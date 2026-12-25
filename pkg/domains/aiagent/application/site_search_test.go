package application

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

type siteSearchStub struct {
	hits               []uuid.UUID
	posts              map[uuid.UUID]PostExcerpt
	searchErr, readErr error
	onSearch, onRead   func()
	searched, read     int
	scope              ReplyScope
	query              string
	size               int
	ids                []uuid.UUID
}

func (s *siteSearchStub) Search(_ context.Context, scope ReplyScope, q string, size int) ([]uuid.UUID, error) {
	s.searched++
	s.scope, s.query, s.size = scope, q, size
	if s.onSearch != nil {
		s.onSearch()
	}
	return s.hits, s.searchErr
}

func (s *siteSearchStub) ReadPublicPosts(_ context.Context, _ ReplyScope, ids []uuid.UUID) (map[uuid.UUID]PostExcerpt, error) {
	s.read++
	s.ids = slices.Clone(ids)
	if s.onRead != nil {
		s.onRead()
	}
	return s.posts, s.readErr
}

func siteScope() ReplyScope {
	return ReplyScope{AgentID: sharedomain.NewID(), PostID: sharedomain.NewID(), CircleID: sharedomain.NewID(), Public: true, Trigger: domain.TriggerSourceManual}
}

func siteSession(t *testing.T, scope ReplyScope, stub *siteSearchStub, limit, budget int) *ReplySession {
	t.Helper()
	policy := ResolveReplyPolicy(conf.AiAgentReplyTools{
		Enabled: true, AllowedTools: []string{"site_search"}, MaxQueryChars: 4, MaxSummaryChars: 20, MaxMaterialChars: budget,
	}, domain.ReplyToolsConfig{SiteSearch: true, Scope: scope.Scope, MaxResults: limit}, scope, false)
	s, err := NewReplySession(scope, policy, NewSiteSearchTool(stub, stub))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func siteCall(args string) ToolCall {
	return ToolCall{ID: "search", Name: domain.ToolSiteSearch, Args: json.RawMessage(args)}
}

func TestSiteSearchScope(t *testing.T) {
	t.Parallel()
	s := siteScope()
	if id, ok := s.SiteSearchCircle(); !ok || id != s.CircleID {
		t.Fatal("全局默认须同圈")
	}
	s.Scope = domain.ScopeAllPublic
	if id, ok := s.SiteSearchCircle(); !ok || id != uuid.Nil {
		t.Fatal("全局显式全站权限未生效")
	}
	s.AgentCircleID = &s.CircleID
	if _, ok := s.SiteSearchCircle(); ok {
		t.Fatal("圈内机器人越权全站")
	}
	s.Scope = domain.ScopeCurrentCircle
	if id, ok := s.SiteSearchCircle(); !ok || id != s.CircleID {
		t.Fatal("圈内机器人应可搜当前圈")
	}
	other := sharedomain.NewID()
	for _, mutate := range []func(*ReplyScope){
		func(s *ReplyScope) { s.AgentCircleID = &other },
		func(s *ReplyScope) { s.Public = false },
		func(s *ReplyScope) { s.CircleID = uuid.Nil },
		func(s *ReplyScope) { s.Scope = "unknown" },
		func(s *ReplyScope) { s.Trigger = domain.TriggerSourceAuto },
	} {
		bad := s
		mutate(&bad)
		if _, ok := bad.SiteSearchCircle(); ok {
			t.Fatalf("错误放行：%+v", bad)
		}
	}
}

func TestSiteSearchStrictQuery(t *testing.T) {
	t.Parallel()
	for _, args := range []string{
		`{"query":" "}`, `{"query":"一二三四五"}`, `{"query":42}`, `{"query":{"match_all":{}}}`,
		`{"query":"a","query":"b"}`, `{"query":"a","size":1}`, `{"query":"a","viewer_id":"x"}`,
		`{"query":"a","circle_id":"x"}`, `{"query":"a","search_after":[]}`, `{"query":"a","dsl":{}}`,
	} {
		stub := &siteSearchStub{}
		got, err := siteSession(t, siteScope(), stub, 2, 0).Execute(t.Context(), siteCall(args))
		if err != nil || got.Status != ToolInvalid || stub.searched != 0 || stub.read != 0 {
			t.Fatalf("无效参数 %s：%+v %v", args, got, err)
		}
	}
}

func TestSiteSearchBatchAndOrder(t *testing.T) {
	t.Parallel()
	scope := siteScope()
	scope.AgentCircleID = &scope.CircleID
	first, second, gone, foreign := sharedomain.NewID(), sharedomain.NewID(), sharedomain.NewID(), sharedomain.NewID()
	now := time.Now().UTC()
	stub := &siteSearchStub{
		hits: []uuid.UUID{scope.PostID, gone, foreign, second, second, uuid.Nil, first},
		posts: map[uuid.UUID]PostExcerpt{
			first:   {ID: first, CircleID: scope.CircleID, Title: "<b>标题</b>", Summary: "夜景😀" + strings.Repeat("中", 30), Content: "私有正文", CreateTime: now},
			second:  {ID: second, CircleID: scope.CircleID, Title: "第二", Summary: "要点 https://example.org/a user@example.org 13812345678"},
			foreign: {ID: foreign, CircleID: sharedomain.NewID(), Summary: "已移圈"},
		},
	}
	s := siteSession(t, scope, stub, 3, 0)
	got, err := s.Execute(t.Context(), siteCall(`{"query":" 夜景对焦 "}`))
	if err != nil || got.Status != ToolOK || len(got.Materials) != 2 {
		t.Fatalf("检索失败：%+v %v", got, err)
	}
	if stub.searched != 1 || stub.read != 1 || stub.query != "夜景对焦" || stub.size != 7 || stub.scope.CircleID != scope.CircleID ||
		!slices.Equal(stub.ids, []uuid.UUID{gone, foreign, second, first}) {
		t.Fatalf("未按候选顺序去重后批量读取：%+v", stub)
	}
	a, b := got.Materials[0], got.Materials[1]
	if a.Number != 1 || a.PostID != second.String() || a.Text != "要点" || b.Number != 2 || b.PostID != first.String() || b.Title != "标题" ||
		b.Text != "夜景😀"+strings.Repeat("中", 17) || !b.Truncated || b.PublishedAt != now.Format(time.RFC3339) {
		t.Fatalf("材料不符：%+v", got.Materials)
	}
	if !s.CanReadPost(first) || !s.CanReadPost(second) || s.CanReadPost(gone) || s.CanReadPost(foreign) || s.Sources()[0].CircleID != scope.CircleID {
		t.Fatal("详情授权或来源圈子不符")
	}
	if siteSession(t, scope, stub, 3, 0).CanReadPost(first) {
		t.Fatal("跨会话授权")
	}
}

func TestSiteSearchOnlyReturnedIDsAuthorized(t *testing.T) {
	t.Parallel()
	scope := siteScope()
	scope.Scope = domain.ScopeAllPublic
	other, first, second := sharedomain.NewID(), sharedomain.NewID(), sharedomain.NewID()
	stub := &siteSearchStub{hits: []uuid.UUID{first, second}, posts: map[uuid.UUID]PostExcerpt{
		first: {ID: first, CircleID: other, Summary: "摘要"}, second: {ID: second, CircleID: other, Summary: "未返回"},
	}}
	for _, tc := range []struct{ limit, budget int }{{1, 0}, {2, 1}} {
		s := siteSession(t, scope, stub, tc.limit, tc.budget)
		got, err := s.Execute(t.Context(), siteCall(`{"query":"全站"}`))
		if err != nil || len(got.Materials) != 1 || !s.CanReadPost(first) || s.CanReadPost(second) || stub.scope.Scope != domain.ScopeAllPublic {
			t.Fatalf("结果上限或材料预算失效：%+v %v", got, err)
		}
	}
}

func TestSiteSearchFailureAndCancellation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		want  ToolStatus
		reads int
	}{
		{"empty", ToolEmpty, 0}, {"filtered", ToolEmpty, 1}, {"index", ToolUnavailable, 0}, {"visibility", ToolUnavailable, 1},
		{"timeout", ToolTimeout, 0}, {"cancelSearch", ToolCanceled, 0}, {"cancelRead", ToolCanceled, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			scope, id := siteScope(), sharedomain.NewID()
			stub := &siteSearchStub{hits: []uuid.UUID{id}, posts: map[uuid.UUID]PostExcerpt{id: {ID: id, CircleID: scope.CircleID, Summary: "不可返回"}}}
			switch tc.name {
			case "empty":
				stub.hits = nil
			case "filtered":
				stub.posts = nil
			case "index":
				stub.searchErr = errors.New("敏感查询")
			case "visibility":
				stub.readErr = errors.New("敏感查询")
			case "timeout":
				stub.searchErr = context.DeadlineExceeded
			case "cancelSearch":
				stub.onSearch = cancel
			case "cancelRead":
				stub.onRead = cancel
			}
			s := siteSession(t, scope, stub, 2, 0)
			got, err := s.Execute(ctx, siteCall(`{"query":"搜索"}`))
			if got.Status != tc.want || stub.read != tc.reads || len(got.Materials) != 0 || s.CanReadPost(id) || err != nil && strings.Contains(err.Error(), "敏感查询") {
				t.Fatalf("失败或取消时泄漏数据：%+v %v", got, err)
			}
		})
	}
}

