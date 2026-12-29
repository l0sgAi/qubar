package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
)

// ReplySession 仅属于一次回复，同轮多个调用也按消息顺序串行执行。不得跨请求缓存。
type ReplySession struct {
	scope                      ReplyScope
	policy                     EffectivePolicy
	tools                      map[domain.ToolName]Tool
	ids                        map[string]bool
	attempted                  map[domain.ToolName]bool
	calls, webCalls, remaining int
	sources                    []ToolSource
}

// NewReplySession 只接受服务端 ResolveReplyPolicy 的结果，忽略外部指定的搜索范围。
func NewReplySession(scope ReplyScope, p EffectivePolicy, tools ...Tool) (*ReplySession, error) {
	if !scope.eligible() || !p.Enabled() || !ValidReplyToolsConfig(p.ReplyToolsConfig, scope.AgentCircleID != nil) ||
		p.MaxSummaryChars <= 0 || p.MaxBodyChars <= 0 || p.MaxMaterialChars <= 0 {
		return nil, errors.New("invalid reply tool scope or policy")
	}
	scope.Scope = p.Scope
	if scope.AgentCircleID != nil {
		id := *scope.AgentCircleID
		scope.AgentCircleID = &id
	}
	s := &ReplySession{scope: scope, policy: p, tools: make(map[domain.ToolName]Tool), ids: make(map[string]bool), attempted: make(map[domain.ToolName]bool), remaining: p.MaxMaterialChars}
	for _, t := range tools {
		if t == nil || !t.Name().Valid() || s.tools[t.Name()] != nil {
			return nil, errors.New("unknown or duplicate reply tool")
		}
		s.tools[t.Name()] = t
	}
	return s, nil
}

func (s *ReplySession) Scope() ReplyScope {
	scope := s.scope
	if scope.AgentCircleID != nil {
		id := *scope.AgentCircleID
		scope.AgentCircleID = &id
	}
	return scope
}
func (s *ReplySession) Policy() EffectivePolicy { return s.policy }
func (s *ReplySession) RemainingChars() int     { return s.remaining }
func (s *ReplySession) Sources() []ToolSource   { return slices.Clone(s.sources) }

func (s *ReplySession) CanReadPost(id uuid.UUID) bool {
	return id != uuid.Nil && (id == s.scope.PostID || slices.ContainsFunc(s.sources, func(src ToolSource) bool { return src.PostID == id }))
}

// Execute 每次尝试都计入总上限。只向模型返回 ToolResult，error 仅供服务端控制流使用。
func (s *ReplySession) Execute(ctx context.Context, call ToolCall) (ToolResult, error) {
	r := ToolResult{CallID: call.ID, Status: ToolLimit}
	if err := ctx.Err(); err != nil {
		r.Status = replyContextStatus(err)
		return r, err
	}
	if s.calls >= s.policy.MaxCalls || s.remaining <= 0 {
		return r, nil
	}
	s.calls++
	if strings.TrimSpace(call.ID) == "" || s.ids[call.ID] {
		r.Status = ToolInvalid
		return r, nil
	}
	s.ids[call.ID] = true
	if !call.Name.Valid() {
		r.Status = ToolInvalid
		return r, nil
	}
	tool := s.tools[call.Name]
	if !s.policy.Allows(call.Name) || tool == nil {
		r.Status = ToolDenied
		return r, nil
	}
	input, ok := decodeToolInput(call, s.policy.MaxQueryChars)
	if !ok {
		r.Status = ToolInvalid
		return r, nil
	}
	if call.Name == domain.ToolGetPost && !s.CanReadPost(input.PostID) {
		// 与查无此帖、已撤回或转私密统一，不向模型区分未授权 ID。
		r.Status = ToolUnavailable
		return r, nil
	}
	if call.Name == domain.ToolWebSearch {
		if s.webCalls >= s.policy.MaxWebCalls {
			return r, nil
		}
		s.webCalls++
	}
	s.attempted[call.Name] = true
	items, status, err := tool.Execute(ctx, s, input)
	r.Status = status
	if ctx.Err() != nil {
		r.Status = replyContextStatus(ctx.Err())
		return r, ctx.Err()
	}
	if status == "" || err != nil && status == ToolOK {
		r.Status = ToolUnavailable
	}
	if err == nil && r.Status == ToolOK {
		r.Materials = s.record(call.Name, input, items)
		if len(r.Materials) == 0 {
			r.Status = ToolEmpty
		}
	}
	return r, err
}

