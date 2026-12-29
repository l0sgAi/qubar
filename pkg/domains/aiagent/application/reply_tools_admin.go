package application

import (
	"context"
	"encoding/json"
	"slices"

	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
)

// ReplyToolCapabilities 管理表单专用，只暴露状态和可填上限。与机器人列表无关。
type ReplyToolCapabilities struct {
	CanEdit       bool                       `json:"can_edit"`
	Enabled       bool                       `json:"enabled"`
	Tools         map[domain.ToolName]string `json:"tools"`
	MaxCalls      int                        `json:"max_calls"`
	MaxResults    int                        `json:"max_results"`
	WebDailyQuota int                        `json:"web_daily_quota"`
}

func (s *agentServiceImpl) ReplyToolCapabilities(ctx context.Context, adminID uuid.UUID) (*ReplyToolCapabilities, error) {
	if err := s.ensureAdmin(ctx, adminID); err != nil {
		return nil, err
	}
	return replyToolCapabilities(true), nil
}

func (s *circleAgentServiceImpl) CircleReplyToolCapabilities(ctx context.Context, operatorID, circleID uuid.UUID) (*ReplyToolCapabilities, error) {
	role, err := s.circleManagerRole(ctx, circleID, operatorID)
	if err != nil {
		return nil, err
	}
	return replyToolCapabilities(role == circleRoleOwner), nil
}

// 使用与运行时相同的平台上限归一化逻辑。平台暂时停用时仍可关闭或预设工具。
func replyToolLimits(c conf.AiAgentReplyTools) ReplyToolCapabilities {
	if !normalizeReplyLimits(&c) {
		return ReplyToolCapabilities{}
	}
	if !ValidReplyToolsConfig(domain.ReplyToolsConfig{WebDailyQuota: c.AgentWebDailyQuota}, false) {
		c.AgentWebDailyQuota = 0
	}
	return ReplyToolCapabilities{MaxCalls: c.MaxCalls, MaxResults: c.MaxResults, WebDailyQuota: c.AgentWebDailyQuota}
}

func replyToolCapabilities(canEdit bool) *ReplyToolCapabilities {
	c := conf.ReplyAgentConfig()
	limits := replyToolLimits(c.ReplyTools)
	// 先检查平台授权，再区分联网服务未配置。管理查询不构造虚假的触发帖或用户身份。
	probe := domain.ReplyToolsConfig{SiteSearch: true, GetPost: true, WebSearch: true, WebDailyQuota: limits.WebDailyQuota}
	p := resolveReplyToolSettings(c.ReplyTools, probe, false, true)
	limits.CanEdit = canEdit
	limits.Enabled = p.MaxCalls > 0
	limits.Tools = make(map[domain.ToolName]string, 3)
	for _, name := range []domain.ToolName{domain.ToolSiteSearch, domain.ToolGetPost, domain.ToolWebSearch} {
		switch {
		case name == domain.ToolWebSearch && limits.Enabled && c.ReplyTools.WebEnabled &&
			slices.Contains(c.ReplyTools.AllowedTools, string(name)) &&
			(c.ReplyTools.WebDailyQuota == 0 || c.ReplyTools.AgentWebDailyQuota == 0):
			limits.Tools[name] = "no_quota"
		case !p.Allows(name):
			limits.Tools[name] = "disabled"
		case name == domain.ToolWebSearch && ResolveReplySearch(c).Provider == "":
			limits.Tools[name] = "not_configured"
		default:
			limits.Tools[name] = "available"
		}
	}
	return &limits
}

func buildReplyTools(raw json.RawMessage, circle bool) (json.RawMessage, error) {
	// 只校验显式提交的额度；缺省值按运行时平台上限收窄，不固化在 JSONB。
	cfg, err := domain.ParseReplyTools(raw, 0)
	limits := replyToolLimits(conf.ReplyAgentConfig().ReplyTools)
	if err != nil || !ValidReplyToolsConfig(cfg, circle) ||
		cfg.MaxCalls > limits.MaxCalls || cfg.MaxResults > limits.MaxResults ||
		cfg.WebDailyQuota > limits.WebDailyQuota {
		return nil, errInvalidReplyTools
	}
	return raw, nil
}

// 展示时重新计算交集，不改写已保存的配置。实际触发还须通过 ResolveReplyPolicy 的入口与可见性检查。
func replyToolViews(a *domain.AiAgent) (domain.ReplyToolsConfig, domain.ReplyToolsConfig) {
	c := conf.ReplyAgentConfig()
	raw, ok := a.AutoConfig[domain.AutoConfigKeyReplyTools]
	if !ok {
		raw = json.RawMessage(`{}`)
	}
	saved, err := domain.ParseReplyTools(raw, min(domain.DefaultReplyWebQuota, replyToolLimits(c.ReplyTools).WebDailyQuota))
	if err != nil || !ValidReplyToolsConfig(saved, a.CircleID != nil) {
		saved = domain.ReplyToolsConfig{Scope: domain.ScopeCurrentCircle}
	}
	effective := resolveReplyToolSettings(c.ReplyTools, saved, a.CircleID != nil, ResolveReplySearch(c).Provider != "").ReplyToolsConfig
	if effective.Scope == "" {
		effective.Scope = domain.ScopeCurrentCircle
	}
	return saved, effective
}
