package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
)

func enableReplyToolAdminTest(t *testing.T) {
	t.Helper()
	before := conf.Config.AiAgent
	t.Cleanup(func() { conf.Config.AiAgent = before })
	conf.Config.AiAgent.ReplyTools = conf.AiAgentReplyTools{
		Enabled: true, WebEnabled: true, AllowedTools: []string{"site_search", "web_search", "get_post"},
		AgentWebDailyQuota: 10, WebDailyQuota: 20,
	}
	conf.Config.AiAgent.Search = conf.AiAgentSearch{Provider: "bocha", APIKey: "test-only-credential"}
}

func toolsInput(raw string) *AutoConfigInput {
	return &AutoConfigInput{ReplyTools: json.RawMessage(raw)}
}

func (f *fakeAgentRepo) ListByOffset(_ context.Context, _ string, _, _ int) ([]domain.AiAgent, int64, error) {
	var agents []domain.AiAgent
	for _, a := range f.byID {
		if a.CircleID == nil {
			agents = append(agents, *a)
		}
	}
	return agents, int64(len(agents)), nil
}

func TestReplyTools_RoundTrip(t *testing.T) {
	enableReplyToolAdminTest(t)
	ctx := t.Context()
	repo := newFakeAgentRepo()
	global := newGlobalAgentSvc(repo)
	global.SetBotUserCreator(&fakeBotUserCreator{})
	circle := newCircleAgentSvc(repo, newFakeCircleRoles())
	for _, inCircle := range []bool{false, true} {
		create := createInput()
		create.AutoConfig = toolsInput(`{"get_post":true}`)
		var vo *AgentVO
		var err error
		if inCircle {
			vo, err = circle.CreateCircleAgent(ctx, ownerID, circleAID, create)
		} else {
			vo, err = global.CreateAgent(ctx, adminID, create)
		}
		if err != nil || !vo.AutoConfig.ReplyTools.GetPost || vo.AutoConfig.ReplyTools.Scope != domain.ScopeCurrentCircle {
			t.Fatalf("创建失败: %+v %v", vo, err)
		}
		id := vo.ID
		update := func(input UpdateAgentInput) *AgentVO {
			t.Helper()
			var got *AgentVO
			if inCircle {
				got, err = circle.UpdateCircleAgent(ctx, ownerID, id, input)
			} else {
				got, err = global.UpdateAgent(ctx, adminID, id, input)
			}
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		for mask := 1; mask <= 7; mask++ {
			want := domain.ReplyToolsConfig{
				SiteSearch: mask&1 != 0, GetPost: mask&2 != 0, WebSearch: mask&4 != 0, Scope: domain.ScopeCurrentCircle,
				MaxCalls: 1, MaxResults: 5, WebDailyQuota: 10,
			}
			if !inCircle {
				want.Scope = domain.ScopeAllPublic
			}
			raw, err := json.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			got := update(UpdateAgentInput{AutoConfig: toolsInput(string(raw))})
			if got.AutoConfig.ReplyTools != want || got.EffectiveReplyTools.WebSearch != want.WebSearch {
				t.Fatalf("组合 %d 保存或回显错误: %+v", mask, got)
			}
			// 旧客户端仅编辑运营字段，不得清空工具。圈内普通管理员也可这样编辑。
			legacy := UpdateAgentInput{Model: strPtr("next"), AutoConfig: &AutoConfigInput{AutoReply: &domain.AutoReplyConfig{WindowHours: 12}}}
			if inCircle {
				if _, err := circle.UpdateCircleAgent(ctx, adminID, id, legacy); err != nil {
					t.Fatal(err)
				}
			} else {
				legacy.AutoConfig.AutoPost = &domain.AutoPostConfig{DailyMax: 2}
				update(legacy)
			}
			var list *AgentListResult
			var detail *AgentVO
			if inCircle {
				list, err = circle.ListCircleAgents(ctx, adminID, circleAID, "", 1, 20)
				if err == nil {
					detail, err = circle.GetCircleAgent(ctx, adminID, id)
				}
			} else {
				list, err = global.ListAgents(ctx, adminID, "", 1, 20)
				if err == nil {
					detail, err = global.GetAgent(ctx, adminID, id)
				}
			}
			if err != nil || len(list.Agents) != 1 || list.Agents[0].AutoConfig.ReplyTools != want ||
				detail.AutoConfig.ReplyTools != want || detail.Model != "next" || detail.EffectiveReplyTools != got.EffectiveReplyTools {
				t.Fatalf("旧客户端更新后列表/详情不一致: %+v %+v %v", list, detail, err)
			}
		}
		off := update(UpdateAgentInput{AutoConfig: toolsInput(`{"site_search":false,"web_search":false,"get_post":false,"scope":"current_circle","max_calls":0,"max_results":0,"web_daily_quota":0}`)})
		if off.AutoConfig.ReplyTools != (domain.ReplyToolsConfig{Scope: domain.ScopeCurrentCircle}) ||
			off.AutoConfig.AutoReply.WindowHours != 12 || !inCircle && off.AutoConfig.AutoPost.DailyMax != 2 {
			t.Fatalf("全关或保留兄弟键失败: %+v", off.AutoConfig)
		}
	}
}

func TestReplyTools_Permissions(t *testing.T) {
	ctx := t.Context()
	repo := newFakeAgentRepo()
	g := seedGlobalAgent(repo)
	c := seedCircleAgent(repo)
	circle := newCircleAgentSvc(repo, newFakeCircleRoles())
	global := newGlobalAgentSvc(repo)
	input := createInput()
	input.AutoConfig = toolsInput(`{"get_post":true}`)
	update := UpdateAgentInput{Name: strPtr("不应保存"), AutoConfig: toolsInput("{}")}
	for _, uid := range []uuid.UUID{adminID, memberID, outsiderID, mutedOwner} {
		_, err := circle.CreateCircleAgent(ctx, uid, circleAID, input)
		if !IsNotCircleAdminErr(err) && !IsNotCircleOwnerErr(err) {
			t.Fatalf("创建越权: %v", err)
		}
		_, err = circle.UpdateCircleAgent(ctx, uid, c.ID, update)
		if !IsNotCircleOwnerErr(err) || c.Name == "不应保存" {
			t.Fatalf("混合更新越权: %v", err)
		}
	}
	if _, err := circle.UpdateCircleAgent(ctx, adminID, g.ID, update); !IsAgentNotFoundErr(err) {
		t.Fatalf("跨域应返回404: %v", err)
	}
	if _, err := global.UpdateAgent(ctx, adminID, c.ID, update); !IsAgentNotFoundErr(err) {
		t.Fatalf("跨域应返回404: %v", err)
	}
	global.SetRoleReader(&fakeUserRoleReader{role: 0, ok: true})
	if _, err := global.CreateAgent(ctx, memberID, input); !IsNotAdminErr(err) {
		t.Fatal(err)
	}
	if _, err := global.UpdateAgent(ctx, memberID, g.ID, update); !IsNotAdminErr(err) {
		t.Fatal(err)
	}
	if _, err := global.ReplyToolCapabilities(ctx, memberID); !IsNotAdminErr(err) {
		t.Fatal(err)
	}
	if len(repo.updated) != 0 || len(repo.byID) != 2 {
		t.Fatal("拒绝后仍写库")
	}
	input.AutoConfig = toolsInput(`{"scope":"all_public"}`)
	if _, err := circle.CreateCircleAgent(ctx, ownerID, circleAID, input); !IsInvalidAutoConfigErr(err) {
		t.Fatal(err)
	}
	if _, err := circle.UpdateCircleAgent(ctx, ownerID, c.ID, UpdateAgentInput{AutoConfig: input.AutoConfig}); !IsInvalidAutoConfigErr(err) {
		t.Fatal(err)
	}
	input.AutoConfig = nil
	vo, err := circle.CreateCircleAgent(ctx, adminID, circleAID, input)
	if err != nil || !vo.AutoConfig.ReplyTools.SiteSearch || !vo.AutoConfig.ReplyTools.WebSearch || vo.AutoConfig.ReplyTools.GetPost {
		t.Fatalf("未配置时应可创建且默认开启搜索: %+v %v", vo, err)
	}
}

func TestReplyTools_StrictValidation(t *testing.T) {
	enableReplyToolAdminTest(t)
	conf.Config.AiAgent.ReplyTools.MaxResults = 3
	conf.Config.AiAgent.ReplyTools.MaxCalls = 2
	for _, raw := range []string{
		"null", "[]", "true", `{"scope":""}`, `{"scope":"private"}`, `{"scope":null}`,
		`{"site_search":1}`, `{"get_post":null}`,
		`{"max_calls":-1}`, `{"max_calls":3}`, `{"max_results":4}`, `{"max_results":-1}`, `{"max_results":2.5}`,
		`{"web_daily_quota":-1}`, `{"web_daily_quota":11}`, `{"unknown":true}`, `{"SITE_SEARCH":true}`,
		`{"get_post":true,"get_post":false}`, `{"endpoint":"sensitive"}`, `{"api_key":"sensitive"}`,
	} {
		if _, err := buildReplyTools(json.RawMessage(raw), false); !errors.Is(err, errInvalidReplyTools) || strings.Contains(err.Error(), "sensitive") {
			t.Errorf("应拒绝非法配置且错误脱敏: %s, %v", raw, err)
		}
	}
}

func TestReplyTools_CapabilitiesAndRevocation(t *testing.T) {
	enableReplyToolAdminTest(t)
	ctx := t.Context()
	repo := newFakeAgentRepo()
	svc := newGlobalAgentSvc(repo)
	circle := newCircleAgentSvc(repo, newFakeCircleRoles())
	for _, uid := range []uuid.UUID{ownerID, adminID, memberID, mutedOwner} {
		caps, err := circle.CircleReplyToolCapabilities(ctx, uid, circleAID)
		if uid == ownerID || uid == adminID {
			if err != nil || caps.CanEdit != (uid == ownerID) {
				t.Fatalf("空列表权限错误: %+v %v", caps, err)
			}
		} else if !IsNotCircleAdminErr(err) {
			t.Fatalf("无权访问: %v", err)
		}
	}
	caps, err := svc.ReplyToolCapabilities(ctx, adminID)
	if err != nil || !caps.CanEdit || !caps.Enabled || caps.MaxCalls != 3 || caps.MaxResults != 5 || caps.WebDailyQuota != 10 || caps.Tools[domain.ToolWebSearch] != "available" {
		t.Fatalf("平台上限错误: %+v %v", caps, err)
	}
	data, err := json.Marshal(caps)
	if err != nil || strings.Contains(string(data), conf.Config.AiAgent.Search.APIKey) {
		t.Fatal("能力响应泄露凭据")
	}
	a := seedGlobalAgent(repo)
	update := UpdateAgentInput{AutoConfig: toolsInput(`{"site_search":true,"get_post":true,"web_search":true,"max_calls":3,"max_results":5,"web_daily_quota":10}`)}
	vo, err := svc.UpdateAgent(ctx, adminID, a.ID, update)
	if err != nil || !vo.EffectiveReplyTools.WebSearch {
		t.Fatal(err)
	}
	saved := vo.AutoConfig.ReplyTools
	p := &conf.Config.AiAgent.ReplyTools
	p.MaxCalls, p.MaxResults, p.AgentWebDailyQuota = 1, 2, 3
	p.AllowedTools = []string{"web_search", "get_post"}
	vo, err = svc.GetAgent(ctx, adminID, a.ID)
	if err != nil || vo.AutoConfig.ReplyTools != saved || vo.EffectiveReplyTools.SiteSearch || vo.EffectiveReplyTools.MaxCalls != 1 || vo.EffectiveReplyTools.MaxResults != 2 || vo.EffectiveReplyTools.WebDailyQuota != 3 {
		t.Fatalf("平台收紧未生效: %+v %v", vo, err)
	}
	if _, err := svc.UpdateAgent(ctx, adminID, a.ID, update); !IsInvalidAutoConfigErr(err) {
		t.Fatalf("不应接受已超限的原值: %v", err)
	}
	conf.Config.AiAgent.Search.APIKey = ""
	caps, err = svc.ReplyToolCapabilities(ctx, adminID)
	if err != nil || caps.Tools[domain.ToolWebSearch] != "not_configured" || caps.Tools[domain.ToolSiteSearch] != "disabled" {
		t.Fatalf("未区分联网未配置与未授权: %+v %v", caps, err)
	}
	p.Enabled = false
	vo, err = svc.UpdateAgent(ctx, adminID, a.ID, UpdateAgentInput{Model: strPtr("next")})
	if err != nil || vo.AutoConfig.ReplyTools != saved || vo.EffectiveReplyTools != (domain.ReplyToolsConfig{Scope: domain.ScopeCurrentCircle}) {
		t.Fatalf("停用后未保留保存值或未关闭工具: %+v %v", vo, err)
	}
}

func TestReplyTools_SearchKeyReadiness(t *testing.T) {
	enableReplyToolAdminTest(t)
	repo := newFakeAgentRepo()
	svc := newGlobalAgentSvc(repo)
	a := seedGlobalAgent(repo)
	a.AutoConfig = domain.AutoConfigJSON{domain.AutoConfigKeyReplyTools: json.RawMessage(`{"web_search":true,"web_daily_quota":1}`)}
	for _, tc := range []struct {
		name, key, status string
	}{
		{"首尾空白与合法边界", " \t!test~\n", "available"},
		{"全空白", " \t", "not_configured"},
		{"中间空格", "a b", "not_configured"},
		{"中间换行", "a\nb", "not_configured"},
		{"控制字符", "a\x7fb", "not_configured"},
		{"非ASCII", "a测b", "not_configured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conf.Config.AiAgent.Search.APIKey = tc.key
			caps, err := svc.ReplyToolCapabilities(t.Context(), adminID)
			if err != nil || caps.Tools[domain.ToolWebSearch] != tc.status {
				t.Errorf("联网能力应为 %s，得到 %+v, %v", tc.status, caps, err)
			}
			vo, err := svc.GetAgent(t.Context(), adminID, a.ID)
			if err != nil || !vo.AutoConfig.ReplyTools.WebSearch || vo.EffectiveReplyTools.WebSearch != (tc.status == "available") {
				t.Errorf("保存值应保留，生效值应与联网能力一致，错误 %v", err)
			}
		})
	}
}

