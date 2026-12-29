//go:build integration

package composition

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	collectapp "interestBar/pkg/domains/collect/application"
	collectdomain "interestBar/pkg/domains/collect/domain"
	collectinfra "interestBar/pkg/domains/collect/infrastructure"
	commentdomain "interestBar/pkg/domains/comment/domain"
	commentinfra "interestBar/pkg/domains/comment/infrastructure"
	likeapp "interestBar/pkg/domains/like/application"
	likeinfra "interestBar/pkg/domains/like/infrastructure"
	postapp "interestBar/pkg/domains/post/application"
	postinfra "interestBar/pkg/domains/post/infrastructure"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// 固定在事件已投递、尚未落库的时刻，避免依赖消费者调度时机。
type pendingPublisher struct{}

func (pendingPublisher) PublishPostLike(context.Context, uuid.UUID, uuid.UUID, int64) error {
	return nil
}
func (pendingPublisher) PublishCommentLike(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int64) error {
	return nil
}
func (pendingPublisher) PublishPostCollect(context.Context, uuid.UUID, uuid.UUID, int64) error {
	return nil
}

func pendingLikes(t *testing.T, user uuid.UUID, kind string, canceled, added uuid.UUID) {
	t.Helper()
	svc := likeapp.NewLikeService(likeinfra.NewPostLikeCache(), likeinfra.NewCommentLikeCache(), pendingPublisher{})
	svc.SetPostTarget(&likePostTarget{delegate: newPostService(NewDeps())})
	svc.SetCommentTarget(&likeCommentTarget{delegate: newCommentService(NewDeps())})
	for _, in := range []likeapp.ToggleInput{
		{Type: kind, TargetID: canceled, Action: "unlike"},
		{Type: kind, TargetID: added, Action: "like"},
	} {
		res, err := svc.Toggle(t.Context(), user, in)
		if err != nil || res.IsLiked != (in.Action == "like") {
			t.Fatalf("Toggle(%+v) = %+v, %v", in, res, err)
		}
	}
}

func TestPendingPostLike(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	user := newInteractionUser(t)
	canceled, added := newTestPost(t, db), newTestPost(t, db)
	insertInteraction(t, db, "post_like", "post_id", user, canceled)
	pendingLikes(t, user, "post", canceled, added)
	svc := newPostService(NewDeps())
	checkPending(t, redispkg.GetUserPostLikeListKey(user), redispkg.GetUserPostLikeLoadedKey(user), canceled, added, func() map[uuid.UUID]bool {
		likes, _, err := svc.BatchCheckInteractions(t.Context(), user, []uuid.UUID{canceled, added, sharedomain.NewID()})
		if err != nil {
			t.Fatal(err)
		}
		return likes
	})
	if liked, err := svc.IsLikedByUser(t.Context(), user, canceled); err != nil || liked {
		t.Fatalf("IsLikedByUser = %v, %v", liked, err)
	}
}

