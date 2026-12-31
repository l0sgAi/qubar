// Package domain 定义独立的智能搜索配置和查询计划。
package domain

import (
	"context"
	"errors"
	"interestBar/pkg/shared/modelconfig"

	"github.com/google/uuid"
)

type Config = modelconfig.Config
type Repository = modelconfig.Repository

type Terms struct {
	Core     []string `json:"core_terms"`
	Phrases  []string `json:"phrases"`
	Expanded []string `json:"expanded_terms"`
}

var (
	ErrBusy         = modelconfig.ErrBusy
	ErrQuota        = modelconfig.ErrQuota
	ErrDuplicate    = modelconfig.ErrDuplicate
	ErrPlanNotFound = errors.New("rewrite plan not found")
	ErrProtocol     = modelconfig.ErrProtocol
	ErrAuth         = modelconfig.ErrAuth
	ErrConnection   = modelconfig.ErrConnection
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
