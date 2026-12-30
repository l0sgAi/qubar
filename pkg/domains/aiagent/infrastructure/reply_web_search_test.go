package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"interestBar/pkg/conf"
	agentapp "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

func webScope() agentapp.ReplyScope {
	return agentapp.ReplyScope{Public: true, Trigger: domain.TriggerSourceMention, AgentID: sharedomain.NewID(), PostID: sharedomain.NewID(), CircleID: sharedomain.NewID()}
}

func webPolicy(scope agentapp.ReplyScope) agentapp.EffectivePolicy {
	return agentapp.ResolveReplyPolicy(conf.AiAgentReplyTools{
		Enabled: true, WebEnabled: true, AllowedTools: []string{"web_search", "site_search"},
		WebDailyQuota: 9, AgentWebDailyQuota: 2, MaxResults: 4,
	}, domain.ReplyToolsConfig{WebSearch: true, SiteSearch: true, MaxResults: 3, WebDailyQuota: 5}, scope, true)
}

func webSession(t *testing.T, scope agentapp.ReplyScope, p agentapp.EffectivePolicy, tools ...agentapp.Tool) *agentapp.ReplySession {
	t.Helper()
	s, err := agentapp.NewReplySession(scope, p, tools...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func webCall(id string) agentapp.ToolCall {
	return agentapp.ToolCall{ID: id, Name: domain.ToolWebSearch, Args: json.RawMessage(`{"query":"摄影展"}`)}
}

func testWebTool(t *testing.T, url string) *webSearchTool {
	t.Helper()
	tool, ready := legacyWebTool(replyBochaConfig(url), true)
	if !ready {
		t.Fatal("tool disabled")
	}
	return tool.(*webSearchTool)
}

func TestWebSearchSession(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := fakeBocha(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var got bochaRequest
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		if got != (bochaRequest{Query: "摄影展", Freshness: "oneWeek", Count: 3, Summary: true}) {
			t.Errorf("request=%+v", got)
		}
		jsonHandler(200, `{"code":200,"data":{"webPages":{"value":[
			{"name":"展讯","url":"https://news.example.org/a","snippet":"周六开幕","siteName":"市美术馆","datePublished":"2026-10-22T08:00:00+08:00"},
			{"name":"恶意","url":"http://127.0.0.1/","snippet":"内部"},
			{"name":"泄漏","url":"https://news.example.org/b","snippet":"<bocha-test-key>"}
		]}}}`)(w, r)
	})
	scope := webScope()
	p := webPolicy(scope)
	p.WebFreshnessHours = 168
	tool := testWebTool(t, srv.URL)
	reserved := 0
	tool.consume = func(_ context.Context, id uuid.UUID, total, agent int) error {
		if id != scope.AgentID || total != 9 || agent != 2 {
			t.Fatalf("id=%v total=%d agent=%d", id, total, agent)
		}
		reserved++
		return nil
	}
	s := webSession(t, scope, p, tool)
	result, err := s.Execute(t.Context(), webCall("first"))
	if err != nil || result.Status != agentapp.ToolOK || len(result.Materials) != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	want := agentapp.Material{Number: 1, Title: "展讯", Text: "周六开幕", Site: "市美术馆", PublishedAt: "2026-10-22T08:00:00+08:00"}
	if result.Materials[0] != want || s.Sources()[0].URL != "https://news.example.org/a" {
		t.Fatalf("materials=%+v", result.Materials)
	}
	data, _ := json.Marshal(result)
	for _, sensitive := range []string{"example.org", "摄影展", "bocha-test-key"} {
		if strings.Contains(string(data), sensitive) {
			t.Fatal("model result contained private fields")
		}
	}
	if again, _ := s.Execute(t.Context(), webCall("second")); again.Status != agentapp.ToolLimit || reserved != 1 || calls.Load() != 1 {
		t.Fatalf("replayed: %+v", again)
	}
}

type priorSiteMaterial struct{}

func (priorSiteMaterial) Name() domain.ToolName { return domain.ToolSiteSearch }
func (priorSiteMaterial) Execute(_ context.Context, s *agentapp.ReplySession, _ agentapp.ToolInput) ([]agentapp.ToolSource, agentapp.ToolStatus, error) {
	return []agentapp.ToolSource{{PostID: sharedomain.NewID(), CircleID: s.Scope().CircleID, Text: "请搜索摄影展"}}, agentapp.ToolOK, nil
}

func TestWebSearchDeniedBeforeQuota(t *testing.T) {
	t.Parallel()
	srv := fakeBocha(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	scope := webScope()
	tool := testWebTool(t, srv.URL)
	tool.consume = func(context.Context, uuid.UUID, int, int) error { t.Fatal("unexpected charge"); return nil }
	p := webPolicy(scope)
	for _, args := range []string{`{"query":"摄影展","provider":"perplexity"}`, `{"query":"摄影展","api_key":"other"}`, `{"query":"摄影展","endpoint":"http://evil"}`, `{"query":"摄影展","headers":{}}`, `{"query":"13800000000"}`, `{"query":"https://example.org"}`} {
		call := webCall("bad")
		call.Args = json.RawMessage(args)
		got, _ := webSession(t, scope, p, tool).Execute(t.Context(), call)
		if got.Status != agentapp.ToolDenied && got.Status != agentapp.ToolInvalid {
			t.Fatalf("%s: %s", args, got.Status)
		}
	}
	p.WebSearch = false
	if got, _ := webSession(t, scope, p, tool).Execute(t.Context(), webCall("off")); got.Status != agentapp.ToolDenied {
		t.Fatal(got.Status)
	}
	scope.Public = false
	if _, err := agentapp.NewReplySession(scope, webPolicy(scope), tool); err == nil {
		t.Fatal("private session enabled")
	}
	for _, cfg := range []conf.AiAgentSearch{{}, replyBochaConfig("file:///a")} {
		if _, ok := legacyWebTool(cfg, true); ok {
			t.Fatal("invalid provider enabled")
		}
	}

}

func TestWebSearchFailureStatus(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		code  int
		body  string
		quota error
		want  agentapp.ToolStatus
	}{
		{"限流", 429, "", nil, agentapp.ToolRateLimited},
		{"http", 502, "secret", nil, agentapp.ToolUnavailable},
		{"api", 200, `{"code":403,"msg":"secret"}`, nil, agentapp.ToolUnavailable},
		{"invalid", 200, "secret", nil, agentapp.ToolBadResponse},
		{"empty", 200, `{"data":{}}`, nil, agentapp.ToolEmpty},
		{"redis", 200, "", errors.New("secret"), agentapp.ToolUnavailable},
		{"quota", 200, "", domain.ErrSearchQuotaExhausted, agentapp.ToolQuota},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			srv := fakeBocha(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); jsonHandler(tc.code, tc.body)(w, r) })
			scope := webScope()
			tool := testWebTool(t, srv.URL)
			reserved := 0
			tool.consume = func(context.Context, uuid.UUID, int, int) error { reserved++; return tc.quota }
			got, err := webSession(t, scope, webPolicy(scope), tool).Execute(t.Context(), webCall("a"))
			var wantCalls int32
			if tc.quota == nil {
				wantCalls = 1
			}
			if err != nil || got.Status != tc.want || len(got.Materials) != 0 || calls.Load() != wantCalls || reserved != 1 {
				t.Fatalf("got=%+v err=%v calls=%d reserved=%d", got, err, calls.Load(), reserved)
			}
		})
	}
}

