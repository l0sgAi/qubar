// Package domain 保存综合搜索的有界排序窗口，窗口只记候选键，不能作为授权依据。
package domain

import (
	"context"

	"github.com/google/uuid"
)

type Kind string

const (
	Post    Kind = "post"
	Circle  Kind = "circle"
	User    Kind = "user"
	PerKind      = 100
)

type Key struct {
	Type Kind      `json:"type"`
	ID   uuid.UUID `json:"id"`
}

type Window struct {
	Binding [32]byte
	Secret  []byte
	Keys    []Key
}

type WindowStore interface {
	Save(ctx context.Context, id uuid.UUID, w Window) error
	Load(ctx context.Context, id uuid.UUID) (*Window, error)
}
