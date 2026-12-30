//go:build integration

package infrastructure_test

import (
	"reflect"
	"testing"
	"time"

	"interestBar/pkg/domains/search/domain"
	"interestBar/pkg/domains/search/infrastructure"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }

func TestSearchWindowCache(t *testing.T) {
	t.Parallel()
	testkit.Redis(t)
	cache := infrastructure.WindowCache{Client: redispkg.Client}
	id := sharedomain.NewID()
	key := redispkg.GetSearchWindowKey(id)
	testkit.CleanupKeys(t, key)
	w := domain.Window{Secret: []byte("test"), Keys: []domain.Key{{Type: domain.User, ID: sharedomain.NewID()}}}
	if err := cache.Save(t.Context(), id, w); err != nil {
		t.Fatal(err)
	}
	ttl, err := redispkg.Client.TTL(t.Context(), key).Result()
	if err != nil || ttl <= 0 || ttl > 10*time.Minute {
		t.Fatal(ttl, err)
	}
	stored, err := cache.Load(t.Context(), id)
	if err != nil || !reflect.DeepEqual(stored, &w) {
		t.Fatal(stored, err)
	}
	if err := redispkg.Client.Del(t.Context(), key).Err(); err != nil {
		t.Fatal(err)
	}
	if old, err := cache.Load(t.Context(), id); err != nil || old != nil {
		t.Fatal("过期窗口仍可读取", err)
	}
}
