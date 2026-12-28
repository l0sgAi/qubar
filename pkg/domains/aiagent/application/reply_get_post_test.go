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

type detailReaderStub struct {
	rows    map[uuid.UUID]PostExcerpt
	err     error
	batches [][]uuid.UUID
	cancel  context.CancelFunc
}

func (r *detailReaderStub) ReadPublicPosts(_ context.Context, _ ReplyScope, ids []uuid.UUID) (map[uuid.UUID]PostExcerpt, error) {
	r.batches = append(r.batches, slices.Clone(ids))
	if r.cancel != nil {
		r.cancel()
	}
	return r.rows, r.err
}

// 模拟站内检索，授权集合仍经真实会话按实际入选结果构建。
type detailSearchStub []ToolSource

func (detailSearchStub) Name() domain.ToolName { return domain.ToolSiteSearch }

func (s detailSearchStub) Execute(context.Context, *ReplySession, ToolInput) ([]ToolSource, ToolStatus, error) {
	return s, ToolOK, nil
}

func detailScope() ReplyScope {
	return ReplyScope{AgentID: sharedomain.NewID(), PostID: sharedomain.NewID(), CircleID: sharedomain.NewID(),
		Trigger: domain.TriggerSourceManual, Public: true, Scope: domain.ScopeCurrentCircle}
}

