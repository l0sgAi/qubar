package infrastructure

import (
	"context"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"interestBar/pkg/domains/smartsearch/domain"

	"github.com/google/uuid"
)

type configRepoPG struct {
	db    *gorm.DB
	scope string
}

func NewRepository(db *gorm.DB) domain.Repository {
	return configRepoPG{db: db, scope: "platform"}
}

// NewClassificationRepository 使用独立行，不接受来自 HTTP 的 scope。
func NewClassificationRepository(db *gorm.DB) domain.Repository {
	return configRepoPG{db: db, scope: "circle-classification"}
}

func (r configRepoPG) Load(ctx context.Context) (domain.Config, error) {
	var cfg domain.Config
	err := r.db.WithContext(ctx).Where("scope = ?", r.scope).Limit(1).Find(&cfg).Error
	return cfg, err
}

// 基于上一次快照提交，避免并发保存把另一地址的密钥移植到新地址。
func (r configRepoPG) Save(ctx context.Context, next domain.Config, previous uuid.UUID) error {
	tx := r.db.WithContext(ctx)
	next.Scope = r.scope
	if previous == uuid.Nil {
		tx = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&next)
	} else {
		tx = tx.Model(&next).Where("scope = ? AND revision = ?", r.scope, previous).
			Select("Enabled", "Protocol", "BaseURL", "Model", "EncryptedKey", "Revision", "UpdateTime").Updates(&next)
	}
	if tx.Error != nil {
		return tx.Error
	}
	if tx.RowsAffected != 1 {
		return domain.ErrBusy
	}
	return nil
}
