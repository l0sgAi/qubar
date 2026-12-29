package application

import (
	"context"
	"errors"

	"interestBar/pkg/domains/circle/domain"

	"github.com/google/uuid"
)

// CircleVisibility 私密圈内容可见性 Facade（跨域只读，composition 桥接给 post / comment / like /
// collect / history / recommend / trending / discover）。
//
// 可见性定义：圈子不是私密圈（join_type≠2），或查看者是该圈成员且 status ∈ JoinedMemberStatuses
// （正常 / 禁言）。访客（viewerID==uuid.Nil）一律视为非成员；成员身份直查 PG，退出 / 移出立即生效。
type CircleVisibility interface {
	// CanView 查看者能否看到该圈内容。circleID 为 uuid.Nil（如草稿未绑定圈子）视为可见。
	CanView(ctx context.Context, viewerID, circleID uuid.UUID) (bool, error)
	// HiddenCircleIDs 查看者不可见的圈子 ID：所有私密圈 − 查看者已加入的私密圈。
	// ES 帖子查询用作 must_not terms circle_id，PG 回源结果按它过滤。
	HiddenCircleIDs(ctx context.Context, viewerID uuid.UUID) ([]uuid.UUID, error)
}

// NewCircleVisibility 直接读取圈子权限与成员状态，避免全局缓存的旧快照放行非成员。
func NewCircleVisibility(repo domain.CircleRepository, memberRepo domain.MemberRepository) CircleVisibility {
	return &circleVisibility{repo: repo, memberRepo: memberRepo}
}

// circleVisibility CircleVisibility 实现（单圈判断和列表排除均不复用其他请求的权限快照）。
type circleVisibility struct {
	repo       domain.CircleRepository
	memberRepo domain.MemberRepository
}

// CanView 实现 CircleVisibility。
func (v *circleVisibility) CanView(ctx context.Context, viewerID, circleID uuid.UUID) (bool, error) {
	if circleID == uuid.Nil {
		return true, nil
	}
	// 与列表相同，软删除不改变原帖的私密性。圈子详情独立检查删除状态。
	joinType, _, err := v.repo.GetVisibilityState(ctx, circleID)
	if errors.Is(err, domain.ErrCircleNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if joinType != domain.CircleJoinTypePrivate {
		return true, nil
	}
	return v.isJoined(ctx, viewerID, circleID)
}

// HiddenCircleIDs 实现 CircleVisibility。
func (v *circleVisibility) HiddenCircleIDs(ctx context.Context, viewerID uuid.UUID) ([]uuid.UUID, error) {
	privateIDs, err := v.repo.ListPrivateIDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(privateIDs) == 0 || viewerID == uuid.Nil {
		return privateIDs, nil
	}
	joined, err := v.memberRepo.ListJoinedMemberships(ctx, viewerID, privateIDs)
	if err != nil {
		return nil, err
	}
	hidden := make([]uuid.UUID, 0, len(privateIDs))
	for _, id := range privateIDs {
		if _, ok := joined[id]; !ok {
			hidden = append(hidden, id)
		}
	}
	return hidden, nil
}

// isJoined 查看者是否以正常 / 禁言身份加入该圈（访客恒 false）。
func (v *circleVisibility) isJoined(ctx context.Context, viewerID, circleID uuid.UUID) (bool, error) {
	if viewerID == uuid.Nil {
		return false, nil
	}
	joined, err := v.memberRepo.ListJoinedMemberships(ctx, viewerID, []uuid.UUID{circleID})
	if err != nil {
		return false, err
	}
	_, ok := joined[circleID]
	return ok, nil
}
