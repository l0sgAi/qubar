package application

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"strings"
	"unicode"
)

var privateLiteral = regexp.MustCompile("(?i)" + strings.Join([]string{
	`[a-z0-9._%+~-]+@[a-z0-9.-]+\.[a-z]{2,}`,
	`\b(?:sk-|pplx-|gh[pousr]_|github_pat_)[a-z0-9_-]{6,}`,
	`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`,
	`\beyJ[a-z0-9_-]+\.eyJ[a-z0-9_-]+\.[a-z0-9_-]+`,
	`\bauthorization["']?\s*[:=：]\s*["']?(?:bearer|basic|token|api[_-]?key)\s+[a-z0-9._~+/=-]+`,
}, "|"))

// 配置前缀可由环境变量名或 HTTP 头提供，例如 AWS_SECRET_ACCESS_KEY、X-API-Key。
// 冒号后的裸值按可见 ASCII 整段提取，避免在 !、@ 等口令字符前截断。
var credentialAssignment = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])((?:[a-z0-9]+[_-])*(?:` +
	`api[_ -]?key|(?:access|refresh|api|id)[_ -]?token|token|(?:secret[_ -]?)?access[_ -]?key(?:[_ -]?(?:id|secret))?|` +
	`(?:client[_ -]?)?secret(?:[_ -]?key)?|password|passwd|pwd|cookie|密钥|密码` +
	`))["']?\s*(?:=\s*["']?[^\s"',;，。！？]+|[:：]\s*(?:["'][^"']+["']|([!-~]+)))`)

// 仅用于带空格的 API Key 话题标签。识别语言标识符和版本号，避免将
// C++、带点的包名或短版本误作凭据。无分隔符的长数字串仍按凭据保护。
var topicIdentifier = regexp.MustCompile(`(?i)^[a-z]+(?:\.[a-z]+)*(?:\+\+|#)?(?:[0-9]{1,2}|[-.]v?[0-9]{1,4}(?:\.[0-9]+)*[a-z]*)?$`)

var authValue = regexp.MustCompile(`(?i)\b(bearer|basic)\s+([a-z0-9._~+/=-]+)`)

func containsPrivateData(query string) bool {
	// 仅规范化本地检查副本。网页复制的号码和请求头常用不换行空格分隔。
	query = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, query)
	if privateLiteral.MatchString(query) || containsPhoneNumber(query) {
		return true
	}
	for _, m := range credentialAssignment.FindAllStringSubmatch(query, -1) {
		// 等号或带引号的值已经明确赋值。冒号后的首词若只是标题的一部分，
		// 需再看字段写法和令牌特征，避免把“API Key: Google Cloud 如何配置”当成密钥。
		field, bareValue := m[1], m[2]
		if bareValue == "" || strings.ContainsAny(field, "_-") || len(bareValue) >= 16 {
			return true
		}
		// JSON / 配置中的连写字段明确标识凭据，后面有说明也不能忽略纯字母值。
		switch strings.ToLower(field) {
		case "apikey", "accesstoken", "refreshtoken", "apitoken", "idtoken",
			"accesskey", "accesskeyid", "accesskeysecret", "secretaccesskey", "clientsecret", "secretkey":
			return true
		}
		// 只有 API Key 标题的首个术语可以带版本和符号。Access Token、Client Secret
		// 等字段即使附有文字说明，仍需检查裸值。请求头、等号和引号赋值已在上方处理。
		atEnd := strings.HasSuffix(query, bareValue)
		if strings.EqualFold(field, "API Key") && !atEnd && topicIdentifier.MatchString(bareValue) {
			continue
		}
		if strings.IndexFunc(bareValue, func(r rune) bool { return !unicode.IsLetter(r) }) >= 0 ||
			len(bareValue) >= 6 && atEnd {
			return true
		}
	}
	for _, m := range authValue.FindAllStringSubmatch(query, -1) {
		value := strings.TrimRight(m[2], ".")
		if strings.EqualFold(m[1], "basic") {
			// 省略头名时，按 Basic 的用户名:密码结构验证，避免匹配 Basic Authentication。
			raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(value, "="))
			if err == nil && bytes.Contains(raw, []byte(":")) {
				return true
			}
			continue
		}
		// 没有授权头时，单个连字符或斜杠不足以区分令牌与技术术语。
		if len(value) >= 16 || len(value) >= 6 && (strings.ContainsAny(value, "0123456789_~+=") ||
			strings.Count(value, "-") >= 2 || strings.Count(value, ".") >= 2) {
			return true
		}
	}
	return false
}

// 无国际前缀时限定手机号、带区号的座机或北美本地分组，避免拼接任意产品型号和数字。
var localPhone = regexp.MustCompile(`(?:^|[^0-9])(?:` +
	`(?:86[ .-]?)?1[3-9]\d[ .-]?\d{4}[ .-]?\d{4}|` +
	`(?:0\d{2,3}[ .-]|\(0\d{2,3}\)[ .-]?)\d{3,4}[ .-]?\d{4}|` +
	`(?:[2-9]\d{2}[ .-]|\([2-9]\d{2}\)[ .-]?)[2-9]\d{2}[ .-]\d{4}` +
	`)(?:[^0-9]|$)`)

var internationalPhone = regexp.MustCompile(`(?:^|[^+0-9])\+[1-9]\d*(?:[ .-]?(?:\(\d{1,4}\)|\d+))*`)

func containsPhoneNumber(query string) bool {
	if localPhone.MatchString(query) {
		return true
	}
	// 只在带 + 区号的连续候选内数位数，支持 +1 (202) 555-0123 等写法。
	for _, candidate := range internationalPhone.FindAllString(query, -1) {
		// 每个分组结束时判断一次，防止号码后附加年份或分机号导致总位数超限。
		// 连续数字中间不作截断，避免把长编号的前缀当作完整号码。
		digits := 0
		for i := 0; i < len(candidate); i++ {
			if candidate[i] < '0' || candidate[i] > '9' {
				continue
			}
			digits++
			endGroup := i+1 == len(candidate) || candidate[i+1] < '0' || candidate[i+1] > '9'
			if endGroup && digits >= 10 && digits <= 15 {
				return true
			}
		}
	}
	return false
}
