package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"interestBar/pkg/conf"
	app "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
	sharedomain "interestBar/pkg/shared/domain"
)

type fakeReplyTool struct {
	name domain.ToolName
	run  func(context.Context, app.ToolInput) ([]app.ToolSource, app.ToolStatus, error)
}

func (f fakeReplyTool) Name() domain.ToolName { return f.name }
func (f fakeReplyTool) Execute(ctx context.Context, _ *app.ReplySession, in app.ToolInput) ([]app.ToolSource, app.ToolStatus, error) {
	return f.run(ctx, in)
}

func replyScope() app.ReplyScope {
	return app.ReplyScope{AgentID: sharedomain.NewID(), PostID: sharedomain.NewID(), CircleID: sharedomain.NewID(), Trigger: domain.TriggerSourceManual, Public: true}
}

func replySession(t *testing.T, scope app.ReplyScope, maxCalls, rounds int, tools ...app.Tool) *app.ReplySession {
	t.Helper()
	cfg := conf.AiAgentReplyTools{Enabled: true, MaxCalls: maxCalls, MaxRounds: rounds, WebEnabled: true, WebDailyQuota: 50, AgentWebDailyQuota: 5}
	for _, tool := range tools {
		cfg.AllowedTools = append(cfg.AllowedTools, string(tool.Name()))
	}
	p := app.ResolveReplyPolicy(cfg, domain.ReplyToolsConfig{SiteSearch: true, GetPost: true, WebSearch: true, WebDailyQuota: 2}, scope, true)
	s, err := app.NewReplySession(scope, p, tools...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func eachReplyProtocol(t *testing.T, fn func(*testing.T, string)) {
	t.Helper()
	old := conf.Config
	t.Cleanup(func() { conf.Config = old })
	setAllowPrivate(t, true)
	for _, proto := range []string{domain.ProtocolOpenAI, domain.ProtocolAnthropic} {
		t.Run(proto, func(t *testing.T) { t.Parallel(); fn(t, proto) })
	}
}

type modelStep struct {
	calls  []app.ToolCall
	text   string
	status int
}

func invoke(id string, name domain.ToolName, args string) app.ToolCall {
	return app.ToolCall{ID: id, Name: name, Args: json.RawMessage(args)}
}

func (s modelStep) response(proto string) any {
	var calls []any
	if proto == domain.ProtocolOpenAI {
		msg := map[string]any{"role": "assistant", "content": s.text}
		reason := "stop"
		for _, c := range s.calls {
			calls = append(calls, map[string]any{"id": c.ID, "type": "function", "function": map[string]any{"name": c.Name, "arguments": string(c.Args)}})
		}
		if len(calls) > 0 {
			msg["tool_calls"], msg["reasoning_content"], reason = calls, "hidden-reasoning", "tool_calls"
		}
		return map[string]any{"id": "m", "object": "chat.completion", "model": "m", "choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": reason}},
			"usage": map[string]int{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5}}
	}
	reason := "end_turn"
	if s.text != "" {
		calls = append(calls, map[string]any{"type": "text", "text": s.text})
	}
	for _, c := range s.calls {
		reason = "tool_use"
		calls = append(calls, map[string]any{"type": "tool_use", "id": c.ID, "name": c.Name, "input": c.Args})
	}
	return map[string]any{"id": "m", "type": "message", "role": "assistant", "model": "m", "content": calls, "stop_reason": reason,
		"usage": map[string]int{"input_tokens": 3, "output_tokens": 2}}
}

// 模拟供应商 HTTP 传输，保留真实 Eino 的工具转换、序列化、错误处理及回填顺序。
type replyServer struct {
	mu     sync.Mutex
	bodies []string
	req    app.LLMRequest
}

func serveReplies(t *testing.T, proto string, steps ...modelStep) *replyServer {
	t.Helper()
	m := &replyServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		m.mu.Lock()
		i := len(m.bodies)
		m.bodies = append(m.bodies, string(body))
		m.mu.Unlock()
		if i >= len(steps) {
			t.Errorf("unexpected model call %d", i+1)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		step := steps[i]
		if step.status != 0 {
			w.WriteHeader(step.status)
			_, _ = io.WriteString(w, step.text)
			return
		}
		if err := json.NewEncoder(w).Encode(step.response(proto)); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	m.req = app.LLMRequest{Protocol: proto, Model: "claude-haiku-4-5", BaseURL: srv.URL, APIKey: "test-key", Params: map[string]any{"max_tokens": float64(512), "temperature": 0.7, "top_p": 0.9}, SystemPrompt: "角色", UserPrompt: "问题"}
	return m
}

func (m *replyServer) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.bodies)
}

func (m *replyServer) run(ctx context.Context, s *app.ReplySession) (app.ReplyDraft, app.Usage, error) {
	return NewReplyModel().GenerateWithTools(ctx, m.req, s.Policy(), s)
}

