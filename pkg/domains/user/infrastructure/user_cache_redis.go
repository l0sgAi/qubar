package infrastructure

import (
	"context"
	"time"

	"interestBar/pkg/domains/user/domain"
	redispkg "interestBar/pkg/server/storage/redis"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const userInfoCacheTTL = 30 * time.Minute

type userCacheRedis struct{}

func NewUserCache() domain.UserCache {
	return &userCacheRedis{}
}

// GetUser 同一条命令读取阻断标记和压缩资料，避免旧版本实例迟到的回填影响状态判断。
func (c *userCacheRedis) GetUser(ctx context.Context, id uuid.UUID) (*domain.SysUser, error) {
	values, err := redispkg.Client.MGet(ctx, redispkg.GetUserBlockedKey(id), redispkg.GetUserInfoKey(id)).Result()
	if err != nil {
		return nil, err
	}
	if values[0] != nil {
		return nil, domain.ErrAccountBlocked
	}
	raw, ok := values[1].(string)
	if !ok {
		return nil, nil
	}
	var user domain.SysUser
	if err := redispkg.DecodeJSONCompressed([]byte(raw), &user); err != nil {
		return nil, err
	}
	return &user, nil
}

// 与 BlockUser 串行：回填在前则由处置删除，处置在前则丢弃过期快照。
var cacheActiveUser = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 then return 0 end
redis.call('SET', KEYS[2], ARGV[1], 'EX', ARGV[2])
return 1
`)

func (c *userCacheRedis) SetUser(ctx context.Context, id uuid.UUID, user *domain.SysUser) error {
	data, _, err := redispkg.EncodeJSONCompressed(user)
	if err != nil {
		return err
	}
	keys := []string{redispkg.GetUserBlockedKey(id), redispkg.GetUserInfoKey(id)}
	ok, err := cacheActiveUser.Run(ctx, redispkg.Client, keys, data, int64(userInfoCacheTTL/time.Second)).Int()
	if err == nil && ok == 0 {
		return domain.ErrAccountBlocked
	}
	return err
}

func (c *userCacheRedis) BlockUser(ctx context.Context, id uuid.UUID) error {
	_, err := redispkg.Client.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Set(ctx, redispkg.GetUserBlockedKey(id), "1", 0)
		p.Del(ctx, redispkg.GetUserInfoKey(id))
		return nil
	})
	return err
}

func (c *userCacheRedis) IsBlocked(ctx context.Context, id uuid.UUID) (bool, error) {
	n, err := redispkg.Client.Exists(ctx, redispkg.GetUserBlockedKey(id)).Result()
	return n > 0, err
}
