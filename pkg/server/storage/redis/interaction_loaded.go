package redis

import (
	"context"
	"errors"
	"fmt"
	"time"

	"interestBar/pkg/shared/interaction"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// BatchCheck 在同一事务中读取覆盖层、ZSET 和完整标记。pending 的 0 是确定的取消，
// 1 在 ZSET 容量淘汰后仍是确定的命中。只续期 ZSET 和标记（#129）。
func (k Interaction) BatchCheck(ctx context.Context, user uuid.UUID, ids []uuid.UUID) (interaction.Check, error) {
	res := interaction.Check{Hits: make(map[uuid.UUID]bool, len(ids))}
	if len(ids) == 0 {
		return res, nil
	}
	keys := k.keys(user)
	members := make([]string, len(ids))
	for i, id := range ids {
		members[i] = id.String()
	}

	deadline := time.Now().Add(postStatsTTL)
	pipe := Client.TxPipeline()
	pending := pipe.HMGet(ctx, keys[2], members...)
	scores := pipe.ZMScore(ctx, keys[0], members...)
	loaded := pipe.Get(ctx, keys[1])
	pipe.PExpireAt(ctx, keys[0], deadline)
	pipe.PExpireAt(ctx, keys[1], deadline)
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return res, fmt.Errorf("failed to batch check %s: %w", keys[0], err)
	}

	if err := errors.Join(pending.Err(), scores.Err()); err != nil {
		return res, err
	}
	if err := loaded.Err(); err != nil && !errors.Is(err, redis.Nil) {
		return res, err
	}
	if len(pending.Val()) != len(ids) || len(scores.Val()) != len(ids) {
		return res, fmt.Errorf("incomplete interaction response for %s", keys[0])
	}
	switch loaded.Val() {
	case "1":
		res.State = interaction.Complete
	case "0":
		res.State = interaction.Overflow
	}
	for i, score := range scores.Val() {
		if pending.Val()[i] != nil {
			value, ok := pending.Val()[i].(string)
			if !ok || len(value) < 5 || value[1] != ':' || (value[0] != '1' && value[0] != '0') {
				return res, fmt.Errorf("invalid pending interaction for %s", ids[i])
			}
			res.Hits[ids[i]] = value[0] == '1'
			continue
		}
		res.Hits[ids[i]] = score > 0
		if score <= 0 && res.State != interaction.Complete {
			res.Missed = append(res.Missed, ids[i])
		}
	}
	return res, nil
}

// 合并快照和返回本页覆盖值必须在同一个脚本内完成，避免 PG 查询期间发生的操作
// 只修正缓存却没有修正当前响应。完整装载时也要恢复 PG 中尚不存在的新增成员，
// 否则 ZSET 被清空后重新标为完整，pending 过期又会一直误判为未赞。
// 完整装载扫描有界，pending 数超过容量时直接降级，避免对大 Hash 做 HGETALL。
var mergeInteractions = redis.NewScript(interactionLua + `
local mode = ARGV[3]
if mode == 'overflow' then
    redis.call('SET', loaded, '0', 'NX', 'EX', ttl)
    return {}
end

local function apply(id, recent, score)
    if recent then
        local state, recentScore = decode(recent)
        if state == '0' then
            redis.call('ZREM', zset, id)
            return
        end
        score = recentScore
    end
    redis.call('ZADD', zset, 'NX', score, id)
end

local last = 4 + 2 * tonumber(ARGV[4])
for i = 5, last, 2 do
    local id = ARGV[i]
    apply(id, redis.call('HGET', pending, id), ARGV[i + 1])
end
if mode == 'full' then
    if redis.call('HLEN', pending) > limit then
        redis.call('SET', loaded, '0', 'EX', ttl)
    else
        local changes = redis.call('HGETALL', pending)
        for i = 1, #changes, 2 do
            apply(changes[i], changes[i + 1])
        end
        redis.call('SET', loaded, '1', 'NX', 'EX', ttl)
    end
end
finish()

local overrides = {}
for i = last + 1, #ARGV do
    local value = decode(redis.call('HGET', pending, ARGV[i]))
    if value then
        table.insert(overrides, i - last)
        table.insert(overrides, tonumber(value))
    end
end
return overrides
`)

// Merge 完整装载或逐批回填。只返回请求中存在更新操作的下标与值，不传回整个集合。
func (k Interaction) Merge(ctx context.Context, user uuid.UUID, snapshot interaction.Snapshot, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	mode := "partial"
	switch snapshot.State {
	case interaction.Complete:
		mode = "full"
	case interaction.Overflow:
		mode = "overflow"
	}
	args := make([]any, 0, 4+2*len(snapshot.Entries)+len(ids))
	args = append(args, interactionCapacity, int64(postStatsTTL/time.Second), mode, len(snapshot.Entries))
	now := time.Now().UnixMilli()
	for _, e := range snapshot.Entries {
		score := e.At.UnixMilli()
		if score <= 0 {
			score = now
		}
		args = append(args, e.ID.String(), score)
	}
	for _, id := range ids {
		args = append(args, id.String())
	}
	values, err := mergeInteractions.Run(ctx, Client, k.keys(user), args...).Int64Slice()
	if err != nil {
		return nil, fmt.Errorf("failed to merge interactions: %w", err)
	}
	if len(values) == 0 {
		return nil, nil
	}
	if len(values)%2 != 0 {
		return nil, errors.New("invalid interaction override count")
	}
	overrides := make(map[uuid.UUID]bool, len(values)/2)
	for i := 0; i < len(values); i += 2 {
		if values[i] <= 0 || values[i] > int64(len(ids)) {
			return nil, errors.New("invalid interaction override index")
		}
		overrides[ids[values[i]-1]] = values[i+1] == 1
	}
	return overrides, nil
}