func replyContextStatus(err error) ToolStatus {
	if errors.Is(err, context.DeadlineExceeded) {
		return ToolTimeout
	}
	return ToolCanceled
}

// 按 token 读取一个键值对，拒绝额外字段、大小写变体、重复键及尾随 JSON。
func decodeToolInput(call ToolCall, limit int) (ToolInput, bool) {
	d := json.NewDecoder(bytes.NewReader(call.Args))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') || !utf8.Valid(call.Args) {
		return ToolInput{}, false
	}
	key, err := d.Token()
	var value string
	if err != nil || d.Decode(&value) != nil {
		return ToolInput{}, false
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') {
		return ToolInput{}, false
	}
	if _, err = d.Token(); err != io.EOF {
		return ToolInput{}, false
	}
	if call.Name == domain.ToolGetPost {
		id, err := uuid.Parse(value)
		return ToolInput{PostID: id}, key == "post_id" && len(value) == 36 && err == nil && id != uuid.Nil
	}
	value = strings.TrimSpace(value)
	return ToolInput{Query: value}, key == "query" && value != "" && utf8.RuneCountInString(value) <= limit
}

// record 只登记实际返回的材料。站内同帖共享编号，详情仍按本次文本消耗预算。
func (s *ReplySession) record(name domain.ToolName, in ToolInput, items []ToolSource) []Material {
	var out []Material
	for _, src := range items {
		if len(out) >= s.policy.MaxResults || s.remaining <= 0 {
			break
		}
		var postID string
		if name == domain.ToolWebSearch {
			if src.URL == "" || src.PostID != uuid.Nil {
				continue
			}
		} else {
			if src.PostID == uuid.Nil || src.CircleID == uuid.Nil ||
				s.scope.Scope != domain.ScopeAllPublic && src.CircleID != s.scope.CircleID ||
				name == domain.ToolSiteSearch && src.PostID == s.scope.PostID ||
				name == domain.ToolGetPost && src.PostID != in.PostID {
				continue
			}
			src.URL = ""
			postID = src.PostID.String()
		}
		if strings.TrimSpace(src.Text) == "" {
			continue
		}
		limit := s.policy.MaxSummaryChars
		if name == domain.ToolGetPost {
			limit = s.policy.MaxBodyChars
		}
		// 标题、站点和时间也消耗预算，至少保留一个正文字符。
		left := s.remaining
		clip := func(value string, n int) string {
			r := []rune(value)
			if len(r) > n {
				r = r[:n]
				src.Truncated = true
			}
			left -= len(r)
			return string(r)
		}
		src.Title = clip(src.Title, min(left-1, s.policy.MaxSummaryChars))
		src.Site = clip(src.Site, min(left-1, s.policy.MaxSummaryChars))
		src.PublishedAt = clip(src.PublishedAt, min(left-1, s.policy.MaxSummaryChars))
		src.Text = clip(strings.TrimSpace(src.Text), min(left, limit))
		s.remaining = left
		idx := slices.IndexFunc(s.sources, func(old ToolSource) bool {
			return postID != "" && old.PostID == src.PostID || src.URL != "" && old.URL == src.URL
		})
		if idx < 0 {
			src.Number = len(s.sources) + 1
			s.sources = append(s.sources, src)
		} else {
			src.Number = s.sources[idx].Number
		}
		out = append(out, Material{Number: src.Number, PostID: postID, Title: src.Title, Text: src.Text,
			Site: src.Site, PublishedAt: src.PublishedAt, Truncated: src.Truncated})
		if name == domain.ToolGetPost {
			break
		}
	}
	return out
}