func TestSiteSearchPrivateText(t *testing.T) {
	t.Parallel()
	for _, value := range []string{
		"微信号：demo_ID-88", "微信 demo77", "WeChat=sample", "QQ: 1234567",
		"手机：+86 138 1234 5678", "电话 010-12345678", "邮箱：abc+demo@example.org",
		"token=sample", "Bearer sample.jwt.value", "password: 'sample value'", "Cookie: sid=sample",
		"api-key=sample", "API_KEY: sample", "AccessKeyId=sample", "secret_access_key=sample",
		"signature=sample", "token&#61;sample", "token=<b>sample</b>", "Bearer&nbsp;sample",
		"git+ssh://example.org/path", "mailto:demo@example.org",
	} {
		if got := siteSearchText("公开 " + value + " 材料"); got != "公开 材料" {
			t.Errorf("清洗 %q 后得到 %q", value, got)
		}
	}
}

func TestSiteSearchRedactsBeforeClipping(t *testing.T) {
	t.Parallel()
	scope := siteScope()
	id, masked := sharedomain.NewID(), sharedomain.NewID()
	// 原文的第 20 个字符在敏感值中间。清洗后，预算应留给后面的公开文字。
	stub := &siteSearchStub{hits: []uuid.UUID{masked, id}, posts: map[uuid.UUID]PostExcerpt{
		masked: {ID: masked, CircleID: scope.CircleID, Title: "无摘要", Summary: "微信号:example token=sample"},
		id: {ID: id, CircleID: scope.CircleID, Title: "夜景 微信号：abcdefghijklmnopqrst " + strings.Repeat("星", 30),
			Summary: "对焦 Bearer abcdefghijklmnopqrst " + strings.Repeat("月", 30)},
	}}
	s := siteSession(t, scope, stub, 2, 27)
	got, err := s.Execute(t.Context(), siteCall(`{"query":"夜景"}`))
	if err != nil || got.Status != ToolOK || len(got.Materials) != 1 || s.CanReadPost(masked) || !s.CanReadPost(id) {
		t.Fatalf("纯敏感摘要不得登记来源或授权详情：%+v %v", got, err)
	}
	m := got.Materials[0]
	if m.Title != "夜景 "+strings.Repeat("星", 17) || m.Text != "对焦 月月月月" || !m.Truncated || s.RemainingChars() != 0 {
		t.Fatalf("清洗与截断顺序不符：%+v", m)
	}
	if sources := s.Sources(); len(sources) != 1 || sources[0].Title != m.Title || sources[0].Text != m.Text {
		t.Fatalf("服务端来源与入模材料不一致：%+v", sources)
	}
}
