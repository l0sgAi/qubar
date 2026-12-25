package infrastructure

import (
	"net/http"
	"strings"
	"time"

	"interestBar/pkg/conf"
)

// 每次构造独立客户端，复用 netguard 的连接池。即使重定向目标是公网，
// 也不能将查询或请求头转发给另一个端点。
func newReplyBocha(cfg conf.AiAgentSearch, allowPrivate bool) *bochaSource {
	key := strings.TrimSpace(cfg.APIKey)
	if !strings.EqualFold(strings.TrimSpace(cfg.Provider), "bocha") || key == "" ||
		strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return nil
	}
	timeout := defaultSearchTimeout
	if cfg.TimeoutSec > 0 {
		timeout = time.Duration(min(cfg.TimeoutSec, 30)) * time.Second
	}
	src, err := newBochaSource(cfg.Endpoint, key, timeout, allowPrivate)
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
