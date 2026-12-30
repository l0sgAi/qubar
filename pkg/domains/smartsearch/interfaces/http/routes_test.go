package http

import (
	"context"
	"strings"
	"testing"

	"interestBar/pkg/composition/hertzadapter"
	"interestBar/pkg/domains/smartsearch/application"
	"interestBar/pkg/domains/smartsearch/domain"
	"interestBar/pkg/shared/appctx"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/httputil"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/google/uuid"
)

type readOnlyConfig struct {
	domain.Repository
	loads int
}

func (r *readOnlyConfig) Load(context.Context) (domain.Config, error) {
	r.loads++
	return domain.Config{EncryptedKey: "sensitive", BaseURL: "https://private.example.com/v1"}, nil
}

type adminRole struct{ admin uuid.UUID }

func (a adminRole) GetUserRole(_ context.Context, user uuid.UUID) (int, bool, error) {
	if a.admin == user {
		return 1, true, nil
	}
	return 0, true, nil
}

// 真实路由验证授权中间件先于请求体、配置和模型。真实会话在装配层另验。
func TestSmartSearchRoutes(t *testing.T) {
	t.Parallel()
	repo := &readOnlyConfig{}
	svc := application.NewService(repo, nil, nil, "data-key")
	admin, other := sharedomain.NewID(), sharedomain.NewID()
	svc.SetAccess(adminRole{admin}, nil)
	h := server.New(server.WithDisablePrintRoute(true))
	var user uuid.UUID
	RegisterRoutes(hertzadapter.ForEngine(h), svc, func(c appctx.AppContext) {
		if user == uuid.Nil {
			httputil.Unauthorized(c)
			return
		}
		c.SetLoginID(user.String())
	})
	check := func(method, path, body string, status int, contains string) {
		t.Helper()
		data := &ut.Body{Body: strings.NewReader(body), Len: len(body)}
		w := ut.PerformRequest(h.Engine, method, path, data, ut.Header{Key: "Content-Type", Value: "application/json"})
		if w.Code != status || !strings.Contains(w.Body.String(), contains) || strings.Contains(w.Body.String(), "sensitive") {
			t.Fatalf("%s %s = %d %s", method, path, w.Code, w.Body.String())
		}
	}
	const cfg = "/admin/smart-search"
	const rewrite = "/search/smart/rewrite"
	check("GET", cfg, "", 401, "")
	check("PUT", cfg, "bad json", 401, "")
	check("POST", cfg+"/test", "", 401, "")
	check("POST", rewrite, "bad json", 401, "")
	user = other
	check("GET", cfg, "", 403, "")
	check("PUT", cfg, "{}", 403, "")
	check("POST", cfg+"/test", "{}", 403, "")
	if repo.loads != 0 {
		t.Fatal("未授权读配置")
	}
	user = uuid.Nil
	check("GET", "/search/smart/status", "", 200, `"data":{"available":false}`)
	user = admin
	check("GET", cfg, "", 200, `"has_api_key":true`)
	check("POST", rewrite, `{"keyword":"风光摄影","request_id":"`+sharedomain.NewID().String()+`"}`, 200, `"data":{"mode":"normal"}`)
	check("POST", rewrite, `{"keyword":"风光摄影","request_id":"bad"}`, 400, "")
}
