package http

import (
	"context"
	"strings"
	"testing"

	"interestBar/pkg/composition/hertzadapter"
	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
	"interestBar/pkg/shared/appctx"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/google/uuid"
)

type toolRoles struct{ role int16 }

func (*toolRoles) GetUserRole(context.Context, uuid.UUID) (int, bool, error) { return 1, true, nil }
func (r *toolRoles) GetCircleMembership(context.Context, uuid.UUID, uuid.UUID) (int16, int16, bool, error) {
	return r.role, 1, true, nil
}

type toolRepo struct {
	domain.AgentRepository
	agent domain.AiAgent
}

func (r *toolRepo) GetByID(context.Context, uuid.UUID) (*domain.AiAgent, error) { return &r.agent, nil }
func (r *toolRepo) UpdateFields(_ context.Context, _ uuid.UUID, fields map[string]any) error {
	r.agent.AutoConfig = domain.AutoConfigJSON(fields["auto_config"].(domain.AutoConfigPatch))
	return nil
}

// 走真实 Hertz 路由与 JSON 绑定，确保静态路径不会被 /:id 抢占，显式 null 和未知键均能到达严格校验。
func TestReplyToolRoutes(t *testing.T) {
	before := conf.Config
	conf.Config = &conf.AppConfig{}
	t.Cleanup(func() { conf.Config = before })
	repo := &toolRepo{agent: domain.AiAgent{ID: sharedomain.NewID()}}
	roles := &toolRoles{role: 20}
	g := application.NewAgentService(repo)
	g.SetRoleReader(roles)
	c := application.NewCircleAgentService(repo)
	c.SetCircleRoleReader(roles)
	h := server.New()
	uid, cid := sharedomain.NewID(), sharedomain.NewID()
	RegisterRoutes(hertzadapter.ForEngine(h), g, c, nil, func(ac appctx.AppContext) { ac.SetLoginID(uid.String()) })
	request := func(method, path, body string, status int, expected string) {
		t.Helper()
		var data *ut.Body
		if body != "" {
			data = &ut.Body{Body: strings.NewReader(body), Len: len(body)}
		}
		w := ut.PerformRequest(h.Engine, method, path, data, ut.Header{Key: "Content-Type", Value: "application/json"})
		if w.Code != status || !strings.Contains(w.Body.String(), expected) || strings.Contains(w.Body.String(), "sensitive") {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
	}
	request("GET", "/agent/reply-tools", "", 200, `"can_edit":true`)
	request("GET", "/circle/agent/reply-tools", "", 400, "Invalid circle id")
	request("GET", "/circle/agent/reply-tools?circle_id="+cid.String(), "", 200, `"can_edit":false`)
	id := repo.agent.ID.String()
	valid := `{"auto_config":{"reply_tools":{"get_post":true}}}`
	invalid := `{"auto_config":{"reply_tools":{"get_post":true,"api_key":"sensitive"}}}`
	request("PUT", "/agent/"+id, valid, 200, `"get_post":true`)
	request("PUT", "/agent/"+id, invalid, 400, "reply_tools is invalid")
	request("PUT", "/agent/"+id, `{"auto_config":{"reply_tools":null}}`, 400, "reply_tools is invalid")
	request("PUT", "/circle/agent/"+id, valid, 404, "Agent not found")
	repo.agent.CircleID = &cid
	request("PUT", "/circle/agent/"+id, invalid, 403, "Circle owner privileges required")
	request("POST", "/circle/agent", `{"circle_id":"`+cid.String()+`","auto_config":{"reply_tools":{}}}`, 403, "Circle owner privileges required")
	roles.role = 30
	request("PUT", "/circle/agent/"+id, invalid, 400, "reply_tools is invalid")
	request("PUT", "/circle/agent/"+id, valid, 200, `"get_post":true`)
}
