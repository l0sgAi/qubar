package infrastructure

import (
	"context"
	"errors"
	"strings"
	"time"

	"interestBar/pkg/conf"
	agentapp "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
	redispkg "interestBar/pkg/server/storage/redis"

	"github.com/google/uuid"
)

type webSearchTool struct {
	source  *bochaSource
	title   string
	consume func(context.Context, uuid.UUID, int, int) error
}

// NewWebSearchTool 按回复构造，publicTitle 仅取已确认公开的触发帖标题。
// 返回的可用性用于 ResolveReplyPolicy，不替代平台授权、机器人开关和会话校验。
func NewWebSearchTool(search conf.AiAgentSearch, allowPrivate bool, publicTitle string) (agentapp.Tool, bool) {
	q := replyWebQuota{now: time.Now, key: redispkg.GetAiAgentReplyWebQuotaKey}
	t := &webSearchTool{source: newReplyBocha(search, allowPrivate), title: strings.TrimSpace(publicTitle), consume: q.consume}
	return t, t.source != nil && t.title != ""
}

func (*webSearchTool) Name() domain.ToolName { return domain.ToolWebSearch }

func (t *webSearchTool) Execute(ctx context.Context, s *agentapp.ReplySession, in agentapp.ToolInput) ([]agentapp.ToolSource, agentapp.ToolStatus, error) {
	if s == nil || t.source == nil || in.PostID != uuid.Nil {
		return nil, agentapp.ToolDenied, nil
	}
	scope, p := s.Scope(), s.Policy()
	// 会话已校验触发方式、圈子归属和单次联网次数。只允许在收到任何材料之前外发。
	if !scope.Public || (scope.Scope != domain.ScopeCurrentCircle && scope.Scope != domain.ScopeAllPublic) ||
		!p.WebSearch || p.MaxWebCalls != 1 || p.MaxResults <= 0 || p.MaxResults > 5 ||
		p.PlatformWebDailyQuota <= 0 || p.PlatformWebDailyQuota > 10000 || p.WebDailyQuota <= 0 || len(s.Sources()) != 0 {
		return nil, agentapp.ToolDenied, nil
	}
	freshness, allowed := replyFreshness(p.WebFreshnessHours)
	query, safe := publicWebQuery(in.Query, t.title, p.MaxQueryChars)
	if !allowed || !safe || strings.Contains(query, t.source.apiKey) {
		return nil, agentapp.ToolDenied, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, webFailure(err), err
	}
	err := t.consume(ctx, scope.AgentID, p.PlatformWebDailyQuota, p.WebDailyQuota)
	if ctx.Err() != nil {
		return nil, webFailure(ctx.Err()), ctx.Err()
	}
	if err != nil {
		return nil, webFailure(err), nil
	}

	items, err := t.source.search(ctx, bochaRequest{Query: query, Count: p.MaxResults, Summary: true, Freshness: freshness})
	if ctx.Err() != nil {
		return nil, webFailure(ctx.Err()), ctx.Err()
	}
	if err != nil {
		return nil, webFailure(err), nil
	}
	out := make([]agentapp.ToolSource, 0, len(items))
	for _, raw := range items {
		item, ok := safeWebItem(raw, t.source.apiKey)
		if !ok {
			continue
		}
		src := agentapp.ToolSource{Title: item.Title, Text: item.Snippet, Site: item.Source, URL: item.URL}
		if !item.PublishedAt.IsZero() {
			src.PublishedAt = item.PublishedAt.Format(time.RFC3339)
		}
		out = append(out, src)
	}
	if len(out) == 0 {
		return nil, agentapp.ToolEmpty, nil
	}
	return out, agentapp.ToolOK, nil
}

// 对外仅暴露固定状态，禁止将供应商错误、请求或 Redis 细节回填模型或记录日志。
func webFailure(err error) agentapp.ToolStatus {
	switch {
	case errors.Is(err, context.Canceled):
		return agentapp.ToolCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return agentapp.ToolTimeout
	case errors.Is(err, domain.ErrSearchQuotaExhausted):
		return agentapp.ToolQuota
	case errors.Is(err, errBochaInvalid):
		return agentapp.ToolBadResponse
	default:
		return agentapp.ToolUnavailable
	}
}
