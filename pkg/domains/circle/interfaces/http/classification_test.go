package http

import (
	"context"
	"strings"
	"testing"

	"interestBar/pkg/composition/hertzadapter"
	"interestBar/pkg/domains/circle/application"
	"interestBar/pkg/shared/appctx"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/httputil"
	"interestBar/pkg/shared/modelconfig"
	"interestBar/pkg/shared/modelsettings"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/google/uuid"
)

type classAdmin struct {
	admin uuid.UUID
	cfg   modelconfig.Config
	loads int
}

func (a *classAdmin) Load(context.Context) (modelconfig.Config, error) { a.loads++; return a.cfg, nil }
func (a *classAdmin) Save(_ context.Context, c modelconfig.Config, _ uuid.UUID) error {
	a.cfg = c
	return nil
}
func (a *classAdmin) GetUserRole(_ context.Context, u uuid.UUID) (int, bool, error) {
	if u == a.admin {
		return 1, true, nil
	}
	return 0, true, nil
}
func TestClassificationRoutes(t *testing.T) {
	t.Parallel()
	a := &classAdmin{admin: sharedomain.NewID()}
	s := application.NewClassification(modelsettings.Manager{Repo: a, Roles: a, DataKey: "fixture"}, nil, nil, nil, nil, nil)
	h := server.New(server.WithDisablePrintRoute(true))
	var user uuid.UUID
	RegisterClassification(hertzadapter.ForEngine(h), s, func(c appctx.AppContext) {
		if user == uuid.Nil {
			httputil.Unauthorized(c)
			return
		}
		c.SetLoginID(user.String())
	})
	const draft = `{"protocol":"openai","base_url":"https://8.8.8.8/v1","model":"sample","api_key":"fake-secret","enabled":true}`
	check := func(method string, want int, contains string) {
		t.Helper()
		path := "/admin/circle-classification"
		if method == "POST" {
			path += "/test"
		}
		w := ut.PerformRequest(h.Engine, method, path, &ut.Body{Body: strings.NewReader(draft), Len: len(draft)}, ut.Header{Key: "Content-Type", Value: "application/json"})
		body := w.Body.String()
		if w.Code != want || !strings.Contains(body, contains) || strings.Contains(body, "fake-secret") || (a.cfg.EncryptedKey != "" && strings.Contains(body, a.cfg.EncryptedKey)) {
			t.Fatalf("%s 返回 %d 或配置脱敏异常", method, w.Code)
		}
	}
	for _, method := range []string{"GET", "PUT", "POST"} {
		user = uuid.Nil
		check(method, 401, "")
		user = sharedomain.NewID()
		check(method, 403, "")
	}
	if a.loads != 0 {
		t.Fatal("非站点管理员已读配置")
	}
	user = a.admin
	check("GET", 200, `"enabled":false`)
	check("PUT", 200, `"has_api_key":true`)
	check("GET", 200, `"enabled":true`)
}

type createRecorder struct {
	application.CircleService
	got application.CreateCircleInput
}

func (f *createRecorder) CreateCircle(_ context.Context, _ uuid.UUID, in application.CreateCircleInput) error {
	f.got = in
	return nil
}
func TestCircleOptionalCategory(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		field string
		want  uuid.UUID
	}{
		{"", uuid.Nil}, {`,"category_id":null`, uuid.Nil}, {`,"category_id":"00000000-0000-0000-0000-000000000000"`, uuid.Nil}, {`,"category_id":"` + testTarget + `"`, uuid.MustParse(testTarget)},
	} {
		r := &createRecorder{}
		ctx, raw := newJSONCtx(`{"name":"周末拍鸟","description":"主要聊长焦镜头和飞鸟抓拍，偶尔约户外观鸟","join_type":2` + tc.field + `}`)
		NewHandler(r).CreateCircle(ctx)
		if raw.Response.StatusCode() != 200 || r.got.Name != "周末拍鸟" || r.got.CategoryID != tc.want || r.got.JoinType != 2 || !strings.Contains(string(raw.Response.Body()), "创建圈子成功") {
			t.Fatal("旧客户端或未分类创建不兼容")
		}
	}
}

type circleSQLFailure string

func (e circleSQLFailure) SQLState() string { return string(e) }
func (e circleSQLFailure) Error() string    { return "private-circle-text fixture-secret" }

func TestCircleErrorDiagnostics(t *testing.T) {
	t.Parallel()
	fields := circleErrorFields(circleSQLFailure("23505"))
	if len(fields) != 2 || fields[0].Key != "error_type" || fields[0].String == "" || fields[1].Key != "sqlstate" || fields[1].String != "23505" {
		t.Fatal("缺少可诊断字段")
	}
	for _, f := range fields {
		if strings.Contains(f.String, "private-circle-text") || strings.Contains(f.String, "fixture-secret") {
			t.Fatal("错误正文进入日志")
		}
	}
	if len(circleErrorFields(circleSQLFailure("unsafe-data"))) != 1 {
		t.Fatal("不应记录异常状态码正文")
	}
}
