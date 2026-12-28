package application

import (
	"context"
	"errors"
	"slices"
	"testing"

	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

type guestVisibility struct {
	CircleVisibility
	hidden []uuid.UUID
	err    error
}

func (v guestVisibility) HiddenCircleIDs(_ context.Context, viewer uuid.UUID) ([]uuid.UUID, error) {
	if viewer != uuid.Nil {
		return nil, errors.New("非访客")
	}
	return v.hidden, v.err
}

type guestIndexFunc func(context.Context, string, uuid.UUID, []uuid.UUID, int) ([]uuid.UUID, error)

func (f guestIndexFunc) SearchPostIDs(ctx context.Context, q string, id uuid.UUID, hidden []uuid.UUID, size int) ([]uuid.UUID, error) {
	return f(ctx, q, id, hidden, size)
}

func TestGuestPostSearch(t *testing.T) {
	t.Parallel()
	hidden := []uuid.UUID{sharedomain.NewID()}
	candidate := sharedomain.NewID()
	for _, circle := range []uuid.UUID{sharedomain.NewID(), uuid.Nil} {
		s := GuestPostSearch{
			Visibility: guestVisibility{hidden: hidden},
			Index: guestIndexFunc(func(_ context.Context, q string, id uuid.UUID, excluded []uuid.UUID, size int) ([]uuid.UUID, error) {
				if q != "夜景" || id != circle || !slices.Equal(excluded, hidden) || size != 5 {
					t.Fatalf("检索参数不符：%q %v %v %d", q, id, excluded, size)
				}
				return []uuid.UUID{candidate}, nil
			}),
		}
		got, err := s.Search(t.Context(), " 夜景 ", circle, 5)
		if err != nil || !slices.Equal(got, []uuid.UUID{candidate}) {
			t.Fatalf("检索结果 %v, %v", got, err)
		}
	}
}

func TestGuestPostSearchFailClosed(t *testing.T) {
	t.Parallel()
	s := GuestPostSearch{Index: guestIndexFunc(func(context.Context, string, uuid.UUID, []uuid.UUID, int) ([]uuid.UUID, error) {
		t.Fatal("不应查询索引")
		return nil, nil
	})}
	check := func(ctx context.Context, q string, size int) {
		t.Helper()
		if ids, err := s.Search(ctx, q, uuid.Nil, size); err == nil || len(ids) > 0 {
			t.Fatalf("无效请求返回候选：%v, %v", ids, err)
		}
	}
	check(t.Context(), "夜景", 1)
	s.Visibility = guestVisibility{err: errors.New("可见性未知")}
	check(t.Context(), "夜景", 1)
	s.Visibility = guestVisibility{}
	check(t.Context(), " ", 1)
	check(t.Context(), "夜景", 0)
	check(t.Context(), "夜景", 101)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	check(ctx, "夜景", 1)
}
