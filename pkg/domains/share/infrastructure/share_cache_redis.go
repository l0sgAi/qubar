package infrastructure

import (
	"context"

	"interestBar/pkg/domains/share/domain"
	redispkg "interestBar/pkg/server/storage/redis"

	"github.com/google/uuid"
)

// shareCountCacheRedis 基于 Redis String 的 ShareCountCache 实现（脚本见 redis/share_lua.go）。
type shareCountCacheRedis struct{}

// NewShareCountCache 构造 ShareCountCache。
func NewShareCountCache() domain.ShareCountCache {
	return &shareCountCacheRedis{}
}

func (c *shareCountCacheRedis) Get(ctx context.Context, postID uuid.UUID) (int64, bool, error) {
	return redispkg.GetPostShareCount(ctx, postID)
}

func (c *shareCountCacheRedis) BeginRefresh(ctx context.Context, postID, token uuid.UUID) error {
	return redispkg.BeginPostShareCountRefresh(ctx, postID, token)
}

func (c *shareCountCacheRedis) FinishRefresh(ctx context.Context, postID, token uuid.UUID, count int64) (bool, error) {
	return redispkg.FinishPostShareCountRefresh(ctx, postID, token, count)
}
