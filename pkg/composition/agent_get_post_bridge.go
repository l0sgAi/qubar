package composition

import (
	"context"
	"slices"

	agentapp "interestBar/pkg/domains/aiagent/application"
	postdomain "interestBar/pkg/domains/post/domain"
	postinfra "interestBar/pkg/domains/post/infrastructure"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type agentPublicPostReader struct {
	repo        postdomain.PublicPostRepository
	withContent bool
}

// NewAgentPublicPostReader 搜索与发布复核传 false，只有 get_post 在会话授权后使用正文模式。
func NewAgentPublicPostReader(db *gorm.DB, withContent bool) agentapp.PublicPostReader {
	return &agentPublicPostReader{repo: postinfra.NewPublicPostRepository(db), withContent: withContent}
}

func (b *agentPublicPostReader) ReadPublicPosts(ctx context.Context, scope agentapp.ReplyScope, ids []uuid.UUID) (map[uuid.UUID]agentapp.PostExcerpt, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 || b.withContent && len(ids) != 1 || !scope.AllowsPublicPost(scope.PostID, scope.CircleID) {
		return nil, nil
	}
	// 即使查的是全站其他圈，也在同一快照确认触发帖仍在原公开圈，不外借触发帖的正文。
	batch := ids
	if !slices.Contains(ids, scope.PostID) {
		batch = append(slices.Clone(ids), scope.PostID)
	}
	var contentID uuid.UUID
	if b.withContent {
		contentID = ids[0]
	}
	rows, err := b.repo.ListPublicByIDs(ctx, batch, contentID)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]agentapp.PostExcerpt, len(rows))
	for _, p := range rows {
		if scope.AllowsPublicPost(p.ID, p.CircleID) {
			out[p.ID] = agentapp.PostExcerpt{ID: p.ID, CircleID: p.CircleID, Title: p.Title,
				Summary: p.Summary, Content: p.Content, CreateTime: p.CreateTime}
		}
	}
	if _, ok := out[scope.PostID]; !ok {
		return nil, nil
	}
	if len(batch) != len(ids) {
		delete(out, scope.PostID)
	}
	return out, nil
}
