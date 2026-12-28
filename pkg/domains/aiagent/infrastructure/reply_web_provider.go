package infrastructure

import (
	agentapp "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
)

// 只装配已经通过共享配置检查的单一供应商，构造失败时禁止回落。
func newReplyWebSource(cfg agentapp.ReplySearchConfig) domain.ReplyWebSearch {
	switch cfg.Provider {
	case agentapp.ReplySearchBocha:
		if b := newReplyBocha(cfg); b != nil {
			return b
		}
	case agentapp.ReplySearchPerplexity:
		return newReplyPerplexity(cfg)
	}
	return nil
}
