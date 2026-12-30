package composition

import (
	"context"

	circleapp "interestBar/pkg/domains/circle/application"
	circledomain "interestBar/pkg/domains/circle/domain"
	circleinfra "interestBar/pkg/domains/circle/infrastructure"
	postdomain "interestBar/pkg/domains/post/domain"
	searchapp "interestBar/pkg/domains/search/application"
	searchdomain "interestBar/pkg/domains/search/domain"
	userdomain "interestBar/pkg/domains/user/domain"

	"github.com/google/uuid"
)

// searchCatalog 以当前数据为准，ES 与翻页窗口均只提供 ID 和顺序。
type searchCatalog struct {
	posts      postdomain.PostRepository
	circles    circledomain.CircleRepository
	users      userdomain.UserRepository
	visibility circleapp.CircleVisibility
	batch      circleinfra.PostVisibility
}

func (c searchCatalog) CanSearch(ctx context.Context, viewer, circle uuid.UUID) (bool, error) {
	ok, err := (&circleStatusCheckerForPost{circleRepo: c.circles}).IsCircleAvailable(ctx, circle)
	if !ok || err != nil {
		return false, err
	}
	return c.visibility.CanView(ctx, viewer, circle)
}

func (c searchCatalog) Read(ctx context.Context, kind searchdomain.Kind, q searchapp.Query, ids []uuid.UUID) (map[uuid.UUID]searchapp.Item, error) {
	out := make(map[uuid.UUID]searchapp.Item, len(ids))
	switch kind {
	case searchdomain.User:
		users, err := c.users.GetByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		for id, u := range users {
			if u.Status == userdomain.UserStatusActive && u.AgentCircleID == nil && u.AgentMentionDisabled == 0 {
				out[id] = searchapp.Item{Title: u.Username, AvatarURL: u.AvatarURL}
			}
		}
	case searchdomain.Circle:
		circles, err := c.circles.GetByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		for id, circle := range circles {
			if circle.Status == circledomain.CircleStatusNormal && circle.JoinType != circledomain.CircleJoinTypePrivate {
				out[id] = searchapp.Item{Title: circle.Name, Summary: circle.Description, AvatarURL: circle.AvatarURL}
			}
		}
	case searchdomain.Post:
		posts, err := c.posts.ListByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		circles := make([]uuid.UUID, 0, len(posts))
		for _, p := range posts {
			circles = append(circles, p.CircleID)
		}
		visible, err := c.batch.VisibleCircles(ctx, q.Viewer, circles)
		if err != nil {
			return nil, err
		}
		for _, p := range posts {
			if visible[p.CircleID] && (q.CircleID == uuid.Nil || p.CircleID == q.CircleID) {
				out[p.ID] = searchapp.Item{Title: p.Title, Summary: p.Summary}
			}
		}
	default:
		return nil, searchapp.ErrInvalid
	}
	return out, nil
}
