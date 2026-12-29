package application

import (
	"context"
	"errors"
	"testing"

	"interestBar/pkg/domains/user/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

type staleUserRepo struct{ domain.UserRepository }

func (staleUserRepo) GetByID(_ context.Context, id uuid.UUID) (*domain.SysUser, error) {
	return &domain.SysUser{ID: id, Status: domain.UserStatusActive}, nil
}

type blockedRefill struct {
	domain.UserCache
	setErr, checkErr error
	blocked          bool
}

func (blockedRefill) GetUser(context.Context, uuid.UUID) (*domain.SysUser, error) {
	return nil, nil
}

func (c blockedRefill) SetUser(context.Context, uuid.UUID, *domain.SysUser) error {
	return c.setErr
}

func (c blockedRefill) IsBlocked(context.Context, uuid.UUID) (bool, error) {
	return c.blocked, c.checkErr
}

func TestGetByID_BlockedDuringRefill(t *testing.T) {
	t.Parallel()
	unavailable := errors.New("redis unavailable")
	for _, tc := range []struct {
		name     string
		cache    blockedRefill
		wantUser bool
		wantErr  error
	}{
		{"blocked", blockedRefill{setErr: domain.ErrAccountBlocked}, false, nil},
		{"failed write, blocked", blockedRefill{setErr: unavailable, blocked: true}, false, nil},
		{"failed write, unknown", blockedRefill{setErr: unavailable, checkErr: unavailable}, false, unavailable},
		{"failed write, active", blockedRefill{setErr: unavailable}, true, nil},
	} {
		svc := NewUserService(staleUserRepo{}, tc.cache, nil)
		user, err := svc.GetByID(t.Context(), sharedomain.NewID())
		if !errors.Is(err, tc.wantErr) || (user != nil) != tc.wantUser {
			t.Errorf("%s: visible=%v err=%v", tc.name, user != nil, err)
		}
	}
}
