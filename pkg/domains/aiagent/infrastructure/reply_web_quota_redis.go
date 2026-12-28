package infrastructure

import (
	"context"
	"errors"
	"time"

	"interestBar/pkg/domains/aiagent/domain"
	redispkg "interestBar/pkg/server/storage/redis"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// 同一日的两个计数在一条 HSET 中同时更新。先校验两者，任一超额均不写入。
// 已发出的付费请求即使超时也不退款，不访问自动发帖的键。
var reserveReplyWeb = redis.NewScript(`
local counts = redis.call('HMGET', KEYS[1], 'total', ARGV[1])
local total = tonumber(counts[1] or '0')
local agent = tonumber(counts[2] or '0')
if not total or not agent or total < 0 or agent < 0 or agent > total or
    total % 1 ~= 0 or agent % 1 ~= 0 or (not counts[1] and redis.call('EXISTS', KEYS[1]) == 1) then
    return redis.error_reply('invalid reply web quota')
end
if total >= tonumber(ARGV[2]) or agent >= tonumber(ARGV[3]) then return 0 end
redis.call('HSET', KEYS[1], 'total', total + 1, ARGV[1], agent + 1)
redis.call('EXPIREAT', KEYS[1], ARGV[4])
return 1
`)

var errReplyWebQuotaUnavailable = errors.New("reply web quota unavailable")

type replyWebQuota struct {
	now func() time.Time
	key func(string) string
}

func (q replyWebQuota) consume(ctx context.Context, id uuid.UUID, total, agent int) error {
	if redispkg.Client == nil || id == uuid.Nil || total <= 0 || agent <= 0 {
		return errReplyWebQuotaUnavailable
	}
	day, expiry := quotaDay(q.now())
	ok, err := reserveReplyWeb.Run(ctx, redispkg.Client, []string{q.key(day)}, id.String(), total, agent, expiry.Unix()).Int()
	if err != nil {
		return errReplyWebQuotaUnavailable
	}
	if ok != 1 {
		return domain.ErrSearchQuotaExhausted
	}
	return nil
}