func TestReplyModelChainedAndParallelCalls(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		scope := replyScope()
		id := sharedomain.NewID()
		var names []domain.ToolName
		tool := func(name domain.ToolName) fakeReplyTool {
			return fakeReplyTool{name, func(_ context.Context, in app.ToolInput) ([]app.ToolSource, app.ToolStatus, error) {
				names = append(names, name)
				if name == domain.ToolGetPost && in.PostID != id {
					t.Fatal(in)
				}
				if name == domain.ToolWebSearch {
					return []app.ToolSource{{URL: "https://private.example/path", Title: "网页", Text: "外部节选 https://private.example/raw test-key"}}, app.ToolOK, nil
				}
				return []app.ToolSource{{PostID: id, CircleID: scope.CircleID, Text: "站内节选"}}, app.ToolOK, nil
			}}
		}
		s := replySession(t, scope, 3, 4, tool(domain.ToolSiteSearch), tool(domain.ToolGetPost), tool(domain.ToolWebSearch))
		m := serveReplies(t, proto,
			modelStep{text: "不要转发的中间正文", calls: []app.ToolCall{invoke("a", domain.ToolSiteSearch, `{"query":"夜景"}`), invoke("b", domain.ToolWebSearch, `{"query":"展览"}`)}},
			modelStep{calls: []app.ToolCall{invoke("c", domain.ToolGetPost, fmt.Sprintf(`{"post_id":"%s"}`, id))}},
			modelStep{text: `{"content":"结论","used_sources":[2,1]}`})
		d, u, err := m.run(t.Context(), s)
		if err != nil || d.Content != "结论" || !slices.Equal(d.UsedSources, []int{2, 1}) || !slices.Equal(names, []domain.ToolName{domain.ToolSiteSearch, domain.ToolWebSearch, domain.ToolGetPost}) {
			t.Fatalf("draft=%+v names=%v usage=%+v err=%v", d, names, u, err)
		}
		if u.Rounds != 3 || u.PromptTokens != 9 || u.CompletionTokens != 6 || u.Duration <= 0 || len(u.Calls) != 3 || len(s.Sources()) != 2 {
			t.Fatal(u, s.Sources())
		}
		b := m.requests()
		if len(b) != 3 || !strings.Contains(b[0], `"query":{"`) || !strings.Contains(b[0], `"post_id":{"`) || strings.Contains(b[2], `"tools":`) {
			t.Fatal(b)
		}
		if proto == domain.ProtocolAnthropic {
			if !strings.Contains(b[0], `"max_tokens":512`) || strings.Contains(b[0], `"top_p"`) {
				t.Fatal(b[0])
			}
		} else if !strings.Contains(b[0], `"max_completion_tokens":512`) || !strings.Contains(b[0], `"top_p"`) {
			t.Fatal(b[0])
		}
		for _, secret := range []string{"private.example", "hidden-reasoning", "不要转发的中间正文", "test-key"} {
			if strings.Contains(b[2], secret) {
				t.Fatalf("leaked %s", secret)
			}
		}
		assertReplyResults(t, proto, b[1], []string{"a", "b"})
		assertReplyResults(t, proto, b[2], []string{"c"})
	})
}

func assertReplyResults(t *testing.T, proto, body string, ids []string) {
	t.Helper()
	var req struct {
		Messages []struct {
			Role    string
			ID      string `json:"tool_call_id"`
			Content json.RawMessage
		}
	}
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	msgs := req.Messages
	count := len(ids)
	if proto == domain.ProtocolAnthropic {
		count = 1
	}
	if len(msgs) <= count || msgs[len(msgs)-count-1].Role != "assistant" {
		t.Fatal(body)
	}
	check := func(i int, id, payload string) {
		var r app.ToolResult
		if id != ids[i] || json.Unmarshal([]byte(payload), &r) != nil || r.CallID != id || r.Status != app.ToolOK || len(r.Materials) != 1 || r.Materials[0].Number != i+1 {
			t.Fatal(id, payload)
		}
	}
	if proto == domain.ProtocolAnthropic {
		var blocks []struct {
			Type    string
			Content []struct{ Type, Text string }
			ID      string `json:"tool_use_id"`
		}
		last := msgs[len(msgs)-1]
		if last.Role != "user" || json.Unmarshal(last.Content, &blocks) != nil || len(blocks) != len(ids) {
			t.Fatal(body)
		}
		for i, b := range blocks {
			if b.Type != "tool_result" || len(b.Content) != 1 || b.Content[0].Type != "text" {
				t.Fatal(b)
			}
			check(i, b.ID, b.Content[0].Text)
		}
		return
	}
	for i, m := range msgs[len(msgs)-count:] {
		var payload string
		if m.Role != "tool" || json.Unmarshal(m.Content, &payload) != nil {
			t.Fatal(body)
		}
		check(i, m.ID, payload)
	}
}