func detailSession(t *testing.T, scope ReplyScope, reader PublicPostReader, search detailSearchStub, body, total int) *ReplySession {
	t.Helper()
	cfg := conf.AiAgentReplyTools{Enabled: true, AllowedTools: []string{"site_search", "get_post"},
		MaxBodyChars: body, MaxMaterialChars: total, MaxResults: 1}
	saved := domain.ReplyToolsConfig{GetPost: true, SiteSearch: search != nil, Scope: scope.Scope}
	s, err := NewReplySession(scope, ResolveReplyPolicy(cfg, saved, scope, false), NewGetPostTool(reader), search)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func detailCall(id string, postID uuid.UUID) ToolCall {
	return ToolCall{ID: id, Name: domain.ToolGetPost, Args: json.RawMessage(`{"post_id":"` + postID.String() + `"}`)}
}

func TestGetPostOnlyTriggerAndRuneLimits(t *testing.T) {
	t.Parallel()
	scope := detailScope()
	p := PostExcerpt{ID: scope.PostID, CircleID: scope.CircleID, Title: "**标题**", Content: "中文🌱A" + strings.Repeat("长", 5000),
		CreateTime: time.Date(2026, 12, 25, 1, 2, 3, 0, time.UTC)}
	r := &detailReaderStub{rows: map[uuid.UUID]PostExcerpt{p.ID: p}}
	for _, tc := range []struct {
		body, total int
		want        string
	}{
		{4, 100, "中文🌱A"}, {100, 25, "中文🌱"},
	} {
		s := detailSession(t, scope, r, nil, tc.body, tc.total)
		got, err := s.Execute(t.Context(), detailCall("detail", p.ID))
		if err != nil || got.Status != ToolOK || len(got.Materials) != 1 {
			t.Fatalf("读取触发帖 = %+v, %v", got, err)
		}
		m := got.Materials[0]
		if m.Number != 1 || m.PostID != p.ID.String() || m.Title != "标题" || m.Text != tc.want ||
			m.PublishedAt != "2026-12-25T01:02:03Z" || !m.Truncated || s.RemainingChars() != tc.total-22-len([]rune(tc.want)) {
			t.Fatalf("材料 = %+v，剩余 %d", m, s.RemainingChars())
		}
	}
}

func TestGetPostOnlyReturnedIDsInThisSession(t *testing.T) {
	t.Parallel()
	scope := detailScope()
	scope.Trigger, scope.Scope = domain.TriggerSourceMention, domain.ScopeAllPublic
	other, returned, omitted := sharedomain.NewID(), sharedomain.NewID(), sharedomain.NewID()
	search := detailSearchStub{{PostID: returned, CircleID: other, Text: "摘要"}, {PostID: omitted, CircleID: other, Text: "候选"}}
	r := &detailReaderStub{rows: map[uuid.UUID]PostExcerpt{returned: {ID: returned, CircleID: other, Content: "全文"}}}
	session := detailSession(t, scope, r, search, 0, 0)
	got, err := session.Execute(t.Context(), ToolCall{ID: "search", Name: domain.ToolSiteSearch, Args: json.RawMessage(`{"query":"检索"}`)})
	if err != nil || len(got.Materials) != 1 || session.CanReadPost(omitted) {
		t.Fatalf("检索 = %+v, %v", got, err)
	}
	detail, err := session.Execute(t.Context(), detailCall("detail", returned))
	if err != nil || detail.Status != ToolOK || len(detail.Materials) != 1 || detail.Materials[0].Text != "全文" ||
		detail.Materials[0].Number != got.Materials[0].Number || len(session.Sources()) != 1 {
		t.Fatalf("详情未复用来源 = %+v, %v", detail, err)
	}
	for s, id := range map[*ReplySession]uuid.UUID{
		session:                                  omitted,
		detailSession(t, scope, r, search, 0, 0): returned,
		detailSession(t, scope, r, nil, 0, 0):    sharedomain.NewID(),
	} {
		got, err := s.Execute(t.Context(), detailCall("outside", id))
		if err != nil || got.Status != ToolUnavailable || len(got.Materials) != 0 {
			t.Fatalf("未授权 = %+v, %v", got, err)
		}
	}
	if len(r.batches) != 1 || !slices.Equal(r.batches[0], []uuid.UUID{returned}) {
		t.Fatalf("越权 ID 到达仓储 %v", r.batches)
	}
}

func TestGetPostInvalidInput(t *testing.T) {
	t.Parallel()
	scope := detailScope()
	r := &detailReaderStub{}
	for _, arg := range []string{`{"post_id":"https://example.org/post/1"}`, `{"post_id":"abc"}`,
		`{"post_id":"` + uuid.Nil.String() + `"}`, `{"post_id":"` + scope.PostID.String() + `","viewer":"admin"}`} {
		s := detailSession(t, scope, r, nil, 0, 0)
		got, err := s.Execute(t.Context(), ToolCall{ID: "invalid", Name: domain.ToolGetPost, Args: json.RawMessage(arg)})
		if err != nil || got.Status != ToolInvalid || len(r.batches) != 0 {
			t.Fatalf("非法入参 = %+v, %v", got, err)
		}
	}
}

func TestGetPostAndSourceReviewFailClosed(t *testing.T) {
	t.Parallel()
	scope := detailScope()
	id := scope.PostID
	okPost := PostExcerpt{ID: id, CircleID: scope.CircleID, Content: "不可泄露"}
	for _, r := range []*detailReaderStub{
		{},
		{rows: map[uuid.UUID]PostExcerpt{id: {ID: id, CircleID: sharedomain.NewID(), Content: okPost.Content}}},
		{rows: map[uuid.UUID]PostExcerpt{id: {ID: sharedomain.NewID(), CircleID: scope.CircleID, Content: okPost.Content}}},
		{rows: map[uuid.UUID]PostExcerpt{id: okPost}, err: errors.New("数据库异常")},
	} {
		s := detailSession(t, scope, r, nil, 0, 0)
		got, err := s.Execute(t.Context(), detailCall("read", id))
		if !errors.Is(err, r.err) || got.Status != ToolUnavailable || len(got.Materials) != 0 || len(s.Sources()) != 0 {
			t.Fatalf("异常时返回正文 = %+v, %v", got, err)
		}
		if err := NewPostSourceReviewer(r).Recheck(t.Context(), scope, []uuid.UUID{id}); err == nil {
			t.Fatal("来源复核未拦截")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := &detailReaderStub{rows: map[uuid.UUID]PostExcerpt{id: okPost}, cancel: cancel}
	s := detailSession(t, scope, r, nil, 0, 0)
	got, err := s.Execute(ctx, detailCall("cancel", id))
	if !errors.Is(err, context.Canceled) || got.Status != ToolCanceled || len(got.Materials) != 0 || len(s.Sources()) != 0 {
		t.Fatalf("取消时返回正文 = %+v, %v", got, err)
	}
	if err := NewPostSourceReviewer(r).Recheck(ctx, scope, []uuid.UUID{id}); !errors.Is(err, context.Canceled) || len(r.batches) != 1 {
		t.Fatalf("取消后仍执行复核 %v, %v", r.batches, err)
	}
}
