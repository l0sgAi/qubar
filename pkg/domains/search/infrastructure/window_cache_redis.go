package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"interestBar/pkg/domains/search/domain"
	redispkg "interestBar/pkg/server/storage/redis"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type WindowCache struct{ Client *redis.Client }

func (c WindowCache) Save(ctx context.Context, id uuid.UUID, w domain.Window) error {
	raw, err := json.Marshal(w)
	if err != nil {
		return err
	}
	return c.Client.Set(ctx, redispkg.GetSearchWindowKey(id), raw, 10*time.Minute).Err()
}

func (c WindowCache) Load(ctx context.Context, id uuid.UUID) (*domain.Window, error) {
	data, err := c.Client.Get(ctx, redispkg.GetSearchWindowKey(id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var w domain.Window
	if err := json.Unmarshal(data, &w); err != nil {
		return nil, err
	}
	return &w, nil
}
