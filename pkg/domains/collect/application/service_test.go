package application

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"interestBar/pkg/domains/collect/domain"
	"interestBar/pkg/logger"
	"interestBar/pkg/shared/interaction"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

func TestMain(m *testing.M) {
	logger.Log = zap.NewNop()
	os.Exit(m.Run())
}

// fakeCollectCache 模拟用户收藏 ZSET：inZset 之外的都算 miss。
type fakeCollectCache struct {
	inZset     map[uuid.UUID]bool
	setArgs    []bool
	backfilled []uuid.UUID
	setErr     error
}

func (c *fakeCollectCache) Set(_ context.Context, _, postID uuid.UUID, change interaction.Change) (domain.ToggleResult, error) {
	collected := change.Want
	c.setArgs = append(c.setArgs, collected)
	if c.setErr != nil {
		return 0, c.setErr
	}
	c.inZset[postID] = collected
	return domain.ToggleResultUnchanged, nil
}
func (c *fakeCollectCache) StatsExists(context.Context, uuid.UUID) (bool, error) { return true, nil }
func (c *fakeCollectCache) BatchCheck(_ context.Context, _ uuid.UUID, ids []uuid.UUID) (interaction.Check, error) {
	hits := map[uuid.UUID]bool{}
	var missed []uuid.UUID
	for _, id := range ids {
		hits[id] = c.inZset[id]
		if !c.inZset[id] {
			missed = append(missed, id)
		}
	}
	return interaction.Check{Hits: hits, Missed: missed}, nil
}
func (c *fakeCollectCache) Merge(_ context.Context, _ uuid.UUID, snapshot interaction.Snapshot, _ []uuid.UUID) (map[uuid.UUID]bool, error) {
	for _, entry := range snapshot.Entries {
		c.backfilled = append(c.backfilled, entry.ID)
		c.inZset[entry.ID] = true
	}
	return nil, nil
}

// fakeCollectRepo 模拟 post_collect 流水：SetCollected 只在状态迁移时返回 changed=true。
type fakeCollectRepo struct {
	rows  map[uuid.UUID]bool
	dbErr error
}

func (r *fakeCollectRepo) ListCollectedPostIDs(context.Context, uuid.UUID, string, int, string) ([]uuid.UUID, int64, string, error) {
	return nil, 0, "", nil
}
func (r *fakeCollectRepo) IsCollected(_ context.Context, _, postID uuid.UUID) (bool, error) {
	return r.rows[postID], r.dbErr
}
func (r *fakeCollectRepo) SetCollected(_ context.Context, _, postID uuid.UUID, active bool) (time.Time, error) {
	if r.dbErr != nil {
		return time.Time{}, r.dbErr
	}
	if r.rows[postID] == active {
		return time.Time{}, nil
	}
	r.rows[postID] = active
	return time.Now(), nil
}

func (r *fakeCollectRepo) RollbackCollected(ctx context.Context, userID, postID uuid.UUID, _ time.Time) (time.Time, error) {
	return r.SetCollected(ctx, userID, postID, !r.rows[postID])
}

type fakeCollectPublisher struct {
	amounts []int64
	err     error
}

func (p *fakeCollectPublisher) PublishPostCollect(_ context.Context, _, _ uuid.UUID, amount int64) error {
	if p.err != nil {
		return p.err
	}
	p.amounts = append(p.amounts, amount)
	return nil
}

type fakePostTarget struct{ hidden bool }

func (fakePostTarget) Exists(context.Context, uuid.UUID) (bool, error) { return true, nil }
func (fakePostTarget) RestoreStats(context.Context, uuid.UUID) error   { return nil }
func (t fakePostTarget) CanView(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return !t.hidden, nil
}

func newCollectTestService(cache *fakeCollectCache, repo *fakeCollectRepo, pub *fakeCollectPublisher) CollectService {
	svc := NewCollectService(cache, repo, pub)
	svc.SetPostTarget(fakePostTarget{})
	return svc
}

func newFakes() (*fakeCollectCache, *fakeCollectRepo, *fakeCollectPublisher) {
	return &fakeCollectCache{inZset: map[uuid.UUID]bool{}}, &fakeCollectRepo{rows: map[uuid.UUID]bool{}}, &fakeCollectPublisher{}
}

// 回归 #46（收藏同病）：ZSET 过期但 DB 已收藏，点击应取消，而不是再收藏一次让 collect_count 漂移。
func TestCollectToggle_CacheMissButCollectedInDB_Uncollects(t *testing.T) {
	cache, repo, pub := newFakes()
	postID := uuid.New()
	repo.rows[postID] = true

	res, err := newCollectTestService(cache, repo, pub).Toggle(context.Background(), uuid.New(), ToggleInput{PostID: postID})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsCollected || repo.rows[postID] {
		t.Fatal("want uncollected")
	}
	if len(cache.backfilled) != 1 {
		t.Fatal("DB-confirmed state must be backfilled before setting")
	}
	if len(pub.amounts) != 1 || pub.amounts[0] != -1 {
		t.Fatalf("want one -1 event, got %v", pub.amounts)
	}
}

