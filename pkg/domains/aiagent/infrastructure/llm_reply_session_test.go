package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"interestBar/pkg/conf"
	app "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
	sharedomain "interestBar/pkg/shared/domain"
)

func TestReplyModelBudgetsAndInvalidCalls(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		valid := func(id string) app.ToolCall { return invoke(id, domain.ToolSiteSearch, `{"query":"夜景"}`) }
		for _, tc := range []struct {
			name  string
			calls []app.ToolCall
			want  []app.ToolStatus
			stop  bool
		}{
			{"over", []app.ToolCall{valid("a"), valid("b"), valid("c"), valid("d")}, []app.ToolStatus{app.ToolEmpty, app.ToolEmpty, app.ToolEmpty, app.ToolLimit}, false},
			{"duplicate", []app.ToolCall{valid("a"), valid("a")}, []app.ToolStatus{app.ToolEmpty, app.ToolInvalid}, true},
			{"empty-id", []app.ToolCall{valid("")}, []app.ToolStatus{app.ToolInvalid}, true},
			{"malformed", []app.ToolCall{invoke("a", domain.ToolSiteSearch, `{"query":2}`), invoke("b", domain.ToolSiteSearch, `{"query":"x","id":"secret"}`), invoke("c", domain.ToolSiteSearch, `{"query":"x","query":"y"}`), valid("d")}, []app.ToolStatus{app.ToolInvalid, app.ToolInvalid, app.ToolInvalid, app.ToolLimit}, false},
			// 本组只启用站内搜索，明确区分未知工具与未启用工具。
			{"unauthorized", []app.ToolCall{
				invoke("a", "secret", `{}`),
				invoke("b", domain.ToolWebSearch, `{"query":"secret"}`),
				invoke("c", domain.ToolGetPost, fmt.Sprintf(`{"post_id":"%s"}`, sharedomain.NewID())),
			}, []app.ToolStatus{app.ToolInvalid, app.ToolDenied, app.ToolDenied}, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				hits := 0
				s := replySession(t, replyScope(), 3, 4, fakeReplyTool{domain.ToolSiteSearch, func(context.Context, app.ToolInput) ([]app.ToolSource, app.ToolStatus, error) {
					hits++
					return nil, app.ToolEmpty, nil
				}})
				m := serveReplies(t, proto, modelStep{calls: tc.calls}, modelStep{text: "回答"})
				_, u, err := m.run(t.Context(), s)
				if (err != nil) != tc.stop || len(u.Calls) != len(tc.want) {
					t.Fatal(u, err)
				}
				for i, want := range tc.want {
					if u.Calls[i].Status != want {
						t.Fatal(i, u.Calls[i], want)
					}
					if want == app.ToolEmpty {
						hits--
					}
				}
				if hits != 0 {
					t.Fatal("工具执行次数不符", hits)
				}
				if !tc.stop {
					b := m.requests()[1]
					if strings.Contains(b, "secret") || strings.Contains(b, `"tools":`) {
						t.Fatal(b)
					}
				}
			})
		}
	})
}

type observedReplyExecutor struct {
	app.ToolExecutor
	results []app.ToolResult
}

func (e *observedReplyExecutor) Execute(ctx context.Context, call app.ToolCall) (app.ToolResult, error) {
	r, err := e.ToolExecutor.Execute(ctx, call)
	e.results = append(e.results, r)
	return r, err
}

// 已启用详情工具时，猜测 ID 的拒绝状态由会话定义。模型层须原样回填安全状态，
// 同时确保未执行详情读取，未登记材料，也未把原始参数或虚假引用交给下一轮。
func TestReplyModelGuessedPostID(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		hits := 0
		s := replySession(t, replyScope(), 1, 2, fakeReplyTool{domain.ToolGetPost, func(context.Context, app.ToolInput) ([]app.ToolSource, app.ToolStatus, error) {
			hits++
			return nil, app.ToolEmpty, nil
		}})
		observer := &observedReplyExecutor{ToolExecutor: s}
		id := sharedomain.NewID().String()
		call := invoke("guess", domain.ToolGetPost, fmt.Sprintf(`{"post_id":"%s"}`, id))
		m := serveReplies(t, proto, modelStep{calls: []app.ToolCall{call}}, modelStep{text: `{"content":"已查证","used_sources":[1]}`})
		d, u, err := NewReplyModel().GenerateWithTools(t.Context(), m.req, s.Policy(), observer)
		if err != nil || hits != 0 || len(s.Sources()) != 0 || len(observer.results) != 1 || len(u.Calls) != 1 {
			t.Fatal(err, hits, s.Sources(), observer.results, u)
		}
		r := observer.results[0]
		if r.CallID != call.ID || r.Status == "" || r.Status == app.ToolOK || len(r.Materials) != 0 ||
			u.Calls[0].Name != call.Name || u.Calls[0].Status != r.Status || u.Fallback != r.Status {
			t.Fatal(r, u)
		}
		if len(d.UsedSources) != 0 || !strings.Contains(d.Content, "未找到") {
			t.Fatal(d)
		}
		payload, err := json.Marshal(r)
		b := m.requests()
		if err != nil || len(b) != 2 || !strings.Contains(b[1], fmt.Sprintf("%q", payload)) ||
			strings.Contains(b[1], id) || strings.Contains(b[1], "post_id") || strings.Contains(b[1], "materials") {
			t.Fatal(err, b)
		}
	})
}

