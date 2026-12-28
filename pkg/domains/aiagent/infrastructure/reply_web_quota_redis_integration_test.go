//go:build integration

package infrastructure

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	agentapp "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
)

// 每个测试使用独立的平台账本，避免并行工作树互相影响。
func isolatedWebQuota(t *testing.T, now time.Time) replyWebQuota {
	t.Helper()
	testkit.Redis(t)
	prefix := sharedomain.NewID().String() + ":"
	q := replyWebQuota{
		now: func() time.Time { return now },
		key: func(day string) string { return redispkg.GetAiAgentReplyWebQuotaKey(prefix + day) },
	}
	for _, date := range []time.Time{now, now.Add(24 * time.Hour)} {
		day, _ := quotaDay(date)
		testkit.CleanupKeys(t, q.key(day))
	}
	return q
}

func TestReplyWebQuotaConcurrent(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := time.Now()
	q := isolatedWebQuota(t, now)
	day, expiry := quotaDay(now)
	key := q.key(day)
	const total, limit = 11, 5
	ids := []uuid.UUID{sharedomain.NewID(), sharedomain.NewID(), sharedomain.NewID()}
	var wg sync.WaitGroup
	var successes [3]atomic.Int32
	for i, id := range ids {
		for range 20 {
			wg.Go(func() {
				err := q.consume(ctx, id, total, limit)
				if err == nil {
					successes[i].Add(1)
				} else if !errors.Is(err, domain.ErrSearchQuotaExhausted) {
					t.Errorf("consume: %v", err)
				}
			})
		}
	}
	wg.Wait()
	var sum int
	for i, id := range ids {
		got, err := redispkg.Client.HGet(ctx, key, id.String()).Int()
		if err != nil || got != int(successes[i].Load()) || got > limit {
			t.Fatalf("agent %d: count=%d ok=%d err=%v", i, got, successes[i].Load(), err)
		}
		sum += got
	}
	if got, err := redispkg.Client.HGet(ctx, key, "total").Int(); err != nil || got != total || sum != total {
		t.Fatalf("total=%d sum=%d err=%v", got, sum, err)
	}
	if ttl, err := redispkg.Client.TTL(ctx, key).Result(); err != nil || ttl <= 0 || (ttl-time.Until(expiry)).Abs() > 2*time.Second {
		t.Fatalf("ttl=%v expiry=%v err=%v", ttl, expiry, err)
	}
}

func TestReplyWebQuotaMidnightAndAutoPost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, expiry := quotaDay(time.Now())
	midnight := expiry.Add(-quotaExpireBuffer)
	q := isolatedWebQuota(t, midnight.Add(-time.Second))
	a, b := sharedomain.NewID(), sharedomain.NewID()
	day, _ := quotaDay(q.now())
	testkit.CleanupKeys(t, redispkg.GetAiAgentSearchQuotaKey(a, day))
	post := searchQuotaRedis{now: q.now}
	if err := q.consume(ctx, a, 2, 1); err != nil {
		t.Fatal(err)
	}
	if err := q.consume(ctx, a, 2, 1); !errors.Is(err, domain.ErrSearchQuotaExhausted) {
		t.Fatalf("agent: %v", err)
	}
	if err := post.Consume(ctx, a, 1); err != nil {
		t.Fatalf("auto post: %v", err)
	}
	if err := q.consume(ctx, b, 2, 1); err != nil {
		t.Fatal(err)
	}
	if err := q.consume(ctx, a, 2, 2); !errors.Is(err, domain.ErrSearchQuotaExhausted) {
		t.Fatalf("platform: %v", err)
	}
	q.now = func() time.Time { return midnight.UTC() }
	if err := q.consume(ctx, a, 2, 1); err != nil {
		t.Fatalf("new day: %v", err)
	}
}

func TestReplyWebQuotaCorruptLedger(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	q := isolatedWebQuota(t, time.Now())
	day, _ := quotaDay(q.now())
	key := q.key(day)
	id := sharedomain.NewID()
	if err := redispkg.Client.HSet(ctx, key, "total", "unexpected").Err(); err != nil {
		t.Fatal(err)
	}
	if err := q.consume(ctx, id, 10, 2); !errors.Is(err, errReplyWebQuotaUnavailable) {
		t.Fatalf("corrupt ledger: %v", err)
	}
	if n, err := redispkg.Client.HLen(ctx, key).Result(); err != nil || n != 1 {
		t.Fatalf("unexpected write: fields=%d err=%v", n, err)
	}
}

// 通过真实会话和 Redis 证实失败也扣一次；新会话不能绕过日额度。
func TestWebSearchFailedRequestUsesQuota(t *testing.T) {
	t.Parallel()
	q := isolatedWebQuota(t, time.Now())
	var hits atomic.Int32
	srv := fakeBocha(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	tool := testWebTool(t, srv.URL)
	tool.consume = q.consume
	scope := webScope()
	p := webPolicy(scope)
	p.WebDailyQuota = 1
	for _, want := range []agentapp.ToolStatus{agentapp.ToolUnavailable, agentapp.ToolQuota} {
		got, err := webSession(t, scope, p, tool).Execute(t.Context(), webCall("first"))
		if err != nil || got.Status != want {
			t.Fatalf("got=%+v err=%v want=%s", got, err, want)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("requests=%d", hits.Load())
	}
}
