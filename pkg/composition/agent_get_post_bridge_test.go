package composition

import (
	"context"
	"slices"
	"testing"

	agentapp "interestBar/pkg/domains/aiagent/application"
	agentdomain "interestBar/pkg/domains/aiagent/domain"
	postdomain "interestBar/pkg/domains/post/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

// 只注入批量读取桩。桥接没有用户详情服务、浏览计数、历史或事件发布端口可调用。
type publicPostReadSpy struct {
	rows      []postdomain.Post
	batches   [][]uuid.UUID
	contentID uuid.UUID
}

func (r *publicPostReadSpy) ListPublicByIDs(_ context.Context, ids []uuid.UUID, contentID uuid.UUID) ([]postdomain.Post, error) {
	r.contentID = contentID
	r.batches = append(r.batches, slices.Clone(ids))
	return r.rows, nil
}

func TestAgentPublicPostReaderOnlyBatchRead(t *testing.T) {
	t.Parallel()
	scope := agentapp.ReplyScope{AgentID: sharedomain.NewID(), PostID: sharedomain.NewID(), CircleID: sharedomain.NewID(),
		Trigger: agentdomain.TriggerSourceManual, Scope: agentdomain.ScopeAllPublic, Public: true}
	other := postdomain.Post{ID: sharedomain.NewID(), CircleID: sharedomain.NewID(), Content: "正文"}
	target := postdomain.Post{ID: scope.PostID, CircleID: scope.CircleID}
	spy := &publicPostReadSpy{rows: []postdomain.Post{other, target}}
	reader := &agentPublicPostReader{repo: spy, withContent: true}
	ids := []uuid.UUID{other.ID}
	got, err := reader.ReadPublicPosts(t.Context(), scope, ids)
	if err != nil || len(got) != 1 || got[other.ID].Content != other.Content ||
		spy.contentID != other.ID || len(spy.batches) != 1 || !slices.Equal(spy.batches[0], []uuid.UUID{other.ID, scope.PostID}) {
		t.Fatalf("期望只批量读取一次，结果 %v, %v, %v", got, err, spy.batches)
	}
	spy.rows = []postdomain.Post{other}
	if got, err := reader.ReadPublicPosts(t.Context(), scope, ids); err != nil || len(got) != 0 {
		t.Fatalf("触发帖失效仍可读 %v, %v", got, err)
	}
	scope.AgentCircleID = &scope.CircleID
	if got, err := reader.ReadPublicPosts(t.Context(), scope, ids); err != nil || len(got) != 0 || len(spy.batches) != 2 {
		t.Fatalf("圈内机器人越圈查询 %v, %v, %v", got, err, spy.batches)
	}
}
