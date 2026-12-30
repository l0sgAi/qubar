package infrastructure

import (
	"context"

	"interestBar/pkg/domains/circle/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// PostVisibility 批量查询给定候选帖的圈子可见性，与 CircleVisibility 相同，
// 软删除不改变原帖的私密性。只查候选涉及的圈子，不需要加载全站私密圈 ID。
type PostVisibility struct{ DB *gorm.DB }

func (v PostVisibility) VisibleCircles(ctx context.Context, viewer uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	visible := make(map[uuid.UUID]bool, len(ids))
	if len(ids) == 0 {
		return visible, nil
	}
	var found []uuid.UUID
	err := v.DB.WithContext(ctx).Table("domains.circle AS c").
		Where("c.id IN ?", ids).
		Where(`c.join_type <> ? OR EXISTS (
    SELECT 1 FROM domains.circle_member m WHERE m.circle_id = c.id
    AND m.user_id = ? AND m.status IN ?
  )`, domain.CircleJoinTypePrivate, viewer, domain.JoinedMemberStatuses).
		Pluck("c.id", &found).Error
	if err != nil {
		return nil, err
	}
	for _, id := range found {
		visible[id] = true
	}
	return visible, nil
}
