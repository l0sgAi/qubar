package domain

import (
	"context"

	"github.com/google/uuid"
)

// PublicPostRepository 仅按访客权限批量读取公开帖，不提供互动、浏览或账号查询能力。
// 返回值只填 ID、圈子、标题、摘要、发布时间，仅 contentID 指定的详情行带正文。结果无序，缺失即不可用。
type PublicPostRepository interface {
	ListPublicByIDs(ctx context.Context, ids []uuid.UUID, contentID uuid.UUID) ([]Post, error)
}
