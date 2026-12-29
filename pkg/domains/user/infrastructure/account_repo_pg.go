package infrastructure

import (
	"context"
	"errors"

	"interestBar/pkg/domains/user/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func NewAccountRepository(db *gorm.DB) domain.AccountRepository {
	return &userRepoPG{db: db}
}

// Deactivate 持排他行锁直至阻断标记落地。重复处置不改时间，仍执行阻断以便补偿。
// 机器人用户的 status 恒为正常，启停由机器人领域管理。
func (r *userRepoPG) Deactivate(ctx context.Context, id uuid.UUID, action domain.AccountAction, block func() error) error {
	if id == uuid.Nil || (action != domain.DisableAccount && action != domain.DeleteAccount) {
		return domain.ErrInvalidAccount
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user domain.SysUser
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "status", "deleted").Where("id = ? AND role IS DISTINCT FROM 2", id).First(&user).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrInvalidAccount
		}
		if err != nil {
			return err
		}
		changes := make(map[string]any)
		if user.Status != 0 {
			changes["status"] = 0
		}
		if action == domain.DeleteAccount && user.Deleted != domain.UserStatusDeleted {
			changes["deleted"] = domain.UserStatusDeleted
		}
		if len(changes) > 0 {
			if err := tx.Model(&user).Updates(changes).Error; err != nil {
				return err
			}
		}
		return block()
	})
}

// WhileActive 在真正签发时复核账号，锁覆盖登录及索引登记，避免先读到正常状态、
// 注销完毕后才写入新会话。仅登录时执行，普通鉴权不查库。
func (r *userRepoPG) WhileActive(ctx context.Context, id uuid.UUID, issue func() error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user domain.SysUser
		err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
			Select("id").Where("id = ? AND status = ? AND deleted = 0", id, domain.UserStatusActive).First(&user).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrAccountBlocked
		}
		if err != nil {
			return err
		}
		return issue()
	})
}
