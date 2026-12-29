package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"interestBar/pkg/conf"
	agentapp "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
)

const testFastKey = "pplx-local-fixture"

type localSearchTransport struct {
	t         *testing.T
	target    *url.URL
	transport http.RoundTripper
}

// 只在测试中替换拨号目标。先检查实际构造的固定 URL，再转发到本机桩。
func (l localSearchTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != "POST" || req.URL.String() != "https://api.perplexity.ai/search" ||
		req.Header.Get("Authorization") != "Bearer "+testFastKey || req.Header.Get("Content-Type") != "application/json" {
		l.t.Error("请求目标、方法或凭据不匹配")
		return nil, errors.New("unexpected request")
	}
	r := req.Clone(req.Context())
	r.URL.Scheme, r.URL.Host, r.Host = l.target.Scheme, l.target.Host, l.target.Host
	return l.transport.RoundTrip(r)
}

func fastConfig() conf.AiAgent {
	return conf.AiAgent{Search: replyBochaConfig(""), ReplySearch: conf.AiAgentReplySearch{Provider: "perplexity", PerplexityAPIKey: testFastKey}}
}

func fastWebTool(t *testing.T, c conf.AiAgent, handler http.HandlerFunc) *webSearchTool {
	t.Helper()
	srv := fakeBocha(t, handler)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	tool, ok := NewWebSearchTool(agentapp.ResolveReplySearch(c), "本周摄影展几点开幕")
	if !ok {
		t.Fatal("未启用 Fast")
	}
	w := tool.(*webSearchTool)
	src := w.source.(*perplexitySource)
	if src.client.Timeout != 4*time.Second || src.client.CheckRedirect == nil {
		t.Fatal("超时或重定向保护错误")
	}
	src.client.Transport = localSearchTransport{t, target, srv.Client().Transport}
	w.consume = func(context.Context, uuid.UUID, int, int) error { return nil }
	return w
}

func TestFastSearchMappingAndCitations(t *testing.T) {
	t.Parallel()
	for h, recency := range map[int]string{0: "", 24: "day", 168: "week", 720: "month"} {
		c := fastConfig()
		want := map[string]any{"query": "摄影展", "max_results": float64(3), "search_type": "fast"}
		if h != 0 {
			c.ReplySearch.Country = "SG"
			c.ReplySearch.Languages = []string{"en", "zh"}
			want["country"] = "SG"
			want["search_language_filter"] = []any{"en", "zh"}
			want["search_recency_filter"] = recency
		}
		var hits atomic.Int32
		tool := fastWebTool(t, c, func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			var got map[string]any
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
				t.Error("请求包含非必要字段或过滤条件错误")
			}
			jsonHandler(200, `{"results":[
    {"title":"私有","url":"http://127.0.0.1/","snippet":"丢弃"},
    {"title":" 展览\n 简介 ","url":"https://1.1.1.1/expo","snippet":" 周六\u0000开幕 ","date":"2026-12-01","last_updated":"2026-12-10","source":"美术馆"},
    {"title":"无发布日期","url":"https://news.example.org/a","snippet":"第二场","last_updated":"2026-11-20"},
    {"title":"时间戳","url":"https://news.example.org/b","snippet":"第三场","date":"2026-12-15T12:00:00+08:00"},
    {"title":"超出限制","url":"https://news.example.org/c","snippet":"第四场"}
   ]}`)(w, r)
		})
		scope := webScope()
		p := webPolicy(scope)
		p.WebFreshnessHours = h
		s := webSession(t, scope, p, tool)
		got, err := s.Execute(t.Context(), webCall("one"))
		m := got.Materials
		if err != nil || got.Status != agentapp.ToolOK || len(m) != 3 || m[0].Title != "展览 简介" || m[0].Text != "周六 开幕" ||
			m[0].Site != "美术馆" || m[0].PublishedAt != "2026-12-01T00:00:00Z" || m[1].PublishedAt != "" || m[2].PublishedAt != "2026-12-15T12:00:00+08:00" {
			t.Fatalf("时效 %d 时归一化错误: %+v %v", h, got, err)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), "https://") || len(s.Sources()) != 3 {
			t.Fatal("模型材料与服务端引用未隔离")
		}
		final := agentapp.NewReplyFinalizer(nil)
		body, err := final.Finalize(t.Context(), s, agentapp.ReplyDraft{Content: "周六开幕", UsedSources: []int{1}})
		if err != nil || !strings.Contains(body, "https://1.1.1.1/expo") || strings.Contains(body, "example.org") {
			t.Fatal("引用不匹配", err)
		}
		if _, err = final.Finalize(t.Context(), s, agentapp.ReplyDraft{Content: "错误", UsedSources: []int{4}}); err == nil {
			t.Fatal("接受了虚构来源")
		}
		if second, _ := s.Execute(t.Context(), webCall("two")); second.Status != agentapp.ToolLimit || hits.Load() != 1 {
			t.Fatal("重复联网")
		}
	}
}

func TestFastSearchFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		code int
		body string
		want agentapp.ToolStatus
	}{
		{"限流", 429, "private", agentapp.ToolRateLimited},
		{"鉴权失败", 401, testFastKey, agentapp.ToolUnavailable},
		{"服务故障", 503, "private", agentapp.ToolUnavailable},
		{"重定向", 307, "", agentapp.ToolUnavailable},
		{"非法响应", 200, `{"results":[]} trailing`, agentapp.ToolBadResponse},
		{"缺字段", 200, `{"error":"private"}`, agentapp.ToolBadResponse},
		{"空值", 200, `{"results":null}`, agentapp.ToolBadResponse},
		{"过大", 200, `{"results":[]}` + strings.Repeat(" ", maxSearchBodyBytes), agentapp.ToolBadResponse},
		{"无结果", 200, `{"results":[]}`, agentapp.ToolEmpty},
		{"不安全", 200, `{"results":[{"title":"标题","url":"https://example.org","snippet":"pplx-local-fixture"}]}`, agentapp.ToolEmpty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			target := fakeBocha(t, func(http.ResponseWriter, *http.Request) { t.Error("请求切换到了博查或重定向目标") })
			c := fastConfig()
			c.Search.Endpoint = target.URL
			c.AllowPrivateBaseURL = true
			tool := fastWebTool(t, c, func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.Header().Set("Location", target.URL)
				jsonHandler(tc.code, tc.body)(w, r)
			})
			scope := webScope()
			s := webSession(t, scope, webPolicy(scope), tool)
			got, err := s.Execute(t.Context(), webCall("one"))
			if err != nil || got.Status != tc.want || len(got.Materials) != 0 || len(s.Sources()) != 0 || hits.Load() != 1 {
				t.Fatalf("错误降级异常: %v %v", got.Status, err)
			}
			body, err := agentapp.NewReplyFinalizer(nil).Finalize(t.Context(), s, agentapp.ReplyDraft{Content: "查证成功"})
			if err != nil || !strings.Contains(body, "未找到可用资料") {
				t.Fatal("无来源仍声称查证成功")
			}
		})
	}
}

func TestFastSearchCancelAndTimeout(t *testing.T) {
	t.Parallel()
	for _, cancelParent := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		release := make(chan struct{})
		var hits atomic.Int32
		tool := fastWebTool(t, fastConfig(), func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if cancelParent {
				cancel()
			}
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
		t.Cleanup(func() { close(release) })
		tool.source.(*perplexitySource).client.Timeout = 250 * time.Millisecond
		scope := webScope()
		got, err := webSession(t, scope, webPolicy(scope), tool).Execute(ctx, webCall("one"))
		if hits.Load() != 1 || cancelParent && (got.Status != agentapp.ToolCanceled || !errors.Is(err, context.Canceled)) ||
			!cancelParent && (got.Status != agentapp.ToolTimeout || err != nil) {
			t.Fatalf("超时或取消异常 %v %v", got.Status, err)
		}
	}
}

type stubReplySearch struct{ calls int }

func (s *stubReplySearch) SearchReply(_ context.Context, q domain.ReplyWebQuery) ([]domain.TopicItem, error) {
	s.calls++
	if q != (domain.ReplyWebQuery{Query: "摄影展", MaxResults: 3}) {
		return nil, domain.ErrWebResponse
	}
	return []domain.TopicItem{{Title: "新供应商", URL: "https://example.org", Snippet: "材料"}}, nil
}

func TestWebSearchProviderSubstitution(t *testing.T) {
	t.Parallel()
	stub := &stubReplySearch{}
	scope := webScope()
	tool := &webSearchTool{source: stub, apiKey: "fixture", question: "周末摄影展", consume: func(context.Context, uuid.UUID, int, int) error { return nil }}
	s := webSession(t, scope, webPolicy(scope), tool)
	got, err := s.Execute(t.Context(), webCall("a"))
	if err != nil || got.Status != agentapp.ToolOK || stub.calls != 1 || len(got.Materials) != 1 || got.Materials[0].Title != "新供应商" {
		t.Fatal("无法替换供应商")
	}
}
