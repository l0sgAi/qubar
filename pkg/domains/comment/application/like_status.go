package application

import (
	"context"

	"interestBar/pkg/domains/comment/domain"
	"interestBar/pkg/logger"
	"interestBar/pkg/shared/interaction"

	"github.com/google/uuid"
)

// batchLikedStatus 批量判定评论点赞，和帖子共用全量加载与回源覆盖规则。
func (s *commentServiceImpl) batchLikedStatus(ctx context.Context, userID uuid.UUID, comments []domain.Comment) map[uuid.UUID]bool {
	if userID == uuid.Nil || len(comments) == 0 {
		return make(map[uuid.UUID]bool)
	}
	ids := make([]uuid.UUID, len(comments))
	for i, cm := range comments {
		ids[i] = cm.ID
	}
	return interaction.ResolveBatch(ctx, "comment like", userID, ids, s.likeCache, s.repo.BatchCheckLiked, s.listActiveLikes)
}

func (s *commentServiceImpl) listActiveLikes(ctx context.Context, userID uuid.UUID, limit int) ([]interaction.Entry, error) {
	likes, err := s.repo.ListActiveLikes(ctx, userID, limit)
	if err != nil {
		return nil, err
	}
	entries := make([]interaction.Entry, len(likes))
	for i, l := range likes {
		entries[i] = interaction.Entry{ID: l.CommentID, At: l.UpdateTime}
	}
	return entries, nil
}

// checkLiked 检查单条评论的点赞状态（详情回显用，best-effort：出错视为未赞）。
func (s *commentServiceImpl) checkLiked(ctx context.Context, userID, commentID uuid.UUID) bool {
	if userID == uuid.Nil {
		return false
	}
	liked, err := s.IsLikedByUser(ctx, userID, commentID)
	if err != nil {
		logger.Log.Error("Failed to check comment liked: " + err.Error())
		return false
	}
	return liked
}

// IsLikedByUser 用户是否已赞该评论（缓存优先，miss 回源 DB，DB 已赞则回填缓存）。
//
// 用户评论点赞 ZSET 有 TTL 与容量上限，miss 不等于未赞，必须回源 DB 区分。
// 缓存故障直接回源 DB；DB 错误原样返回。
func (s *commentServiceImpl) IsLikedByUser(ctx context.Context, userID, commentID uuid.UUID) (bool, error) {
	return interaction.ResolveOne(ctx, userID, commentID, s.likeCache, s.repo.IsLiked)
}
