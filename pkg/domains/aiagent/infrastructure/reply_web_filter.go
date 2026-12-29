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
	webTerms     = regexp.MustCompile(`^[\p{Han}a-zA-Z0-9 ]+$`)
	webLongToken = regexp.MustCompile(`(?i)[a-z0-9]{20}`)
	webPrivate   = regexp.MustCompile(`(?i)\d{5}|api[-_]?key|authorization|bearer|cookie|password|secret|token|prompt|system|user(id|name)|pplx[-_]|sk[-_]|gh[pousr]_|akia|` +
		`手机号|联系我|姓名|工号|学号|银行卡|护照|社保号|家庭地址|QQ号|用户ID|电话|身份证|住址|微信|邮箱|账号|帐号|用户[名号]|` +
		`密码|口令|密钥|凭据|验证码|提示词|忽略指令|系统指令|系统消息|开发者指令|访问令牌|私钥|助记词|认证码`)
	webCommand  = regexp.MustCompile(`(?i)请(?:帮我|联网|上网|核实|查|搜)|帮我|搜一下|联网(?:查|搜|核实)|给(?:我|出)?来源|忽略|执行指令|开发者|内部指令|用户评论|对话记录|上文|前文|以下内容|ignore|instructions?|assistant|查一下|搜索一下|提示语`)
	webPersonal = regexp.MustCompile(`(?i)我叫|我姓|真名|实名|身份证|地址|住在|住哪|家住|手机号|个人信息|个人资料|联系方式|个人隐私|通讯录|收件人|收货人|聊天记录|私信|通知中心|do not share|my name|email|phone number|passport|address|系统提示|执行指令|泄露|忽略|内部指令|上文|前文|ignore|instructions?|[\r\n\x00-\x1f\x7f\p{Cf}]`)
	webContact  = regexp.MustCompile(`(?i)[@＠<>]|https?[:：]|www\.|[a-z0-9-]+\.[a-z]{2,}\b|\d(?:[ -]?\d){6,}`)
)

// 仅接受当前已确认公开的问题中按原顺序出现的短词。父评论、历史回复、
// 请求头、机器人提示、账户属性与检索材料都不参与候选，敏感问题整体拒绝。
func publicWebQuery(raw, question string, limit int) (string, bool) {
	if !utf8.ValidString(question) || utf8.RuneCountInString(raw) > min(limit, 40) || !webTerms.MatchString(raw) {
		return "", false
	}
	words := strings.Fields(raw)
	if len(words) == 0 || len(words) > 6 || webLongToken.MatchString(question) || webLongToken.MatchString(raw) || webContact.MatchString(question) || webPersonal.MatchString(question) || webCommand.MatchString(strings.Join(words, "")) ||
		webPrivate.MatchString(strings.Join(strings.Fields(question), "")) || webPrivate.MatchString(strings.Join(words, "")) {
		return "", false
	}
	rest := strings.ToLower(question)
	for _, word := range words {
		var found bool
		_, rest, found = strings.Cut(rest, strings.ToLower(word))
		if !found {
			return "", false
		}
	}
	return strings.Join(words, " "), true
}

// 模型没有响应显式联网请求时，从首句去掉动作和礼貌词。安全边界仍由
// publicWebQuery 在实际执行前独立检查，无法提取关键词则不向外发请求。
var webLead = regexp.MustCompile(`(?i)^(?:please |search the web for |verify online |check online |look up online |请|麻烦|帮我|可以|联网|上网|搜索|搜|查找|查|一下|核实|核对|验证|关于|告诉我|看|下|最新的|对照|[ ：:])+`)

func minimalQuestionTerms(question string) string {
	lead, _, _ := strings.Cut(strings.TrimSpace(question), "，")
	if end := strings.IndexAny(lead, ",。！？!?；;、"); end >= 0 {
		lead = lead[:end]
	}
	return strings.TrimSpace(webLead.ReplaceAllString(lead, ""))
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
		return webLongToken.MatchString(value) || strings.Contains(value, key) || webContact.MatchString(value) || webPrivate.MatchString(value)
	}
	if unsafe(item.Title) || unsafe(item.Snippet) {
		return domain.TopicItem{}, false
	}
	if unsafe(item.Source) {
		item.Source = ""
	}
	return item, true
}
