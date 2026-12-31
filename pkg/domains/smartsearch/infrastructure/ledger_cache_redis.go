package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"interestBar/pkg/domains/smartsearch/domain"
	redispkg "interestBar/pkg/server/storage/redis"
	"interestBar/pkg/util/crypto"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// 幂等占位和两项额度检查在同一脚本完成。计数异常时禁止外发。
// 一旦尝试外发，即使对端超时也不退款或隐式重试。
var reserve = redis.NewScript(`
if redis.call('EXISTS', KEYS[2]) == 1 then return 2 end
local v = redis.call('HMGET', KEYS[1], 'total', ARGV[1])
local total = tonumber(v[1] or '0')
local user = tonumber(v[2] or '0')
if not total or not user or user < 0 or user > total or total % 1 ~= 0 or user % 1 ~= 0 or
   (not v[1] and redis.call('EXISTS', KEYS[1]) == 1) then return 0 end
if total >= tonumber(ARGV[2]) or user >= tonumber(ARGV[3]) then return 0 end
redis.call('SET', KEYS[2], 'pending', 'EX', 600)
redis.call('HSET', KEYS[1], 'total', total + 1, ARGV[1], user + 1)
redis.call('EXPIREAT', KEYS[1], ARGV[4])
return 1
`)

type ledgerRedis struct {
	dataKey        string
	quotaKey       func(string) string
	requestKey     func(uuid.UUID, uuid.UUID) string
	total, perUser int
}

func NewLedger(dataKey string) domain.Ledger {
	return ledgerRedis{dataKey: dataKey, quotaKey: redispkg.GetSmartSearchQuotaKey, total: 3000, perUser: 30}
}

type ModelQuota interface {
	Reserve(context.Context, uuid.UUID, uuid.UUID) error
}

// NewClassificationQuota 仅暴露扣费端口，两组键均独立于智能搜索。
func NewClassificationQuota(dataKey string) ModelQuota {
	return ledgerRedis{dataKey: dataKey, quotaKey: redispkg.GetCircleClassQuotaKey, requestKey: redispkg.GetCircleClassRequestKey, total: 3000, perUser: 30}
}

func (r ledgerRedis) Reserve(ctx context.Context, viewer, request uuid.UUID) error {
	if viewer == uuid.Nil || request == uuid.Nil || r.dataKey == "" || redispkg.Client == nil {
		return domain.ErrQuota
	}
	now := time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600))
	expires := time.Date(now.Year(), now.Month(), now.Day()+1, 1, 0, 0, 0, now.Location())
	requestKey := r.requestKey
	if requestKey == nil {
		requestKey = redispkg.GetSmartSearchPlanKey
	}
	keys := []string{r.quotaKey(now.Format("20060102")), requestKey(viewer, request)}
	result, err := reserve.Run(ctx, redispkg.Client, keys, viewer.String(), r.total, r.perUser, expires.Unix()).Int()
	if err != nil {
		return domain.ErrQuota
	}
	switch result {
	case 1:
		return nil
	case 2:
		return domain.ErrDuplicate
	default:
		return domain.ErrQuota
	}
}

func (r ledgerRedis) Store(ctx context.Context, request uuid.UUID, p domain.Plan) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	encrypted, err := crypto.Encrypt(r.dataKey, string(raw))
	if err != nil {
		return err
	}
	// 不延长幂等窗口，不复活已过期的占位。
	return redispkg.Client.Do(ctx, "SET", redispkg.GetSmartSearchPlanKey(p.Viewer, request), encrypted, "XX", "KEEPTTL").Err()
}

func (r ledgerRedis) Read(ctx context.Context, viewer, request uuid.UUID) (domain.Plan, error) {
	var p domain.Plan
	if redispkg.Client == nil {
		return p, domain.ErrQuota
	}
	encrypted, err := redispkg.Client.Get(ctx, redispkg.GetSmartSearchPlanKey(viewer, request)).Result()
	if errors.Is(err, redis.Nil) || (err == nil && encrypted == "pending") {
		return p, domain.ErrPlanNotFound
	}
	if err != nil {
		return p, err
	}
	raw, err := crypto.Decrypt(r.dataKey, encrypted)
	if err != nil {
		return p, err
	}
	err = json.Unmarshal([]byte(raw), &p)
	return p, err
}
