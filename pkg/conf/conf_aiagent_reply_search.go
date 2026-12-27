package conf

import (
	"sync"

	"github.com/spf13/viper"
)

// AiAgentReplySearch 仅用于回复。自动发帖始终读取 AiAgentSearch。
type AiAgentReplySearch struct {
	Provider         string   `mapstructure:"provider" json:"provider" yaml:"provider"`
	PerplexityAPIKey string   `mapstructure:"perplexity_api_key" json:"-" yaml:"perplexity_api_key"`
	TimeoutSec       int      `mapstructure:"timeout_sec" json:"timeout_sec" yaml:"timeout_sec"`
	Country          string   `mapstructure:"country" json:"country" yaml:"country"`
	Languages        []string `mapstructure:"languages" json:"languages" yaml:"languages"`
}

var replyConfigMu sync.RWMutex

// ReplyAgentConfig 管理端和回复执行链读取同一批次的授权、供应商与凭据。
func ReplyAgentConfig() AiAgent {
	replyConfigMu.RLock()
	defer replyConfigMu.RUnlock()
	return Config.AiAgent
}

// Viper 默认合并到旧值。刷新时先清空搜索与授权字段，防止删除配置后沿用旧密钥或预算。
// 其他配置段保留原来的合并行为。
func loadAppConfig(v *viper.Viper) error {
	replyConfigMu.Lock()
	defer replyConfigMu.Unlock()
	wasConfigured := Config != nil && Config.AiAgent.ReplySearch.Provider != ""
	if Config != nil {
		Config.AiAgent.Search = AiAgentSearch{}
		Config.AiAgent.ReplyTools = AiAgentReplyTools{}
		Config.AiAgent.ReplySearch = AiAgentReplySearch{}
	}
	if err := v.Unmarshal(&Config); err != nil {
		// 反序列化可能写入了部分字段，禁止使用不完整的授权。
		if Config != nil {
			Config.AiAgent.ReplySearch = AiAgentReplySearch{Provider: "off"}
		}
		return err
	}
	// 只有旧配置可沿用博查。新段残缺或热更新被删除时不能自动切换供应商。
	if Config.AiAgent.ReplySearch.Provider == "" && (v.InConfig("aiagent.reply_search") || wasConfigured) {
		Config.AiAgent.ReplySearch.Provider = "off"
	}
	return nil
}
