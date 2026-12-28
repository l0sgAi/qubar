package application

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"interestBar/pkg/server/utils"
	"interestBar/pkg/util/netguard"
)

// 机器人直调评论服务，绕过 HTTP 请求的 max=10000 校验。超长整条拒绝，避免截断链接或改变语义。
const maxReplyCommentChars = 10000

var (
	errInvalidReplyDraft  = errors.New("invalid reply draft")
	errInvalidReplySource = errors.New("invalid reply source")

	// 只允许模型提交纯正文。拦截显式链接、图片、HTML、参考式链接和裸域名。
	replyLinkPattern    = regexp.MustCompile(`(?i)(//|(?:https?|javascript|vbscript|data|file|mailto|ftp|blob):|/post/|<[/!?a-z]|!\[|[\[【]\s*\d+(?:\s*[,，、-]\s*\d+)*\s*[\]】]|\]\s*[(\[:]|[\pL\pN-]+\.[a-z]{2,}\b)`)
	replyHeadingPattern = regexp.MustCompile(`(?i)^(?:来源|出处|引用|参考|资料来源|信息来源|参考资料|参考链接|参考文献|引用来源|参考来源|sources?|references?|citations?)(?:$|[\pP\pS\s\d])`)
)

// 把 Markdown 控制符作为文本交给 MdPreview。转义句点也能阻断自动链接，
// 全角 @ 避免旧评论的本地提及缓存把模型输出变成用户链接。
func escapeReplyText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '[', ']', '(', ')', '\\', '$':
			// MdPreview 把反斜杠加方括号或圆括号识别为公式，须用字符实体。
			b.WriteString("&#")
			b.WriteString(strconv.Itoa(int(r)))
			b.WriteByte(';')
		case '@':
			b.WriteRune('＠')
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '&':
			b.WriteString("&amp;")
		default:
			if strings.ContainsRune("!*_~#|^{}+-=.:`", r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func cleanReplyText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\r' || r == '\n' || r == '\u2028' || r == '\u2029':
			return '\n'
		case r == '\t':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, utils.SanitizeForPg(strings.ReplaceAll(s, "\r\n", "\n")))
}

func replyBody(content string) (string, error) {
	content = strings.TrimSpace(cleanReplyText(content))
	if content == "" || utf8.RuneCountInString(content) > maxReplyCommentChars || replyLinkPattern.MatchString(content) {
		return "", errInvalidReplyDraft
	}
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		// 去除列表、标题、加粗等装饰后再判断来源小节。
		heading := strings.TrimFunc(line, func(r rune) bool {
			return unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r)
		})
		if replyHeadingPattern.MatchString(heading) {
			return "", errInvalidReplyDraft
		}
		lines[i] = escapeReplyText(strings.TrimSpace(line))
	}
	return strings.Join(lines, "\n"), nil
}

// 仅生成链接，不请求目标网页。拒绝浏览器与 Go 对 host 解释不同的写法；
// 域名须经公网 DNS 复核，解析失败或混有任一非公网地址即拒绝整条回复。
func replyWebURL(ctx context.Context, resolver netguard.Resolver, raw string) (string, error) {
	if len(raw) > 2048 || !utf8.ValidString(raw) || strings.ContainsAny(raw, "\\<>\"") ||
		strings.IndexFunc(raw, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r != ' ' && unicode.IsSpace(r)
		}) >= 0 {
		return "", errInvalidReplySource
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") {
		return "", errInvalidReplySource
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" || ip.Is4() && strings.HasPrefix(u.Host, "[") {
			return "", errInvalidReplySource
		}
	} else if !replyWebHost.MatchString(host) || strings.ContainsAny(u.Host, "[]") || len(host) > 253 {
		return "", errInvalidReplySource
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", errInvalidReplySource
		}
	}
	// CheckURL 的严格模式仅接受 HTTPS。用同一主机检查两种协议，保留原始链接协议。
	if _, err := netguard.CheckURL("https://"+u.Host, false); err != nil {
		return "", errInvalidReplySource
	}
	if err := netguard.CheckHostResolves(ctx, resolver, host, false); err != nil {
		return "", errInvalidReplySource
	}
	return replyURLReplacer.Replace(u.String()), nil
}

var (
	replyWebHost = regexp.MustCompile(`(?i)^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{1,62}$`)
	// Markdown 会解码 HTML 实体；先保护 &，防止查询参数被当作实体吞掉。
	replyURLReplacer = strings.NewReplacer("&", "&amp;", "(", "%28", ")", "%29", " ", "%20")
)
