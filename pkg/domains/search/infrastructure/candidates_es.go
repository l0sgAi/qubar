package infrastructure

import (
	"context"

	"interestBar/pkg/domains/search/application"
	"interestBar/pkg/domains/search/domain"
	"interestBar/pkg/server/storage/elasticsearch"

	"github.com/google/uuid"
)

type Indices struct {
	Posts, Circles, Users elasticsearch.CandidateIndex
}

func (idx Indices) Recall(ctx context.Context, kind domain.Kind, q application.Query, limit int) ([]uuid.UUID, error) {
	switch kind {
	case domain.Post:
		// 首屏只召回 ID，实际展示前批量复核这些 ID，避免扫描全站私密圈。
		if q.Terms != nil {
			return idx.Posts.SearchExpandedPostIDs(ctx, q.Keyword, q.CircleID, limit, elasticsearch.PostTerms{
				Core: q.Terms.Core, Phrases: q.Terms.Phrases, Expanded: q.Terms.Expanded,
			})
		}
		return idx.Posts.SearchPostIDs(ctx, q.Keyword, q.CircleID, nil, limit)
	case domain.Circle:
		return idx.Circles.SearchCircleIDs(ctx, q.Keyword, limit)
	case domain.User:
		return idx.Users.SearchUserIDs(ctx, q.Keyword, limit)
	default:
		return nil, application.ErrInvalid
	}
}
