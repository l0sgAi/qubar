//go:build integration

package composition

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"interestBar/pkg/composition/hertzadapter"
	"interestBar/pkg/conf"
	circleapp "interestBar/pkg/domains/circle/application"
	circleinfra "interestBar/pkg/domains/circle/infrastructure"
	postdomain "interestBar/pkg/domains/post/domain"
	searchinfra "interestBar/pkg/domains/search/infrastructure"
	searchhttp "interestBar/pkg/domains/search/interfaces/http"
	smartapp "interestBar/pkg/domains/smartsearch/application"
	smartdomain "interestBar/pkg/domains/smartsearch/domain"
	smartinfra "interestBar/pkg/domains/smartsearch/infrastructure"
	es "interestBar/pkg/server/storage/elasticsearch"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"
	"interestBar/pkg/util/crypto"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/google/uuid"
)

// 不覆盖全站模型配置与日账本。真实 PG 配置和 Redis Lua 在 smartsearch/infrastructure 独立验证。
// 此处经真实会话、路由、ES、窗口与权限回源，模型只模拟一轮别名补全。
type smartFixture struct {
	smartdomain.Repository
	config             smartdomain.Config
	plans              map[uuid.UUID]smartdomain.Plan
	calls              int
	readErr, configErr error
}

func (s *smartFixture) Load(context.Context) (smartdomain.Config, error) {
	return s.config, s.configErr
}
func (s *smartFixture) Reserve(_ context.Context, _, request uuid.UUID) error {
	if _, ok := s.plans[request]; ok {
		return smartdomain.ErrDuplicate
	}
	s.plans[request] = smartdomain.Plan{}
	return nil
}
func (s *smartFixture) Store(_ context.Context, request uuid.UUID, plan smartdomain.Plan) error {
	s.plans[request] = plan
	return nil
}
func (s *smartFixture) Read(_ context.Context, _, request uuid.UUID) (smartdomain.Plan, error) {
	if s.readErr != nil {
		return smartdomain.Plan{}, s.readErr
	}
	plan, ok := s.plans[request]
	if !ok {
		return smartdomain.Plan{}, smartdomain.ErrPlanNotFound
	}
	return plan, nil
}
func (s *smartFixture) BuildQuery(_ context.Context, _ smartdomain.Config, _, _ string) (smartdomain.Terms, error) {
	s.calls++
	return smartdomain.Terms{Core: []string{"Sony", "camera"}, Phrases: []string{"Sony mirrorless"}, Expanded: []string{"Alpha"}}, nil
}

