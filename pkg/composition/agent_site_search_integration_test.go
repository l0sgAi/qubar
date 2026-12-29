//go:build integration

package composition

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"

	"interestBar/pkg/conf"
	agentapp "interestBar/pkg/domains/aiagent/application"
	agentdomain "interestBar/pkg/domains/aiagent/domain"
	circleapp "interestBar/pkg/domains/circle/application"
	circledomain "interestBar/pkg/domains/circle/domain"
	circleinfra "interestBar/pkg/domains/circle/infrastructure"
	postapp "interestBar/pkg/domains/post/application"
	postdomain "interestBar/pkg/domains/post/domain"
	postinfra "interestBar/pkg/domains/post/infrastructure"
	"interestBar/pkg/server/storage/elasticsearch"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
)

// siteSearchPGFixture 仅在测试中以两次真实 PG 批量读取实现 #361 端口。
// 生产共用读取器由 #364 提供，#368 负责注入。故意不按同圈过滤，以验证搜索工具的范围检查。
type siteSearchPGFixture struct {
	posts   postdomain.PostRepository
	circles circledomain.CircleRepository
}

func (f siteSearchPGFixture) ReadPublicPosts(ctx context.Context, _ agentapp.ReplyScope, ids []uuid.UUID) (map[uuid.UUID]agentapp.PostExcerpt, error) {
	posts, err := f.posts.ListByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	cids := make([]uuid.UUID, 0, len(posts))
	for _, p := range posts {
		cids = append(cids, p.CircleID)
	}
	circles, err := f.circles.GetByIDs(ctx, cids)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]agentapp.PostExcerpt)
	for _, p := range posts {
		c := circles[p.CircleID]
		if c != nil && c.Status == circledomain.CircleStatusNormal && c.JoinType == circledomain.CircleJoinTypeDirect {
			out[p.ID] = agentapp.PostExcerpt{ID: p.ID, CircleID: p.CircleID, Title: p.Title, Summary: p.Summary, CreateTime: p.CreateTime}
		}
	}
	return out, nil
}

