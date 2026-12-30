package application

import (
	"context"
	"errors"
	"testing"

	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

type testPlans struct{ err error }

func (p *testPlans) Resolve(context.Context, uuid.UUID, uuid.UUID, string, string) (PostTerms, error) {
	if p.err != nil {
		return PostTerms{}, p.err
	}
	return PostTerms{Expanded: []string{"Sony"}}, nil
}

func TestSmartSearchWindow(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc, _ := makeFixture(4, 1, 2)
	plans := &testPlans{}
	svc.SetRewriteReader(plans)
	q := Query{Keyword: "索尼", Viewer: sharedomain.NewID(), Mode: "smart", RewriteID: "first"}
	page, err := svc.Search(ctx, q, 2, "")
	if err != nil || !page.HasMore {
		t.Fatal(err)
	}
	if p, err := svc.Search(ctx, q, 10, page.Cursor); err != nil || len(p.Items) != 5 {
		t.Fatal("有效计划未能续页", err)
	}
	for _, change := range []func(*Query){
		func(q *Query) { q.Mode = "normal"; q.RewriteID = "" },
		func(q *Query) { q.RewriteID = "next" },
		func(q *Query) { q.Tab = "post" },
		func(q *Query) { q.CircleID = sharedomain.NewID() },
		func(q *Query) { q.Viewer = sharedomain.NewID() },
	} {
		next := q
		change(&next)
		if _, err = svc.Search(ctx, next, 2, page.Cursor); !errors.Is(err, ErrInvalid) {
			t.Fatal("游标未绑定原计划、查看者、页签、模式和范围")
		}
	}
	plans.err = context.DeadlineExceeded
	if _, err = svc.Search(ctx, q, 2, page.Cursor); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("读取超时应允许原计划重试，得到 %v", err)
	}
	plans.err = nil
	if next, err := svc.Search(ctx, q, 2, page.Cursor); err != nil || len(next.Items) != 2 {
		t.Fatalf("应可重试同一游标，得到 %v", err)
	}
	plans.err = ErrInvalid
	if _, err = svc.Search(ctx, q, 2, page.Cursor); !errors.Is(err, ErrInvalid) {
		t.Fatal("过期计划仍可翻页")
	}
	if _, err = svc.Search(ctx, Query{Keyword: q.Keyword, Viewer: q.Viewer}, 2, ""); err != nil {
		t.Fatal("过期计划影响普通搜索")
	}
	for _, bad := range []Query{
		{Keyword: q.Keyword, Viewer: q.Viewer, Mode: "smart"},
		{Keyword: q.Keyword, Viewer: q.Viewer, Mode: "normal", RewriteID: "first"},
	} {
		if _, err = svc.Search(ctx, bad, 2, ""); !errors.Is(err, ErrInvalid) {
			t.Fatal("未拒绝模式与计划不一致的请求")
		}
	}
}
