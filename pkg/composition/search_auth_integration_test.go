//go:build integration

package composition

import (
	"context"
	"net/http"
	"testing"

	"interestBar/pkg/composition/hertzadapter"
	"interestBar/pkg/conf"
	circleapp "interestBar/pkg/domains/circle/application"
	discoverapp "interestBar/pkg/domains/discover/application"
	discoverdomain "interestBar/pkg/domains/discover/domain"
	postapp "interestBar/pkg/domains/post/application"
	recommendapp "interestBar/pkg/domains/recommend/application"
	recommenddomain "interestBar/pkg/domains/recommend/domain"
	trendingapp "interestBar/pkg/domains/trending/application"
	trendingdomain "interestBar/pkg/domains/trending/domain"
	userapp "interestBar/pkg/domains/user/application"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/google/uuid"
)

// 只替换业务服务。路由、Hertz 参数绑定和 Redis 会话校验走真实路径。
type searchAuthPosts struct{ postapp.PostService }
type searchAuthCircles struct{ circleapp.CircleService }
type searchAuthUsers struct {
	userapp.UserService
	circleID uuid.UUID
	keyword  string
}
type searchAuthHome struct{ recommendapp.RecommendService }
type searchAuthDiscover struct{ discoverapp.DiscoverService }
type searchAuthTrending struct{ trendingapp.TrendingService }

func (s *searchAuthPosts) GetUserPosts(context.Context, uuid.UUID, uuid.UUID, string, int, []any) (*postapp.PostSearchResult, error) {
	return &postapp.PostSearchResult{}, nil
}
func (s *searchAuthPosts) GetPostDetail(context.Context, uuid.UUID, uuid.UUID) (*postapp.PostDetailVO, error) {
	return &postapp.PostDetailVO{}, nil
}
func (s *searchAuthCircles) GetUserCircles(context.Context, uuid.UUID, uuid.UUID, string, int16, int, string) (*circleapp.MyCircleSearchResult, error) {
	return &circleapp.MyCircleSearchResult{}, nil
}
func (s *searchAuthCircles) GetCircleDetail(context.Context, uuid.UUID, uuid.UUID) (*circleapp.CircleDetailVO, error) {
	return &circleapp.CircleDetailVO{}, nil
}
func (s *searchAuthCircles) GetCirclePosts(context.Context, uuid.UUID, uuid.UUID, int, int, []any) (*circleapp.CirclePostResult, error) {
	return &circleapp.CirclePostResult{}, nil
}
func (s *searchAuthUsers) Search(_ context.Context, keyword string, _ int, _ []any, circleID uuid.UUID) (*userapp.UserSearchResult, error) {
	s.circleID, s.keyword = circleID, keyword
	return &userapp.UserSearchResult{}, nil
}
func (s *searchAuthHome) GetHomeFeed(context.Context, uuid.UUID, string, int, int, string, []any) (*recommenddomain.FeedPage, error) {
	return &recommenddomain.FeedPage{}, nil
}
func (s *searchAuthDiscover) GetDiscover(context.Context, *uuid.UUID, string, int, int, string) (*discoverdomain.DiscoverBoard, error) {
	return &discoverdomain.DiscoverBoard{}, nil
}
func (s *searchAuthTrending) GetTrending(context.Context, uuid.UUID, string, string, int, int) (*trendingdomain.TrendingBoard, error) {
	return &trendingdomain.TrendingBoard{}, nil
}

func TestSearchAuthentication(t *testing.T) {
	t.Parallel()
	initStreamSaToken(t)
	h := server.New(server.WithDisablePrintRoute(true))
	root := hertzadapter.ForEngine(h)
	users := &searchAuthUsers{}
	registerPost(root, &searchAuthPosts{}, RequireLogin, OptionalLogin)
	registerCircle(root, &searchAuthCircles{}, RequireLogin, OptionalLogin)
	registerUser(root, users, RequireLogin, OptionalLogin)
	registerRecommend(root, &searchAuthHome{}, RequireLogin, OptionalLogin)
	registerDiscover(root, &searchAuthDiscover{}, RequireLogin)
	registerTrending(root, &searchAuthTrending{}, RequireLogin, OptionalLogin)
	id := sharedomain.NewID()
	uid := id.String()
	expired := globalLogin(t, uid, "old")
	expireKeys(t, 0, streamSaTokenPrefix+"token:"+expired)
	valid := globalLogin(t, uid, "web")
	check := func(path, token string, status int) {
		t.Helper()
		w := ut.PerformRequest(h.Engine, http.MethodGet, path, nil, ut.Header{Key: conf.Config.SaToken.TokenName, Value: token})
		if w.Code != status {
			t.Fatalf("GET %s status=%d want %d", path, w.Code, status)
		}
	}
	profiles := []string{"/post/user/" + uid + "?", "/circle/user?user_id=" + uid + "&"}
	for _, token := range []string{"", sharedomain.NewID().String(), expired} {
		for _, path := range []string{"/post/list", "/circle/list", "/user/search"} {
			check(path, token, 401)
			check(path+"?search_after=invalid", token, 401)
		}
		check("/post/list?circle_id="+uid+"&search_after=old", token, 401)
		for _, prefix := range profiles {
			check(prefix+"keyword=C%2B%2B&search_after=old", token, 401)
			check(prefix+"keyword=Go+1.26", token, 401)
			check(prefix+"keyword=%20", token, 200)
			check(prefix+"size=3", token, 200)
		}
		for _, path := range []string{"/post/home?tab=hot", "/post/home?tab=latest", "/discover/", "/trending/", "/circle/posts?circle_id=" + uid + "&type=1", "/circle/detail/" + uid, "/post/detail/" + uid} {
			check(path, token, 200)
		}
	}
	for _, prefix := range profiles {
		check(prefix+"keyword=C%2B%2B", valid, 200)
	}
	check("/user/search?circle_id="+uid, valid, 200)
	if users.circleID != id || users.keyword != "" {
		t.Fatal("圈内选人必须保留空词和圈子范围")
	}
}
