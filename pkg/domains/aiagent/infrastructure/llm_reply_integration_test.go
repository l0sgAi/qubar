//go:build integration

package infrastructure

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"interestBar/pkg/conf"
	app "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"
)

// 用独立 Redis 计数模拟已付费的外部操作，模型下一轮报错时也不能重放。
// 不占用自动发帖或联网搜索的真实额度。
func TestReplyModelPaidToolOnce(t *testing.T) {
	t.Parallel()
	testkit.Redis(t)
	for _, proto := range []string{domain.ProtocolOpenAI, domain.ProtocolAnthropic} {
		t.Run(proto, func(t *testing.T) {
			t.Parallel()
			key := "test:aiagent:reply:" + sharedomain.NewID().String()
			testkit.CleanupKeys(t, key)
			tool := fakeReplyTool{domain.ToolWebSearch, func(ctx context.Context, _ app.ToolInput) ([]app.ToolSource, app.ToolStatus, error) {
				if err := redispkg.Client.Incr(ctx, key).Err(); err != nil {
					return nil, app.ToolUnavailable, err
				}
				return []app.ToolSource{{URL: "https://example.org", Text: "展览"}}, app.ToolOK, nil
			}}
			s := replySession(t, replyScope(), 3, 4, tool)
			m := serveReplies(t, proto, modelStep{calls: []app.ToolCall{
				invoke("a", domain.ToolWebSearch, `{"query":"展览"}`),
				invoke("b", domain.ToolWebSearch, `{"query":"展览"}`),
			}}, modelStep{status: 400, text: `{"error":{"code":"unsupported_tools"}}`})
			_, u, err := m.run(t.Context(), s)
			if err == nil || u.Rounds != 2 || len(u.Calls) != 2 || u.Calls[0].Status != app.ToolOK || u.Calls[1].Status != app.ToolLimit || len(m.requests()) != 2 {
				t.Fatal(u, err)
			}
			if n, err := redispkg.Client.Get(t.Context(), key).Int(); err != nil || n != 1 {
				t.Fatal(n, err)
			}
		})
	}
}

// 真实 Redis 双账本 + 两种模型的本地 HTTP 替身，不验证真实模型选词和供应商账单。
func TestReplyWebRewriteBudget(t *testing.T) {
	t.Parallel()
	testkit.Redis(t)
	for _, proto := range []string{domain.ProtocolOpenAI, domain.ProtocolAnthropic} {
		t.Run(proto, func(t *testing.T) {
			t.Parallel()
			for _, limit := range []int{1, 2} {
				scope := webScope()
				ledger := isolatedWebQuota(t, time.Now())
				day, _ := quotaDay(ledger.now())
				var hits atomic.Int32
				srv := fakeBocha(t, func(w http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					var q bochaRequest
					if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.Query != "近期重大新闻" && q.Query != "2026年12月 全球 新闻" {
						t.Error("外发了无效参数或未保留模型查询")
					}
					jsonHandler(200, `{"data":{"webPages":{"value":[{"name":"科技展","url":"https://news.example.org/article","snippet":"今日开幕"}]}}}`)(w, r)
				})
				tool := testWebTool(t, srv.URL)
				tool.consume = ledger.consume
				cfg := conf.AiAgentReplyTools{Enabled: true, WebEnabled: true, AllowedTools: []string{"web_search"}, MaxWebCalls: limit, WebDailyQuota: 3, AgentWebDailyQuota: 2}
				p := app.ResolveReplyPolicy(cfg, domain.ReplyToolsConfig{WebSearch: true, WebDailyQuota: 2}, scope, true)
				session := webSession(t, scope, p, tool)
				m := serveReplies(t, proto,
					modelStep{calls: []app.ToolCall{invoke("bad", domain.ToolWebSearch, `{"query":"13800000000"}`)}},
					modelStep{calls: []app.ToolCall{
						invoke("fix", domain.ToolWebSearch, `{"query":"近期重大新闻"}`),
						invoke("follow", domain.ToolWebSearch, `{"query":"2026年12月 全球 新闻"}`),
					}},
					modelStep{text: `{"content":"科技展今日开幕","used_sources":[1]}`})
				m.req.UserPrompt = "@miemie 总结最近的大新闻。"
				draft, u, err := m.run(t.Context(), session)
				if err != nil || draft.Content != "科技展今日开幕" || len(draft.UsedSources) != 1 || int(hits.Load()) != limit || len(u.Calls) != 3 || u.Calls[0].Status != app.ToolInvalid {
					t.Fatalf("本地纠错后执行或计费异常：%+v %+v %d %v", draft, u, hits.Load(), err)
				}
				retry := m.requests()[1]
				if !strings.Contains(retry, "invalid") || !strings.Contains(retry, `"tools":`) || strings.Contains(retry, "13800000000") {
					t.Fatal("未安全回填可修正状态")
				}
				for _, field := range []string{"total", scope.AgentID.String()} {
					n, err := redispkg.Client.HGet(t.Context(), ledger.key(day), field).Int()
					if err != nil || n != limit {
						t.Fatalf("双账本预期 %d 实际 %d，%v", limit, n, err)
					}
				}
			}
		})
	}
}