func TestReplyModelStopsAtRoundLimit(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		hits := 0
		s := replySession(t, replyScope(), 3, 2, fakeReplyTool{domain.ToolSiteSearch, func(context.Context, app.ToolInput) ([]app.ToolSource, app.ToolStatus, error) {
			hits++
			return nil, app.ToolEmpty, nil
		}})
		m := serveReplies(t, proto, modelStep{calls: []app.ToolCall{invoke("a", domain.ToolSiteSearch, `{"query":"a"}`)}}, modelStep{calls: []app.ToolCall{invoke("b", domain.ToolSiteSearch, `{"query":"b"}`)}})
		_, u, err := m.run(t.Context(), s)
		if !errors.Is(err, errReplyBudget) || hits != 1 || u.Rounds != 2 || strings.Contains(m.requests()[1], `"tools":`) {
			t.Fatal(u, hits, err)
		}
	})
}

func TestReplyModelCancellation(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		hits := 0
		s := replySession(t, replyScope(), 3, 4, fakeReplyTool{domain.ToolSiteSearch, func(context.Context, app.ToolInput) ([]app.ToolSource, app.ToolStatus, error) {
			hits++
			cancel()
			return nil, app.ToolEmpty, nil
		}})
		m := serveReplies(t, proto, modelStep{calls: []app.ToolCall{invoke("a", domain.ToolSiteSearch, `{"query":"a"}`), invoke("b", domain.ToolSiteSearch, `{"query":"b"}`)}})
		_, u, err := m.run(ctx, s)
		if !errors.Is(err, context.Canceled) || u.Rounds != 1 || hits != 1 || len(m.requests()) != 1 {
			t.Fatal(u, hits, err)
		}
		_, u, err = m.run(ctx, s)
		if !errors.Is(err, context.Canceled) || u.Rounds != 0 {
			t.Fatal(u, err)
		}
	})
}

func TestReplyModelTotalDeadline(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		s := replySession(t, replyScope(), 3, 4, fakeReplyTool{name: domain.ToolSiteSearch})
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		defer srv.Close()
		defer close(release)
		p := s.Policy()
		p.TimeoutSec = 1
		req := app.LLMRequest{Protocol: proto, BaseURL: srv.URL, Model: "m", APIKey: "test-key", UserPrompt: "问题"}
		_, u, err := NewReplyModel().GenerateWithTools(t.Context(), req, p, s)
		if !errors.Is(err, context.DeadlineExceeded) || u.Rounds != 1 || u.Duration > 3*time.Second {
			t.Fatal(u, err)
		}
	})
}

func TestReplyModelContextLength(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		s := replySession(t, replyScope(), 3, 4, fakeReplyTool{name: domain.ToolSiteSearch})
		m := serveReplies(t, proto, modelStep{text: strings.Repeat("大", 30000)})
		m.req.UserPrompt = strings.Repeat("x", maxReplyContext)
		_, u, err := m.run(t.Context(), s)
		if !errors.Is(err, errReplyBudget) || u.Rounds != 0 {
			t.Fatal(u, err)
		}
		m.req.UserPrompt = strings.Repeat("x", maxReplyContext/2)
		_, u, err = m.run(t.Context(), s)
		if !errors.Is(err, errReplyBudget) || u.Rounds != 1 || u.PromptTokens != 3 {
			t.Fatal(u, err)
		}
	})
}

func TestReplyModelIsolationAndPlainGenerate(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		model := NewReplyModel()
		var wg sync.WaitGroup
		for _, name := range []domain.ToolName{domain.ToolSiteSearch, domain.ToolWebSearch, domain.ToolGetPost} {
			s := replySession(t, replyScope(), 3, 4, fakeReplyTool{name: name})
			m := serveReplies(t, proto, modelStep{text: "你好"}, modelStep{text: "普通"})
			wg.Go(func() {
				d, u, err := model.GenerateWithTools(t.Context(), m.req, s.Policy(), s)
				if err != nil || d.Content != "你好" || len(u.Calls) != 0 || u.Rounds != 1 {
					t.Error(u, d, err)
					return
				}
				plain, err := NewLLMCaller().Generate(t.Context(), m.req)
				if err != nil || plain.Content != "普通" || plain.PromptTokens != 3 || plain.CompletionTokens != 2 {
					t.Error(plain, err)
					return
				}
				b := m.requests()
				for _, other := range []domain.ToolName{domain.ToolSiteSearch, domain.ToolGetPost, domain.ToolWebSearch} {
					if strings.Contains(b[0], `"name":"`+string(other)+`"`) != (name == other) {
						t.Error(name, b[0])
					}
				}
				if strings.Contains(b[1], `"tools":`) || strings.Contains(b[1], "used_sources") {
					t.Error(b[1])
				}
			})
		}
		wg.Wait()
	})
}

func TestReplyModelRejectsPrivateBaseURL(t *testing.T) {
	old := conf.Config
	t.Cleanup(func() { conf.Config = old })
	setAllowPrivate(t, false)
	for _, proto := range []string{domain.ProtocolOpenAI, domain.ProtocolAnthropic} {
		s := replySession(t, replyScope(), 3, 4, fakeReplyTool{name: domain.ToolGetPost})
		m := serveReplies(t, proto)
		if _, _, err := m.run(t.Context(), s); err == nil || len(m.requests()) != 0 {
			t.Fatal(err, m.requests())
		}
	}
}