func TestSmartSearchResults(t *testing.T) {
	t.Parallel()
	testkit.ES(t)
	db := testkit.PG(t)
	initStreamSaToken(t)
	viewer, other := insertNormalUser(t, db), insertNormalUser(t, db)
	public, another := insertCircle(t, db), insertCircle(t, db)
	var posts []map[string]any
	var hidden uuid.UUID
	// 原词和扩展词共同命中第一条，第三条只由别名命中。用户与圈子只含别名。
	for i, title := range []string{"微单 Alpha", "微单", "Sony mirrorless Alpha", "Sony camera"} {
		circle := public
		if i == 3 {
			circle = another
		}
		p := postdomain.Post{ID: sharedomain.NewID(), UserID: viewer, CircleID: circle, Title: title}
		if i == 2 {
			hidden = p.ID
		}
		testkit.CleanupRows(t, "domains.post", "id", p.ID)
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		posts = append(posts, map[string]any{"id": p.ID, "circle_id": circle, "title": title})
	}
	idx := searchinfra.Indices{
		Posts:   searchTestIndex(t, posts),
		Circles: searchTestIndex(t, []map[string]any{{"id": public, "name": "Alpha", "join_type": 0}}),
		Users:   searchTestIndex(t, []map[string]any{{"id": other, "username": "Alpha"}}),
	}
	encrypted, err := crypto.Encrypt("test-data-key", "test-credential")
	if err != nil {
		t.Fatal(err)
	}
	model := &smartFixture{plans: map[uuid.UUID]smartdomain.Plan{}, config: smartdomain.Config{
		ID: sharedomain.NewID(), Revision: sharedomain.NewID(), Enabled: true, Protocol: "openai", BaseURL: "https://8.8.8.8/v1", Model: "sample", EncryptedKey: encrypted,
	}}
	service := smartapp.NewService(model, model, model, "test-data-key")
	circles := circleinfra.NewCircleRepository(db)
	vis := circleapp.NewCircleVisibility(circles, circleinfra.NewMemberRepository(db))
	f := unifiedFixture{h: server.New(server.WithDisablePrintRoute(true)), token: globalLogin(t, viewer.String(), "web")}
	registerSearchServices(hertzadapter.ForEngine(f.h), NewDeps(), circles, vis, idx, service, RequireLogin)
	const keyword = "微单"
	rewrite := func(token string, request uuid.UUID, circle string, status int) smartapp.Result {
		t.Helper()
		body, err := json.Marshal(smartapp.Query{Keyword: keyword, RequestID: request.String(), CircleID: circle})
		if err != nil {
			t.Fatal(err)
		}
		w := ut.PerformRequest(f.h.Engine, "POST", "/search/smart/rewrite", &ut.Body{Body: bytes.NewReader(body), Len: len(body)},
			ut.Header{Key: conf.Config.SaToken.TokenName, Value: token}, ut.Header{Key: "Content-Type", Value: "application/json"})
		if w.Code != status {
			t.Fatalf("改写状态码 %d，预期 %d", w.Code, status)
		}
		var envelope struct{ Data smartapp.Result }
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Data
	}
	request := sharedomain.NewID()
	plain := searchhttp.Request{Keyword: keyword}
	if p := f.request(t, f.token, plain, 200); len(p.Items) != 2 || len(p.FailedTypes) > 0 {
		t.Fatal("普通检索结果错误", p)
	}
	expired := globalLogin(t, viewer.String(), "expired")
	expireKeys(t, 0, streamSaTokenPrefix+"token:"+expired)
	invalid := []string{"", sharedomain.NewID().String(), expired}
	for _, token := range invalid {
		rewrite(token, request, "", 401)
	}
	if model.calls != 0 || len(model.plans) != 0 {
		t.Fatal("匿名或普通检索调用了模型或扣费")
	}
	result := rewrite(f.token, request, "", 200)
	if result.Mode != "smart" || result.RewriteID == "" {
		t.Fatal("未获得改写")
	}
	smart := searchhttp.Request{Keyword: keyword, Mode: "smart", RewriteID: result.RewriteID}
	page := f.request(t, f.token, smart, 200)
	if len(page.Items) != 4 || len(page.FailedTypes) > 0 {
		t.Fatal("原词或补词漏召回", page)
	}
	seen := map[uuid.UUID]bool{}
	for _, item := range page.Items {
		if item.Type != "post" || seen[item.ID] {
			t.Fatal("别名泄漏到其他类型或重复帖子")
		}
		seen[item.ID] = true
	}
	if !seen[hidden] {
		t.Fatal("未召回别名匹配")
	}
	postTab := smart
	postTab.Tab = "post"
	if p := f.request(t, f.token, postTab, 200); len(p.Items) != 4 {
		t.Fatal("帖子页丢失改写", p)
	}
	smart.Size = 1
	first := f.request(t, f.token, smart, 200)
	if len(first.Items) != 1 || first.Items[0].Title != keyword || first.Cursor == "" {
		t.Fatal("原词没有优先展示", first)
	}
	smart.Cursor = first.Cursor
	smart.Size = 20
	for _, token := range invalid {
		f.request(t, token, smart, 401)
	}
	f.request(t, globalLogin(t, other.String(), "web"), smart, 400)

	// 已付费计划的两条读路径分别故障时，拒绝返回结果，但允许恢复后以同一游标重试。
	for _, failure := range []*error{&model.readErr, &model.configErr} {
		*failure = context.DeadlineExceeded
		if bad := f.request(t, f.token, smart, 503); len(bad.Items) != 0 || bad.Cursor != "" {
			t.Fatal("读取失败时不得返回未复核结果")
		}
		*failure = nil
		if retried := f.request(t, f.token, smart, 200); len(retried.Items) != 3 || model.calls != 1 || len(model.plans) != 1 {
			t.Fatal("恢复后应使用原计划和原游标，不重新计费")
		}
	}

	if err := db.Exec("UPDATE domains.post SET status=4 WHERE id=?", hidden).Error; err != nil {
		t.Fatal(err)
	}
	next := f.request(t, f.token, smart, 200)
	if len(next.Items) != 2 || next.HasMore || model.calls != 1 {
		t.Fatal("撤权未生效或翻页重复计费", next)
	}
	for _, item := range next.Items {
		if item.ID == hidden {
			t.Fatal("下架帖子仍可见")
		}
	}
	scoped := searchhttp.Request{Keyword: keyword, Mode: "smart", CircleID: public.String(), RewriteID: result.RewriteID}
	f.request(t, f.token, scoped, 400)
	scoped.RewriteID = rewrite(f.token, sharedomain.NewID(), public.String(), 200).RewriteID
	if p := f.request(t, f.token, scoped, 200); len(p.Items) != 2 {
		t.Fatal("圈内范围被扩大", p)
	}
	if err := db.Exec("UPDATE domains.circle SET join_type=2 WHERE id=?", public).Error; err != nil {
		t.Fatal(err)
	}
	testkit.CleanupKeys(t, redispkg.GetCircleInfoKey(public))
	f.request(t, f.token, scoped, 403)
	rewrite(f.token, sharedomain.NewID(), public.String(), 403)
	delete(model.plans, request)
	f.request(t, f.token, smart, 400)
	if model.calls != 2 {
		t.Fatal("失效计划触发隐式重算")
	}
	for _, tc := range []struct{ role, status int }{{0, 403}, {1, 200}, {0, 403}} {
		if err := db.Exec("UPDATE domains.users SET role=? WHERE id=?", tc.role, viewer).Error; err != nil {
			t.Fatal(err)
		}
		w := ut.PerformRequest(f.h.Engine, http.MethodGet, "/admin/smart-search", nil, ut.Header{Key: conf.Config.SaToken.TokenName, Value: f.token})
		if w.Code != tc.status {
			t.Errorf("角色变更后管理权限未刷新 %d", w.Code)
		}
	}
}

