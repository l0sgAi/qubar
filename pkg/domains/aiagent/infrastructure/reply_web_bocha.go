package infrastructure

import (
	"context"
	"errors"
	"net/http"
	"time"

	agentapp "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
)

// 每次构造独立客户端，复用 netguard 的连接池。即使重定向目标是公网，
// 也不能将查询或请求头转发给另一个端点。
func newReplyBocha(cfg agentapp.ReplySearchConfig) *bochaSource {
	if cfg.Provider != agentapp.ReplySearchBocha || cfg.APIKey == "" {
		return nil
	}
	timeout := defaultSearchTimeout
	if cfg.TimeoutSec > 0 {
		timeout = time.Duration(min(cfg.TimeoutSec, 30)) * time.Second
	}
	src, err := newBochaSource(cfg.Endpoint, cfg.APIKey, timeout, cfg.AllowPrivate)
	if err != nil {
		return nil
	}
	src.acceptURL = publicWebLink
	src.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return src
}

// 仅接受平台白名单档位，0 表示不限时效，不继承自动发帖的最近 24 小时。
func replyFreshness(hours int) (string, bool) {
	switch hours {
	case 0:
		return "noLimit", true
	case 24, 168, 720:
		return bochaFreshness(hours), true
	default:
		return "", false
	}
}

// SearchReply 保留回复不限时效的语义，不使用自动发帖的默认值。
func (b *bochaSource) SearchReply(ctx context.Context, q domain.ReplyWebQuery) ([]domain.TopicItem, error) {
	f, ok := replyFreshness(q.FreshnessHours)
	if !ok {
		return nil, domain.ErrWebUnavailable
	}
	items, err := b.search(ctx, bochaRequest{Query: q.Query, Count: q.MaxResults, Freshness: f, Summary: true})
	if errors.Is(err, errBochaInvalid) {
		return nil, domain.ErrWebResponse
	}
	return items, replySearchError(err)
}
