// 圈内列表的四项展示计数由 post 域提供，缺行默认零。
package application

import (
	"context"
	"testing"

	"interestBar/pkg/domains/circle/domain"

	"github.com/google/uuid"
)

// postsRepo 只实现 GetCirclePosts 用到的 GetByID / GetVisibilityState（无私密圈）。
type postsRepo struct {
	domain.CircleRepository
	circle domain.Circle
}

func (r *postsRepo) GetByID(_ context.Context, id uuid.UUID) (*domain.Circle, error) {
	if id != r.circle.ID {
		return nil, domain.ErrCircleNotFound
	}
	c := r.circle
	return &c, nil
}

func (r *postsRepo) GetVisibilityState(context.Context, uuid.UUID) (int16, bool, error) {
	return r.circle.JoinType, r.circle.Deleted != 0, nil
}

// fakePostsSearcher 固定返回一页 ES 帖子快照。
type fakePostsSearcher struct {
	CircleSearcher
	docs []PostDoc
}

func (s *fakePostsSearcher) SearchCirclePosts(_ context.Context, _ uuid.UUID, _, size int, _ []interface{}) (*RawCirclePostResult, error) {
	return &RawCirclePostResult{Posts: s.docs, Total: int64(len(s.docs)), Size: size}, nil
}

// fakePostFetcher 模拟 post 域桥接：stats 为 Redis post:stats 命中的帖子（未命中不在 map 里）。
type fakePostFetcher struct {
	stats      map[uuid.UUID]CirclePostStats
	shares     map[uuid.UUID]int
	statsCalls [][]uuid.UUID
}

func (f *fakePostFetcher) GetMediaByPostIDs(context.Context, []string) (map[string][]string, error) {
	return map[string][]string{}, nil
}

func (f *fakePostFetcher) BatchGetShareCounts(context.Context, []uuid.UUID) map[uuid.UUID]int {
	return f.shares
}

func (f *fakePostFetcher) BatchGetStats(_ context.Context, postIDs []uuid.UUID) map[uuid.UUID]CirclePostStats {
	f.statsCalls = append(f.statsCalls, postIDs)
	out := map[uuid.UUID]CirclePostStats{}
	for _, id := range postIDs {
		if st, ok := f.stats[id]; ok {
			out[id] = st
		}
	}
	return out
}

// newCirclePostsFixture 一个公开圈 + 两篇 ES 快照帖子（hit 在 Redis 有实时计数，miss 没有）。
func newCirclePostsFixture() (svc *circleServiceImpl, circleID, hit, miss uuid.UUID) {
	circleID, hit, miss = uuid.New(), uuid.New(), uuid.New()
	repo := &postsRepo{circle: domain.Circle{ID: circleID, Name: "c"}}
	searcher := &fakePostsSearcher{docs: []PostDoc{
		{ID: hit.String(), CircleID: circleID.String(), UserID: uuid.NewString()},
		{ID: miss.String(), CircleID: circleID.String(), UserID: uuid.NewString()},
	}}
	svc = NewCircleService(repo, nil, nil, nil, nil, searcher, nil).(*circleServiceImpl)
	return svc, circleID, hit, miss
}

func assertCounts(t *testing.T, label string, p CirclePostListItem, view, comment, like, collect int) {
	t.Helper()
	if p.ViewCount != view || p.CommentCount != comment || p.LikeCount != like || p.CollectCount != collect {
		t.Fatalf("%s counts = view %d comment %d like %d collect %d; want %d %d %d %d", label,
			p.ViewCount, p.CommentCount, p.LikeCount, p.CollectCount, view, comment, like, collect)
	}
}

func TestGetCirclePosts_StatsOverlay(t *testing.T) {
	t.Parallel()
	svc, circleID, hit, miss := newCirclePostsFixture()
	fetcher := &fakePostFetcher{
		stats:  map[uuid.UUID]CirclePostStats{hit: {ViewCount: 11, CommentCount: 3, LikeCount: 4, CollectCount: 2}},
		shares: map[uuid.UUID]int{hit: 7},
	}
	svc.SetPostFetcher(fetcher)

	res, err := svc.GetCirclePosts(context.Background(), uuid.Nil, circleID, 1, 20, nil)
	if err != nil {
		t.Fatalf("GetCirclePosts: %v", err)
	}
	if len(res.Posts) != 2 || res.Posts[0].ID != hit || res.Posts[1].ID != miss {
		t.Fatalf("posts = %+v; want [hit, miss]", res.Posts)
	}
	assertCounts(t, "hit", res.Posts[0], 11, 3, 4, 2) // Redis 命中：用实时值
	assertCounts(t, "miss", res.Posts[1], 0, 0, 0, 0) // 缺行：四项为零
	if res.Posts[0].ShareCount != 7 || res.Posts[1].ShareCount != 0 {
		t.Fatalf("share_count = %d / %d; want 7 / 0", res.Posts[0].ShareCount, res.Posts[1].ShareCount)
	}
	// 一页只取一次实时计数，入参为整页帖子
	if len(fetcher.statsCalls) != 1 || len(fetcher.statsCalls[0]) != 2 {
		t.Fatalf("BatchGetStats calls = %v; want one call with 2 ids", fetcher.statsCalls)
	}
}

func TestGetCirclePosts_StatsUnavailableDefaultsToZero(t *testing.T) {
	t.Parallel()
	cases := map[string]PostMediaFetcher{
		"overlay failed (empty map)": &fakePostFetcher{}, // 两级均无法读取
		"fetcher not injected":       nil,
	}
	for name, fetcher := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			svc, circleID, _, _ := newCirclePostsFixture()
			if fetcher != nil {
				svc.SetPostFetcher(fetcher)
			}
			res, err := svc.GetCirclePosts(context.Background(), uuid.Nil, circleID, 1, 20, nil)
			if err != nil {
				t.Fatalf("GetCirclePosts: %v", err)
			}
			assertCounts(t, "first", res.Posts[0], 0, 0, 0, 0)
			assertCounts(t, "second", res.Posts[1], 0, 0, 0, 0)
		})
	}
}
