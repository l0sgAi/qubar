// Package domain 定义独立的智能搜索配置和查询计划。
package domain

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

type Terms struct {
	Core     []string `json:"core_terms"`
	Phrases  []string `json:"phrases"`
	Expanded []string `json:"expanded_terms"`
}

var (
	ErrBusy         = errors.New("config changed")
	ErrQuota        = errors.New("quota unavailable")
	ErrDuplicate    = errors.New("duplicate request")
	ErrPlanNotFound = errors.New("rewrite plan not found")
	ErrProtocol     = errors.New("incompatible output")
	ErrAuth         = errors.New("model authentication failed")
	ErrConnection   = errors.New("model unavailable")
)

type Plan struct {
	ID       uuid.UUID
	Viewer   uuid.UUID
	Circle   uuid.UUID
	Revision uuid.UUID
	Keyword  string
	Terms    Terms
}

type Ledger interface {
	Reserve(ctx context.Context, viewer, request uuid.UUID) error
	Store(ctx context.Context, request uuid.UUID, plan Plan) error
	Read(ctx context.Context, viewer, request uuid.UUID) (Plan, error)
}