func TestReplyToolDefaultsAndPartialUpdate(t *testing.T) {
	enableReplyToolAdminTest(t)
	for _, local := range []bool{true, false} {
		repo := newFakeAgentRepo()
		global := newGlobalAgentSvc(repo)
		global.SetBotUserCreator(&fakeBotUserCreator{})
		circle := newCircleAgentSvc(repo, newFakeCircleRoles())
		var vo *AgentVO
		var err error
		if local {
			vo, err = circle.CreateCircleAgent(t.Context(), ownerID, circleAID, createInput())
		} else {
			vo, err = global.CreateAgent(t.Context(), adminID, createInput())
		}
		if err != nil {
			t.Fatal(err)
		}
		saved := vo.AutoConfig.ReplyTools
		if !saved.WebSearch || !saved.SiteSearch || saved.GetPost || saved.WebDailyQuota != 3 || saved.Scope != domain.ScopeCurrentCircle || !vo.EffectiveReplyTools.WebSearch {
			t.Fatalf("新建未配置工具的机器人默认值异常 %+v", vo)
		}
		a := repo.byID[vo.ID]
		a.AutoConfig = domain.AutoConfigJSON{domain.AutoConfigKeyReplyTools: json.RawMessage(`{"site_search":false,"web_daily_quota":0}`)}
		saved, eff := replyToolViews(a)
		if !saved.WebSearch || saved.SiteSearch || saved.WebDailyQuota != 0 || eff.WebSearch || eff.SiteSearch {
			t.Fatal("存量显式关闭或零额度未保留")
		}
		raw, err := buildReplyTools(json.RawMessage(`{"get_post":true}`), local)
		if err != nil || string(raw) != `{"get_post":true}` {
			t.Fatal("局部更新不应回写默认值")
		}
		if _, err := buildReplyTools(json.RawMessage(`{"web_search":true,"web_daily_quota":0}`), local); err != nil {
			t.Fatal(err)
		}
	}
	a := &domain.AiAgent{}
	conf.Config.AiAgent.ReplyTools.AgentWebDailyQuota = 1
	saved, eff := replyToolViews(a)
	if saved.WebDailyQuota != 1 || eff.WebDailyQuota != 1 {
		t.Fatal("默认日额度未受平台限制")
	}
	conf.Config.AiAgent.ReplyTools.WebDailyQuota = 0
	if replyToolCapabilities(true).Tools[domain.ToolWebSearch] != "no_quota" {
		t.Fatal("无额度未提示")
	}
	if _, eff := replyToolViews(a); eff.WebSearch || !eff.SiteSearch {
		t.Fatal("联网零额度影响了独立的站内授权")
	}
}