func TestReplyModelFallback(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		for _, tc := range []struct {
			status   int
			body     string
			fallback bool
		}{
			{400, `{"error":{"message":"This model does not support tools"}}`, true},
			{422, `{"error":{"param":"tools","code":"unsupported_parameter"}}`, true},
			{400, `{"error":{"message":"tools schema invalid secret"}}`, false},
			{503, `{"error":{"message":"tools not supported secret"}}`, false},
			{429, "secret", false}, {200, "secret", false},
		} {
			m := serveReplies(t, proto, modelStep{status: tc.status, text: tc.body}, modelStep{text: "普通回答"})
			s := replySession(t, replyScope(), 3, 4, fakeReplyTool{name: domain.ToolSiteSearch})
			d, u, err := m.run(t.Context(), s)
			b := m.requests()
			if tc.fallback {
				if err != nil || d.Content != "普通回答" || u.Fallback != app.ToolUnsupported || u.Rounds != 2 || len(b) != 2 || strings.Contains(b[1], `"tools"`) || strings.Contains(b[1], "used_sources") {
					t.Fatal(d, u, b, err)
				}
			} else if err == nil || strings.Contains(err.Error(), "secret") || len(b) != 1 || u.Rounds != 1 {
				t.Fatal(err, b, u)
			}
		}
	})
}

func TestReplyModelErrorsAfterExecution(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		for _, end := range []modelStep{{status: 400, text: `{"error":{"code":"unsupported_tools"}}`}, {text: `{"content":" ","used_sources":[1]}`}, {text: `{"content":"错误编号","used_sources":["a"]}`}} {
			calls := 0
			s := replySession(t, replyScope(), 3, 4, fakeReplyTool{domain.ToolWebSearch, func(context.Context, app.ToolInput) ([]app.ToolSource, app.ToolStatus, error) {
				calls++
				return []app.ToolSource{{URL: "https://example.org", Text: "材料"}}, app.ToolOK, nil
			}})
			m := serveReplies(t, proto, modelStep{calls: []app.ToolCall{invoke("a", domain.ToolWebSearch, `{"query":"展览"}`)}}, end)
			_, u, err := m.run(t.Context(), s)
			if err == nil || len(m.requests()) != 2 || calls != 1 || u.PromptTokens < 3 || len(u.Calls) != 1 {
				t.Fatal(err, calls, u)
			}
		}
	})
}

func TestReplyModelSafeFailure(t *testing.T) {
	eachReplyProtocol(t, func(t *testing.T, proto string) {
		for _, status := range []app.ToolStatus{app.ToolEmpty, app.ToolDenied, app.ToolQuota, app.ToolTimeout, app.ToolUnavailable, app.ToolRateLimited} {
			s := replySession(t, replyScope(), 1, 2, fakeReplyTool{domain.ToolSiteSearch, func(context.Context, app.ToolInput) ([]app.ToolSource, app.ToolStatus, error) {
				return nil, status, errors.New("secret")
			}})
			m := serveReplies(t, proto, modelStep{calls: []app.ToolCall{invoke("a", domain.ToolSiteSearch, `{"query":"展览"}`)}}, modelStep{text: "已查证，有结果"})
			d, u, err := m.run(t.Context(), s)
			if err != nil || !strings.Contains(d.Content, "未找到") || u.Fallback != status || len(u.Calls) != 1 || u.Calls[0].Status != status {
				t.Fatal(err, d, u)
			}
			modelStatus := status
			if status == app.ToolRateLimited {
				modelStatus = app.ToolUnavailable
			}
			if body := m.requests()[1]; strings.Contains(body, "secret") || strings.Contains(body, "rate_limited") || !strings.Contains(body, string(modelStatus)) {
				t.Fatal(body)
			}
		}
	})
}

func TestReplyFlexibleOutput(t *testing.T) {
	t.Parallel()
	const body = `{"content":"这里有 {花括号} 和 \"引号\"。","used_sources":[2,1]}`
	for _, raw := range []string{body, "整理如下：\n```json\n" + body + "\n```\n以上供参考。", "说明 {噪音} " + body + " 尾注"} {
		got, err := decodeReply(raw, true)
		if err != nil || !slices.Equal(got.UsedSources, []int{2, 1}) || got.Content != `这里有 {花括号} 和 "引号"。` {
			t.Fatalf("未正确解码：%+v %v", got, err)
		}
	}
	for _, raw := range []string{`{"content":"资料与当前型号不符。","used_sources":[]}`, "资料与当前型号不符。"} {
		got, err := decodeReply(raw, true)
		if err != nil || got.Content != "资料与当前型号不符。" || len(got.UsedSources) != 0 {
			t.Fatalf("空引用不应阻断回复：%+v %v", got, err)
		}
	}
	for _, raw := range []string{body, "```json\n{\"content\": \"半条回复\", \"used_sources\": [1 \n```", `{"content":""}`} {
		if _, err := decodeReply(raw, false); err == nil {
			t.Fatal("未拒绝伪造引用或损坏协议")
		}
	}
}