// 这里固定的是可核查的结构化输入，不断言真实模型必须选定哪一个同义词。
// 原词和技术符号不能因补词消失。否定语义的真实相关性另按设计人工验收。
func TestSmartSearchIdentifiers(t *testing.T) {
	t.Parallel()
	testkit.ES(t)
	viewer, circle := sharedomain.NewID(), sharedomain.NewID()
	cases := []struct{ original, phrase, nearby string }{
		{"RTX 5090", "GeForce 5090", "RTX 4090"},
		{"Go 1.26", "Golang 1.26", "Go 1.25"},
		{"C++", "cpp", "C#"},
		{"不要游戏本的轻薄电脑", "轻薄非游戏笔记本", "游戏本"},
	}
	var docs []map[string]any
	var exact, alternates []uuid.UUID
	for _, tc := range cases {
		for i, title := range []string{tc.original, tc.phrase, tc.nearby} {
			id := sharedomain.NewID()
			if i == 0 {
				exact = append(exact, id)
			}
			if i == 1 {
				alternates = append(alternates, id)
			}
			docs = append(docs, map[string]any{"id": id, "circle_id": circle, "user_id": viewer, "title": title})
		}
	}
	idx := searchTestIndex(t, docs)
	for i, tc := range cases {
		ids, err := idx.SearchExpandedPostIDs(t.Context(), tc.original, circle, 100, es.PostTerms{Expanded: []string{tc.phrase}})
		if err != nil || !slices.Contains(ids, exact[i]) || !slices.Contains(ids, alternates[i]) {
			t.Errorf("原词或合法补词未召回 %q %v", tc.original, err)
		}
	}
}

// 固定协议输出，经与生产相同的解码器和真实 ES 验证核心词约束。模型效果另行抽检。
func TestSmartSearchCoreTerms(t *testing.T) {
	t.Parallel()
	const keyword = "RTX 5090"
	circle := sharedomain.NewID()
	exact, related, unrelated := sharedomain.NewID(), sharedomain.NewID(), sharedomain.NewID()
	idx := searchTestIndex(t, []map[string]any{
		{"id": exact, "circle_id": circle, "title": "RTX 5090 显卡"},
		{"id": related, "circle_id": circle, "title": "GeForce Blackwell 评测"},
		{"id": unrelated, "circle_id": circle, "title": "旧显卡保养"},
	})
	for _, raw := range []string{
		`{"core_terms":["RTX 5090","显卡"],"phrases":[],"expanded_terms":["GeForce Blackwell"]}`,
		`{"expanded_terms":["显卡","GeForce Blackwell"],"phrases":[],"core_terms":["RTX 5090","显卡"]}`,
	} {
		terms, err := smartinfra.DecodeFixtureTerms(raw, keyword)
		if err != nil {
			t.Fatal(err)
		}
		ids, err := idx.SearchExpandedPostIDs(t.Context(), keyword, circle, 100, es.PostTerms{
			Core: terms.Core, Phrases: terms.Phrases, Expanded: terms.Expanded,
		})
		if err != nil || !slices.Contains(ids, exact) || !slices.Contains(ids, related) || slices.Contains(ids, unrelated) {
			t.Fatalf("应保留精确型号和别名，不能只因泛词显卡召回无关帖子：%v %v", ids, err)
		}
	}
}
