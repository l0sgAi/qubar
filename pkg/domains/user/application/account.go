package application

import (
	"context"
	"errors"
	"fmt"

	"interestBar/pkg/domains/user/domain"

	"github.com/google/uuid"
)

// RevokeSessions 注销该账号所有终端，由装配层接入 auth。
type RevokeSessions func(context.Context, uuid.UUID) error

var ErrSessionCleanup = errors.New("account blocked, session cleanup incomplete")

// DeactivateAccount 仅供受控运维入口使用。Redis 阻断失败时不提交数据库；
// 若数据库提交结果不明，保留阻断标记。后续清理失败不解禁，原参数重跑即可补偿。
func DeactivateAccount(ctx context.Context, repo domain.AccountRepository, cache domain.UserCache,
	revoke RevokeSessions, id uuid.UUID, action domain.AccountAction) error {
	if err := repo.Deactivate(ctx, id, action, func() error {
		return cache.BlockUser(ctx, id)
	}); err != nil {
		return err
	}
	if err := revoke(ctx, id); err != nil {
		return fmt.Errorf("%w: %w", ErrSessionCleanup, err)
	}
	return nil
}
