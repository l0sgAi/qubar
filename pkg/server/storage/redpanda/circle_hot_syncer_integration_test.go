//go:build integration

package redpanda_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	redispkg "interestBar/pkg/server/storage/redis"
	"interestBar/pkg/server/storage/redpanda"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func newHotCircle(t *testing.T, hot, deleted int) uuid.UUID {
	t.Helper()
	db := testkit.PG(t)
	testkit.Redis(t)
	id := sharedomain.NewID()
	testkit.CleanupRows(t, "domains.circle", "id", id)
	testkit.CleanupKeys(t, redispkg.GetCircleHotKey(id), redispkg.GetCircleStatsKey(id), redispkg.GetCircleHotPendingKey(id))
	if err := db.Exec("INSERT INTO domains.circle (id, name, description, rule, creator_id, hot, deleted) VALUES (?, ?, '', '', ?, ?, ?)",
		id, "it-"+id.String(), sharedomain.NewID(), hot, deleted).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

func setHotDelta(t *testing.T, id uuid.UUID, delta int64) {
	t.Helper()
	if err := redispkg.Client.Set(t.Context(), redispkg.GetCircleHotKey(id), delta, time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
}

func checkHotDelta(t *testing.T, id uuid.UUID, want int64) {
	t.Helper()
	got, err := redispkg.Client.Get(t.Context(), redispkg.GetCircleHotKey(id)).Int64()
	if err != nil || got != want {
		t.Errorf("circle %s: delta = %d, %v, want %d", id, got, err, want)
	}
}

func checkCircleHot(t *testing.T, id uuid.UUID, want int, seeded bool) {
	t.Helper()
	var hot int
	if err := testkit.PG(t).Raw("SELECT hot FROM domains.circle WHERE id = ?", id).Row().Scan(&hot); err != nil || hot != want {
		t.Errorf("circle %s: DB hot = %d, %v, want %d", id, hot, err, want)
	}
	key := redispkg.GetCircleStatsKey(id)
	if seeded {
		if got, err := redispkg.Client.HGet(t.Context(), key, "hot").Int(); err != nil || got != want {
			t.Errorf("circle %s: cache hot = %d, %v, want %d", id, got, err, want)
		}
	} else {
		checkNoHotKeys(t, key)
	}
}

func checkNoHotKeys(t *testing.T, keys ...string) {
	t.Helper()
	if n, err := redispkg.Client.Exists(t.Context(), keys...).Result(); err != nil || n != 0 {
		t.Fatalf("unexpected keys among %s: %d, %v", keys, n, err)
	}
}

func seedCircleHot(t *testing.T, id uuid.UUID, hot int) {
	t.Helper()
	if err := redispkg.SeedCircleStatisticsIfAbsent(id, &redispkg.CircleStatistics{Hot: hot}); err != nil {
		t.Fatal(err)
	}
}

func flushHotKeys(t *testing.T, keys ...string) {
	t.Helper()
	if err := redpanda.FlushCircleHotForTest(keys, false, nil); err != nil {
		t.Fatal(err)
	}
}

func TestCircleHotSyncerFailure(t *testing.T) {
	t.Parallel()
	id, other := newHotCircle(t, 9, 0), newHotCircle(t, 7, 0)
	setHotDelta(t, id, 4)
	setHotDelta(t, other, -5)
	seedCircleHot(t, id, 9)
	key := redispkg.GetCircleHotKey(id)
	keys := []string{key, redispkg.GetCircleHotKey(other)}
	err := redpanda.FlushCircleHotForTest(keys, false, func(tx *gorm.DB) error {
		// 已从原键读后清零，生产者在新周期累加，随后让真实 PG 事务回滚。
		checkNoHotKeys(t, keys...)
		if err := redispkg.Client.IncrBy(t.Context(), key, 3).Err(); err != nil {
			t.Fatal(err)
		}
		return tx.Exec("SELECT 1/0").Error
	})
	var pgErr interface{ SQLState() string }
	if !errors.As(err, &pgErr) || pgErr.SQLState() != "22012" {
		t.Fatalf("expected batch rollback, got %v", err)
	}
	checkHotDelta(t, id, 7)
	checkHotDelta(t, other, -5)
	checkCircleHot(t, id, 9, true)
	checkCircleHot(t, other, 7, false)
	for _, key := range keys {
		if ttl, err := redispkg.Client.TTL(t.Context(), key).Result(); err != nil || ttl <= 0 {
			t.Fatalf("restored delta TTL = %v, %v", ttl, err)
		}
	}
	flushHotKeys(t, keys...)
	flushHotKeys(t, keys...)
	checkCircleHot(t, id, 16, true)
	checkCircleHot(t, other, 2, false)
	checkNoHotKeys(t, key, keys[1], redispkg.GetCircleHotPendingKey(id), redispkg.GetCircleHotPendingKey(other))
}

func TestCircleHotSyncerPartialScan(t *testing.T) {
	t.Parallel()
	id := newHotCircle(t, 9, 0)
	setHotDelta(t, id, 4)
	err := redpanda.FlushCircleHotForTest([]string{redispkg.GetCircleHotKey(id)}, true, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("scan error = %v", err)
	}
	checkHotDelta(t, id, 4)
	checkNoHotKeys(t, redispkg.GetCircleHotPendingKey(id))
	checkCircleHot(t, id, 9, false)
}

func TestCircleHotSyncerBounds(t *testing.T) {
	t.Parallel()
	lower, upper := newHotCircle(t, 9, 0), newHotCircle(t, math.MaxInt32, 0)
	gone, zero, bad := newHotCircle(t, 3, 1), newHotCircle(t, 1, 0), newHotCircle(t, 7, 0)
	seedCircleHot(t, lower, 9)
	seedCircleHot(t, gone, 3)
	setHotDelta(t, lower, math.MinInt64)
	setHotDelta(t, upper, 1)
	setHotDelta(t, gone, 5)
	setHotDelta(t, zero, 0)
	badKey := redispkg.GetCircleHotKey(bad)
	if err := redispkg.Client.Set(t.Context(), badKey, "bad", time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, id := range []uuid.UUID{lower, gone, zero} {
		keys = append(keys, redispkg.GetCircleHotKey(id), redispkg.GetCircleHotPendingKey(id))
	}
	upperKey := redispkg.GetCircleHotKey(upper)
	err := redpanda.FlushCircleHotForTest(append(keys, badKey, upperKey, keys[0]), false, nil)
	var pgErr interface{ SQLState() string }
	if !errors.As(err, &pgErr) || pgErr.SQLState() != "22003" {
		t.Fatalf("expected hot overflow, got %v", err)
	}
	checkHotDelta(t, upper, 1)
	checkNoHotKeys(t, redispkg.GetCircleHotPendingKey(upper))
	checkNoHotKeys(t, keys...)
	checkCircleHot(t, lower, 0, true)
	checkCircleHot(t, upper, math.MaxInt32, false)
	if err := redispkg.Client.IncrBy(t.Context(), upperKey, -2).Err(); err != nil {
		t.Fatal(err)
	}
	flushHotKeys(t, upperKey)
	checkCircleHot(t, upper, math.MaxInt32-1, false)
	checkNoHotKeys(t, upperKey)
	checkCircleHot(t, gone, 3, true)
	checkCircleHot(t, zero, 1, false)
	if v, err := redispkg.Client.Get(t.Context(), badKey).Result(); err != nil || v != "bad" {
		t.Fatalf("invalid delta unexpectedly changed: %q, %v", v, err)
	}
}

func TestCircleHotSyncerRecovery(t *testing.T) {
	t.Parallel()
	id := newHotCircle(t, 3, 0)
	key, pending := redispkg.GetCircleHotKey(id), redispkg.GetCircleHotPendingKey(id)
	seedCircleHot(t, id, 3)
	setHotDelta(t, id, 5)
	// 模拟实例领取后断开：另一实例在事务结束前不能碰暂存或刚写入的增量。
	err := testkit.PG(t).Transaction(func(tx *gorm.DB) error {
		var xid string
		if err := tx.Raw("SELECT pg_current_xact_id()::text").Scan(&xid).Error; err != nil {
			return err
		}
		for range 2 {
			deltas, err := redispkg.ClaimCircleHot(t.Context(), []uuid.UUID{id}, xid)
			if err != nil || deltas[id] != 5 {
				t.Fatalf("claim = %v, %v", deltas, err)
			}
		}
		checkNoHotKeys(t, key)
		if ttl, err := redispkg.Client.TTL(t.Context(), pending).Result(); err != nil || ttl != -1 {
			t.Fatalf("unexpected pending TTL = %v, %v", ttl, err)
		}
		setHotDelta(t, id, 2)
		flushHotKeys(t, key, pending)
		checkHotDelta(t, id, 2)
		checkCircleHot(t, id, 3, true)
		return context.Canceled
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted transaction = %v", err)
	}
	// 仅从暂存键恢复，随后模拟 PG 已成功提交、本端未收到成功响应。
	err = redpanda.FlushCircleHotForTest([]string{pending}, false, func(tx *gorm.DB) error {
		if err := tx.Commit().Error; err != nil {
			return err
		}
		setHotDelta(t, id, 11) // 提交后、清理暂存前，生产者写入下一轮增量。
		return context.DeadlineExceeded
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("commit result = %v", err)
	}
	checkNoHotKeys(t, pending)
	checkHotDelta(t, id, 11)
	checkCircleHot(t, id, 10, true)
	flushHotKeys(t, key, pending)
	checkNoHotKeys(t, key, pending)
	checkCircleHot(t, id, 21, true)
}

// 多个同步器同时拿到相同的扫描结果，只有一个能领取同一笔增量。
func TestCircleHotSyncerConcurrent(t *testing.T) {
	t.Parallel()
	id := newHotCircle(t, 8, 0)
	seedCircleHot(t, id, 8)
	setHotDelta(t, id, 9)
	keys := []string{redispkg.GetCircleHotKey(id), redispkg.GetCircleHotPendingKey(id)}
	const workers = 6
	start := make(chan struct{})
	results := make(chan error, workers)
	for range workers {
		go func() {
			<-start
			results <- redpanda.FlushCircleHotForTest(keys, false, nil)
		}()
	}
	close(start)
	for range workers {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	checkCircleHot(t, id, 17, true)
	checkNoHotKeys(t, keys...)
}
