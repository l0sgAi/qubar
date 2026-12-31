// Package modelconfig 定义平台模型的连接配置与公共错误，配置范围由装配层固定。
package modelconfig

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

type Config struct {
	ID           uuid.UUID `gorm:"primaryKey"`
	Scope        string
	Revision     uuid.UUID
	Enabled      bool
	Protocol     string
	BaseURL      string
	Model        string
	EncryptedKey string    `json:"-"`
	CreateTime   time.Time `gorm:"autoCreateTime"`
	UpdateTime   time.Time `gorm:"autoUpdateTime"`
}

func (Config) TableName() string { return "domains.smart_search_config" }

type Repository interface {
	Load(context.Context) (Config, error)
	Save(ctx context.Context, next Config, previous uuid.UUID) error
}

var (
	ErrBusy       = errors.New("config changed")
	ErrQuota      = errors.New("quota unavailable")
	ErrDuplicate  = errors.New("duplicate request")
	ErrProtocol   = errors.New("incompatible output")
	ErrAuth       = errors.New("model authentication failed")
	ErrConnection = errors.New("model unavailable")
)
