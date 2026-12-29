package redis

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"interestBar/pkg/logger"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// 领取与暂存原子完成。同事务重发取回原值，其他实例跳过，生产者继续写原键。
// INCRBY 0 让 Redis 校验 int64，实际传递用字符串，避免 Lua number 丢失精度。
const claimCircleHotScript = `
local pending = redis.pcall('GET', KEYS[2])
if type(pending) == 'table' then return 'invalid' end
if pending then
    if string.sub(pending, 1, #ARGV[1]) == ARGV[1] then
        return string.sub(pending, #ARGV[1] + 1)
    end
    return ''
end
if redis.call('EXISTS', KEYS[1]) == 0 then return '' end
if type(redis.pcall('INCRBY', KEYS[1], 0)) == 'table' then return 'invalid' end
local delta = redis.call('GET', KEYS[1])
if delta ~= '0' then redis.call('SET', KEYS[2], ARGV[1] .. delta) end
redis.call('DEL', KEYS[1])
return delta
`

// 领取只发一次。若流水线超时后自动重发并先完成提交，迟到的原请求可能
// 以已提交的事务号领取下一轮增量。只限制本命令，沿用原连接池。
type circleHotClaimCmd struct{ *redis.Cmd }

func (circleHotClaimCmd) NoRetry() bool { return true }

// ClaimCircleHot 将增量移至待确认键。流水线通信出错必须回滚整个 PG 事务，
// 包括 Redis 已执行但本端没拿到返回值的领取，均可按事务号找回。
func ClaimCircleHot(ctx context.Context, ids []uuid.UUID, xid string) (map[uuid.UUID]int64, error) {
	return claimCircleHot(ctx, Client.Pipeline(), ids, xid)
}

func claimCircleHot(ctx context.Context, pipe redis.Pipeliner, ids []uuid.UUID, xid string) (map[uuid.UUID]int64, error) {
	cmds := make([]*redis.Cmd, len(ids))
	for i, id := range ids {
		cmd := redis.NewCmd(ctx, "eval", claimCircleHotScript, 2, GetCircleHotKey(id), GetCircleHotPendingKey(id), xid+":")
		cmd.SetFirstKeyPos(3)
		if err := pipe.Process(ctx, circleHotClaimCmd{cmd}); err != nil {
			return nil, err
		}
		cmds[i] = cmd
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("claim circle hot: %w", err)
	}
	deltas := make(map[uuid.UUID]int64, len(ids))
	for i, cmd := range cmds {
		v, err := cmd.Text()
		if err != nil {
			return nil, err
		}
		switch v {
		case "", "0":
			continue
		case "invalid":
			logger.Log.Warn(fmt.Sprintf("Invalid hot accumulator for circle %s", ids[i]))
			continue
		}
		delta, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return nil, err
		}
		deltas[ids[i]] = delta
	}
	return deltas, nil
}

// 只有所属事务才能结算。回滚时 INCRBY 合并并发新增量，防止覆盖，失败则保留暂存键。
// 提交后按数据库实值刷新已回种的统计 Hash，避免重试或缓存刚回种时再次累加。
const settleCircleHotScript = `
local pending = redis.call('GET', KEYS[2])
if not pending or string.sub(pending, 1, #ARGV[1]) ~= ARGV[1] then return 0 end
if ARGV[2] == 'rollback' then
    redis.call('INCRBY', KEYS[1], string.sub(pending, #ARGV[1] + 1))
    if redis.call('PTTL', KEYS[1]) < tonumber(ARGV[3]) then
        redis.call('PEXPIRE', KEYS[1], ARGV[3])
    end
elseif ARGV[2] ~= '' and redis.pcall('HEXISTS', KEYS[3], ARGV[4]) == 1 then
    redis.call('HSET', KEYS[3], 'hot', ARGV[2])
    redis.call('EXPIRE', KEYS[3], ARGV[5])
end
return redis.call('DEL', KEYS[2])
`

// SettleCircleHot 在同一脚本中确认暂存及刷新热度，提交后忽略不存在或已删除的行。
func SettleCircleHot(ctx context.Context, ids []uuid.UUID, xid string, committed bool, hot map[uuid.UUID]int, ttl time.Duration) error {
	_, err := Client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, id := range ids {
			action := "rollback"
			if committed {
				action = ""
				if v, ok := hot[id]; ok {
					action = strconv.Itoa(v)
				}
			}
			keys := []string{GetCircleHotKey(id), GetCircleHotPendingKey(id), GetCircleStatsKey(id)}
			pipe.Eval(ctx, settleCircleHotScript, keys, xid+":", action, ttl.Milliseconds(), circleStatsSeededField, int64(circleStatsTTL/time.Second))
		}
		return nil
	})
	return err
}
