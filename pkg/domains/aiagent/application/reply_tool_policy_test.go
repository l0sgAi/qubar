package application

import (
	"testing"

	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

func contractFixture() (conf.AiAgentReplyTools, domain.ReplyToolsConfig, ReplyScope) {
	return conf.AiAgentReplyTools{
			Enabled: true, AllowedTools: []string{"site_search", "get_post", "web_search"},
			WebEnabled: true, WebDailyQuota: 10000, AgentWebDailyQuota: 1000,
		}, domain.ReplyToolsConfig{
			SiteSearch: true, GetPost: true, WebSearch: true, WebDailyQuota: 1000,
		}, ReplyScope{
			AgentID: sharedomain.NewID(), PostID: sharedomain.NewID(), CircleID: sharedomain.NewID(),
			Trigger: domain.TriggerSourceMention, Public: true,
		}
}

func TestReplyToolPolicyIntersection(t *testing.T) {
	c, saved, scope := contractFixture()
	if ResolveReplyPolicy(conf.AiAgentReplyTools{}, saved, scope, true).Enabled() ||
		ResolveReplyPolicy(c, domain.ReplyToolsConfig{}, scope, true).Enabled() {
		t.Fatal("平台或机器人缺省时必须关闭")
	}
	p := ResolveReplyPolicy(c, saved, scope, true)
	if !p.SiteSearch || !p.GetPost || !p.WebSearch || p.Scope != domain.ScopeCurrentCircle ||
		p.MaxCalls != 3 || p.MaxResults != 5 || p.MaxWebCalls != 1 || p.MaxRounds != 4 || p.TimeoutSec != 30 ||
		p.MaxQueryChars != 128 || p.MaxSummaryChars != 500 || p.MaxBodyChars != 4000 || p.MaxMaterialChars != 8000 ||
		p.WebDailyQuota != 1000 || p.PlatformWebDailyQuota != 10000 || p.WebFreshnessHours != 0 {
		t.Fatalf("默认值或上界错误 %+v", p)
	}
	saved.MaxResults, saved.MaxCalls, saved.Scope = 5, 3, domain.ScopeAllPublic
	c.MaxResults, c.MaxCalls, c.AgentWebDailyQuota, c.MaxRounds = 2, 1, 10, 1
	c.AllowedTools = []string{"web_search", "get_post"}
	scope.Trigger = domain.TriggerSourceManual
	p = ResolveReplyPolicy(c, saved, scope, true)
	if p.SiteSearch || !p.WebSearch || !p.GetPost || p.MaxResults != 2 || p.MaxCalls != 1 ||
		p.WebDailyQuota != 10 || p.Scope != domain.ScopeAllPublic || p.MaxRounds != 1 {
		t.Fatalf("平台未收紧 %+v", p)
	}
	saved.MaxResults, saved.WebDailyQuota, saved.GetPost = 1, 1, false
	p = ResolveReplyPolicy(c, saved, scope, true)
	if p.MaxResults != 1 || p.WebDailyQuota != 1 || p.GetPost || !p.WebSearch {
		t.Fatalf("单机限制未生效 %+v", p)
	}
	scope.AgentCircleID = &scope.CircleID
	if ResolveReplyPolicy(c, saved, scope, true).Enabled() {
		t.Fatal("圈内机器人不能请求全站")
	}
	saved.Scope = domain.ScopeCurrentCircle
	if !ResolveReplyPolicy(c, saved, scope, true).Enabled() {
		t.Fatal("公开本圈手动回复应可用")
	}
}

func TestReplyToolPolicyFailClosed(t *testing.T) {
	c, saved, scope := contractFixture()
	for _, mutate := range []func(*conf.AiAgentReplyTools){
		func(c *conf.AiAgentReplyTools) { c.Enabled = false },
		func(c *conf.AiAgentReplyTools) { c.AllowedTools = nil },
		func(c *conf.AiAgentReplyTools) { c.AllowedTools = []string{"get_post", "get_post"} },
		func(c *conf.AiAgentReplyTools) { c.AllowedTools = []string{"get_post", "other"} },
		func(c *conf.AiAgentReplyTools) { c.MaxCalls = 4 },
		func(c *conf.AiAgentReplyTools) { c.MaxWebCalls = 2 },
		func(c *conf.AiAgentReplyTools) { c.MaxResults = 6 },
		func(c *conf.AiAgentReplyTools) { c.MaxRounds = -1 },
		func(c *conf.AiAgentReplyTools) { c.TimeoutSec = 31 },
		func(c *conf.AiAgentReplyTools) { c.MaxQueryChars = 129 },
		func(c *conf.AiAgentReplyTools) { c.MaxBodyChars = 4001 },
		func(c *conf.AiAgentReplyTools) { c.MaxSummaryChars = 501 },
		func(c *conf.AiAgentReplyTools) { c.MaxMaterialChars = 8001 },
	} {
		bad := c
		mutate(&bad)
		if ResolveReplyPolicy(bad, saved, scope, true).Enabled() {
			t.Fatalf("平台限制失效 %+v", bad)
		}
	}
	for _, mutate := range []func(*ReplyScope){
		func(s *ReplyScope) { s.Public = false },
		func(s *ReplyScope) { s.AgentID = uuid.Nil },
		func(s *ReplyScope) { s.PostID = uuid.Nil },
		func(s *ReplyScope) { s.CircleID = uuid.Nil },
		func(s *ReplyScope) { s.AgentCircleID = &s.PostID },
		func(s *ReplyScope) { s.Trigger = domain.TriggerSourceKeyword },
		func(s *ReplyScope) { s.Trigger = domain.TriggerSourceAuto },
		func(s *ReplyScope) { s.Trigger = 0 },
	} {
		bad := scope
		mutate(&bad)
		if ResolveReplyPolicy(c, saved, bad, true).Enabled() {
			t.Fatalf("越权 %+v", bad)
		}
	}
	for _, bad := range []domain.ReplyToolsConfig{
		{GetPost: true, Scope: "unknown"}, {SiteSearch: true, MaxCalls: 4},
		{SiteSearch: true, MaxResults: -1}, {WebSearch: true, WebDailyQuota: 1001},
	} {
		if ResolveReplyPolicy(c, bad, scope, true).Enabled() {
			t.Fatalf("非法单机配置生效 %+v", bad)
		}
	}
}

func TestReplyToolWebAuthorization(t *testing.T) {
	c, saved, scope := contractFixture()
	for _, h := range []int{0, 24, 168, 720} {
		c.WebFreshnessHours = h
		p := ResolveReplyPolicy(c, saved, scope, true)
		if !p.WebSearch || p.WebFreshnessHours != h {
			t.Fatalf("时效配置错误 %+v", p)
		}
	}
	for _, mutate := range []func(*conf.AiAgentReplyTools){
		func(c *conf.AiAgentReplyTools) { c.WebEnabled = false },
		func(c *conf.AiAgentReplyTools) { c.WebDailyQuota = 0 },
		func(c *conf.AiAgentReplyTools) { c.WebDailyQuota = 10001 },
		func(c *conf.AiAgentReplyTools) { c.AgentWebDailyQuota = 0 },
		func(c *conf.AiAgentReplyTools) { c.AgentWebDailyQuota = 1001 },
		func(c *conf.AiAgentReplyTools) { c.WebFreshnessHours = 1 },
		func(c *conf.AiAgentReplyTools) { c.AllowedTools = []string{"get_post"} },
	} {
		bad := c
		mutate(&bad)
		if p := ResolveReplyPolicy(bad, saved, scope, true); p.WebSearch || !p.GetPost {
			t.Fatalf("联网未独立停用 %+v", p)
		}
	}
	if ResolveReplyPolicy(c, saved, scope, false).WebSearch {
		t.Fatal("缺少凭据不应联网")
	}
	saved.WebDailyQuota = 0
	if ResolveReplyPolicy(c, saved, scope, true).WebSearch {
		t.Fatal("单机无额度不应联网")
	}
}