func TestPendingCommentLike(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	user, post := newInteractionUser(t), newTestPost(t, db)
	repo := commentinfra.NewCommentRepository(db)
	add := func(root *uuid.UUID) uuid.UUID {
		c := &commentdomain.Comment{PostID: post, RootID: root, UserID: sharedomain.NewID(), Content: "测试评论"}
		if err := repo.Create(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		testkit.CleanupRows(t, "domains.comment", "id", c.ID)
		testkit.CleanupRows(t, "domains.comment_like", "comment_id", c.ID)
		return c.ID
	}
	root := add(nil)
	canceled, added := add(&root), add(&root)
	add(&root) // 另一个 miss 强制走 PG，旧赞也会出现在全量快照里
	insertInteraction(t, db, "comment_like", "comment_id", user, canceled)
	pendingLikes(t, user, "comment", canceled, added)
	svc := newCommentService(NewDeps())
	checkPending(t, redispkg.GetUserCommentLikeListKey(user), redispkg.GetUserCommentLikeLoadedKey(user), canceled, added, func() map[uuid.UUID]bool {
		res, err := svc.GetReplies(t.Context(), user, root, 20, 1, "")
		if err != nil || len(res.Items) != 3 {
			t.Fatalf("GetReplies = %+v, %v", res, err)
		}
		likes := make(map[uuid.UUID]bool)
		for _, reply := range res.Items {
			likes[reply.ID] = reply.Liked
		}
		return likes
	})
	if liked, err := svc.IsLikedByUser(t.Context(), user, canceled); err != nil || liked {
		t.Fatalf("IsLikedByUser = %v, %v", liked, err)
	}
}

func TestPendingPostCollect(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	user := newInteractionUser(t)
	canceled, added := newTestPost(t, db), newTestPost(t, db)
	testkit.CleanupRows(t, "domains.post_collect", "user_id", user)
	insertInteraction(t, db, "post_collect", "post_id", user, canceled)
	// 收藏流水同步更新，使用并发查询已读到的旧快照，复现晚到的 PG 结果。
	snapshot := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	defer snapshot.Rollback()
	repo := postinfra.NewPostRepository(snapshot)
	if ok, err := repo.IsCollected(t.Context(), user, canceled); err != nil || !ok {
		t.Fatalf("snapshot = %v, %v", ok, err)
	}
	svc := collectapp.NewCollectService(collectinfra.NewPostCollectCache(), collectinfra.NewPostCollectRepository(db), pendingPublisher{})
	svc.SetPostTarget(&collectPostTarget{delegate: newPostService(NewDeps())})
	for _, in := range []collectapp.ToggleInput{{PostID: canceled, Action: "uncollect"}, {PostID: added, Action: "collect"}} {
		res, err := svc.Toggle(t.Context(), user, in)
		if err != nil || res.IsCollected != (in.Action == "collect") {
			t.Fatalf("Toggle(%+v) = %+v, %v", in, res, err)
		}
	}
	reader := postapp.NewPostService(repo, nil, postinfra.NewPostLikeCache(), postinfra.NewPostCollectCache(), nil, nil)
	checkPending(t, redispkg.GetUserPostCollectListKey(user), redispkg.GetUserPostCollectLoadedKey(user), canceled, added, func() map[uuid.UUID]bool {
		_, collects, err := reader.BatchCheckInteractions(t.Context(), user, []uuid.UUID{canceled, added, sharedomain.NewID()})
		if err != nil {
			t.Fatal(err)
		}
		return collects
	})
}

func checkPending(t *testing.T, zset, marker string, canceled, added uuid.UUID, read func() map[uuid.UUID]bool) {
	t.Helper()
	ctx := t.Context()
	for _, mode := range []string{"1", "0"} {
		if mode == "0" {
			if err := redispkg.Client.Del(ctx, zset).Err(); err != nil {
				t.Fatal(err)
			}
			if err := redispkg.Client.Set(ctx, marker, mode, time.Minute).Err(); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 {
			got := read()
			if got[canceled] || !got[added] {
				t.Errorf("marker=%s canceled=%v added=%v", mode, got[canceled], got[added])
			}
			if got := loadedMarker(t, marker); got != mode {
				t.Errorf("marker = %q, want %q", got, mode)
			}
			if err := redispkg.Client.ZScore(ctx, zset, canceled.String()).Err(); !errors.Is(err, redis.Nil) {
				t.Errorf("marker=%s stale PG value cached", mode)
			}
		}
	}
}

type failedCollectPublisher struct{ cancel context.CancelFunc }

func (p failedCollectPublisher) PublishPostCollect(context.Context, uuid.UUID, uuid.UUID, int64) error {
	p.cancel()
	return errors.New("broker unavailable")
}

// 发布失败时请求上下文可能已取消。独立限时补偿必须同时撤销行、覆盖层与计数。
func TestPendingCollectRollback(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	user, id := newInteractionUser(t), newTestPost(t, db)
	testkit.CleanupRows(t, "domains.post_collect", "user_id", user)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	repo, cache := collectinfra.NewPostCollectRepository(db), collectinfra.NewPostCollectCache()
	svc := collectapp.NewCollectService(cache, repo, failedCollectPublisher{cancel: cancel})
	svc.SetPostTarget(&collectPostTarget{delegate: newPostService(NewDeps())})
	if _, err := svc.Toggle(ctx, user, collectapp.ToggleInput{PostID: id, Action: "collect"}); !errors.Is(err, collectdomain.ErrEventPublishFailed) {
		t.Fatalf("publish error: %v", err)
	}
	if active, err := repo.IsCollected(t.Context(), user, id); err != nil || active {
		t.Fatalf("row active=%v, %v", active, err)
	}
	check, err := cache.BatchCheck(t.Context(), user, []uuid.UUID{id})
	if err != nil || check.Hits[id] || len(check.Missed) != 0 {
		t.Fatalf("pending rollback: %+v, %v", check, err)
	}
	if n, err := redispkg.Client.HGet(t.Context(), redispkg.GetPostStatsKey(id), "collect_count").Int(); err != nil || n != 0 {
		t.Fatalf("rollback count=%d, %v", n, err)
	}
}

// 旧版回填了已取消的收藏，显式再取消可纠正缓存，不能重复扣减其他用户贡献的计数。
func TestPendingCollectRepair(t *testing.T) {
	t.Parallel()
	db, ctx := testkit.PG(t), t.Context()
	user, id := newInteractionUser(t), newTestPost(t, db)
	testkit.CleanupRows(t, "domains.post_collect", "user_id", user)
	key := redispkg.GetUserPostCollectListKey(user)
	if err := redispkg.Client.ZAdd(ctx, key, redis.Z{Score: 1, Member: id.String()}).Err(); err != nil {
		t.Fatal(err)
	}
	if err := redispkg.UpdatePostStatistics(id, &redispkg.PostStatistics{CollectCount: 4}); err != nil {
		t.Fatal(err)
	}
	repo, cache := collectinfra.NewPostCollectRepository(db), collectinfra.NewPostCollectCache()
	svc := collectapp.NewCollectService(cache, repo, failedCollectPublisher{cancel: func() { t.Fatal("unexpected event") }})
	svc.SetPostTarget(&collectPostTarget{delegate: newPostService(NewDeps())})
	if res, err := svc.Toggle(ctx, user, collectapp.ToggleInput{PostID: id, Action: "uncollect"}); err != nil || res.IsCollected {
		t.Fatalf("uncollect: %+v, %v", res, err)
	}
	if err := redispkg.Client.ZScore(ctx, key, id.String()).Err(); !errors.Is(err, redis.Nil) {
		t.Fatalf("stale member: %v", err)
	}
	if n, err := redispkg.Client.HGet(ctx, redispkg.GetPostStatsKey(id), "collect_count").Int(); err != nil || n != 4 {
		t.Fatalf("repair count=%d, %v", n, err)
	}
}
