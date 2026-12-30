package infrastructure

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"interestBar/pkg/domains/aiagent/domain"
	"interestBar/pkg/util/netguard"
)

// 只识别可直接外发的联系方式、链接和凭据格式。话题、语种、技术符号和词序由模型决定。
var webSensitive = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://|www\.)\S+|[\w.%+\-]+@[\w.\-]+\.[a-z]{2,}|` +
	`(?:\+?86[ -]?)?1[3-9](?:[ -]?\d){9}|\b(?:sk-|pplx-|gh[pousr]_)[a-z0-9_-]{6,}|\bAKIA[A-Z0-9]{16}\b|` +
	`\bbearer\s+[a-z0-9._~+/=-]{8,}|(?:\b(?:password|api[ _-]?key|access[_-]?key|token|cookie|secret)|密钥|密码)\s*["']?\s*[:：=]\s*["']?[^\s，。！？]+`)

func publicWebQuery(raw string, limit int) (string, bool) {
	query := strings.TrimSpace(raw)
	if query == "" || !utf8.ValidString(query) || utf8.RuneCountInString(query) > limit ||
		strings.IndexFunc(query, unicode.IsControl) >= 0 || webSensitive.MatchString(query) {
		return "", false
	}
	return query, true
}

// 对齐发布端 #367 的静态规则。只校验链接，发布前仍须独立复核 DNS。
var webSourceHost = regexp.MustCompile(`^(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z][A-Za-z0-9-]{1,62}$`)

func publicWebLink(raw string) bool {
	// URL.String 会转义路径中的控制字符，必须在转义前检查原文。
	if len(raw) > maxTopicURLBytes || !utf8.ValidString(raw) || strings.ContainsAny(raw, "\\<>\"") ||
		strings.IndexFunc(raw, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r != ' ' && unicode.IsSpace(r)
		}) >= 0 {
		return false
	}
	u, ok := safeResultURL(raw)
	if !ok || strings.HasSuffix(u.Host, ":") || len(u.String()) > maxTopicURLBytes {
		return false
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" || ip.Is4() && strings.HasPrefix(u.Host, "[") {
			return false
		}
	} else if len(host) > 253 || strings.ContainsAny(u.Host, "[]") || !webSourceHost.MatchString(host) {
		return false
	}
	host = strings.ToLower(host)
	if strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return false
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return false
		}
	}
	// 两种展示协议共用严格主机校验，保留来源的原始协议。
	_, err := netguard.CheckURL("https://"+u.Host, false)
	return err == nil
}

// 供应商字段均不可信。站点缺失时旧适配器用域名兜底，回复不把该域名回填模型。
func safeWebItem(item domain.TopicItem, key string) (domain.TopicItem, bool) {
	if item.Snippet == "" || !publicWebLink(item.URL) || strings.Contains(item.URL, key) {
		return domain.TopicItem{}, false
	}
	unsafe := func(value string) bool {
		return strings.Contains(value, key) || webSensitive.MatchString(value) || strings.ContainsAny(value, "<>")
	}
	if unsafe(item.Title) || unsafe(item.Snippet) {
		return domain.TopicItem{}, false
	}
	if unsafe(item.Source) || webSourceHost.MatchString(item.Source) {
		item.Source = ""
	}
	return item, true
}
