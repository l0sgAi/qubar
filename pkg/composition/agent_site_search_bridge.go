package composition

import (
	"context"
	"errors"

	agentapp "interestBar/pkg/domains/aiagent/application"
	postapp "interestBar/pkg/domains/post/application"
	"interestBar/pkg/server/storage/elasticsearch"

	"github.com/google/uuid"
)

// NewAgentSiteSearch 供回复链路装配，访客检索不复用登录用户的搜索结果。
func NewAgentSiteSearch(visibility postapp.CircleVisibility) agentapp.PublicPostSearch {
	return agentSiteSearch{delegate: postapp.GuestPostSearch{
		Index:      elasticsearch.PostCandidateIndex{Client: elasticsearch.Client, Index: elasticsearch.GetPostIndexName()},
		Visibility: visibility,
	}}
}

type agentSiteSearch struct {
	delegate postapp.GuestPostSearch
}

func (b agentSiteSearch) Search(ctx context.Context, scope agentapp.ReplyScope, query string, size int) ([]uuid.UUID, error) {
	circleID, ok := scope.SiteSearchCircle()
	if !ok {
		return nil, errors.New("站内检索范围无效")
	}
	return b.delegate.Search(ctx, query, circleID, size)
}
