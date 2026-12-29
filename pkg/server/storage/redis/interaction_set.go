package redis

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"interestBar/pkg/conf"
	"interestBar/pkg/shared/interaction"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// Interaction 区分三套独立的交互缓存。前两个 key 的过期时间始终相同。
// pending 按 Hash 字段独立过期，任何查询或对其他目标的操作都不会延长它。
type Interaction uint8

const (
	PostLike Interaction = iota
	CommentLike
	PostCollect
)

func (k Interaction) keys(user uuid.UUID) []string {
	switch k {
	case PostLike:
		return []string{GetUserPostLikeListKey(user), GetUserPostLikeLoadedKey(user), GetUserPostLikePendingKey(user)}
	case CommentLike:
		return []string{GetUserCommentLikeListKey(user), GetUserCommentLikeLoadedKey(user), GetUserCommentLikePendingKey(user)}
	case PostCollect:
		return []string{GetUserPostCollectListKey(user), GetUserPostCollectLoadedKey(user), GetUserPostCollectPendingKey(user)}
	default:
		panic("unknown interaction kind")
	}
}

// 与两个消费者的秒级兜底一致。额外覆盖同步投递的 3 秒超时，避免短窗口内补偿凭据先过期。
func (k Interaction) pendingTTL(config *conf.Redpanda) int {
	seconds := config.LikeEventFlushInterval
	if k == PostCollect {
		seconds = config.CollectEventFlushInterval
	}
	if seconds <= 0 {
		seconds = 10
	}
	return 2*seconds + 3
}

const interactionCapacity = 2000

// 与消费者一样在启动时取配置。运行时更新配置不会改变已启动的消费者周期。
var interactionTTL [3]int

func (k Interaction) initTTL() {
	interactionTTL[k] = k.pendingTTL(&conf.Config.Redpanda)
}

// 两个写脚本共用同一淘汰、降级及续期规则。Redis 在脚本执行期间冻结过期时钟。
const interactionLua = `
local zset, loaded, pending = KEYS[1], KEYS[2], KEYS[3]
local limit, ttl = tonumber(ARGV[1]), ARGV[2]
local function decode(value)
    if not value then return nil end
    local state, score, version = string.match(value, '^([01]):(%d+):(.+)$')
    if not state then error('invalid pending interaction') end
    return state, score, version
end
local function finish()
    local excess = redis.call('ZCARD', zset) - limit
    if excess > 0 then
        redis.call('ZREMRANGEBYRANK', zset, 0, excess - 1)
        redis.call('SET', loaded, '0', 'EX', ttl)
    end
    redis.call('EXPIRE', zset, ttl)
    redis.call('EXPIRE', loaded, ttl)
end
`

// Hash 值为 1/0:毫秒时间:操作版本（点赞 UUIDv7，收藏 PG 行版本）。先判版本再补偿，防止失败请求
// 在后续取消又重赞时覆盖新操作。评论没有计数 Hash，计数仅由 PG 维护（#207）。
var setInteraction = redis.NewScript(interactionLua + `
local id, now, want, previous = ARGV[3], ARGV[4], ARGV[5], ARGV[6]
local version, rollback, lifetime = ARGV[7], ARGV[8], ARGV[9]
local state, score, lastVersion = decode(redis.call('HGET', pending, id))
-- 旧实例留下的脏缓存由显式操作纠正，不能覆盖并发新写，也不计数。
if ARGV[11] == '1' then
    if state then return 0 end
    if want == '1' then
        redis.call('ZADD', zset, 'NX', now, id)
    else
        redis.call('ZREM', zset, id)
    end
    finish()
    return 0
end
if rollback == '1' and (state ~= previous or version ~= lastVersion) then
    return 0
end

-- 收藏流水先写 PG，再更新 Redis。较早的写请求晚到时不能覆盖新的行版本。
local rowVersion = tonumber(version)
if rowVersion and tonumber(lastVersion) and tonumber(lastVersion) >= rowVersion then
    return 0
end
local current = state or previous
-- 收藏刚写入的 PG 新值可能已被并发回填写到 ZSET，不能拿它当作迁移前的状态。
if not state and not rowVersion and redis.call('ZSCORE', zset, id) then
    current = '1'
end
local delta = tonumber(want) - tonumber(current)
if delta ~= 0 and KEYS[4] then
    local count = redis.call('HINCRBY', KEYS[4], ARGV[10], delta)
    if count < 0 then redis.call('HSET', KEYS[4], ARGV[10], 0) end
end
if delta ~= 0 or rowVersion then
    redis.call('HSETEX', pending, 'EX', lifetime, 'FIELDS', 1, id, want .. ':' .. now .. ':' .. version)
end
if want == '0' then
    redis.call('ZREM', zset, id)
elseif delta ~= 0 then
    redis.call('ZADD', zset, now, id)
else
    redis.call('ZADD', zset, 'NX', score or now, id)
end
if KEYS[4] then redis.call('EXPIRE', KEYS[4], ttl) end
finish()
return delta
`)

// Set 与交互状态原子地维护 pending 和帖子计数，返回真实迁移的方向（-1 / 0 / 1）。
func (k Interaction) Set(ctx context.Context, user, id uuid.UUID, change interaction.Change) (int64, error) {
	keys := k.keys(user)
	field := "like_count"
	if k != CommentLike {
		keys = append(keys, GetPostStatsKey(id))
	}
	if k == PostCollect {
		field = "collect_count"
	}
	version := change.ID.String()
	if !change.RowVersion.IsZero() {
		version = strconv.FormatInt(change.RowVersion.UnixMicro(), 10)
	}
	result, err := setInteraction.Run(ctx, Client, keys,
		interactionCapacity, int64(postStatsTTL/time.Second), id.String(), time.Now().UnixMilli(),
		change.Want, change.Previous, version, change.Rollback, interactionTTL[k], field, change.Repair).Int64()
	if err != nil {
		return 0, fmt.Errorf("failed to set interaction: %w", err)
	}
	return result, nil
}