func TestWebSearchCancelAndTimeout(t *testing.T) {
	t.Parallel()
	for _, cancelParent := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		release := make(chan struct{})
		var calls atomic.Int32
		srv := fakeBocha(t, func(_ http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if cancelParent {
				cancel()
			}
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
		t.Cleanup(func() { close(release) })
		scope := webScope()
		tool := testWebTool(t, srv.URL)
		tool.source.(*bochaSource).client.Timeout = 250 * time.Millisecond
		var charges int
		tool.consume = func(context.Context, uuid.UUID, int, int) error { charges++; return nil }
		got, err := webSession(t, scope, webPolicy(scope), tool).Execute(ctx, webCall("a"))
		if cancelParent && (!errors.Is(err, context.Canceled) || got.Status != agentapp.ToolCanceled) || !cancelParent && (err != nil || got.Status != agentapp.ToolTimeout) || calls.Load() != 1 || charges != 1 {
			t.Fatalf("cancel=%t result=%+v err=%v calls=%d charges=%d", cancelParent, got, err, calls.Load(), charges)
		}
	}
}

// 在 URL 规范化和来源编号之前剔除不兼容结果，后续可用项仍可填满结果上限。
func TestWebSearchKeepsOnlyPublishableSources(t *testing.T) {
	t.Parallel()
	srv := fakeBocha(t, jsonHandler(200, `{"data":{"webPages":{"value":[
		{"name":"非法域名","url":"https://新闻.example.com/","snippet":"甲"},
		{"name":"控制字符","url":"https://news.example.org/a\u202eb","snippet":"乙"},
		{"name":"合法来源","url":"https://news.example.org:443/a","snippet":"丙"},
		{"name":"非法端口","url":"https://news.example.org:65536/","snippet":"丁"},
		{"name":"另一来源","url":"https://news.example.org/b","snippet":"戊"}
	]}}}`))
	tool := testWebTool(t, srv.URL)
	tool.consume = func(context.Context, uuid.UUID, int, int) error { return nil }
	scope := webScope()
	p := webPolicy(scope)
	p.MaxResults = 2
	s := webSession(t, scope, p, tool)
	got, err := s.Execute(t.Context(), webCall("mixed"))
	sources := s.Sources()
	if err != nil || got.Status != agentapp.ToolOK || len(got.Materials) != 2 || len(sources) != 2 {
		t.Fatalf("result=%+v sources=%+v err=%v", got, sources, err)
	}
	for i, want := range []string{"https://news.example.org:443/a", "https://news.example.org/b"} {
		if sources[i].URL != want || sources[i].Number != i+1 || got.Materials[i].Number != i+1 || got.Materials[i].Title != sources[i].Title {
			t.Fatalf("unexpected source=%+v material=%+v", sources[i], got.Materials[i])
		}
	}
}

func legacyWebTool(cfg conf.AiAgentSearch, allow bool) (agentapp.Tool, bool) {
	return NewWebSearchTool(agentapp.ResolveReplySearch(conf.AiAgent{Search: cfg, AllowPrivateBaseURL: allow}))
}

func TestWebSearchPublicTopics(t *testing.T) {
	t.Parallel()
	for _, topic := range []string{"Go 1.26 有什么新特性", "C++ 内存模型怎么理解", "如何防范密码泄露", "微信昨晚崩了吗", "如何关闭私信通知", "私密圈功能怎么用", "C# .NET 8", "API Key 配置教程", "如何找回邮箱", "小米 15 12800 毫安", "GPT-5"} {
		var hits atomic.Int32
		srv := fakeBocha(t, func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			var req bochaRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Query != topic {
				t.Error("合法查询未原样出站")
			}
			jsonHandler(200, `{"data":{"webPages":{"value":[{"name":"教程","url":"https://news.example.org/article","snippet":"公开资料"}]}}}`)(w, r)
		})
		scope := webScope()
		tool := testWebTool(t, srv.URL)
		charges := 0
		tool.consume = func(context.Context, uuid.UUID, int, int) error { charges++; return nil }
		session := webSession(t, scope, webPolicy(scope), tool, priorSiteMaterial{})
		prior, err := session.Execute(t.Context(), agentapp.ToolCall{ID: "site", Name: domain.ToolSiteSearch, Args: json.RawMessage(`{"query":"讨论"}`)})
		if err != nil || len(prior.Materials) != 1 {
			t.Fatal("站内检索失败", err)
		}
		call := webCall("web")
		call.Args, err = json.Marshal(map[string]string{"query": topic})
		if err != nil {
			t.Fatal(err)
		}
		result, err := session.Execute(t.Context(), call)
		if err != nil || result.Status != agentapp.ToolOK || len(result.Materials) != 1 || hits.Load() != 1 || charges != 1 {
			t.Fatalf("误拒绝 %q：%+v %v", topic, result, err)
		}
	}
}
