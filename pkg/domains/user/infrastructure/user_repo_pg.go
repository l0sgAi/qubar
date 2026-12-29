// Package infrastructure 提供 user 领域基础设施层实现：PostgreSQL 持久化 + Redis 缓存。
package infrastructure

import (
	"context"
	"errors"

	"interestBar/pkg/domains/user/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// userRepoPG 基于 GORM 的 UserRepository 实现。
type userRepoPG struct {
	db *gorm.DB
}

// NewUserRepository 构造一个基于 PostgreSQL 的 UserRepository。
func NewUserRepository(db *gorm.DB) domain.UserRepository {
	return &userRepoPG{db: db}
}

// GetByID 根据用户 ID 查询（仅未删除）。
func (r *userRepoPG) GetByID(ctx context.Context, userID uuid.UUID) (*domain.SysUser, error) {
	var user domain.SysUser
	err := r.db.WithContext(ctx).
		Where("id = ? AND deleted = ?", userID, 0).
		First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &user, nil
}

// GetByEmail 根据邮箱查询。
func (r *userRepoPG) GetByEmail(ctx context.Context, email string) (*domain.SysUser, error) {
	var user domain.SysUser
	err := r.db.WithContext(ctx).
		Where("email = ? AND deleted = ?", email, 0).
		First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &user, nil
}

// GetByIDs 批量查询。
func (r *userRepoPG) GetByIDs(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]*domain.SysUser, error) {
	if len(userIDs) == 0 {
		return make(map[uuid.UUID]*domain.SysUser), nil
	}

	var users []domain.SysUser
	err := r.db.WithContext(ctx).
		Where("id IN ? AND deleted = ?", userIDs, 0).
		Find(&users).Error
	if err != nil {
		return nil, err
	}

	userMap := make(map[uuid.UUID]*domain.SysUser, len(users))
	for i := range users {
		userMap[users[i].ID] = &users[i]
	}
	return userMap, nil
}

// Create 创建用户。
func (r *userRepoPG) Create(ctx context.Context, user *domain.SysUser) error {
	if user.ID == uuid.Nil {
		user.ID = sharedomain.NewID()
	}
	return r.db.WithContext(ctx).Create(user).Error
}

// UpdateFields 按 map 更新指定字段。
//
// 用 Updates(map) 而非 Updates(struct) 是为了支持零值字段更新
// （如 phone=nil 删除手机号），与旧 controller 行为一致。
func (r *userRepoPG) UpdateFields(ctx context.Context, userID uuid.UUID, fields map[string]interface{}) error {
	return r.db.WithContext(ctx).
		Model(&domain.SysUser{}).
		Where("id = ? AND deleted = ?", userID, 0).
		Updates(fields).Error
}

// GetByProviderIDOrEmail 保留已软删除行，防止同一外部身份换邮箱后重新注册。
func (r *userRepoPG) GetByProviderIDOrEmail(ctx context.Context, lookupField, providerID, email string) (*domain.SysUser, error) {
	var user domain.SysUser
	query := r.db.WithContext(ctx).Where("email = ?", email)
	if providerID != "" {
		query = query.Or(clause.Eq{Column: lookupField, Value: providerID})
	}
	// 两种身份命中不同行时，优先处理已禁用或已删除的匹配项。
	err := query.Order("deleted DESC, status ASC").First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &user, err
}

// BindProviderID 只写指定列，避免整行 Save 用旧快照复活并发禁用、删除的账号。
func (r *userRepoPG) BindProviderID(ctx context.Context, id uuid.UUID, field, providerID string) error {
	switch field {
	case "google_id", "github_id", "microsoft_id":
	default:
		return errors.New("unknown OAuth provider column")
	}
	res := r.db.WithContext(ctx).Model(&domain.SysUser{}).
		Where("id = ? AND status = 1 AND deleted = 0", id).
		Where("("+field+" IS NULL OR "+field+" IN ?)", []string{"", providerID}).
		Update(field, providerID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrAccountBlocked
	}
	return nil
}
