//go:build integration

package redis_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"interestBar/pkg/conf"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/interaction"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func setInteraction(t *testing.T, kind redispkg.Interaction, user, id uuid.UUID, change interaction.Change, delta int64) {
	t.Helper()
	testkit.CleanupKeys(t, redispkg.GetPostStatsKey(id))
	got, err := kind.Set(t.Context(), user, id, change)
	if err != nil || got != delta {
		t.Fatalf("Set(%+v) = %d, %v, want %d", change, got, err, delta)
	}
}

// 确定性交错：首次缓存读取无待处理项，拿到 PG 快照后用户立即切换，才把旧结果交还给回填代码。
func TestInteractionPendingRace(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	kind := redispkg.PostLike
	for _, mode := range []string{"full", "partial", "single"} {
		user, canceled, added := newUser(t), sharedomain.NewID(), sharedomain.NewID()
		ids := []uuid.UUID{canceled, added}
		if mode == "partial" {
			if _, err := kind.Merge(ctx, user, interaction.Snapshot{State: interaction.Overflow}, nil); err != nil {
				t.Fatal(err)
			}
		}
		apply := func(id uuid.UUID) {
			if id == canceled {
				setInteraction(t, kind, user, id, interaction.NewChange(true, false), -1)
			} else {
				setInteraction(t, kind, user, id, interaction.NewChange(false, true), 1)
			}
		}
		var got map[uuid.UUID]bool
		if mode == "single" {
			got = make(map[uuid.UUID]bool)
			for _, id := range ids {
				v, err := interaction.ResolveOne(ctx, user, id, kind, func(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
					apply(id)
					return id == canceled, nil
				})
				if err != nil {
					t.Fatal(err)
				}
				got[id] = v
			}
		} else {
			got = interaction.ResolveBatch(ctx, "post like", user, ids, kind,
				func(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]bool, error) {
					if mode != "partial" {
						t.Fatal("unexpected partial load")
					}
					apply(canceled)
					apply(added)
					return map[uuid.UUID]bool{canceled: true}, nil
				}, func(context.Context, uuid.UUID, int) ([]interaction.Entry, error) {
					if mode != "full" {
						t.Fatal("unexpected full load")
					}
					apply(canceled)
					apply(added)
					return []interaction.Entry{{ID: canceled}}, nil
				})
		}
		if got[canceled] || !got[added] {
			t.Errorf("%s stale response: %v", mode, got)
		}
		check, err := kind.BatchCheck(ctx, user, ids)
		if err != nil || check.Hits[canceled] || !check.Hits[added] || len(check.Missed) != 0 {
			t.Errorf("%s stale read: %+v, %v", mode, check, err)
		}
		if err := redispkg.Client.ZScore(ctx, redispkg.GetUserPostLikeListKey(user), canceled.String()).Err(); !errors.Is(err, redis.Nil) {
			t.Errorf("%s stale member: %v", mode, err)
		}
	}
}

// 同一目标连续操作后，过时的补偿不能影响新状态和计数。同状态重试不重复计数。
func TestInteractionPendingRollback(t *testing.T) {
	t.Parallel()
	ctx, kind := t.Context(), redispkg.PostLike
	user, id := newUser(t), sharedomain.NewID()
	first, second, third := interaction.NewChange(false, true), interaction.NewChange(true, false), interaction.NewChange(false, true)
	setInteraction(t, kind, user, id, first, 1)
	setInteraction(t, kind, user, id, second, -1)
	setInteraction(t, kind, user, id, third, 1)
	setInteraction(t, kind, user, id, first.Reverse(), 0)
	setInteraction(t, kind, user, id, third, 0)
	if got, err := redispkg.Client.HGet(ctx, redispkg.GetPostStatsKey(id), "like_count").Int(); err != nil || got != 1 {
		t.Fatalf("stale rollback count=%d err=%v", got, err)
	}
	if err := redispkg.Client.Del(ctx, redispkg.GetUserPostLikeListKey(user)).Err(); err != nil {
		t.Fatal(err)
	}
	setInteraction(t, kind, user, id, third.Reverse(), -1)
	check, err := kind.BatchCheck(ctx, user, []uuid.UUID{id})
	if err != nil || check.Hits[id] || len(check.Missed) != 0 {
		t.Fatalf("rollback = %+v, %v", check, err)
	}
	if got, err := redispkg.Client.HGet(ctx, redispkg.GetPostStatsKey(id), "like_count").Int(); err != nil || got != 0 {
		t.Fatalf("rollback count=%d err=%v", got, err)
	}
}