func TestCollectToggle_ExplicitActionIsIdempotent(t *testing.T) {
	cache, repo, pub := newFakes()
	svc := newCollectTestService(cache, repo, pub)
	postID, user := uuid.New(), uuid.New()

	for i := 0; i < 2; i++ {
		res, err := svc.Toggle(context.Background(), user, ToggleInput{PostID: postID, Action: "collect"})
		if err != nil || !res.IsCollected {
			t.Fatalf("attempt %d: %+v %v", i, res, err)
		}
	}
	if len(pub.amounts) != 1 || pub.amounts[0] != 1 {
		t.Fatalf("want exactly one +1 event, got %v", pub.amounts)
	}
}

func TestCollectToggle_DBFailureLeavesCacheUntouched(t *testing.T) {
	cache, repo, pub := newFakes()
	// 状态解析成功、流水写入失败
	svc := NewCollectService(cache, &failingSetRepo{fakeCollectRepo: repo}, pub)
	svc.SetPostTarget(fakePostTarget{})

	if _, err := svc.Toggle(context.Background(), uuid.New(), ToggleInput{PostID: uuid.New()}); err == nil {
		t.Fatal("want error")
	}
	if len(cache.setArgs) != 0 || len(pub.amounts) != 0 {
		t.Fatal("cache and events must not change when the DB write fails")
	}
}

type failingSetRepo struct{ *fakeCollectRepo }

func (r *failingSetRepo) SetCollected(context.Context, uuid.UUID, uuid.UUID, bool) (time.Time, error) {
	return time.Time{}, errors.New("db down")
}

func TestCollectToggle_CacheFailureStillSucceeds(t *testing.T) {
	cache, repo, pub := newFakes()
	cache.setErr = errors.New("redis down")
	postID := uuid.New()

	res, err := newCollectTestService(cache, repo, pub).Toggle(context.Background(), uuid.New(), ToggleInput{PostID: postID})
	if err != nil || !res.IsCollected {
		t.Fatalf("DB is authoritative, want success: %+v %v", res, err)
	}
	if len(pub.amounts) != 1 {
		t.Fatal("event must follow the DB transition")
	}
}

func TestCollectToggle_InvalidAction(t *testing.T) {
	cache, repo, pub := newFakes()
	_, err := newCollectTestService(cache, repo, pub).Toggle(context.Background(), uuid.New(), ToggleInput{PostID: uuid.New(), Action: "like"})
	if !errors.Is(err, domain.ErrInvalidAction) {
		t.Fatalf("want ErrInvalidAction, got %v", err)
	}
}

// 事件未投递：流水与缓存都必须设回原状态，返回可重试错误（否则 collect_count 永久少记）。
func TestCollectToggle_PublishFailureRollsBack(t *testing.T) {
	cache, repo, pub := newFakes()
	pub.err = errors.New("broker down")
	postID := uuid.New()

	_, err := newCollectTestService(cache, repo, pub).Toggle(context.Background(), uuid.New(), ToggleInput{PostID: postID})
	if !errors.Is(err, domain.ErrEventPublishFailed) {
		t.Fatalf("want ErrEventPublishFailed, got %v", err)
	}
	if repo.rows[postID] {
		t.Fatal("row must be rolled back to not collected")
	}
	if len(cache.setArgs) != 2 || !cache.setArgs[0] || cache.setArgs[1] {
		t.Fatalf("want cache Set(true) then rollback Set(false), got %v", cache.setArgs)
	}
}

// #170：私密圈非成员收藏按不存在处理，不写流水、不改缓存、不发事件。
func TestCollectToggle_PrivateCircleNonMember_NotFound(t *testing.T) {
	cache, repo, pub := newFakes()
	svc := NewCollectService(cache, repo, pub)
	svc.SetPostTarget(fakePostTarget{hidden: true})

	postID := uuid.New()
	_, err := svc.Toggle(context.Background(), uuid.New(), ToggleInput{PostID: postID})
	if !errors.Is(err, domain.ErrPostNotFound) {
		t.Fatalf("want ErrPostNotFound, got %v", err)
	}
	if repo.rows[postID] || len(cache.setArgs) != 0 || len(pub.amounts) != 0 {
		t.Fatal("hidden post must not touch rows, cache or events")
	}
}
