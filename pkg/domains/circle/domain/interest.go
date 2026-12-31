package domain

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

var ErrInactiveCategory = errors.New("inactive category")

// Interests 仅在服务内部使用，不进入圈子详情、列表或缓存。
type Interests struct {
	Primary   uuid.UUID
	Secondary []uuid.UUID
	Tags      []string
}

type InterestStore interface {
	Current(context.Context, Circle) (bool, error)
	Apply(context.Context, Circle, Interests) (bool, error)
}
