package infrastructure

import (
	"context"

	"interestBar/pkg/domains/post/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// NewPublicPostRepository 只暴露公开帖读取端口，避免走用户详情的浏览链路。
func NewPublicPostRepository(db *gorm.DB) domain.PublicPostRepository {
	return &postRepoPG{db: db}
}

// ListPublicByIDs 在同一个 PG 快照里正向确认帖子和圈子状态。
// 与 circle 域的 CircleJoinTypeDirect（0）、CircleStatusNormal（1）一致，未知状态一律排除。
func (r *postRepoPG) ListPublicByIDs(ctx context.Context, ids []uuid.UUID, contentID uuid.UUID) ([]domain.Post, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	columns := "p.id, p.circle_id, p.title, p.summary, p.create_time"
	q := r.db.WithContext(ctx).Table("domains.post AS p")
	if contentID == uuid.Nil {
		q = q.Select(columns)
	} else {
		// 同批还会复核触发帖，只有请求的那一行需要读取正文。
		q = q.Select(columns+", CASE WHEN p.id = ? THEN p.content ELSE '' END AS content", contentID)
	}
	var rows []domain.Post
	err := q.
		Joins("JOIN domains.circle AS c ON c.id = p.circle_id").
		Where("p.id IN ? AND p.deleted = 0 AND p.status = ?", ids, domain.PostStatusPublished).
		Where("c.id <> ? AND c.deleted = 0 AND c.status = 1 AND c.join_type = 0", uuid.Nil).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}