func TestInteractionPendingExpiry(t *testing.T) {
	t.Parallel()
	ctx, kind := t.Context(), redispkg.CommentLike
	user, id, other := newUser(t), sharedomain.NewID(), sharedomain.NewID()
	key, zset := redispkg.GetUserCommentLikePendingKey(user), redispkg.GetUserCommentLikeListKey(user)
	setInteraction(t, kind, user, id, interaction.NewChange(false, true), 1)
	ttl, err := redispkg.Client.HPTTL(ctx, key, id.String()).Result()
	window := int64(2 * conf.Config.Redpanda.LikeEventFlushInterval * 1000)
	if err != nil || len(ttl) != 1 || ttl[0] < window || ttl[0] > window+3000 {
		t.Fatalf("pending TTL = %v, %v, window = %d", ttl, err, window)
	}
	before, err := redispkg.Client.HPExpireTime(ctx, key, id.String()).Result()
	if err != nil || len(before) != 1 || before[0] <= 0 {
		t.Fatalf("field expiration=%v err=%v", before, err)
	}
	if err := redispkg.Client.Del(ctx, zset).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := kind.Merge(ctx, user, interaction.Snapshot{State: interaction.Complete}, nil); err != nil {
		t.Fatal(err)
	}
	setInteraction(t, kind, user, other, interaction.NewChange(false, true), 1)
	if _, err := kind.BatchCheck(ctx, user, []uuid.UUID{id}); err != nil {
		t.Fatal(err)
	}
	after, err := redispkg.Client.HPExpireTime(ctx, key, id.String()).Result()
	if err != nil || len(after) != 1 || before[0] != after[0] {
		t.Fatalf("field expiration changed: %v -> %v, %v", before, after, err)
	}
	if err := redispkg.Client.HPExpire(ctx, key, time.Millisecond, id.String()).Err(); err != nil {
		t.Fatal(err)
	}
	testkit.Eventually(t, time.Second, 10*time.Millisecond, "pending expires independently", func() bool {
		return errors.Is(redispkg.Client.HGet(ctx, key, id.String()).Err(), redis.Nil)
	})
	check, err := kind.BatchCheck(ctx, user, []uuid.UUID{id})
	if err != nil || !check.Hits[id] || check.State != interaction.Complete || !redispkg.Client.HExists(ctx, key, other.String()).Val() {
		t.Fatalf("after field expiration: %+v, %v", check, err)
	}
}

func TestInteractionMergeCapacity(t *testing.T) {
	t.Parallel()
	ctx, kind := t.Context(), redispkg.PostCollect
	for _, state := range []interaction.LoadState{interaction.Complete, interaction.Unloaded} {
		user := newUser(t)
		zset, loaded := redispkg.GetUserPostCollectListKey(user), redispkg.GetUserPostCollectLoadedKey(user)
		members := make([]redis.Z, 2000)
		for i := range members {
			members[i] = redis.Z{Score: float64(i + 1), Member: sharedomain.NewID().String()}
		}
		if err := redispkg.Client.ZAdd(ctx, zset, members...).Err(); err != nil {
			t.Fatal(err)
		}
		if state == interaction.Unloaded {
			if err := redispkg.Client.Set(ctx, loaded, "1", time.Minute).Err(); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := kind.Merge(ctx, user, interaction.Snapshot{State: state, Entries: []interaction.Entry{{ID: sharedomain.NewID()}}}, nil); err != nil {
			t.Fatal(err)
		}
		if n, marker := redispkg.Client.ZCard(ctx, zset).Val(), redispkg.Client.Get(ctx, loaded).Val(); n != 2000 || marker != "0" {
			t.Fatalf("state=%d card=%d marker=%s", state, n, marker)
		}
	}
}
