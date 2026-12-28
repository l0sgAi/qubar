package conf

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/spf13/viper"
)

func TestReplyToolsConfigTemplates(t *testing.T) {
	for _, file := range []string{"config.example.yaml", "config.dev.yaml"} {
		v := viper.New()
		v.SetConfigFile(filepath.Join("..", "..", "configs", file))
		if err := v.ReadInConfig(); err != nil {
			t.Fatal(err)
		}
		var cfg AppConfig
		if err := v.Unmarshal(&cfg); err != nil {
			t.Fatal(err)
		}
		r := cfg.AiAgent.ReplySearch
		if r.Provider != "off" || r.PerplexityAPIKey != "" || r.TimeoutSec != 4 || r.Country != "" || len(r.Languages) > 0 {
			t.Fatal("回复搜索默认值异常")
		}
		c := cfg.AiAgent.ReplyTools
		if c.Enabled || c.WebEnabled || len(c.AllowedTools) != 0 || c.WebDailyQuota != 0 || c.AgentWebDailyQuota != 0 ||
			c.MaxCalls != 3 || c.MaxResults != 5 || c.MaxWebCalls != 1 || c.MaxRounds != 4 || c.TimeoutSec != 30 ||
			c.MaxQueryChars != 128 || c.MaxSummaryChars != 500 || c.MaxBodyChars != 4000 || c.MaxMaterialChars != 8000 ||
			c.WebFreshnessHours != 0 {
			t.Fatalf("%s 回复工具默认值异常 %+v", file, c)
		}
	}
}

func TestReplyToolsConfigEnv(t *testing.T) {
	cfg := loadWithEnv(t, map[string]string{
		"QUBAR_AIAGENT_REPLY_TOOLS_ENABLED":               "true",
		"QUBAR_AIAGENT_REPLY_TOOLS_ALLOWED_TOOLS":         "site_search,get_post",
		"QUBAR_AIAGENT_REPLY_TOOLS_WEB_DAILY_QUOTA":       "100",
		"QUBAR_AIAGENT_REPLY_TOOLS_AGENT_WEB_DAILY_QUOTA": "10",
	})
	c := cfg.AiAgent.ReplyTools
	if !c.Enabled || !slices.Equal(c.AllowedTools, []string{"site_search", "get_post"}) ||
		c.WebDailyQuota != 100 || c.AgentWebDailyQuota != 10 {
		t.Fatalf("回复工具环境变量未生效 %+v", c)
	}
}
