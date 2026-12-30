//go:build integration

package composition

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"interestBar/pkg/composition/hertzadapter"
	"interestBar/pkg/conf"
	circleapp "interestBar/pkg/domains/circle/application"
	circledomain "interestBar/pkg/domains/circle/domain"
	circleinfra "interestBar/pkg/domains/circle/infrastructure"
	postapp "interestBar/pkg/domains/post/application"
	postdomain "interestBar/pkg/domains/post/domain"
	postinfra "interestBar/pkg/domains/post/infrastructure"
	searchapp "interestBar/pkg/domains/search/application"
	searchinfra "interestBar/pkg/domains/search/infrastructure"
	searchhttp "interestBar/pkg/domains/search/interfaces/http"
	userapp "interestBar/pkg/domains/user/application"
	es "interestBar/pkg/server/storage/elasticsearch"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/google/uuid"
)

// 不依赖 CDC 或共享业务索引。索引手写一份旧数据，随后只在 PG 做撤权。
func searchTestIndex(t *testing.T, docs []map[string]any) es.CandidateIndex {
	t.Helper()
	client := testkit.ES(t)
	index := "qubar-420-" + sharedomain.NewID().String()
	mapping := `{"settings":{"number_of_shards":1,"number_of_replicas":0},"mappings":{"properties":{"id":{"type":"keyword"},"circle_id":{"type":"keyword"},"title":{"type":"text","fields":{"keyword":{"type":"keyword"}}},"name":{"type":"text","fields":{"keyword":{"type":"keyword"}}},"username":{"type":"text","fields":{"keyword":{"type":"keyword"}}}}}}`
	r, err := client.Indices.Create(index, client.Indices.Create.WithBody(strings.NewReader(mapping)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	if r.IsError() {
		t.Fatal(r.String())
	}
	t.Cleanup(func() {
		res, err := client.Indices.Delete([]string{index})
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = res.Body.Close() }()
		if res.IsError() {
			t.Error(res.String())
		}
	})
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	for _, doc := range docs {
		doc["deleted"], doc["status"] = 0, 1
		if err := enc.Encode(map[string]any{"index": map[string]any{"_index": index, "_id": doc["id"]}}); err != nil {
			t.Fatal(err)
		}
		if err := enc.Encode(doc); err != nil {
			t.Fatal(err)
		}
	}
	bulk, err := client.Bulk(&body, client.Bulk.WithRefresh("true"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bulk.Body.Close() }()
	var result struct {
		Errors bool `json:"errors"`
	}
	if err := json.NewDecoder(bulk.Body).Decode(&result); err != nil || bulk.IsError() || result.Errors {
		t.Fatal("写入隔离索引失败", err)
	}
	return es.CandidateIndex{Client: client, Index: index}
}

type unifiedFixture struct {
	h                                     *server.Hertz
	viewer, private, hidden, blocked, bot uuid.UUID
	token                                 string
}

func setupUnified(t *testing.T) unifiedFixture {
	t.Helper()
	testkit.ES(t)
	db := testkit.PG(t)
	initStreamSaToken(t)
	var f unifiedFixture
	f.viewer = insertNormalUser(t, db)
	f.token = globalLogin(t, f.viewer.String(), "web")
	public := insertCircle(t, db)
	f.private = insertCircle(t, db)
	testkit.CleanupRows(t, "domains.circle_member", "circle_id", f.private)
	if err := db.Create(&circledomain.CircleMember{ID: sharedomain.NewID(), CircleID: f.private, UserID: f.viewer, Status: circledomain.MemberStatusNormal}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE domains.circle SET join_type = 2 WHERE id = ?", f.private).Error; err != nil {
		t.Fatal(err)
	}
	var posts, users, circles []map[string]any
	for i := range 13 {
		cid := public
		p := postdomain.Post{ID: sharedomain.NewID(), UserID: f.viewer, Title: fmt.Sprintf("focus 摄影 %d", i), Summary: "最新摘要"}
		if i == 0 {
			cid = f.private
			f.hidden = p.ID
		}
		if i == 1 {
			f.blocked = p.ID
		}
		if i == 2 {
			p.Title = "focus"
		}
		p.CircleID = cid
		testkit.CleanupRows(t, "domains.post", "id", p.ID)
		testkit.CleanupKeys(t, redispkg.GetPostStatsKey(p.ID), redispkg.GetPostShareCountKey(p.ID))
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		posts = append(posts, map[string]any{"id": p.ID, "user_id": f.viewer, "circle_id": cid, "title": p.Title, "summary": "过时摘要"})
	}
	for i := range 4 {
		id := insertNormalUser(t, db)
		name := fmt.Sprintf("focus 会员 %d", i)
		if i == 0 {
			f.bot = id
		}
		if err := db.Exec("UPDATE domains.users SET username = ?, role = ? WHERE id = ?", name, []int{2, 0, 0, 0}[i], id).Error; err != nil {
			t.Fatal(err)
		}
		users = append(users, map[string]any{"id": id, "username": name, "email": "hidden@it.qubar.local"})
	}
	for _, id := range []uuid.UUID{public, insertCircle(t, db), f.private} {
		name := "focus " + id.String()
		if err := db.Exec("UPDATE domains.circle SET name = ? WHERE id = ?", name, id).Error; err != nil {
			t.Fatal(err)
		}
		circles = append(circles, map[string]any{"id": id, "name": name, "join_type": 0})
		testkit.CleanupKeys(t, redispkg.GetCircleInfoKey(id))
	}
	idx := searchinfra.Indices{Posts: searchTestIndex(t, posts), Circles: searchTestIndex(t, circles), Users: searchTestIndex(t, users)}
	deps := NewDeps()
	repo := circleinfra.NewCircleRepository(db)
	vis := circleapp.NewCircleVisibility(repo, circleinfra.NewMemberRepository(db))
	f.h = server.New(server.WithDisablePrintRoute(true))
	root := hertzadapter.ForEngine(f.h)
	searchhttp.RegisterRoutes(root, newSearchService(deps, repo, vis, idx), RequireLogin)
	old := postapp.NewPostService(postinfra.NewPostRepository(db), postinfra.NewPostStatsCache(), nil, nil, postinfra.NewIndexedPostSearcher(idx.Posts), nil)
	old.SetUserFacade(&postUserFacade{delegate: userapp.NewUserFacade(newUserService(deps))})
	old.SetCircleFacade(&postCircleFacade{delegate: circleapp.NewCircleFacade(repo)})
	old.SetCircleVisibility(vis)
	old.SetStatusChecker(&circleStatusCheckerForPost{circleRepo: repo})
	old.SetShareCountCache(postinfra.NewPostShareCountCache())
	registerPost(root, old, RequireLogin, OptionalLogin)
	return f
}

func (f unifiedFixture) request(t *testing.T, token string, req searchhttp.Request, status int) searchapp.Page {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	w := ut.PerformRequest(f.h.Engine, http.MethodPost, "/search/unified", &ut.Body{Body: bytes.NewReader(body), Len: len(body)}, ut.Header{Key: conf.Config.SaToken.TokenName, Value: token}, ut.Header{Key: "Content-Type", Value: "application/json"})
	if w.Code != status {
		t.Fatalf("综合检索状态 %d，预期 %d：%s", w.Code, status, w.Body.String())
	}
	var result struct {
		Data searchapp.Page `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(w.Body.Bytes(), []byte("email")) || bytes.Contains(w.Body.Bytes(), []byte("过时摘要")) {
		t.Fatal("响应含邮箱或旧索引字段")
	}
	if cursor := result.Data.Cursor; cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || len(raw) < 16 {
			t.Fatal("游标不可解码", err)
		}
		testkit.CleanupKeys(t, redispkg.GetSearchWindowKey(uuid.UUID(raw[:16])))
	}
	return result.Data
}

func TestUnifiedSearchVisibility(t *testing.T) {
	t.Parallel()
	f := setupUnified(t)
	db := testkit.PG(t)
	req := searchhttp.Request{Keyword: "focus", Size: 1}
	page := f.request(t, f.token, req, 200)
	if !page.HasMore || len(page.Items) != 1 || page.Items[0].Title != "focus" {
		t.Fatal(page)
	}
	req.Cursor, req.Size = page.Cursor, 100
	other := globalLogin(t, sharedomain.NewID().String(), "web")
	expired := globalLogin(t, sharedomain.NewID().String(), "expired")
	expireKeys(t, 0, streamSaTokenPrefix+"token:"+expired)
	for _, token := range []string{"", sharedomain.NewID().String(), expired} {
		f.request(t, token, req, 401)
		f.request(t, token, searchhttp.Request{}, 401)
	}
	f.request(t, other, req, 400)
	f.request(t, f.token, searchhttp.Request{Keyword: "focus", CircleID: uuid.Nil.String()}, 400)
	f.request(t, f.token, searchhttp.Request{Keyword: "focus", CircleID: "bad"}, 400)
	scoped := searchhttp.Request{Keyword: "focus", CircleID: f.private.String()}
	f.request(t, other, scoped, 403)
	if p := f.request(t, f.token, scoped, 200); len(p.Items) != 1 || p.Items[0].ID != f.hidden {
		t.Fatal("圈内范围失效", p)
	}
	if p := f.request(t, f.token, req, 200); len(p.Items) != 18 || p.HasMore || len(p.FailedTypes) > 0 {
		t.Fatal("失效圈子资料或召回总数异常", p)
	}
	for _, change := range []struct {
		sql string
		id  uuid.UUID
	}{
		{"UPDATE domains.circle_member SET status=4 WHERE circle_id=?", f.private},
		{"UPDATE domains.post SET status=4 WHERE id=?", f.blocked},
		{"UPDATE domains.users SET agent_mention_disabled=1 WHERE id=?", f.bot},
	} {
		if err := db.Exec(change.sql, change.id).Error; err != nil {
			t.Fatal(err)
		}
	}
	after := f.request(t, f.token, req, 200)
	if len(after.Items) != 15 {
		t.Fatal("撤权后数量异常", after)
	}
	for _, item := range after.Items {
		if slices.Contains([]uuid.UUID{f.hidden, f.blocked, f.bot, f.private}, item.ID) {
			t.Fatal("泄露已撤权条目", item)
		}
	}
	f.request(t, f.token, scoped, 403)
	if w := ut.PerformRequest(f.h.Engine, http.MethodGet, "/post/list?circle_id="+f.private.String(), nil, ut.Header{Key: conf.Config.SaToken.TokenName, Value: f.token}); w.Code != 403 {
		t.Fatalf("分类搜失权状态 %d", w.Code)
	}
}

func TestUnifiedSearchLatency(t *testing.T) {
	t.Parallel()
	f := setupUnified(t)
	single := func(cursor string) string {
		w := ut.PerformRequest(f.h.Engine, http.MethodGet, "/post/list?keyword=focus&size=5&search_after="+url.QueryEscape(cursor), nil, ut.Header{Key: conf.Config.SaToken.TokenName, Value: f.token})
		var result struct {
			Data postapp.PostSearchResult `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || len(result.Data.Posts) != 5 {
			t.Fatal(err, w.Code, w.Body.String())
		}
		return result.Data.SearchAfter
	}
	unified := func(cursor string) string {
		p := f.request(t, f.token, searchhttp.Request{Keyword: "focus", Size: 5, Cursor: cursor}, 200)
		if len(p.Items) != 5 || len(p.FailedTypes) != 0 {
			t.Fatal(p)
		}
		return p.Cursor
	}
	type scenario struct {
		name        string
		call        func(string) string
		first, next []time.Duration
	}
	cases := []scenario{{name: "帖子", call: single}, {name: "综合", call: unified}}
	for i := -3; i < 30; i++ {
		for j := range cases {
			c := &cases[(j+i+4)%len(cases)]
			start := time.Now()
			cursor := c.call("")
			first := time.Since(start)
			if cursor == "" {
				t.Fatal("首屏缺少游标")
			}
			start = time.Now()
			c.call(cursor)
			next := time.Since(start)
			if i >= 0 {
				c.first = append(c.first, first)
				c.next = append(c.next, next)
			}
		}
	}
	for _, c := range cases {
		slices.Sort(c.first)
		slices.Sort(c.next)
		t.Logf("%s 单并发 3 次预热 30 次测量，首屏 P95 %v，续页 P95 %v", c.name, c.first[28], c.next[28])
	}
}

// TestUnifiedSearchEverydayES 逐条核实原始输入可经 HTTP、真实 ES DSL 和 PG 回源命中。
// 不限制其他正常召回，也不锁死分词器或返回措辞。
func TestUnifiedSearchEverydayES(t *testing.T) {
	t.Parallel()
	testkit.ES(t)
	db := testkit.PG(t)
	initStreamSaToken(t)
	viewer, circle := insertNormalUser(t, db), insertCircle(t, db)
	docs := []map[string]any{}
	words := []string{"风光摄影", "Go 1.26", "C++", "RTX 5090", "小米 15 12800 毫安", "API Key 配置教程", "如何找回邮箱", "@小明，多少钱？", "C#", "GPT-5"}
	for _, title := range words {
		p := postdomain.Post{ID: sharedomain.NewID(), UserID: viewer, CircleID: circle, Title: title}
		testkit.CleanupRows(t, "domains.post", "id", p.ID)
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		docs = append(docs, map[string]any{"id": p.ID, "circle_id": circle, "title": title})
	}
	idx := searchinfra.Indices{Posts: searchTestIndex(t, docs)}
	circles := circleinfra.NewCircleRepository(db)
	vis := circleapp.NewCircleVisibility(circles, circleinfra.NewMemberRepository(db))
	f := unifiedFixture{h: server.New(server.WithDisablePrintRoute(true)), token: globalLogin(t, viewer.String(), "web")}
	searchhttp.RegisterRoutes(hertzadapter.ForEngine(f.h), newSearchService(NewDeps(), circles, vis, idx), RequireLogin)
	for _, word := range words {
		p := f.request(t, f.token, searchhttp.Request{Keyword: word, Tab: "post"}, 200)
		if !slices.ContainsFunc(p.Items, func(i searchapp.Item) bool { return i.Title == word }) {
			t.Errorf("未命中 %q", word)
		}
	}
	f.request(t, f.token, searchhttp.Request{Keyword: "   "}, 400)
	f.request(t, f.token, searchhttp.Request{Keyword: strings.Repeat("a", 2049)}, 400)
	// 其余两个索引未装配，必须区别于真实零结果。
	partial := f.request(t, f.token, searchhttp.Request{Keyword: "C++"}, 200)
	if len(partial.Items) == 0 || len(partial.FailedTypes) != 2 || partial.HasMore {
		t.Fatal("部分失败丢弃有效材料或继续串页", partial)
	}
}
