//go:build integration

package infrastructure_test

import (
	"errors"
	"sync"
	"testing"

	"interestBar/pkg/domains/user/domain"
	"interestBar/pkg/domains/user/infrastructure"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
)

func TestAccountLockingAndCache(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	testkit.Redis(t)
	ctx, id := t.Context(), sharedomain.NewID()
	testkit.CleanupRows(t, "domains.users", "id", id)
	testkit.CleanupKeys(t, redispkg.GetUserBlockedKey(id), redispkg.GetUserInfoKey(id))
	// 旧行 role 可以是 NULL，同样属于可处置的非机器人用户。
	if err := db.Exec("INSERT INTO domains.users(id, username, email, role) VALUES (?, ?, ?, NULL)",
		id, "it254", id.String()+"@it.qubar.local").Error; err != nil {
		t.Fatal(err)
	}

	repo, users, cache := infrastructure.NewAccountRepository(db), infrastructure.NewUserRepository(db), infrastructure.NewUserCache()
	old, err := users.GetByID(ctx, id)
	if err != nil || old == nil {
		t.Fatalf("read account: %v", err)
	}
	// 从另一连接尝试立即获取排他锁，确认整个签发阶段都持有锁。
	if err := repo.WhileActive(ctx, id, func() error {
		err := db.WithContext(ctx).Exec("SELECT id FROM domains.users WHERE id = ? FOR UPDATE NOWAIT", id).Error
		var pgErr interface{ SQLState() string }
		if !errors.As(err, &pgErr) || pgErr.SQLState() != "55P03" {
			return errors.New("login did not lock user row")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 旧读回填、禁用及删除并发，最终只允许软删除，不能回退为正常或仅禁用。
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 8 {
		wg.Go(func() {
			<-start
			if i%2 == 0 {
				if err := cache.SetUser(ctx, id, old); err != nil && !errors.Is(err, domain.ErrAccountBlocked) {
					t.Error(err)
				}
				return
			}
			action := domain.DisableAccount
			if i == 3 {
				action = domain.DeleteAccount
			}
			if err := repo.Deactivate(ctx, id, action, func() error { return cache.BlockUser(ctx, id) }); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	if err := users.BindProviderID(ctx, id, "google_id", sharedomain.NewID().String()); !errors.Is(err, domain.ErrAccountBlocked) {
		t.Fatalf("late OAuth binding accepted: %v", err)
	}
	if err := repo.WhileActive(ctx, id, func() error { return errors.New("issued") }); !errors.Is(err, domain.ErrAccountBlocked) {
		t.Fatalf("late signing: %v", err)
	}
	var row domain.SysUser
	if err := db.First(&row, "id = ?", id).Error; err != nil || row.Status != 0 || row.Deleted != 1 || row.GoogleID != "" {
		t.Fatalf("unexpected final user state: %v", err)
	}
	if n, err := redispkg.Client.Exists(ctx, redispkg.GetUserInfoKey(id)).Result(); err != nil || n != 0 {
		t.Fatalf("stale user info: %d, %v", n, err)
	}
}

func TestAccountRejectsBotAndMissingUser(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	repo := infrastructure.NewAccountRepository(db)
	id := sharedomain.NewID()
	testkit.CleanupRows(t, "domains.users", "id", id)
	if err := db.Create(&domain.SysUser{ID: id, Username: "bot", Email: id.String() + "@it.qubar.local", Role: 2}).Error; err != nil {
		t.Fatal(err)
	}
	for _, target := range []uuid.UUID{id, sharedomain.NewID()} {
		err := repo.Deactivate(t.Context(), target, domain.DeleteAccount, func() error { return errors.New("unexpected block") })
		if !errors.Is(err, domain.ErrInvalidAccount) {
			t.Fatalf("unexpected target result: %v", err)
		}
	}
}
