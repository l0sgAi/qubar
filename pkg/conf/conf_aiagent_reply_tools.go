package conf

// AiAgentReplyTools 回复工具平台限制。与自动发帖分开授权、计费，供应商由 AiAgentReplySearch 选择。
// 开关、白名单与日额度默认关闭。其他上限的有效范围见 docs/agent-reply-tools-design.md。
type AiAgentReplyTools struct {
	Enabled            bool     `mapstructure:"enabled" json:"enabled" yaml:"enabled"`
	AllowedTools       []string `mapstructure:"allowed_tools" json:"allowed_tools" yaml:"allowed_tools"`
	WebEnabled         bool     `mapstructure:"web_enabled" json:"web_enabled" yaml:"web_enabled"`
	MaxCalls           int      `mapstructure:"max_calls" json:"max_calls" yaml:"max_calls"`
	MaxWebCalls        int      `mapstructure:"max_web_calls" json:"max_web_calls" yaml:"max_web_calls"`
	MaxResults         int      `mapstructure:"max_results" json:"max_results" yaml:"max_results"`
	MaxRounds          int      `mapstructure:"max_rounds" json:"max_rounds" yaml:"max_rounds"`
	TimeoutSec         int      `mapstructure:"timeout_sec" json:"timeout_sec" yaml:"timeout_sec"`
	MaxQueryChars      int      `mapstructure:"max_query_chars" json:"max_query_chars" yaml:"max_query_chars"`
	MaxSummaryChars    int      `mapstructure:"max_summary_chars" json:"max_summary_chars" yaml:"max_summary_chars"`
	MaxBodyChars       int      `mapstructure:"max_body_chars" json:"max_body_chars" yaml:"max_body_chars"`
	MaxMaterialChars   int      `mapstructure:"max_material_chars" json:"max_material_chars" yaml:"max_material_chars"`
	WebDailyQuota      int      `mapstructure:"web_daily_quota" json:"web_daily_quota" yaml:"web_daily_quota"`
	AgentWebDailyQuota int      `mapstructure:"agent_web_daily_quota" json:"agent_web_daily_quota" yaml:"agent_web_daily_quota"`
	WebFreshnessHours  int      `mapstructure:"web_freshness_hours" json:"web_freshness_hours" yaml:"web_freshness_hours"`
}
