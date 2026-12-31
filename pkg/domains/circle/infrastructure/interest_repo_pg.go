package infrastructure

import (
	"context"
	"encoding/json"

	"interestBar/pkg/domains/circle/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// 仅在写事务内校验引用完整性，锁至提交，避免目录在校验后停用。
func lockCategories(tx *gorm.DB, ids []uuid.UUID) error {
	var active []uuid.UUID
	err := tx.Table("domains.category").Clauses(clause.Locking{Strength: "SHARE"}).
		Where("status = 1 AND deleted = 0 AND id IN ?", ids).Pluck("id", &active).Error
	if err != nil {
		return err
	}
	if len(active) != len(ids) {
		return domain.ErrInactiveCategory
	}
	return nil
}

type interestStore struct{ db *gorm.DB }

func NewInterestStore(db *gorm.DB) domain.InterestStore {
	// 分类快照及写入的标签不能进入 GORM 参数日志。
	return interestStore{db.Session(&gorm.Session{Logger: logger.Discard})}
}

func unchanged(db *gorm.DB, c domain.Circle) *gorm.DB {
	return db.Model(&domain.Circle{}).
		Where("id = ? AND deleted = 0 AND join_type = 0 AND interest_version = 0", c.ID).
		Where("name = ? AND description = ? AND rule = ?", c.Name, c.Description, c.Rule).
		Where("category_id IS NOT DISTINCT FROM ? AND category_source = ?", c.CategoryID, c.CategorySource)
}

func (s interestStore) Current(ctx context.Context, c domain.Circle) (bool, error) {
	var n int64
	err := unchanged(s.db.WithContext(ctx), c).Count(&n).Error
	return n == 1, err
}

func (s interestStore) Apply(ctx context.Context, c domain.Circle, v domain.Interests) (bool, error) {
	ids := append([]uuid.UUID{v.Primary}, v.Secondary...)
	secondary, err := json.Marshal(v.Secondary)
	if err != nil {
		return false, err
	}
	tags, err := json.Marshal(v.Tags)
	if err != nil {
		return false, err
	}
	updated := false
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCategories(tx, ids); err != nil {
			return err
		}
		fields := map[string]any{
			"secondary_category_ids": string(secondary),
			"interest_tags":          string(tags),
			"interest_version":       gorm.Expr("interest_version + 1"),
		}
		if c.CategoryID == nil {
			fields["category_id"] = v.Primary
			fields["category_source"] = "auto"
		}
		result := unchanged(tx, c).Updates(fields)
		updated = result.RowsAffected == 1
		return result.Error
	})
	return updated && err == nil, err
}