// 临时索引按测试隔离，模拟 CDC 尚未追上 PG。显式映射保证无业务索引和模板时也能测试。
func siteSearchIndex(t *testing.T, docs map[uuid.UUID]uuid.UUID) elasticsearch.PostCandidateIndex {
	t.Helper()
	return siteSearchIndexForTitle(t, docs, "focus 旧标题")
}
func siteSearchIndexForTitle(t *testing.T, docs map[uuid.UUID]uuid.UUID, title string) elasticsearch.PostCandidateIndex {
	t.Helper()
	client := testkit.ES(t)
	index := "qubar-site-search-" + sharedomain.NewID().String()
	mapping := `{"settings":{"number_of_shards":1,"number_of_replicas":0},"mappings":{"properties":{"id":{"type":"keyword"},"circle_id":{"type":"keyword"},"title":{"type":"text","fields":{"keyword":{"type":"keyword"}}},"summary":{"type":"text"}}}}`
	res, err := client.Indices.Create(index, client.Indices.Create.WithBody(bytes.NewBufferString(mapping)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.IsError() {
		t.Fatal(res.String())
	}
	t.Cleanup(func() {
		r, err := client.Indices.Delete([]string{index})
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = r.Body.Close() }()
		if r.IsError() {
			t.Error(r.String())
		}
	})
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for id, circle := range docs {
		if err := enc.Encode(map[string]any{"index": map[string]any{"_index": index, "_id": id}}); err != nil {
			t.Fatal(err)
		}
		if err := enc.Encode(map[string]any{"id": id, "circle_id": circle, "status": 1, "deleted": 0, "title": title, "summary": "过期摘要"}); err != nil {
			t.Fatal(err)
		}
	}
	bulk, err := client.Bulk(&buf, client.Bulk.WithRefresh("true"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bulk.Body.Close() }()
	var result struct {
		Errors bool `json:"errors"`
	}
	if err := json.NewDecoder(bulk.Body).Decode(&result); err != nil || bulk.IsError() || result.Errors {
		t.Fatalf("写入临时索引失败：%v %v %v", err, bulk.Status(), result.Errors)
	}
	return elasticsearch.PostCandidateIndex{Client: client, Index: index}
}

func TestSiteSearchAuthoritativePG(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	home, other := insertCircle(t, db), insertCircle(t, db)
	reader := siteSearchPGFixture{posts: postinfra.NewPostRepository(db), circles: circleinfra.NewCircleRepository(db)}
	create := func(circle uuid.UUID) uuid.UUID {
		p := &postdomain.Post{ID: sharedomain.NewID(), CircleID: circle, UserID: sharedomain.NewID(), Title: "新标题", Summary: "当前摘要", Status: postdomain.PostStatusPublished}
		if err := reader.posts.Create(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		testkit.CleanupRows(t, "domains.post", "id", p.ID)
		return p.ID
	}
	trigger, current, foreign, moved := create(home), create(home), create(other), create(other)
	removed, draft := create(home), create(home)
	index := siteSearchIndex(t, map[uuid.UUID]uuid.UUID{
		trigger: home, current: home, foreign: other, moved: home, removed: home, draft: home,
	})
	visibility := circleapp.NewCircleVisibility(reader.circles, nil, nil)
	search := agentSiteSearch{delegate: postapp.GuestPostSearch{Index: index, Visibility: visibility}}
	scope := agentapp.ReplyScope{AgentID: sharedomain.NewID(), CircleID: home, PostID: trigger, Public: true, Trigger: agentdomain.TriggerSourceMention}
	ids, err := search.Search(t.Context(), scope, "focus", 11)
	if err != nil || len(ids) != 5 || !slices.Contains(ids, moved) || slices.Contains(ids, foreign) {
		t.Fatalf("ES 同圈召回不符：%v %v", ids, err)
	}
	if err := db.Model(&postdomain.Post{}).Where("id = ?", removed).Update("deleted", 1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&postdomain.Post{}).Where("id = ?", draft).Update("status", postdomain.PostStatusDraft).Error; err != nil {
		t.Fatal(err)
	}
	run := func(mode agentdomain.SearchScope, want ...uuid.UUID) {
		t.Helper()
		policy := agentapp.ResolveReplyPolicy(conf.AiAgentReplyTools{Enabled: true, AllowedTools: []string{"site_search"}}, agentdomain.ReplyToolsConfig{SiteSearch: true, Scope: mode}, scope, false)
		session, err := agentapp.NewReplySession(scope, policy, agentapp.NewSiteSearchTool(search, reader))
		if err != nil {
			t.Fatal(err)
		}
		got, err := session.Execute(t.Context(), agentapp.ToolCall{ID: "search", Name: agentdomain.ToolSiteSearch, Args: json.RawMessage(`{"query":"focus"}`)})
		if err != nil || got.Status != agentapp.ToolOK || len(got.Materials) != len(want) {
			t.Fatalf("检索结果不符：%+v %v", got, err)
		}
		for i, m := range got.Materials {
			if m.PostID != want[i].String() || m.Title != "新标题" || m.Text != "当前摘要" || m.PublishedAt == "" {
				t.Fatalf("未按相关性及 PG 最新状态返回：%+v", m)
			}
		}
		for _, id := range []uuid.UUID{current, foreign, moved, removed, draft} {
			if session.CanReadPost(id) != slices.Contains(want, id) {
				t.Fatalf("详情授权不符：%v", id)
			}
		}
	}
	run("", current)
	// 同分时按 UUIDv7 倒序。
	run(agentdomain.ScopeAllPublic, moved, foreign, current)
	if err := db.Model(&circledomain.Circle{}).Where("id = ?", other).Update("join_type", circledomain.CircleJoinTypePrivate).Error; err != nil {
		t.Fatal(err)
	}
	// moved 的索引仍指向公开圈，只有批量回源才能排除。
	run(agentdomain.ScopeAllPublic, current)
}
