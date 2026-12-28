//go:build integration

package infrastructure

import (
	"context"
	"testing"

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
