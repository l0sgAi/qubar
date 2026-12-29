//go:build integration

// share_integration_test.go 分享记录仓储（PG）与分享数缓存（Redis）对开发栈的集成测试（make test-integration，#232）。
package infrastructure_test

import (
	"sync"
	"sync/atomic"
	"testing"

	"interestBar/pkg/domains/share/domain"
	"interestBar/pkg/domains/share/infrastructure"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
)

func TestMain(m *testing.M) { testkit.Main(m) }

func newShare(user, post uuid.UUID) *domain.PostShare {
	return &domain.PostShare{ID: sharedomain.NewID(), UserID: user, PostID: post}
}

// 一人一帖只插入一次：重复插入 created=false，记录数只按分享人计；Delete 只删指定行。
func TestShareRepo_CreateDedupAndCount(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	repo := infrastructure.NewPostShareRepository(db)
	ctx := t.Context()
	postID := sharedomain.NewID()
	testkit.CleanupRows(t, "domains.post_share", "post_id", postID)
	a, b := sharedomain.NewID(), sharedomain.NewID()

	first := newShare(a, postID)
	for i, s := range []struct {
		share *domain.PostShare
		want  bool
	}{
		{first, true},
		{newShare(a, postID), false}, // 同一用户再分享：新主键也不插入
		{newShare(b, postID), true},
		{newShare(b, postID), false},
	} {
		created, err := repo.Create(ctx, s.share)
		if err != nil || created != s.want {
			t.Fatalf("step %d Create = %v, %v; want %v", i, created, err, s.want)
		}
	}
	if n, err := repo.CountByPost(ctx, postID); err != nil || n != 2 {
		t.Fatalf("CountByPost = %d, %v; want 2", n, err)
	}

	// 回滚只删刚插入的那行，另一个用户的记录保留
	if err := repo.Delete(ctx, first.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if n, err := repo.CountByPost(ctx, postID); err != nil || n != 1 {
		t.Fatalf("CountByPost after delete = %d, %v; want 1", n, err)
	}
	if created, err := repo.Create(ctx, newShare(a, postID)); err != nil || !created {
		t.Fatalf("re-share after rollback = %v, %v; want created", created, err)
	}
}

// 并发：同一用户同时插入只有一个成功（唯一索引兜底，不依赖应用层锁）。
func TestShareRepo_ConcurrentSameUser(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	repo := infrastructure.NewPostShareRepository(db)
	ctx := t.Context()
	user, postID := sharedomain.NewID(), sharedomain.NewID()
	testkit.CleanupRows(t, "domains.post_share", "post_id", postID)

	var created atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			ok, err := repo.Create(ctx, newShare(user, postID))
			if err != nil {
				t.Errorf("Create: %v", err)
				return
			}
			if ok {
				created.Add(1)
			}
		})
	}
	wg.Wait()
	if created.Load() != 1 {
		t.Fatalf("created = %d, want exactly 1", created.Load())
	}
	if n, err := repo.CountByPost(ctx, postID); err != nil || n != 1 {
		t.Fatalf("CountByPost = %d, %v; want 1", n, err)
	}
}

// 按同一帖的查询开始顺序刷新。模拟详情回种、并发分享、失败撤销与旧查询迟到。
func TestShareCountCache_ConcurrentRefresh(t *testing.T) {
	t.Parallel()
	testkit.Redis(t)
	cache := infrastructure.NewShareCountCache()
	ctx := t.Context()
	postID := sharedomain.NewID()
	key, marker := redispkg.GetPostShareCountKey(postID), redispkg.GetPostShareRefreshKey(postID)
	testkit.CleanupKeys(t, key, marker)
	begin := func() uuid.UUID {
		t.Helper()
		token := sharedomain.NewID()
		if err := cache.BeginRefresh(ctx, postID, token); err != nil {
			t.Fatal(err)
		}
		if ttl := redispkg.Client.TTL(ctx, marker).Val(); ttl <= 0 {
			t.Fatalf("pending refresh TTL = %v, want > 0", ttl)
		}
		return token
	}
	finish := func(token uuid.UUID, n int64, want bool) {
		t.Helper()
		if ok, err := cache.FinishRefresh(ctx, postID, token, n); err != nil || ok != want {
			t.Fatalf("FinishRefresh(%d) = %v, %v; want %v", n, ok, err, want)
		}
	}
	if _, ok, err := cache.Get(ctx, postID); err != nil || ok {
		t.Fatalf("Get on cold key = ok %v, %v", ok, err)
	}
	old, latest := begin(), begin()
	if err := redispkg.SeedPostShareCounts(ctx, map[uuid.UUID]int64{postID: 3}); err != nil {
		t.Fatal(err)
	}
	finish(old, 2, false)
	finish(latest, 3, true)
	if n, _, _ := cache.Get(ctx, postID); n != 3 {
		t.Fatalf("refresh after read seed = %d, want 3", n)
	}
	if ttl := redispkg.Client.TTL(ctx, key).Val(); ttl <= 0 {
		t.Fatalf("refreshed key TTL = %v, want > 0", ttl)
	}
	// 另一位用户触发的统计重算也看见了待投递的第 4 条明细，并提前抬高缓存。
	pending := begin()
	if fixed, err := redispkg.ReconcilePostShareCounts(map[uuid.UUID]int64{postID: 4}); err != nil || fixed != 1 {
		t.Fatalf("reconcile before rollback = %d, %v; want 1 fixed", fixed, err)
	}
	finish(begin(), 3, true)
	finish(pending, 4, false)
	if n, _, _ := cache.Get(ctx, postID); n != 3 {
		t.Fatalf("late count after rollback = %d, want 3", n)
	}
	finish(begin(), 0, true)
	if n, err := redispkg.Client.Exists(ctx, key, marker).Result(); err != nil || n != 0 {
		t.Fatalf("keys after last rollback = %d, %v; want 0", n, err)
	}
}

// 统计消费者落库后只升不降，不写冷 key。
func TestShareCountCache_Reconcile(t *testing.T) {
	t.Parallel()
	testkit.Redis(t)
	cache := infrastructure.NewShareCountCache()
	ctx := t.Context()
	postID := sharedomain.NewID()
	testkit.CleanupKeys(t, redispkg.GetPostShareCountKey(postID))
	if _, err := redispkg.SeedPostShareCount(ctx, postID, 4); err != nil {
		t.Fatal(err)
	}

	// 校准：低于 PG 抬高，高于 PG 不降；不存在的 key 跳过
	other := sharedomain.NewID()
	testkit.CleanupKeys(t, redispkg.GetPostShareCountKey(other))
	fixed, err := redispkg.ReconcilePostShareCounts(map[uuid.UUID]int64{postID: 6, other: 9})
	if err != nil || fixed != 1 {
		t.Fatalf("Reconcile up = %d, %v; want 1 fixed", fixed, err)
	}
	if v, _, _ := cache.Get(ctx, postID); v != 6 {
		t.Fatalf("after raise = %d, want 6", v)
	}
	if redispkg.Client.Exists(ctx, redispkg.GetPostShareCountKey(other)).Val() != 0 {
		t.Fatal("reconcile must not create missing keys")
	}
	if fixed, err := redispkg.ReconcilePostShareCounts(map[uuid.UUID]int64{postID: 2}); err != nil || fixed != 0 {
		t.Fatalf("Reconcile down = %d, %v; want no-op", fixed, err)
	}
	if v, _, _ := cache.Get(ctx, postID); v != 6 {
		t.Fatalf("after lower reconcile = %d, want 6 kept", v)
	}
}
