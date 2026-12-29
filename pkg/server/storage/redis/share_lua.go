package redis

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// 分享请求可能交错完成。新查询先替换标记，旧查询就不能再把较小的旧计数或已回滚的行写回来。
// KEYS[1] 为回源标记，KEYS[2] 为分享数。ARGV 依次为标记值、明细行数、分享数 TTL（秒）。
const finishShareCountRefreshScript = `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
    return 0
end
if ARGV[2] == '0' then
    redis.call('DEL', KEYS[2])
else
    redis.call('SET', KEYS[2], ARGV[2], 'EX', ARGV[3])
end
redis.call('DEL', KEYS[1])
return 1
`

// seedShareCountScript 冷 key 回种：SET NX（先到的回种生效，后到的不覆盖并发刷新过的值），返回当前值。
//
// KEYS[1] = post:sharecnt:{postID}
// ARGV[1] = DB 行数
// ARGV[2] = TTL（秒）
const seedShareCountScript = `
redis.call('SET', KEYS[1], ARGV[1], 'NX', 'EX', ARGV[2])
return tonumber(redis.call('GET', KEYS[1]))
`

// raiseShareCountScript 落库后校准：key 存在且低于 PG 值时抬高到 PG 值（只升不降，保留 TTL）。
// 详情或列表回种的 PG 快照可能偏旧，这里在每次落库后补回。
//
// KEYS[1] = post:sharecnt:{postID}
// ARGV[1] = PG share_count
const raiseShareCountScript = `
local cur = redis.call('GET', KEYS[1])
if not cur then
    return 0
end
local want = tonumber(ARGV[1])
if tonumber(cur) < want then
    redis.call('SET', KEYS[1], want, 'KEEPTTL')
    return 1
end
return 0
`

var (
	finishShareCountRefresh = redis.NewScript(finishShareCountRefreshScript)
	seedShareCount          = redis.NewScript(seedShareCountScript)
	raiseShareCount         = redis.NewScript(raiseShareCountScript)
)

// BeginPostShareCountRefresh 以唯一请求 ID 登记新一轮查询；进程异常退出时由 TTL 清理。
func BeginPostShareCountRefresh(ctx context.Context, postID, token uuid.UUID) error {
	return Client.Set(ctx, GetPostShareRefreshKey(postID), token.String(), 10*time.Second).Err()
}

// FinishPostShareCountRefresh 按最新一次查询的绝对人数写回。标记被替换、删除或过期时跳过写入。
func FinishPostShareCountRefresh(ctx context.Context, postID, token uuid.UUID, count int64) (bool, error) {
	keys := []string{GetPostShareRefreshKey(postID), GetPostShareCountKey(postID)}
	return finishShareCountRefresh.Run(ctx, Client, keys, token.String(), count, int64(postStatsTTL.Seconds())).Bool()
}

// GetPostShareCount 读分享数；key 不存在返回 (0, false)。
func GetPostShareCount(ctx context.Context, postID uuid.UUID) (int64, bool, error) {
	v, err := Client.Get(ctx, GetPostShareCountKey(postID)).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("failed to get post share count: %w", err)
	}
	return v, true, nil
}

// SeedPostShareCount 冷 key 用 DB 行数回种（SET NX），返回回种后的当前值（已有值时不覆盖，返回已有值）。
func SeedPostShareCount(ctx context.Context, postID uuid.UUID, count int64) (int64, error) {
	ttl := int64(postStatsTTL.Seconds())
	v, err := seedShareCount.Run(ctx, Client, []string{GetPostShareCountKey(postID)}, count, ttl).Int64()
	if err != nil {
		return 0, fmt.Errorf("failed to seed post share count: %w", err)
	}
	return v, nil
}

// ReconcilePostShareCounts 帖子统计落库后校准分享数缓存（口径同 ReconcilePostCommentCounts）：
// 把低于 PG 的值抬回 PG 值，key 不存在则跳过。返回被校正的帖子数。
func ReconcilePostShareCounts(counts map[uuid.UUID]int64) (int, error) {
	fixed := 0
	var firstErr error
	for postID, n := range counts {
		r, err := raiseShareCount.Run(ctx, Client, []string{GetPostShareCountKey(postID)}, n).Int64()
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("failed to reconcile share_count of post %s: %w", postID, err)
			}
			continue
		}
		fixed += int(r)
	}
	return fixed, firstErr
}

// GetPostShareCounts 批量读分享数（MGET，1 RTT，#233 列表回填）。
// 只返回存在且可解析的 key；不存在的 postID 不在结果里，由调用方回源 PG。
func GetPostShareCounts(ctx context.Context, postIDs []uuid.UUID) (map[uuid.UUID]int64, error) {
	result := make(map[uuid.UUID]int64, len(postIDs))
	if len(postIDs) == 0 {
		return result, nil
	}
	keys := make([]string, len(postIDs))
	for i, id := range postIDs {
		keys[i] = GetPostShareCountKey(id)
	}
	vals, err := Client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to batch get post share counts: %w", err)
	}
	for i, v := range vals {
		s, ok := v.(string)
		if !ok {
			continue // nil = key 不存在
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			continue // 脏值按 miss 处理，回源 PG
		}
		result[postIDs[i]] = n
	}
	return result, nil
}

// SeedPostShareCounts 批量冷 key 回种（pipeline SET NX EX，1 RTT，#233 读路径）。
// 已存在的 key 不覆盖：分享刷新或落库校准写入的值比回种用的 PG 快照新，不能被冲掉。
func SeedPostShareCounts(ctx context.Context, counts map[uuid.UUID]int64) error {
	if len(counts) == 0 {
		return nil
	}
	pipe := Client.Pipeline()
	for postID, n := range counts {
		pipe.SetNX(ctx, GetPostShareCountKey(postID), n, postStatsTTL)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("failed to seed post share counts: %w", err)
	}
	return nil
}
