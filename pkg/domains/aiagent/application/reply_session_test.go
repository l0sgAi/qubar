package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"interestBar/pkg/domains/aiagent/domain"
	sharedomain "interestBar/pkg/shared/domain"
)

type contractTool struct {
	name  domain.ToolName
	items []ToolSource
	calls int
	err   error
}

func (f *contractTool) Name() domain.ToolName { return f.name }
func (f *contractTool) Execute(_ context.Context, _ *ReplySession, _ ToolInput) ([]ToolSource, ToolStatus, error) {
	f.calls++
	return f.items, ToolOK, f.err
}

func contractSession(t *testing.T, scope ReplyScope, p EffectivePolicy, tools ...Tool) *ReplySession {
	t.Helper()
	s, err := NewReplySession(scope, p, tools...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func contractCall(t *testing.T, s *ReplySession, id string, name domain.ToolName, args string, want ToolStatus) ToolResult {
	t.Helper()
	r, err := s.Execute(t.Context(), ToolCall{ID: id, Name: name, Args: json.RawMessage(args)})
	if err != nil || r.Status != want || r.CallID != id {
		t.Fatalf("调用 %s 期望 %s，得到 %+v，错误 %v", id, want, r, err)
	}
	return r
}

func TestReplySessionIsolation(t *testing.T) {
	c, saved, scope := contractFixture()
	c.MaxResults, c.MaxSummaryChars, c.MaxBodyChars = 1, 2, 3
	agentCircle := scope.CircleID
	scope.AgentCircleID = &agentCircle
	p := ResolveReplyPolicy(c, saved, scope, true)
	post, excluded := sharedomain.NewID(), sharedomain.NewID()
	site := &contractTool{name: domain.ToolSiteSearch, items: []ToolSource{
		{PostID: scope.PostID, CircleID: scope.CircleID, Text: "原帖"},
		{PostID: excluded, CircleID: sharedomain.NewID(), Text: "跨圈"},
		{PostID: post, CircleID: scope.CircleID, Title: "帖", Text: "中文摘要", Number: 99},
		{PostID: excluded, CircleID: scope.CircleID, Text: "超限"},
	}}
	detail := &contractTool{name: domain.ToolGetPost, items: []ToolSource{{PostID: post, CircleID: scope.CircleID, Text: "你好🙂世界"}}}
	a := contractSession(t, scope, p, site, detail)
	b := contractSession(t, scope, p, site, detail)
	agentCircle = sharedomain.NewID()
	*a.Scope().AgentCircleID = sharedomain.NewID()
	if *a.Scope().AgentCircleID != scope.CircleID || !a.CanReadPost(scope.PostID) || a.CanReadPost(post) {
		t.Fatal("会话应隔离外部指针，且初始只允许触发帖")
	}
	r := contractCall(t, a, "1", site.name, `{"query":"夜景"}`, ToolOK)
	if len(r.Materials) != 1 || r.Materials[0].Number != 1 || r.Materials[0].Text != "中文" || !r.Materials[0].Truncated ||
		!a.CanReadPost(post) || a.CanReadPost(excluded) || b.CanReadPost(post) || len(b.Sources()) != 0 {
		t.Fatalf("搜索授权范围或裁剪错误 %+v", r)
	}
	a.Sources()[0].PostID = excluded
	args := `{"post_id":"` + post.String() + `"}`
	contractCall(t, b, "1", detail.name, args, ToolUnavailable)
	r = contractCall(t, a, "2", detail.name, args, ToolOK)
	if len(r.Materials) != 1 || r.Materials[0].Number != 1 || r.Materials[0].Text != "你好🙂" || !r.Materials[0].Truncated ||
		len(a.Sources()) != 1 || detail.calls != 1 || a.RemainingChars() != p.MaxMaterialChars-6 {
		t.Fatalf("同帖应复用编号并累计预算 %+v", r)
	}
}

func TestReplySessionBudgetAndURL(t *testing.T) {
	c, saved, scope := contractFixture()
	c.MaxMaterialChars = 4
	p := ResolveReplyPolicy(c, saved, scope, true)
	web := &contractTool{name: domain.ToolWebSearch, items: []ToolSource{{URL: "https://example.org/private-path", Title: "举例", Site: "站", Text: "测试"}}}
	s := contractSession(t, scope, p, web)
	r := contractCall(t, s, "web", web.name, `{"query":"公开展会"}`, ToolOK)
	raw, err := json.Marshal(r)
	if err != nil || strings.Contains(string(raw), "example.org") || len(s.Sources()) != 1 || s.Sources()[0].URL != web.items[0].URL ||
		len(r.Materials) != 1 || r.Materials[0].Text != "测" || !r.Materials[0].Truncated || s.RemainingChars() != 0 {
		t.Fatalf("链接或预算错误 %s", raw)
	}
	contractCall(t, s, "again", web.name, `{"query":"公开展会"}`, ToolLimit)
	c.MaxMaterialChars = 1
	p = ResolveReplyPolicy(c, saved, scope, true)
	first, second := sharedomain.NewID(), sharedomain.NewID()
	site := &contractTool{name: domain.ToolSiteSearch, items: []ToolSource{
		{PostID: first, CircleID: scope.CircleID, Title: "标题", Text: "正文"},
		{PostID: second, CircleID: scope.CircleID, Text: "第二条"},
	}}
	s = contractSession(t, scope, p, site)
	contractCall(t, s, "site", site.name, `{"query":"公开展会"}`, ToolOK)
	if !s.CanReadPost(first) || s.CanReadPost(second) || s.RemainingChars() != 0 {
		t.Fatal("预算外候选不得授权")
	}
}

func TestReplySessionRegistrationAndLimits(t *testing.T) {
	c, saved, scope := contractFixture()
	p := ResolveReplyPolicy(c, saved, scope, true)
	web := &contractTool{name: domain.ToolWebSearch}
	for _, tools := range [][]Tool{{nil}, {web, web}, {&contractTool{name: "plugin"}}} {
		if _, err := NewReplySession(scope, p, tools...); err == nil {
			t.Fatal("错误注册未被拒绝")
		}
	}
	s := contractSession(t, scope, p, web)
	const q = `{"query":"城市"}`
	contractCall(t, s, "1", web.name, q, ToolEmpty)
	contractCall(t, s, "2", web.name, q, ToolLimit)
	contractCall(t, s, "2", web.name, q, ToolInvalid)
	contractCall(t, s, "3", web.name, q, ToolLimit)
	if web.calls != 1 {
		t.Fatal("重复联网")
	}
	s = contractSession(t, scope, p, web)
	contractCall(t, s, "1", "unknown", q, ToolInvalid)
	contractCall(t, s, "1", web.name, q, ToolInvalid)
	contractCall(t, s, "3", domain.ToolGetPost, q, ToolDenied)
	contractCall(t, s, "4", web.name, q, ToolLimit)
	if web.calls != 1 {
		t.Fatal("非法调用绕过总次数")
	}
}

func TestReplySessionStrictInput(t *testing.T) {
	c, saved, scope := contractFixture()
	c.MaxQueryChars = 2
	p := ResolveReplyPolicy(c, saved, scope, true)
	site := &contractTool{name: domain.ToolSiteSearch}
	detail := &contractTool{name: domain.ToolGetPost}
	for _, args := range []string{`null`, `{}`, `{"query":null}`, `{"query":7}`, `{"query":"  "}`, `{"query":"超长度"}`,
		`{"Query":"x"}`, `{"query":"x","query":"y"}`, `{"query":"x"}{}`, `{"query":"x","limit":1}`,
		`{"query":"x","user_id":"x"}`, `{"query":"x","scope":"all_public"}`, `{"query":"x","endpoint":"x"}`} {
		s := contractSession(t, scope, p, site)
		contractCall(t, s, "1", site.name, args, ToolInvalid)
	}
	if site.calls != 0 {
		t.Fatal("非法查询进入工具")
	}
	s := contractSession(t, scope, p, site, detail)
	contractCall(t, s, "1", site.name, `{"query":"中🙂"}`, ToolEmpty)
	contractCall(t, s, "2", detail.name, `{"post_id":"https://example.org"}`, ToolInvalid)
	contractCall(t, s, "3", detail.name, `{"post_id":"`+scope.PostID.String()+`"}`, ToolEmpty)
	if site.calls != 1 || detail.calls != 1 {
		t.Fatal("合法参数未执行")
	}
}

func TestReplySessionFailureDoesNotGrantAccess(t *testing.T) {
	c, saved, scope := contractFixture()
	p := ResolveReplyPolicy(c, saved, scope, true)
	post := sharedomain.NewID()
	site := &contractTool{name: domain.ToolSiteSearch, err: errors.New("internal"),
		items: []ToolSource{{PostID: post, CircleID: scope.CircleID, Text: "错误材料"}}}
	s := contractSession(t, scope, p, site)
	call := ToolCall{ID: "1", Name: site.name, Args: json.RawMessage(`{"query":"城市"}`)}
	r, err := s.Execute(t.Context(), call)
	if !errors.Is(err, site.err) || r.Status != ToolUnavailable || len(r.Materials) != 0 || s.CanReadPost(post) || s.RemainingChars() != p.MaxMaterialChars {
		t.Fatal("失败不得登记材料")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err = s.Execute(ctx, call); !errors.Is(err, context.Canceled) || r.Status != ToolCanceled {
		t.Fatal("未响应取消")
	}
	ctx, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	if r, err = s.Execute(ctx, call); !errors.Is(err, context.DeadlineExceeded) || r.Status != ToolTimeout || site.calls != 1 {
		t.Fatal("未响应超时")
	}
}
