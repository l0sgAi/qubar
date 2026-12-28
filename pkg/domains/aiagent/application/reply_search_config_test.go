package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/domain"
)

func TestReplySearchAdminAndRuntime(t *testing.T) {
	enableReplyToolAdminTest(t)
	const key = "pplx-local-fixture"
	c := &conf.Config.AiAgent
	agent := &domain.AiAgent{AutoConfig: domain.AutoConfigJSON{domain.AutoConfigKeyReplyTools: json.RawMessage(`{"web_search":true,"web_daily_quota":1}`)}}
	old := c.Search
	for _, tc := range []struct {
		name string
		r    conf.AiAgentReplySearch
		want string
	}{
		{"旧配置", conf.AiAgentReplySearch{}, "bocha"},
		{"显式博查", conf.AiAgentReplySearch{Provider: "bocha", PerplexityAPIKey: key}, "bocha"},
		{"切换", conf.AiAgentReplySearch{Provider: "perplexity", PerplexityAPIKey: key}, "perplexity"},
		{"缺少专用密钥", conf.AiAgentReplySearch{Provider: "perplexity"}, ""},
		{"错配", conf.AiAgentReplySearch{Provider: "perplexity", PerplexityAPIKey: old.APIKey}, ""},
		{"错放博查密钥", conf.AiAgentReplySearch{Provider: "perplexity", PerplexityAPIKey: "sk-local"}, ""},
		{"无供应商", conf.AiAgentReplySearch{PerplexityAPIKey: key}, ""},
		{"未知", conf.AiAgentReplySearch{Provider: "other", PerplexityAPIKey: key}, ""},
		{"停用", conf.AiAgentReplySearch{Provider: "off"}, ""},
		{"换行", conf.AiAgentReplySearch{Provider: "perplexity", PerplexityAPIKey: "pplx-a\nb"}, ""},
		{"地区", conf.AiAgentReplySearch{Provider: "perplexity", PerplexityAPIKey: key, Country: "US"}, ""},
		{"语言", conf.AiAgentReplySearch{Provider: "perplexity", PerplexityAPIKey: key, Languages: []string{"en", "zh-CN"}}, ""},
		{"超时", conf.AiAgentReplySearch{Provider: "perplexity", PerplexityAPIKey: key, TimeoutSec: 31}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c.ReplySearch = tc.r
			got := ResolveReplySearch(*c)
			caps := replyToolCapabilities(true)
			_, effective := replyToolViews(agent)
			status := "not_configured"
			if tc.want != "" {
				status = "available"
			}
			if got.Provider != tc.want || caps.Tools[domain.ToolWebSearch] != status || effective.WebSearch != (tc.want != "") || c.Search != old {
				t.Fatal("管理端与运行时不一致")
			}
			if tc.want == "bocha" && got.APIKey != old.APIKey || tc.want == "perplexity" && (got.APIKey != key || got.Endpoint != "") {
				t.Fatal("凭据或端点串用")
			}
			data, _ := json.Marshal(caps)
			if strings.Contains(string(data), key) || strings.Contains(string(data), old.APIKey) {
				t.Fatal("泄露凭据")
			}
		})
	}
	c.ReplySearch = conf.AiAgentReplySearch{Provider: "bocha"}
	c.Search.APIKey = key
	if ResolveReplySearch(*c).Provider != "" {
		t.Fatal("博查误用 Perplexity 密钥")
	}
	c.Search = old
	c.Search.Endpoint = "https://api.perplexity.ai/search"
	if ResolveReplySearch(*c).Provider != "" {
		t.Fatal("博查误用 Perplexity 端点")
	}
	c.ReplySearch = conf.AiAgentReplySearch{Provider: "perplexity", PerplexityAPIKey: key}
	c.Search = conf.AiAgentSearch{}
	if ResolveReplySearch(*c).Provider != "perplexity" {
		t.Fatal("错误依赖发帖配置")
	}
}

func TestReplySearchRecheckBeforeOutbound(t *testing.T) {
	for _, change := range []string{"切换供应商", "撤销密钥", "更改过滤条件"} {
		t.Run(change, func(t *testing.T) {
			var f *runFixture
			web := &contractTool{name: domain.ToolWebSearch}
			called := false
			f = newRunFixture(t, runModel(func(ctx context.Context, req LLMRequest, p EffectivePolicy, x ToolExecutor) (ReplyDraft, Usage, error) {
				called = true
				switch change {
				case "切换供应商":
					f.cfg.ReplySearch.Provider = "bocha"
				case "撤销密钥":
					f.cfg.ReplySearch.PerplexityAPIKey = ""
				case "更改过滤条件":
					f.cfg.ReplySearch.Languages[0] = "zh"
				}
				got, _ := x.Execute(ctx, ToolCall{ID: "call", Name: domain.ToolWebSearch, Args: json.RawMessage(`{"query":"公开问题"}`)})
				if got.Status != ToolDenied || ctx.Err() == nil {
					t.Fatal("旧会话未撤销")
				}
				return ReplyDraft{}, Usage{}, nil
			}))
			f.cfg.ReplyTools = conf.AiAgentReplyTools{Enabled: true, WebEnabled: true, AllowedTools: []string{"web_search"}, WebDailyQuota: 3, AgentWebDailyQuota: 1}
			f.cfg.ReplySearch = conf.AiAgentReplySearch{Provider: "perplexity", PerplexityAPIKey: "pplx-local-fixture", Languages: []string{"en"}}
			f.cfg.Search = conf.AiAgentSearch{Provider: "bocha", APIKey: "old"}
			f.bot.AutoConfig = domain.AutoConfigJSON{domain.AutoConfigKeyReplyTools: json.RawMessage(`{"web_search":true,"web_daily_quota":1}`)}
			f.svc.(*replyServiceImpl).tools.Web = func(c ReplySearchConfig, title string) (Tool, bool) {
				return web, c.Provider == "perplexity" && title == f.post.Title
			}
			_, err := f.manual(t.Context())
			if !called || !IsLLMCallErr(err) || web.calls != 0 || f.comments.callCount() != 0 {
				t.Fatal("旧会话继续联网或发布", err)
			}
		})
	}
}
