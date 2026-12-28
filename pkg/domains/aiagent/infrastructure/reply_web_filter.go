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

var (
	// 只接受短关键词，不接受链接、控制字符、指令分隔符或编码串。
	webTerms   = regexp.MustCompile(`^[\p{Han}a-zA-Z0-9 ]+$`)
	webPrivate = regexp.MustCompile(`(?i)\d{5}|[a-z0-9]{20}|api[-_]?key|authorization|bearer|cookie|password|secret|token|prompt|system|user(id|name)|pplx[-_]|sk[-_]|gh[pousr]_|akia|` +
		`手机号|联系我|姓名|工号|学号|银行卡|护照|社保号|家庭地址|QQ号|用户ID|电话|身份证|住址|微信|邮箱|账号|帐号|用户[名号]|` +
		`密码|口令|密钥|凭据|验证码|提示词|忽略指令|系统指令|系统消息|开发者指令|访问令牌|私钥|助记词|认证码`)
	webContact = regexp.MustCompile(`(?i)[@＠<>]|https?[:：]|www\.|[a-z0-9-]+\.[a-z]{2,}\b|\d(?:[ -]?\d){6,}`)
)

// 只选取公开触发帖标题中按原顺序出现的词。标题本身不拼入请求，
// 也不从对话、系统提示、评论或检索材料中补词。无法确定来源时拒绝。
func publicWebQuery(raw, title string, limit int) (string, bool) {
	if !utf8.ValidString(title) || utf8.RuneCountInString(raw) > min(limit, 40) || !webTerms.MatchString(raw) {
		return "", false
	}
	words := strings.Fields(raw)
	if len(words) == 0 || len(words) > 6 || webContact.MatchString(title) ||
		webPrivate.MatchString(strings.Join(strings.Fields(title), "")) || webPrivate.MatchString(strings.Join(words, "")) {
		return "", false
	}
	rest := strings.ToLower(title)
	for _, word := range words {
		var found bool
		_, rest, found = strings.Cut(rest, strings.ToLower(word))
		if !found {
			return "", false
		}
	}
	return strings.Join(words, " "), true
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
		return strings.Contains(value, key) || webContact.MatchString(value) || webPrivate.MatchString(value)
	}
	if unsafe(item.Title) || unsafe(item.Snippet) {
		return domain.TopicItem{}, false
	}
	if unsafe(item.Source) {
		item.Source = ""
	}
	return item, true
}
