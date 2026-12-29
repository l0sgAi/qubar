package application

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"interestBar/pkg/domains/circle/domain"

	"github.com/google/uuid"
)

// visRepo 模拟圈子权限变化和数据库故障。
type visRepo struct {
	domain.CircleRepository
	ids []uuid.UUID
	err error
}

func (r *visRepo) ListPrivateIDs(context.Context) ([]uuid.UUID, error) {
	return r.ids, r.err
}

func (r *visRepo) GetVisibilityState(_ context.Context, id uuid.UUID) (int16, bool, error) {
	if slices.Contains(r.ids, id) {
		return domain.CircleJoinTypePrivate, false, r.err
	}
	return domain.CircleJoinTypeDirect, false, r.err
}

// visMembers 只实现 ListJoinedMemberships：joined 为查看者以正常 / 禁言身份加入的圈子。
type visMembers struct {
	domain.MemberRepository
	joined map[uuid.UUID]bool
}

func (m *visMembers) ListJoinedMemberships(_ context.Context, _ uuid.UUID, circleIDs []uuid.UUID) (map[uuid.UUID]domain.CircleMember, error) {
	out := map[uuid.UUID]domain.CircleMember{}
	for _, id := range circleIDs {
		if m.joined[id] {
			out[id] = domain.CircleMember{CircleID: id, Status: domain.MemberStatusNormal}
		}
	}
	return out, nil
}

func TestCircleVisibility(t *testing.T) {
	ctx := context.Background()
	joinedPrivate, otherPrivate, public := uuid.New(), uuid.New(), uuid.New()
	viewer := uuid.New()
	repo := &visRepo{ids: []uuid.UUID{joinedPrivate, otherPrivate}}
	v := NewCircleVisibility(repo, &visMembers{joined: map[uuid.UUID]bool{joinedPrivate: true}})

	for _, tc := range []struct {
		name           string
		viewer, circle uuid.UUID
		want           bool
	}{
		{"public circle, guest", uuid.Nil, public, true},
		{"no circle (draft)", uuid.Nil, uuid.Nil, true},
		{"private circle, guest", uuid.Nil, joinedPrivate, false},
		{"private circle, member", viewer, joinedPrivate, true},
		{"private circle, non-member", viewer, otherPrivate, false},
	} {
		got, err := v.CanView(ctx, tc.viewer, tc.circle)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %v err %v, want %v", tc.name, got, err, tc.want)
		}
	}

	hidden, err := v.HiddenCircleIDs(ctx, viewer)
	if err != nil || !slices.Equal(hidden, []uuid.UUID{otherPrivate}) {
		t.Fatalf("hidden for member: %v %v", hidden, err)
	}
	hidden, err = v.HiddenCircleIDs(ctx, uuid.Nil)
	if err != nil || len(hidden) != 2 {
		t.Fatalf("hidden for guest: %v %v", hidden, err)
	}
	// 新请求必须看到新的私密圈，不能沿用此前的空缺。
	repo.ids = append(repo.ids, public)
	if visible, err := v.CanView(ctx, viewer, public); err != nil || visible {
		t.Fatalf("新转私密的圈子不能放行：%v %v", visible, err)
	}
	if hidden, err := v.HiddenCircleIDs(ctx, viewer); err != nil || !slices.Contains(hidden, public) {
		t.Fatalf("不可见集合未更新：%v %v", hidden, err)
	}
}

func TestCircleVisibility_ReadFailure(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := &visRepo{err: errors.New("database unavailable")}
	v := NewCircleVisibility(repo, &visMembers{})
	id := uuid.New()
	if visible, err := v.CanView(ctx, uuid.Nil, id); visible || !errors.Is(err, repo.err) {
		t.Fatalf("权限读取失败：%v %v", visible, err)
	}
	if _, err := v.HiddenCircleIDs(ctx, uuid.Nil); !errors.Is(err, repo.err) {
		t.Fatalf("列表读取失败：%v", err)
	}
	repo.err = domain.ErrCircleNotFound
	if visible, err := v.CanView(ctx, uuid.Nil, id); visible || err != nil {
		t.Fatalf("不存在的圈子：%v %v", visible, err)
	}
}

// 私密圈精简详情只输出 id / 名称 / 头像 / join_type / 成员数（+ restricted 标志）。
func TestCircleRestrictedViewFields(t *testing.T) {
	vo := &CircleDetailVO{
		ID: uuid.New(), Name: "n", AvatarURL: "a", Description: "secret", Rule: "secret",
		CreatorID: uuid.New(), JoinType: domain.CircleJoinTypePrivate, MemberCount: 3, Restricted: true,
	}
	raw, err := json.Marshal(vo.RestrictedView())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	want := []string{"avatar_url", "id", "join_type", "member_count", "name", "restricted"}
	if !slices.Equal(keys, want) {
		t.Fatalf("restricted view keys = %v, want %v", keys, want)
	}
}

// activeSearcher 记录 SearchActive 收到的排除集合，返回空榜单。
type activeSearcher struct {
	CircleSearcher
	excluded []uuid.UUID
}

func (s *activeSearcher) SearchActive(_ context.Context, size, offset int, exclude []uuid.UUID) (*RawActiveCircleResult, error) {
	s.excluded = exclude
	return &RawActiveCircleResult{}, nil
}

// 近期活跃圈子在聚合阶段排除全部私密圈（不论查看者是否成员）。
func TestListActiveCircles_ExcludesPrivateCircles(t *testing.T) {
	private := uuid.New()
	searcher := &activeSearcher{}
	svc := NewCircleService(&visRepo{ids: []uuid.UUID{private}}, &visMembers{}, nil, nil, nil, searcher, nil)
	if _, err := svc.ListActiveCircles(context.Background(), 20, 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(searcher.excluded, []uuid.UUID{private}) {
		t.Fatalf("excluded = %v, want private circle", searcher.excluded)
	}
}
