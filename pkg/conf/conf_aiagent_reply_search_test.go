package conf

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestReplySearchEnvironment(t *testing.T) {
	cfg := loadWithEnv(t, map[string]string{
		"QUBAR_AIAGENT_REPLY_SEARCH_PROVIDER":           "perplexity",
		"QUBAR_AIAGENT_REPLY_SEARCH_COUNTRY":            "SG",
		"QUBAR_AIAGENT_REPLY_SEARCH_LANGUAGES":          "en,zh",
		"QUBAR_AIAGENT_REPLY_SEARCH_PERPLEXITY_API_KEY": "pplx-test-only",
		"QUBAR_AIAGENT_SEARCH_API_KEY":                  "bocha-test-only",
	})
	r := cfg.AiAgent.ReplySearch
	if r.Provider != "perplexity" || r.Country != "SG" || !slices.Equal(r.Languages, []string{"en", "zh"}) || r.PerplexityAPIKey != "pplx-test-only" || cfg.AiAgent.Search.APIKey != "bocha-test-only" {
		t.Fatal("回复环境变量未隔离")
	}
	raw, err := json.Marshal(cfg.AiAgent)
	if err != nil || strings.Contains(string(raw), "test-only") {
		t.Fatal("配置序列化泄露凭据")
	}
}

func TestReplySearchReload(t *testing.T) {
	prev := Config
	t.Cleanup(func() { Config = prev })
	Config = nil
	load := func(section string) AiAgent {
		t.Helper()
		if err := feedViper("aiagent:\n  search: {provider: bocha, api_key: old}\n" + section); err != nil {
			t.Fatal(err)
		}
		return ReplyAgentConfig()
	}
	if c := load(""); c.ReplySearch.Provider != "" || c.Search.APIKey != "old" {
		t.Fatal("旧配置兼容失败")
	}
	if c := load("  reply_search: {}"); c.ReplySearch.Provider != "off" {
		t.Fatal("空段不得回落")
	}
	c := load("  reply_search: {provider: perplexity, perplexity_api_key: pplx-test-only, languages: [en]}\n  reply_tools: {web_enabled: true, web_daily_quota: 4}")
	if c.ReplySearch.PerplexityAPIKey == "" || !c.ReplyTools.WebEnabled {
		t.Fatal("加载失败")
	}
	c = load("  reply_search: {provider: perplexity}")
	if c.ReplySearch.PerplexityAPIKey != "" || len(c.ReplySearch.Languages) > 0 || c.ReplyTools.WebEnabled || c.ReplyTools.WebDailyQuota != 0 {
		t.Fatal("热更新沿用了已删除的凭据或授权")
	}
	if c = load(""); c.ReplySearch.Provider != "off" {
		t.Fatal("热更新删除供应商后回落到旧配置")
	}
	if err := feedViper("aiagent:\n  reply_search: {provider: perplexity, perplexity_api_key: pplx-local, timeout_sec: invalid}"); err == nil || ReplyAgentConfig().ReplySearch.Provider != "off" {
		t.Fatal("部分解析错误时仍可联网")
	}
}
