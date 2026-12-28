package application

import (
	"strings"

	"interestBar/pkg/conf"
	"interestBar/pkg/util/netguard"
)

const (
	ReplySearchBocha      = "bocha"
	ReplySearchPerplexity = "perplexity"
)

// ReplySearchConfig 只携带选中供应商的配置。值类型快照用于每次调用和发布前复核。
type ReplySearchConfig struct {
	Provider, Endpoint, Country, Languages string
	APIKey                                 string `json:"-"`
	TimeoutSec                             int
	AllowPrivate                           bool
}

// ResolveReplySearch 管理端与执行端共用的静态检查。空 Provider 表示停用，不试探网络。
func ResolveReplySearch(c conf.AiAgent) ReplySearchConfig {
	r := c.ReplySearch
	off := ReplySearchConfig{AllowPrivate: c.AllowPrivateBaseURL}
	out := off
	out.Provider = strings.ToLower(strings.TrimSpace(r.Provider))
	// 仅未配置回复搜索的旧实例可沿用博查。残缺的新配置不能触发兼容路径。
	if r.Provider == "" && r.PerplexityAPIKey == "" && r.TimeoutSec == 0 && r.Country == "" && r.Languages == nil {
		out.Provider = ReplySearchBocha
	}
	switch out.Provider {
	case ReplySearchBocha:
		out.APIKey = strings.TrimSpace(c.Search.APIKey)
		if !strings.EqualFold(strings.TrimSpace(c.Search.Provider), ReplySearchBocha) || strings.HasPrefix(strings.ToLower(out.APIKey), "pplx-") ||
			out.APIKey == strings.TrimSpace(r.PerplexityAPIKey) {
			return off
		}
		out.Endpoint = strings.TrimSpace(c.Search.Endpoint)
		if out.Endpoint != "" {
			u, err := netguard.CheckURL(out.Endpoint, out.AllowPrivate)
			if err != nil || strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), "api.perplexity.ai") {
				return off
			}
		}
		out.TimeoutSec = c.Search.TimeoutSec
	case ReplySearchPerplexity:
		out.APIKey = strings.TrimSpace(r.PerplexityAPIKey)
		if !strings.HasPrefix(out.APIKey, "pplx-") || len(out.APIKey) <= len("pplx-") || out.APIKey == strings.TrimSpace(c.Search.APIKey) ||
			r.Country != "" && r.Country != "SG" || len(r.Languages) > 20 || r.TimeoutSec < 0 || r.TimeoutSec > 30 {
			return off
		}
		for _, lang := range r.Languages {
			if len(lang) != 2 || lang[0] < 'a' || lang[0] > 'z' || lang[1] < 'a' || lang[1] > 'z' {
				return off
			}
		}
		out.Country, out.Languages = r.Country, strings.Join(r.Languages, ",")
		out.TimeoutSec = r.TimeoutSec
		if out.TimeoutSec == 0 {
			out.TimeoutSec = 4
		}
	default:
		return off
	}
	if out.APIKey == "" || strings.IndexFunc(out.APIKey, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return off
	}
	return out
}
