package application

import (
	"testing"

	sharedomain "interestBar/pkg/shared/domain"
)

// 使用合成凭据和本地模型替身，检查改写前的出站与计费边界，不验证供应商行为。
func TestPrivacyFormatPairs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, private, public string
	}{
		{"国际号码后接年份", "号码 +447700900123 2026 年还在用吗", "区号 +44 和 2026 年的通话资费"},
		{"分组号码后接年份", "号码 +44 7700 900123 2026 年还在用吗", "国际区号 +44 和 +33 怎么区分"},
		{"号码后接更多数字", "联系 +1 (202) 555-0123 123456 分机", "加法 +1234567890123456 怎么写"},
		{"驼峰访问令牌", "我的 accessToken: uQAbPLeXrZaK 为什么过期", "accessToken 在哪配置？"},
		{"驼峰接口密钥", "apiKey: uQAbPLeXrZaK 提示失效", "apiKey 和 API Key 的写法"},
		{"驼峰刷新令牌", "refreshToken: AbCdEfGh 怎么轮换", "refreshToken 和 accessToken 生命周期"},
		{"带说明的客户端凭据", "Client Secret: abc123456 失效", "API Key: C++ SDK 配置教程"},
		{"带说明的访问令牌", "Access Token: abc123456 失效", "API Key: C# 如何调用"},
		{"带说明的刷新令牌", "Refresh Token: abc-1234 失效", "API Key: C++17 中怎么读环境变量"},
		{"带说明的普通标签", "API Key: abc123456 失效", "API Key: Node.js SDK 配置"},
		{"短授权头", "X-Auth-Token: a1b2C", "API Key：GPT-4o 配置教程"},
		{"短令牌头", "X-Session-Token: demo", "API Key：GPT-5.1 配置教程"},
		{"请求头值含连字符", "X-API-Key: abc-1234 请求失败", "API Key: DeepSeek-V3 教程"},
		{"等号赋值优先", "API Key=abc-1234 连接失败", "API Key: Python 3.12 示例"},
		{"短值和后续说明", "token: a1b2C 失效", "API Key: OAuth2 认证方式"},
		{"口令特殊字符", "password: P@ssw0rd!", "password: how to reset a forgotten password"},
		{"无线网络口令", "WiFi 密码：Test!1234", "WiFi 密码：如何找回路由器的管理员密码"},
		{"带符号的请求头", "X-API-Key: !abc1234-sample", "API Key：GPT-5 配置教程"},
		{"含空白的请求头", "X-API-Key:\u00a0!abc1234-sample", "API Key: Go 1.26 使用方法"},
		{"不换行空格", "手机 138\u00a01234\u00a05678", "小米 15\u00a012800 毫安"},
		{"窄不换行空格", "手机 138\u202f1234\u202f5678", "RTX\u202f5090 首发价"},
		{"国际区号括号与空格", "联系 +1\u202f(202) 555-0123", "Bearer token-based authentication 教程"},
		{"环境变量", "AWS_SECRET_ACCESS_KEY=exampleOnly123456", "AWS_SECRET_ACCESS_KEY 在哪里配置？"},
		{"配置赋值", "api_key: abcdefghijklmnop", "API Key: Google Cloud 如何配置"},
		{"冒号单值", "API Key: onlyletters", "API Key: Google Gemini 如何申请？"},
		{"短凭据", "api_key: abc", "API Key 配置教程"},
		{"密钥字段", `{"client_secret":"fixture"}`, "OAuth 客户端的 client_secret 怎么轮换？"},
		{"令牌参数", "refresh_token=dummyOnly", "Access Token 和 Refresh Token 有什么区别"},
		{"口令", "密码：123456", "密码：如何重置登录密码"},
		{"请求头", "X-API-Key: example", "X-API-Key 在请求头里怎么传？"},
		{"Basic头", "Authorization: Basic Zml4dHVyZTpkdW1teQ==", "Basic Authentication 工作原理"},
		{"Cookie头", "Cookie: sessionid=fixture", "Cookie 和 Session 如何配合登录？"},
		{"Basic值", "Basic Zml4dHVyZTpkdW1teQ==", "Basic Auth 与 OAuth 2.0 对比"},
		{"Bearer头", `{"Authorization":"Bearer abc123"}`, "Bearer token-based authentication 教程"},
		{"斜杠令牌", "Bearer dummyOpaque/valueOnly", "Bearer Token/Basic Auth 有什么区别"},
		{"连字符令牌", "Bearer dummyOpaque-valueOnly", "Bearer token-based auth 和 session 的区别"},
		{"混合令牌", "Bearer token-based 示例，另有 Bearer abc123456", "Bearer token 过期后如何刷新？"},
		{"本地短令牌", "Bearer dummyOnly-valueX", "Bearer Token 验证失败怎么办"},
		{"供应商密钥", "检查 pplx-local-fixture", "Perplexity 的密钥前缀是 pplx- 吗？"},
		{"邮箱", "找回 abc+foo@example.com", "如何找回邮箱"},
		{"国际分组号码", "联系电话 +1 202-555-0123", "小米 15 12800 毫安"},
		{"国际区号括号", "拨打 +44 (20) 7946 0958", "伦敦国际区号 +44 怎么拨"},
		{"国际多组号码", "联系 +33 6 12 34 56 78", "C++17 和 C++20 主要区别"},
		{"国际连续号码", "联系电话 +442079460958", "Go 1.26 与 GPT-5"},
		{"本地手机", "手机 138 1234 5678", "138 号段是哪家运营商"},
		{"本地区号", "座机 010-12345678", "010 区号覆盖哪些地方"},
		{"本地分组号码", "电话 (202) 555-0123", "RTX 5090 和 4090 的跑分"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _ := newFixture(t)
			viewer := sharedomain.NewID()
			rewrite := func(keyword string) Result {
				t.Helper()
				got, err := s.Rewrite(t.Context(), viewer, Query{Keyword: keyword, RequestID: sharedomain.NewID().String()})
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			got := rewrite(tc.private)
			if got.Mode != "normal" || got.RewriteID != "" || got.Terms != nil || len(f.used) != 0 || len(f.calls) != 0 {
				t.Fatal("敏感格式应在预留额度和调用模型前切回普通搜索")
			}
			got = rewrite(tc.public)
			if got.Mode != "smart" || got.RewriteID == "" || len(f.used) != 1 || len(f.calls) != 1 || f.calls[0] != tc.public {
				t.Fatal("普通查询应原样改写一次且只占一次额度")
			}
		})
	}
}
