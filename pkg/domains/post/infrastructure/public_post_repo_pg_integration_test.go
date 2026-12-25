//go:build integration

package infrastructure_test

import (
	"context"
	"errors"
	"testing"

	"interestBar/pkg/domains/post/domain"
	"interestBar/pkg/domains/post/infrastructure"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
)

func TestPublicPostRepository_LatestVisibility(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	ctx := t.Context()
	reader := infrastructure.NewPublicPostRepository(db)
	repo := infrastructure.NewPostRepository(db)
	circle := sharedomain.NewID()
	if err := db.Exec(`INSERT INTO domains.circle (id, name, description, rule, creator_id)
		VALUES (?, ?, '', '', ?)`, circle, circle.String(), sharedomain.NewID()).Error; err != nil {
		t.Fatal(err)
	}
	testkit.CleanupRows(t, "domains.circle", "id", circle)
	create := func(status int16) *domain.Post {
		return newPost(t, repo, func(p *domain.Post) {
			p.ID, p.CircleID, p.Status = sharedomain.NewID(), circle, status
			p.MediaExtra = domain.MediaExtraJSON{"private-media"}
		})
	}
	visible := create(domain.PostStatusPublished)
	deleted := create(domain.PostStatusPublished)
	softDelete(t, db, "domains.post", deleted.ID)
	missingCircle := newPost(t, repo, nil)
	ids := []uuid.UUID{deleted.ID, visible.ID, missingCircle.ID, sharedomain.NewID(), visible.ID,
		create(domain.PostStatusReviewing).ID, create(domain.PostStatusRejected).ID, create(domain.PostStatusBlocked).ID}
	rows, err := reader.ListPublicByIDs(ctx, ids, uuid.Nil)
	if err != nil || len(rows) != 1 || rows[0].ID != visible.ID || rows[0].Summary != visible.Summary ||
		rows[0].Content != "" || rows[0].UserID != uuid.Nil || len(rows[0].MediaExtra) != 0 {
		t.Fatalf("公开候选 = %+v, err = %v", rows, err)
	}
	rows, err = reader.ListPublicByIDs(ctx, ids, visible.ID)
	if err != nil || len(rows) != 1 || rows[0].CircleID != circle || rows[0].Title != visible.Title ||
		rows[0].Content != visible.Content || rows[0].CreateTime.IsZero() || rows[0].UserID != uuid.Nil || len(rows[0].MediaExtra) != 0 {
		t.Fatalf("公开详情 = %+v, err = %v", rows, err)
	}
	other := create(domain.PostStatusPublished)
	pair, err := reader.ListPublicByIDs(ctx, []uuid.UUID{visible.ID, other.ID}, visible.ID)
	if err != nil || len(pair) != 2 {
		t.Fatalf("同批读取两帖 = %+v, %v", pair, err)
	}
	for _, p := range pair {
		if (p.ID == visible.ID) != (p.Content != "") {
			t.Fatalf("仅授权的详情行应带正文 %+v", p)
		}
	}
	// 每步只改变一个可见性条件，复读不能沿用旧的成功结果。
	for _, stmt := range []string{
		"UPDATE domains.post SET status = 0 WHERE id = ?",
		"UPDATE domains.post SET status = 1, deleted = 1 WHERE id = ?",
	} {
		if err := db.Exec(stmt, visible.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got, err := reader.ListPublicByIDs(ctx, ids, visible.ID); err != nil || len(got) != 0 {
			t.Fatalf("%s 后仍可见 %v, err = %v", stmt, got, err)
		}
	}
	if err := db.Exec("UPDATE domains.post SET deleted = 0 WHERE id = ?", visible.ID).Error; err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{"join_type = 2", "join_type = 0, status = 2", "status = 1, deleted = 1"} {
		if err := db.Exec("UPDATE domains.circle SET "+fields+" WHERE id = ?", circle).Error; err != nil {
			t.Fatal(err)
		}
		if got, err := reader.ListPublicByIDs(ctx, ids, visible.ID); err != nil || len(got) != 0 {
			t.Fatalf("圈子 %s 后仍可见 %v, err = %v", fields, got, err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if rows, err := reader.ListPublicByIDs(canceled, ids, visible.ID); !errors.Is(err, context.Canceled) || len(rows) != 0 {
		t.Fatalf("取消查询 = %+v, err = %v", rows, err)
	}
}
