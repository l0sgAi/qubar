package application

import (
	"context"
	"encoding/json"
	"strings"

	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/domain"
	"interestBar/pkg/util/netguard"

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

// 只检查本地配置，不请求服务商、解析域名或消耗额度。与博查适配器的构造条件一致。
func replySearchConfigured(c conf.AiAgent) bool {
	key := strings.TrimSpace(c.Search.APIKey)
	if !strings.EqualFold(strings.TrimSpace(c.Search.Provider), "bocha") || key == "" ||
		strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return false
	}
	if endpoint := strings.TrimSpace(c.Search.Endpoint); endpoint != "" {
		_, err := netguard.CheckURL(endpoint, c.AllowPrivateBaseURL)
		return err == nil
	}
	return true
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
	c := conf.Config.AiAgent
	limits := replyToolLimits(c.ReplyTools)
	// 先检查平台授权，再区分联网服务未配置。管理查询不构造虚假的触发帖或用户身份。
	probe := domain.ReplyToolsConfig{SiteSearch: true, GetPost: true, WebSearch: true, WebDailyQuota: limits.WebDailyQuota}
	p := resolveReplyToolSettings(c.ReplyTools, probe, false, true)
	limits.CanEdit = canEdit
	limits.Enabled = p.MaxCalls > 0
	limits.Tools = make(map[domain.ToolName]string, 3)
	for _, name := range []domain.ToolName{domain.ToolSiteSearch, domain.ToolGetPost, domain.ToolWebSearch} {
		switch {
		case !p.Allows(name):
			limits.Tools[name] = "disabled"
		case name == domain.ToolWebSearch && !replySearchConfigured(c):
			limits.Tools[name] = "not_configured"
		default:
			limits.Tools[name] = "available"
		}
	}
	return &limits
}

func buildReplyTools(raw json.RawMessage, circle bool) (json.RawMessage, error) {
	cfg, err := domain.ParseReplyTools(raw)
	limits := replyToolLimits(conf.Config.AiAgent.ReplyTools)
	if err != nil || !ValidReplyToolsConfig(cfg, circle) ||
		cfg.MaxCalls > limits.MaxCalls || cfg.MaxResults > limits.MaxResults ||
		cfg.WebDailyQuota > limits.WebDailyQuota || (cfg.WebSearch && cfg.WebDailyQuota == 0) {
		return nil, errInvalidReplyTools
	}
	return json.Marshal(cfg)
}

// 展示时重新计算交集，不改写已保存的配置。实际触发还须通过 ResolveReplyPolicy 的入口与可见性检查。
func replyToolViews(a *domain.AiAgent) (domain.ReplyToolsConfig, domain.ReplyToolsConfig) {
	c := conf.Config.AiAgent
	saved, err := a.AutoConfig.ReplyTools()
	if err != nil || !ValidReplyToolsConfig(saved, a.CircleID != nil) {
		saved = domain.ReplyToolsConfig{Scope: domain.ScopeCurrentCircle}
	}
	effective := resolveReplyToolSettings(c.ReplyTools, saved, a.CircleID != nil, replySearchConfigured(c)).ReplyToolsConfig
	if effective.Scope == "" {
		effective.Scope = domain.ScopeCurrentCircle
	}
	return saved, effective
}
