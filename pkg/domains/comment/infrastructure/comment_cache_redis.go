package infrastructure

import (
	"interestBar/pkg/domains/comment/domain"
	redispkg "interestBar/pkg/server/storage/redis"
)

// NewCommentLikeCache 构造评论点赞状态读缓存。
func NewCommentLikeCache() domain.CommentLikeCache {
	return redispkg.CommentLike
}
