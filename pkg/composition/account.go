package composition

import (
	"context"

	authinfra "interestBar/pkg/domains/auth/infrastructure"
	userapp "interestBar/pkg/domains/user/application"
	userdomain "interestBar/pkg/domains/user/domain"
	userinfra "interestBar/pkg/domains/user/infrastructure"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// DeactivateAccount 为运维命令装配账号处置用例，不注册公网路由。
func DeactivateAccount(ctx context.Context, db *gorm.DB, id uuid.UUID, action userdomain.AccountAction) error {
	return userapp.DeactivateAccount(ctx, userinfra.NewAccountRepository(db), userinfra.NewUserCache(),
		authinfra.RevokeAccountSessions, id, action)
}
