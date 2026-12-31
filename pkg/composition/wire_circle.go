// Package composition 的 wire_circle.go：circle 领域装配（Service 构造 + 路由注册）。
package composition

import (
	"context"

	"interestBar/pkg/conf"
	categoryinfra "interestBar/pkg/domains/category/infrastructure"
	circleapp "interestBar/pkg/domains/circle/application"
	circledomain "interestBar/pkg/domains/circle/domain"
	circleinfra "interestBar/pkg/domains/circle/infrastructure"
	circlehttp "interestBar/pkg/domains/circle/interfaces/http"
	smartinfra "interestBar/pkg/domains/smartsearch/infrastructure"
	userinfra "interestBar/pkg/domains/user/infrastructure"
	"interestBar/pkg/shared/modelsettings"
	"interestBar/pkg/shared/routing"
)

// newCircleService 构造 CircleService 并返回其依赖的 repo（供桥接器使用）。
func newCircleService(deps *Deps) (circleapp.CircleService, circledomain.CircleRepository, circledomain.MemberRepository) {
	circleRepo := circleinfra.NewCircleRepository(deps.DB.Get())
	memberRepo := circleinfra.NewMemberRepository(deps.DB.Get())
	baseCache := circleinfra.NewCircleBaseCache()
	statsCache := circleinfra.NewCircleStatsCache()
	joinedCache := circleinfra.NewJoinedCirclesCache()
	searcher := circleinfra.NewCircleSearcher()
	publisher := circleinfra.NewCircleEventPublisher()

	svc := circleapp.NewCircleService(
		circleRepo, memberRepo, baseCache, statsCache, joinedCache, searcher, publisher,
	)
	svc.SetInviteLinkRepository(circleinfra.NewInviteLinkRepository(deps.DB.Get()))
	svc.SetInviteEmailRepository(circleinfra.NewInviteEmailRepository(deps.DB.Get()))
	return svc, circleRepo, memberRepo
}

// registerCircle 装配 circle 领域。
func registerCircle(root routing.RouterGroup, svc circleapp.CircleService, authCheck, optionalCheck routing.HandlerFunc) {
	circlehttp.RegisterRoutes(root, svc, authCheck, optionalCheck)
}

func registerClassification(root routing.RouterGroup, deps *Deps, svc circleapp.CircleService, auth routing.HandlerFunc) {
	db := deps.DB.Get()
	repo := categoryinfra.NewCategoryRepository(db)
	catalog := func(ctx context.Context) ([]circleapp.CategoryOption, error) {
		rows, err := repo.GetAllActiveCategories(ctx)
		if err != nil {
			return nil, err
		}
		options := make([]circleapp.CategoryOption, 0, len(rows))
		for _, row := range rows {
			options = append(options, circleapp.CategoryOption{ID: row.ID, Name: row.Name})
		}
		return options, nil
	}
	key := conf.Config.Security.DataKey
	cfg := modelsettings.Manager{Repo: smartinfra.NewClassificationRepository(db), DataKey: key, Roles: replyToolAccess{users: userinfra.NewUserRepository(db)}}
	classifier := circleapp.NewClassification(cfg, catalog, circleinfra.NewClassificationModel(), smartinfra.NewClassificationQuota(key), circleinfra.NewInterestStore(db), circleinfra.NewCircleBaseCache())
	svc.SetClassification(classifier)
	circlehttp.RegisterClassification(root, classifier, auth)
}
