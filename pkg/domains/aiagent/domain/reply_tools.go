package domain

// ToolName 仅允许内置只读工具。
type ToolName string

const (
	ToolSiteSearch ToolName = "site_search"
	ToolGetPost    ToolName = "get_post"
	ToolWebSearch  ToolName = "web_search"
)

func (n ToolName) Valid() bool {
	return n == ToolSiteSearch || n == ToolGetPost || n == ToolWebSearch
}

type SearchScope string

const (
	ScopeCurrentCircle SearchScope = "current_circle"
	ScopeAllPublic     SearchScope = "all_public"
)

// ReplyToolsConfig 对应 auto_config.reply_tools。零值关闭所有工具。
type ReplyToolsConfig struct {
	SiteSearch    bool        `json:"site_search"`
	GetPost       bool        `json:"get_post"`
	WebSearch     bool        `json:"web_search"`
	Scope         SearchScope `json:"scope"`
	MaxResults    int         `json:"max_results"`
	MaxCalls      int         `json:"max_calls"`
	WebDailyQuota int         `json:"web_daily_quota"`
}
