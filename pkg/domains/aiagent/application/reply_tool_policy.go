package application

import (
	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
)

// EffectivePolicy 是一次回复的服务端权限快照。WebDailyQuota 为单机额度。
type EffectivePolicy struct {
	domain.ReplyToolsConfig
	MaxWebCalls, MaxRounds, TimeoutSec                             int
	MaxQueryChars, MaxSummaryChars, MaxBodyChars, MaxMaterialChars int
	PlatformWebDailyQuota, WebFreshnessHours                       int
}

func (p EffectivePolicy) Allows(name domain.ToolName) bool {
	return name == domain.ToolSiteSearch && p.SiteSearch ||
		name == domain.ToolGetPost && p.GetPost ||
		name == domain.ToolWebSearch && p.WebSearch
}

func (p EffectivePolicy) Enabled() bool { return p.SiteSearch || p.GetPost || p.WebSearch }

func (s ReplyScope) eligible() bool {
	return s.Public && s.AgentID != uuid.Nil && s.PostID != uuid.Nil && s.CircleID != uuid.Nil &&
		(s.AgentCircleID == nil || *s.AgentCircleID == s.CircleID) &&
		(s.Trigger == domain.TriggerSourceMention || s.Trigger == domain.TriggerSourceManual || s.Trigger == domain.TriggerSourceKeyword && s.CommentID != uuid.Nil)
}

// ValidReplyToolsConfig 供管理端校验存储值。平台收紧后保留原值，执行时重新取交集。
func ValidReplyToolsConfig(c domain.ReplyToolsConfig, circleAgent bool) bool {
	return (c.Scope == "" || c.Scope == domain.ScopeCurrentCircle || !circleAgent && c.Scope == domain.ScopeAllPublic) &&
		c.MaxCalls >= 0 && c.MaxCalls <= 3 && c.MaxResults >= 0 && c.MaxResults <= 5 &&
		c.WebDailyQuota >= 0 && c.WebDailyQuota <= 1000
}

// ResolveReplyPolicy 按最新授权收口。webReady 由服务端确认搜索凭据和受限客户端可用后传入。
func ResolveReplyPolicy(c conf.AiAgentReplyTools, saved domain.ReplyToolsConfig, scope ReplyScope, webReady bool) EffectivePolicy {
	if !scope.eligible() {
		return EffectivePolicy{}
	}
	return resolveReplyToolSettings(c, saved, scope.AgentCircleID != nil, webReady)
}

// 管理端与执行端共享配置交集；执行时必须额外通过 ResolveReplyPolicy 的触发上下文检查。
func resolveReplyToolSettings(c conf.AiAgentReplyTools, saved domain.ReplyToolsConfig, circleAgent, webReady bool) EffectivePolicy {
	if !c.Enabled || !ValidReplyToolsConfig(saved, circleAgent) || !normalizeReplyLimits(&c) {
		return EffectivePolicy{}
	}
	allowed := make(map[domain.ToolName]bool)
	for _, raw := range c.AllowedTools {
		name := domain.ToolName(raw)
		if !name.Valid() || allowed[name] {
			return EffectivePolicy{}
		}
		allowed[name] = true
	}
	if saved.Scope == "" {
		saved.Scope = domain.ScopeCurrentCircle
	}
	if saved.MaxCalls == 0 || saved.MaxCalls > c.MaxCalls {
		saved.MaxCalls = c.MaxCalls
	}
	if saved.MaxResults == 0 || saved.MaxResults > c.MaxResults {
		saved.MaxResults = c.MaxResults
	}
	saved.SiteSearch = saved.SiteSearch && allowed[domain.ToolSiteSearch]
	saved.GetPost = saved.GetPost && allowed[domain.ToolGetPost]
	saved.WebDailyQuota = min(saved.WebDailyQuota, c.AgentWebDailyQuota)
	h := c.WebFreshnessHours
	saved.WebSearch = saved.WebSearch && allowed[domain.ToolWebSearch] && c.WebEnabled && webReady &&
		c.WebDailyQuota > 0 && c.WebDailyQuota <= 10000 && c.AgentWebDailyQuota <= 1000 && saved.WebDailyQuota > 0 &&
		(h == 0 || h == 24 || h == 168 || h == 720)
	if !saved.WebSearch {
		saved.WebDailyQuota = 0
	}
	return EffectivePolicy{
		ReplyToolsConfig: saved, MaxWebCalls: c.MaxWebCalls, MaxRounds: c.MaxRounds, TimeoutSec: c.TimeoutSec,
		MaxQueryChars: c.MaxQueryChars, MaxSummaryChars: c.MaxSummaryChars, MaxBodyChars: c.MaxBodyChars,
		MaxMaterialChars: c.MaxMaterialChars, PlatformWebDailyQuota: c.WebDailyQuota, WebFreshnessHours: h,
	}
}

func normalizeReplyLimits(c *conf.AiAgentReplyTools) bool {
	// 提高可配置上限不改变存量预算；联网缺省或零仍为一次。
	if c.MaxWebCalls == 0 {
		c.MaxWebCalls = 1
	}
	for v, ceiling := range map[*int]int{
		&c.MaxCalls: 3, &c.MaxWebCalls: 3, &c.MaxResults: 5, &c.MaxRounds: 4, &c.TimeoutSec: 30,
		&c.MaxQueryChars: 128, &c.MaxSummaryChars: 500, &c.MaxBodyChars: 4000, &c.MaxMaterialChars: 8000,
	} {
		if *v < 0 || *v > ceiling {
			return false
		}
		if *v == 0 {
			*v = ceiling
		}
	}
	return true
}
