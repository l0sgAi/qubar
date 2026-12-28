//go:build integration

package infrastructure

import (
	"time"

	agentapp "interestBar/pkg/domains/aiagent/application"
)

// NewIsolatedReplyWebTool 仅在跨包集成测试中替换账本键，沿用真实的额度判断、扣费和博查适配器。
func NewIsolatedReplyWebTool(search agentapp.ReplySearchConfig, title, key string) (agentapp.Tool, bool) {
	tool, ready := NewWebSearchTool(search, title)
	if !ready || key == "" {
		return nil, false
	}
	q := replyWebQuota{now: time.Now, key: func(string) string { return key }}
	tool.(*webSearchTool).consume = q.consume
	return tool, true
}
