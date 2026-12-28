//go:build integration

package composition

import (
	"context"
	"encoding/json"
	"testing"

	"interestBar/pkg/conf"
	agentapp "interestBar/pkg/domains/aiagent/application"
	agentdomain "interestBar/pkg/domains/aiagent/domain"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
)

// 模拟 #363 已通过批量公开性检查的站内搜索结果，详情和发布复核均查真实 PG。
type getPostSearchResult struct{ post agentapp.PostExcerpt }

func (getPostSearchResult) Name() agentdomain.ToolName { return agentdomain.ToolSiteSearch }

func (r getPostSearchResult) Execute(context.Context, *agentapp.ReplySession, agentapp.ToolInput) ([]agentapp.ToolSource, agentapp.ToolStatus, error) {
	return []agentapp.ToolSource{{PostID: r.post.ID, CircleID: r.post.CircleID, Text: r.post.Summary}}, agentapp.ToolOK, nil
}

func TestAgentGetPostRechecksPublicCircle(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	testkit.Redis(t)
	ctx := t.Context()
	own, other := insertCircle(t, db), insertCircle(t, db)
	trigger := insertHotPost(t, db, own, sharedomain.NewID(), 0)
	found := insertHotPost(t, db, other, sharedomain.NewID(), 0)
	if err := db.Exec("UPDATE domains.post SET summary = '摘要', content = '**正文**' WHERE id = ?", found).Error; err != nil {
		t.Fatal(err)
	}
	scope := agentapp.ReplyScope{AgentID: sharedomain.NewID(), PostID: trigger, CircleID: own,
		Trigger: agentdomain.TriggerSourceMention, Public: true, Scope: agentdomain.ScopeCurrentCircle}
	search := NewAgentPublicPostReader(db, false)
	ids := []uuid.UUID{trigger, found}
	rows, err := search.ReadPublicPosts(ctx, scope, ids)
	if err != nil || len(rows) != 1 || rows[trigger].ID != trigger {
		t.Fatalf("同圈检索 = %+v, %v", rows, err)
	}
	scope.Scope = agentdomain.ScopeAllPublic
	rows, err = search.ReadPublicPosts(ctx, scope, []uuid.UUID{found})
	if err != nil || len(rows) != 1 || rows[found].Summary != "摘要" || rows[found].Content != "" {
		t.Fatalf("全站摘要 = %+v, %v", rows, err)
	}
	policy := agentapp.ResolveReplyPolicy(conf.AiAgentReplyTools{Enabled: true, AllowedTools: []string{"site_search", "get_post"}},
		agentdomain.ReplyToolsConfig{GetPost: true, SiteSearch: true, Scope: scope.Scope}, scope, false)
	session, err := agentapp.NewReplySession(scope, policy, getPostSearchResult{rows[found]}, agentapp.NewGetPostTool(NewAgentPublicPostReader(db, true)))
	if err != nil {
		t.Fatal(err)
	}
	result, err := session.Execute(ctx, agentapp.ToolCall{ID: "search", Name: agentdomain.ToolSiteSearch, Args: json.RawMessage(`{"query":"摘要"}`)})
	if err != nil || result.Status != agentapp.ToolOK || !session.CanReadPost(found) {
		t.Fatalf("本次检索未授权 %v, %v", result, err)
	}
	call := agentapp.ToolCall{ID: "before", Name: agentdomain.ToolGetPost, Args: json.RawMessage(`{"post_id":"` + found.String() + `"}`)}
	result, err = session.Execute(ctx, call)
	if err != nil || len(result.Materials) != 1 || result.Materials[0].Text != "正文" || result.Materials[0].Number != 1 {
		t.Fatalf("公开详情 = %+v, %v", result, err)
	}
	review := agentapp.NewPostSourceReviewer(search)
	if err := review.Recheck(ctx, scope, ids); err != nil {
		t.Fatalf("公开来源复核 %v", err)
	}
	if err := db.Exec("UPDATE domains.circle SET join_type = 2 WHERE id = ?", other).Error; err != nil {
		t.Fatal(err)
	}
	call.ID = "after"
	result, err = session.Execute(ctx, call)
	if err != nil || result.Status != agentapp.ToolUnavailable || len(result.Materials) != 0 {
		t.Fatalf("转私密后仍可读 %+v, %v", result, err)
	}
	if err := review.Recheck(ctx, scope, ids); err == nil {
		t.Fatal("部分来源转私密，整批复核须失败")
	}
	for _, id := range ids {
		if exists, err := redispkg.PostStatisticsExists(id); err != nil || exists {
			t.Fatalf("只读查询不应创建浏览统计 %v, %v", exists, err)
		}
	}
}
