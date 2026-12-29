// Package infrastructure 提供 collect 领域基础设施层实现。
package infrastructure

import (
	"context"

	"interestBar/pkg/domains/collect/domain"
	redispkg "interestBar/pkg/server/storage/redis"

	"interestBar/pkg/shared/interaction"

	"github.com/google/uuid"
)

// postCollectCacheRedis 基于 Redis 的 PostCollectCache 实现。
//
// 复用 pkg/server/storage/redis 中收藏专用的 Lua 原子设值脚本和 stats 操作。
type postCollectCacheRedis struct{ interaction.Cache }

// NewPostCollectCache 构造 PostCollectCache。
func NewPostCollectCache() domain.PostCollectCache {
	return &postCollectCacheRedis{Cache: redispkg.PostCollect}
}

func (c *postCollectCacheRedis) Set(ctx context.Context, userID, postID uuid.UUID, change interaction.Change) (domain.ToggleResult, error) {
	r, err := redispkg.PostCollect.Set(ctx, userID, postID, change)
	if err != nil {
		return 0, err
	}
	return domain.ToggleResult(r), nil
}

func (c *postCollectCacheRedis) StatsExists(ctx context.Context, postID uuid.UUID) (bool, error) {
	return redispkg.PostStatisticsExists(postID)
}
