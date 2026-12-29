package infrastructure

import (
	"context"
	"errors"

	redispkg "interestBar/pkg/server/storage/redis"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/sa-tokens/sa-token-go/stputil"
)

// RevokeAccountSessions 仅在账号已阻断且不能再签发时调用。沿用 kickoutAllTerminals 的
// 索引 + 全设备映射兜底。sa-token v0.2.3 踢人会保留账号 Session，且不返回标记写入失败；
// 这里按相同的键协议一次 DEL，连同索引、资料一并删除。失败可按原索引重试。
func RevokeAccountSessions(ctx context.Context, id uuid.UUID) error {
	loginID := id.String()
	tokens, err := NewSessionIndex().List(ctx, loginID)
	if err != nil {
		return err
	}

	prefix := stputil.GetManager().GetConfig().KeyPrefix
	keys := []string{redispkg.GetAuthSessionsKey(loginID), redispkg.GetAuthSessionMetaKey(loginID), prefix + "session:" + loginID}
	it := redispkg.Client.Scan(ctx, 0, prefix+"account:"+loginID+":*", 1000).Iterator()
	for key := range it.Vals(ctx) {
		token, err := redispkg.Client.Get(ctx, key).Result()
		if errors.Is(err, redis.Nil) {
			continue // 映射已自然过期或主动退出
		}
		if err != nil {
			return err
		}
		keys = append(keys, key)
		tokens = append(tokens, token)
	}
	if err := it.Err(); err != nil {
		return err
	}

	for _, token := range tokens {
		keys = append(keys, prefix+"token:"+token, prefix+"token-session:"+token, prefix+"renew:"+token)
	}
	return redispkg.Client.Del(ctx, keys...).Err()
}
