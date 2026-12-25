package application

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// PostCandidateIndex 按相关性返回候选 ID。索引不负责最终可见性判断。
type PostCandidateIndex interface {
	SearchPostIDs(ctx context.Context, keyword string, circleID uuid.UUID, hidden []uuid.UUID, size int) ([]uuid.UUID, error)
}

// GuestPostSearch 只召回访客候选，不组装作者、互动或媒体信息。调用方须按当前公开性批量复核。
type GuestPostSearch struct {
	Index      PostCandidateIndex
	Visibility CircleVisibility
}

// Search 固定访客身份，circleID 为空表示全站；范围、数量由调用方在服务端确定。
func (s GuestPostSearch) Search(ctx context.Context, keyword string, circleID uuid.UUID, size int) ([]uuid.UUID, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	keyword = strings.TrimSpace(keyword)
	if s.Index == nil || s.Visibility == nil || keyword == "" || size < 1 || size > 100 {
		return nil, errors.New("帖子候选检索参数或依赖无效")
	}
	hidden, err := s.Visibility.HiddenCircleIDs(ctx, uuid.Nil)
	if err != nil {
		return nil, err
	}
	return s.Index.SearchPostIDs(ctx, keyword, circleID, hidden, size)
}
