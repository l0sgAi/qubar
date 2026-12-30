package composition

import (
	"context"

	"interestBar/pkg/conf"
	circleapp "interestBar/pkg/domains/circle/application"
	circledomain "interestBar/pkg/domains/circle/domain"
	circleinfra "interestBar/pkg/domains/circle/infrastructure"
	postinfra "interestBar/pkg/domains/post/infrastructure"
	searchapp "interestBar/pkg/domains/search/application"
	searchinfra "interestBar/pkg/domains/search/infrastructure"
	searchhttp "interestBar/pkg/domains/search/interfaces/http"
	smartapp "interestBar/pkg/domains/smartsearch/application"
	smartinfra "interestBar/pkg/domains/smartsearch/infrastructure"
	smarthttp "interestBar/pkg/domains/smartsearch/interfaces/http"
	userinfra "interestBar/pkg/domains/user/infrastructure"
	es "interestBar/pkg/server/storage/elasticsearch"
	redispkg "interestBar/pkg/server/storage/redis"
	"interestBar/pkg/shared/routing"

	"github.com/google/uuid"
)

func newSearchService(deps *Deps, circles circledomain.CircleRepository, visibility circleapp.CircleVisibility, idx searchinfra.Indices) *searchapp.Service {
	db := deps.DB.Get()
	svc := searchapp.NewService(idx, searchinfra.WindowCache{Client: redispkg.Client})
	svc.SetCatalog(searchCatalog{
		posts:      postinfra.NewPostRepository(db),
		circles:    circles,
		users:      userinfra.NewUserRepository(db),
		visibility: visibility,
		batch:      circleinfra.PostVisibility{DB: db},
	})
	return svc
}

func registerSearch(root routing.RouterGroup, deps *Deps, circles circledomain.CircleRepository, visibility circleapp.CircleVisibility, auth routing.HandlerFunc) {
	idx := searchinfra.Indices{
		Posts:   es.CandidateIndex{Client: es.Client, Index: es.GetPostIndexName()},
		Circles: es.CandidateIndex{Client: es.Client, Index: es.GetCircleIndexName()},
		Users:   es.CandidateIndex{Client: es.Client, Index: es.GetUserIndexName()},
	}
	key := conf.Config.Security.DataKey
	smart := smartapp.NewService(smartinfra.NewRepository(deps.DB.Get()), smartinfra.NewLedger(key), smartinfra.NewBuilder(), key)
	registerSearchServices(root, deps, circles, visibility, idx, smart, auth)
}

// 检索域只有计划读取权限，翻页或模式切换无法触发新的模型调用。
type searchRewriteReader struct{ plans smartapp.Service }

func (b searchRewriteReader) Resolve(ctx context.Context, viewer, circle uuid.UUID, keyword, rewriteID string) (searchapp.PostTerms, error) {
	terms, err := b.plans.Resolve(ctx, viewer, circle, keyword, rewriteID)
	if smartapp.IsInvalidErr(err) {
		return searchapp.PostTerms{}, searchapp.ErrInvalid
	}
	if err != nil {
		return searchapp.PostTerms{}, searchapp.ErrUnavailable
	}
	return searchapp.PostTerms{Core: terms.Core, Phrases: terms.Phrases, Expanded: terms.Expanded}, nil
}

func registerSearchServices(root routing.RouterGroup, deps *Deps, circles circledomain.CircleRepository, visibility circleapp.CircleVisibility, idx searchinfra.Indices, smart smartapp.Service, auth routing.HandlerFunc) {
	// 登录后从主库核验角色，绕过用户资料缓存。
	smart.SetAccess(replyToolAccess{users: userinfra.NewUserRepository(deps.DB.Get())}, searchCatalog{circles: circles, visibility: visibility})
	search := newSearchService(deps, circles, visibility, idx)
	search.SetRewriteReader(searchRewriteReader{plans: smart})
	smarthttp.RegisterRoutes(root, smart, auth)
	searchhttp.RegisterRoutes(root, search, auth)
}
