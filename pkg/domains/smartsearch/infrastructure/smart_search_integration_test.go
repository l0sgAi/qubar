//go:build integration

package infrastructure

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"interestBar/pkg/domains/smartsearch/domain"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"
	"interestBar/pkg/util/crypto"

	"github.com/google/uuid"
)

func TestMain(m *testing.M) { testkit.Main(m) }

func TestConfigRevisionAndClear(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := configRepoPG{db: testkit.PG(t), scope: sharedomain.NewID().String()}
	c := domain.Config{ID: sharedomain.NewID(), Revision: sharedomain.NewID(), Enabled: true, Protocol: "openai", BaseURL: "https://example.com/v1", Model: "test"}
	testkit.CleanupRows(t, c.TableName(), "id", c.ID)
	var err error
	c.EncryptedKey, err = crypto.Encrypt("test-data-key", "sample-credential")
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Save(ctx, c, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	got, err := r.Load(ctx)
	if err != nil || got.ID != c.ID || got.EncryptedKey != c.EncryptedKey || !got.Enabled {
		t.Fatalf("保存后读取错误 %v", err)
	}
	before := got.Revision
	got.Revision = sharedomain.NewID()
	got.EncryptedKey = ""
	got.Enabled = false
	got.BaseURL = "https://other.example.com/v1"
	if err = r.Save(ctx, got, before); err != nil {
		t.Fatal(err)
	}
	if err = r.Save(ctx, c, before); !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("旧快照覆盖新地址 %v", err)
	}
	fresh, err := r.Load(ctx)
	if err != nil || fresh.Enabled || fresh.EncryptedKey != "" || fresh.BaseURL != got.BaseURL || fresh.Revision != got.Revision {
		t.Fatalf("换址清除密钥失败 %v", err)
	}
}

func isolatedLedger(t *testing.T) ledgerRedis {
	t.Helper()
	testkit.Redis(t)
	quota := redispkg.GetSmartSearchQuotaKey(sharedomain.NewID().String())
	testkit.CleanupKeys(t, quota)
	return ledgerRedis{total: 7, perUser: 4, dataKey: "test-secret", quotaKey: func(string) string { return quota }}
}

func TestConcurrentLimits(t *testing.T) {
	t.Parallel()
	r := isolatedLedger(t)
	viewers := []uuid.UUID{sharedomain.NewID(), sharedomain.NewID(), sharedomain.NewID()}
	var totals [3]atomic.Int32
	var wg sync.WaitGroup
	for i, viewer := range viewers {
		for range 12 {
			req := sharedomain.NewID()
			testkit.CleanupKeys(t, redispkg.GetSmartSearchPlanKey(viewer, req))
			wg.Go(func() {
				err := r.Reserve(t.Context(), viewer, req)
				if err == nil {
					totals[i].Add(1)
				} else if !errors.Is(err, domain.ErrQuota) {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	n := 0
	for i, viewer := range viewers {
		used := int(totals[i].Load())
		if used > r.perUser {
			t.Fatal("超出个人上限")
		}
		n += used
		if used != 0 {
			stored, err := redispkg.Client.HGet(t.Context(), r.quotaKey(""), viewer.String()).Int()
			if err != nil || stored != used {
				t.Fatal("个人计数不一致")
			}
		}
	}
	total, err := redispkg.Client.HGet(t.Context(), r.quotaKey(""), "total").Int()
	if err != nil || total != r.total || total != n {
		t.Fatalf("全站额度不一致 %d/%d", n, total)
	}
}

func TestPlanTTLAndIdempotency(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := isolatedLedger(t)
	viewer, req := sharedomain.NewID(), sharedomain.NewID()
	key := redispkg.GetSmartSearchPlanKey(viewer, req)
	testkit.CleanupKeys(t, key)
	if err := r.Reserve(ctx, viewer, req); err != nil {
		t.Fatal(err)
	}
	p := domain.Plan{ID: sharedomain.NewID(), Viewer: viewer, Keyword: "索尼微单", Terms: domain.Terms{Expanded: []string{"Sony"}}}
	if err := r.Store(ctx, req, p); err != nil {
		t.Fatal(err)
	}
	if err := r.Reserve(ctx, viewer, req); !errors.Is(err, domain.ErrDuplicate) {
		t.Fatal("重试重复扣费")
	}
	if total, err := redispkg.Client.HGet(ctx, r.quotaKey(""), "total").Int(); err != nil || total != 1 {
		t.Fatal("重试影响额度")
	}
	if ttl, err := redispkg.Client.TTL(ctx, key).Result(); err != nil || ttl <= 0 || ttl > 10*time.Minute {
		t.Fatalf("缺少 TTL %v", err)
	}
	raw, err := redispkg.Client.Get(ctx, key).Result()
	if err != nil || strings.Contains(raw, p.Keyword) || strings.Contains(raw, "Sony") {
		t.Fatal("缓存明文")
	}
	got, err := r.Read(ctx, viewer, req)
	if err != nil || got.ID != p.ID || got.Keyword != p.Keyword {
		t.Fatalf("读取计划失败 %v", err)
	}
	if _, err = r.Read(ctx, sharedomain.NewID(), req); !errors.Is(err, domain.ErrPlanNotFound) {
		t.Fatalf("其他账号应与不存在的计划不可区分，得到 %v", err)
	}
	interrupted, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = r.Read(interrupted, viewer, req); err == nil || errors.Is(err, domain.ErrPlanNotFound) {
		t.Fatalf("读操作取消不应让有效计划失效，得到 %v", err)
	}
	if saved, err := r.Read(ctx, viewer, req); err != nil || saved.ID != p.ID {
		t.Fatalf("依赖恢复后无法读取原计划 %v", err)
	}
	if err = redispkg.Client.Expire(ctx, key, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Read(ctx, viewer, req); !errors.Is(err, domain.ErrPlanNotFound) {
		t.Fatalf("过期计划应返回不存在，得到 %v", err)
	}
	if err = r.Store(ctx, req, p); err == nil {
		t.Fatal("晚到的写入复活计划")
	}
}
