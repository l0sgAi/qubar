//go:build integration

package composition

import (
	"context"
	"strings"
	"testing"

	"interestBar/pkg/composition/hertzadapter"
	"interestBar/pkg/conf"
	circleapp "interestBar/pkg/domains/circle/application"
	circleinfra "interestBar/pkg/domains/circle/infrastructure"
	circlehttp "interestBar/pkg/domains/circle/interfaces/http"
	userinfra "interestBar/pkg/domains/user/infrastructure"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/modelconfig"
	"interestBar/pkg/shared/modelsettings"
	"interestBar/pkg/shared/testkit"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/google/uuid"
)

// 替换配置与供应商，避免改动共享开发栈的站点配置。账号、会话、角色、圈子与成员使用真实存储。
type classificationSession struct {
	modelconfig.Repository
	loads int
}

func (s *classificationSession) Load(context.Context) (modelconfig.Config, error) {
	s.loads++
	return modelconfig.Config{}, nil
}

func TestCircleClassificationSession(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	initStreamSaToken(t)
	uid := insertNormalUser(t, db)
	token := globalLogin(t, uid.String(), "web")
	h := server.New(server.WithDisablePrintRoute(true))
	root := hertzadapter.ForEngine(h)
	settings := &classificationSession{}
	svc := circleapp.NewCircleService(circleinfra.NewCircleRepository(db), circleinfra.NewMemberRepository(db), circleinfra.NewCircleBaseCache(), nil, circleinfra.NewJoinedCirclesCache(), nil, nil)
	classifier := circleapp.NewClassification(modelsettings.Manager{Repo: settings, Roles: replyToolAccess{users: userinfra.NewUserRepository(db)}}, nil, nil, nil, nil, nil)
	svc.SetClassification(classifier)
	registerCircle(root, svc, RequireLogin, OptionalLogin)
	circlehttp.RegisterClassification(root, classifier, RequireLogin)
	check := func(method, path, body string, code int) {
		t.Helper()
		w := ut.PerformRequest(h.Engine, method, path, &ut.Body{Body: strings.NewReader(body), Len: len(body)}, ut.Header{Key: conf.Config.SaToken.TokenName, Value: token}, ut.Header{Key: "Content-Type", Value: "application/json"})
		if w.Code != code {
			t.Fatalf("%s %s 得到 %d，预期 %d", method, path, w.Code, code)
		}
	}
	const url = "/admin/circle-classification"
	name := "好友旅行" + sharedomain.NewID().String()
	testkit.CleanupRows(t, "domains.circle", "name", name)
	testkit.CleanupRows(t, "domains.circle_member", "user_id", uid)
	body := `{"name":"` + name + `","description":"朋友们的旅行计划和碰面安排","join_type":2}`
	check("POST", "/circle/create", body, 200)
	check("POST", "/circle/create", body, 409)
	var id uuid.UUID
	if err := db.Raw("SELECT id FROM domains.circle WHERE name=? AND category_id IS NULL AND join_type=2", name).Row().Scan(&id); err != nil {
		t.Fatal(err)
	}
	var role int
	if err := db.Raw("SELECT role FROM domains.circle_member WHERE circle_id=? AND user_id=?", id, uid).Row().Scan(&role); err != nil || role != 30 {
		t.Fatal("未写入圈主")
	}
	check("GET", url, "", 403)
	check("PUT", url, "{}", 403)
	check("POST", url+"/test", "{}", 403)
	if settings.loads != 0 {
		t.Fatal("私密创建、失败或越权访问读取配置")
	}
	for _, r := range []int{1, 0} {
		if err := db.Exec("UPDATE domains.users SET role=? WHERE id=?", r, uid).Error; err != nil {
			t.Fatal(err)
		}
		if r == 1 {
			check("GET", url, "", 200)
		} else {
			check("GET", url, "", 403)
		}
	}
	expireKeys(t, 0, streamSaTokenPrefix+"token:"+token)
	check("GET", url, "", 401)
	check("PUT", url, "{}", 401)
	check("POST", url+"/test", "{}", 401)
	check("POST", "/circle/create", body, 401)
	if settings.loads != 1 {
		t.Fatal("角色撤销或会话过期后仍读取配置")
	}
}
