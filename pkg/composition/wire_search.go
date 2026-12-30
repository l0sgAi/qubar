package composition

import (
	circleapp "interestBar/pkg/domains/circle/application"
	circledomain "interestBar/pkg/domains/circle/domain"
	circleinfra "interestBar/pkg/domains/circle/infrastructure"
	postinfra "interestBar/pkg/domains/post/infrastructure"
	searchapp "interestBar/pkg/domains/search/application"
	searchinfra "interestBar/pkg/domains/search/infrastructure"
	searchhttp "interestBar/pkg/domains/search/interfaces/http"
	userinfra "interestBar/pkg/domains/user/infrastructure"
	es "interestBar/pkg/server/storage/elasticsearch"
	redispkg "interestBar/pkg/server/storage/redis"
	"interestBar/pkg/shared/routing"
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
	searchhttp.RegisterRoutes(root, newSearchService(deps, circles, visibility, idx), auth)
}
