package domain

import (
	"bytes"
	"encoding/json"
	"errors"
)

const DefaultReplyWebQuota = 3

// ReplyTools 从未配置的字段继承默认值。显式 false 和 0 由解码覆盖默认值。
func (c AutoConfigJSON) ReplyTools() (ReplyToolsConfig, error) {
	raw, ok := c[AutoConfigKeyReplyTools]
	if !ok {
		raw = json.RawMessage(`{}`)
	}
	return ParseReplyTools(raw, DefaultReplyWebQuota)
}

// ParseReplyTools 严格限制对象字段，读写共用。逐键删除已读项，同时拒绝重复键、大小写别名和 null。
// 错误固定，不在错误或日志中带出用户误填的密钥、端点等原始信息。
func ParseReplyTools(raw json.RawMessage, defaultQuota int) (ReplyToolsConfig, error) {
	off := ReplyToolsConfig{Scope: ScopeCurrentCircle}
	cfg := ReplyToolsConfig{SiteSearch: true, WebSearch: true, WebDailyQuota: defaultQuota, Scope: ScopeCurrentCircle}
	invalid := errors.New("invalid reply_tools")
	if !json.Valid(raw) {
		return off, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return off, invalid
	}
	fields := map[string]any{
		"site_search": &cfg.SiteSearch, "get_post": &cfg.GetPost, "web_search": &cfg.WebSearch,
		"scope": &cfg.Scope, "max_calls": &cfg.MaxCalls, "max_results": &cfg.MaxResults,
		"web_daily_quota": &cfg.WebDailyQuota,
	}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		dst := fields[name]
		if err != nil || !ok || dst == nil {
			return off, invalid
		}
		delete(fields, name)
		var value json.RawMessage
		if dec.Decode(&value) != nil || bytes.Equal(value, []byte("null")) || json.Unmarshal(value, dst) != nil {
			return off, invalid
		}
	}
	if cfg.Scope != ScopeCurrentCircle && cfg.Scope != ScopeAllPublic {
		return off, invalid
	}
	return cfg, nil
}
