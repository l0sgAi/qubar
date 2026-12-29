package domain

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// AccountAction 仅允许单向禁用或软删除，不能恢复账号。
type AccountAction string

const (
	DisableAccount AccountAction = "disable"
	DeleteAccount  AccountAction = "delete"
)

var (
	ErrAccountBlocked = errors.New("account is blocked")
	ErrInvalidAccount = errors.New("account not found or managed by the agent service")
)

// AccountRepository 串行化账号处置与终端签发。block 必须在提交前执行。
type AccountRepository interface {
	Deactivate(ctx context.Context, id uuid.UUID, action AccountAction, block func() error) error
	WhileActive(ctx context.Context, id uuid.UUID, issue func() error) error
}
