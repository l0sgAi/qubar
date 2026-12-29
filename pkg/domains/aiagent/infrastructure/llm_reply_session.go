package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	agentapp "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"

	"github.com/cloudwego/eino/schema"
)

// 限制整段对话（含提示、历史调用、工具结果、当前输出）的序列化字节数。
// 材料另由 ReplySession 按平台的字符预算裁剪，不能为了塞进上下文截断协议消息。
const maxReplyContext = 128 << 10

var (
	errReplyBudget = errors.New("reply model budget exceeded")
	linkInMaterial = regexp.MustCompile(`(?i)(?:https?://|www\.)[^\s]+`)
	callIDPattern  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
)

type modelConversation struct {
	policy                                    agentapp.EffectivePolicy
	executor                                  agentapp.ToolExecutor
	history                                   []*schema.Message
	ids                                       map[string]bool
	hasMaterials, webAttempted, siteAttempted bool
	usage                                     agentapp.Usage
}

func (l *llmEino) GenerateWithTools(ctx context.Context, req agentapp.LLMRequest, p agentapp.EffectivePolicy, executor agentapp.ToolExecutor) (agentapp.ReplyDraft, agentapp.Usage, error) {
	start := time.Now()
	if !p.Enabled() || executor == nil || p.TimeoutSec <= 0 || p.TimeoutSec > 30 || p.MaxRounds <= 0 || p.MaxRounds > 4 ||
		p.MaxCalls <= 0 || p.MaxCalls > 3 || p.WebSearch && p.MaxWebCalls != 1 {
		return agentapp.ReplyDraft{}, agentapp.Usage{}, errReplyBudget
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutSec)*time.Second)
	defer cancel()
	c := modelConversation{policy: p, executor: executor, ids: make(map[string]bool),
		history: []*schema.Message{schema.SystemMessage(req.SystemPrompt + replyInstructions), schema.UserMessage(req.UserPrompt)}}
	draft, err := c.run(ctx, l, req)
	c.usage.Duration = time.Since(start)
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			c.usage.Fallback = agentapp.ToolTimeout
		} else {
			c.usage.Fallback = agentapp.ToolCanceled
		}
		return agentapp.ReplyDraft{}, c.usage, ctx.Err()
	}
	switch {
	case errors.Is(err, errToolsUnsupported):
		c.usage.Fallback = agentapp.ToolUnsupported
	case errors.Is(err, errReplyModel):
		c.usage.Fallback = agentapp.ToolUnavailable
	case errors.Is(err, errReplyBudget):
		c.usage.Fallback = agentapp.ToolLimit
	case errors.Is(err, errInvalidReply) && c.usage.Fallback == "":
		c.usage.Fallback = agentapp.ToolBadResponse
	}
	return draft, c.usage, err
}

func (c *modelConversation) tools() []*schema.ToolInfo {
	// 预留最后一轮只生成正文。耗尽总次数后即使还有轮数也只收尾一次。
	if c.usage.Rounds+1 >= c.policy.MaxRounds || len(c.usage.Calls) >= c.policy.MaxCalls || c.usage.Fallback == agentapp.ToolUnsupported {
		return nil
	}
	var tools []*schema.ToolInfo
	for _, name := range []domain.ToolName{domain.ToolSiteSearch, domain.ToolGetPost, domain.ToolWebSearch} {
		if c.policy.Allows(name) && (name != domain.ToolWebSearch || !c.webAttempted) {
			tools = append(tools, toolSchema(name))
		}
	}
	return tools
}

func withinContext(messages []*schema.Message) bool {
	data, err := json.Marshal(messages)
	return err == nil && len(data) <= maxReplyContext
}

func (c *modelConversation) run(ctx context.Context, l *llmEino, req agentapp.LLMRequest) (agentapp.ReplyDraft, error) {
	var empty agentapp.ReplyDraft
	for c.usage.Rounds < c.policy.MaxRounds {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		if !withinContext(c.history) {
			return empty, errReplyBudget
		}
		tools := c.tools()
		c.usage.Rounds++
		msg, err := l.replyRound(ctx, req, c.history, tools)
		if errors.Is(err, errToolsUnsupported) && c.usage.Rounds == 1 && len(tools) > 0 {
			// 仅首次明确拒绝工具时，用原提示和参数普通生成一次，不重放历史。
			c.usage.Fallback = agentapp.ToolUnsupported
			c.history[0] = schema.SystemMessage(req.SystemPrompt)
			continue
		}
		if err != nil {
			return empty, err
		}
		result := llmResult(msg)
		c.usage.PromptTokens += result.PromptTokens
		c.usage.CompletionTokens += result.CompletionTokens
		if msg.ResponseMeta != nil && (msg.ResponseMeta.FinishReason == "length" || msg.ResponseMeta.FinishReason == "max_tokens") {
			return empty, errInvalidReply
		}
		if !withinContext(append(c.history, msg)) {
			return empty, errReplyBudget
		}
		if c.usage.Rounds == 1 && req.RequiredWebQuery != "" && c.policy.WebSearch && len(tools) > 0 {
			msg.ToolCalls = prioritizeWeb(msg.ToolCalls, req.RequiredWebQuery)
		}
		if req.RequiredSiteQuery != "" && c.policy.SiteSearch && len(tools) > 0 && !c.siteAttempted && !containsTool(msg.ToolCalls, domain.ToolSiteSearch) &&
			(len(msg.ToolCalls) == 0 || c.webAttempted || req.RequiredWebQuery == "") {
			msg.ToolCalls = append(msg.ToolCalls, searchCall(domain.ToolSiteSearch, minimalSiteTerms(req.RequiredSiteQuery)))
		}
		if len(msg.ToolCalls) == 0 {
			if !c.hasMaterials && len(c.usage.Calls) > 0 {
				// 没有任何依据时，不能原样发表模型声称已检索的回答。
				return agentapp.ReplyDraft{Content: "未找到可核实的资料。"}, nil
			}
			return decodeReply(result.Content, c.hasMaterials)
		}
		if len(tools) == 0 {
			return empty, errReplyBudget
		}
		if err := c.dispatch(ctx, msg.ToolCalls, req.APIKey); err != nil {
			return empty, err
		}
	}
	return empty, errReplyBudget
}

// 用户明确要求联网时，优先执行模型选出的联网请求。未选择时补一次服务端
// 短词请求。统一经 dispatch 和会话校验，不另建重试或额度通道。
func prioritizeWeb(calls []schema.ToolCall, question string) []schema.ToolCall {
	web := slices.IndexFunc(calls, func(c schema.ToolCall) bool { return c.Function.Name == string(domain.ToolWebSearch) })
	if web >= 0 {
		c := calls[web]
		copy(calls[1:web+1], calls[:web])
		calls[0] = c
		return calls
	}
	return append([]schema.ToolCall{searchCall(domain.ToolWebSearch, minimalQuestionTerms(question))}, calls...)
}

func containsTool(calls []schema.ToolCall, name domain.ToolName) bool {
	return slices.ContainsFunc(calls, func(call schema.ToolCall) bool { return call.Function.Name == string(name) })
}

var siteLead = regexp.MustCompile(`^(?:请|只|仅|在|本圈|本站|站内|当前圈|找|搜|查|一下|检索|搜索|帮我| )+`)

func minimalSiteTerms(question string) string {
	text, _, _ := strings.Cut(question, "，")
	return strings.Trim(siteLead.ReplaceAllString(text, ""), " 。？?！!")
}

func searchCall(name domain.ToolName, query string) schema.ToolCall {
	args, _ := json.Marshal(map[string]string{"query": query})
	call := schema.ToolCall{ID: "required_" + string(name), Type: "function"}
	call.Function.Name = string(name)
	call.Function.Arguments = string(args)
	return call
}

// 同轮请求按序交给 ReplySession 验参、核权、计次和登记来源。只重建调用部分，
// 不重放夹带的正文、隐藏推理和厂商扩展。每个结果紧跟同一条助手消息，按 ID 配对。
func (c *modelConversation) dispatch(ctx context.Context, calls []schema.ToolCall, key string) error {
	c.history = append(c.history, schema.AssistantMessage("", calls))
	for i, tc := range calls {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := domain.ToolName(tc.Function.Name)
		if !callIDPattern.MatchString(tc.ID) || c.ids[tc.ID] || tc.Type != "" && tc.Type != "function" {
			// ID 非法或重复时无法安全关联整轮结果，停止而不带着残缺历史继续生成。
			c.record(name, agentapp.ToolInvalid, 0)
			return errInvalidReply
		}
		c.ids[tc.ID] = true
		if !name.Valid() {
			calls[i].Function.Name = "invalid_tool"
		}
		start := time.Now()
		r := agentapp.ToolResult{CallID: tc.ID, Status: agentapp.ToolLimit}
		switch {
		case len(c.usage.Calls) >= c.policy.MaxCalls || name == domain.ToolWebSearch && c.webAttempted:
		case !name.Valid():
			r.Status = agentapp.ToolInvalid
		case !c.policy.Allows(name):
			r.Status = agentapp.ToolDenied
		default:
			c.webAttempted = c.webAttempted || name == domain.ToolWebSearch
			c.siteAttempted = c.siteAttempted || name == domain.ToolSiteSearch
			var err error
			r, err = c.executor.Execute(ctx, agentapp.ToolCall{ID: tc.ID, Name: name, Args: json.RawMessage(tc.Function.Arguments)})
			if r.CallID != tc.ID || !safeStatus(r.Status) || err != nil && r.Status == agentapp.ToolOK {
				r = agentapp.ToolResult{CallID: tc.ID, Status: agentapp.ToolUnavailable}
			}
		}
		c.record(name, r.Status, time.Since(start))
		if r.Status == agentapp.ToolRateLimited {
			r.Status = agentapp.ToolUnavailable // 日志区分上游限流，模型仍沿用原降级契约。
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.Status != agentapp.ToolOK {
			r.Materials = nil
			calls[i].Function.Arguments = "{}"
		} else if len(r.Materials) > 0 {
			c.hasMaterials = true
			for j := range r.Materials {
				m := &r.Materials[j]
				for _, field := range []*string{&m.Title, &m.Text, &m.Site, &m.PublishedAt} {
					*field = linkInMaterial.ReplaceAllString(*field, "[链接已移除]")
					if key != "" {
						*field = strings.ReplaceAll(*field, key, "[已隐藏]")
					}
				}
			}
		}
		payload, err := json.Marshal(r)
		if err != nil {
			return errInvalidReply
		}
		c.history = append(c.history, schema.ToolMessage(string(payload), tc.ID))
	}
	return nil
}

func (c *modelConversation) record(name domain.ToolName, status agentapp.ToolStatus, elapsed time.Duration) {
	if !name.Valid() {
		name = ""
	}
	c.usage.Calls = append(c.usage.Calls, agentapp.ToolUsage{Name: name, Status: status, Duration: elapsed})
	if status != agentapp.ToolOK {
		c.usage.Fallback = status
	}
}

// 只允许公共契约中的状态进入历史和用量，避免适配器错把内部错误作为状态返回。
func safeStatus(status agentapp.ToolStatus) bool {
	switch status {
	case agentapp.ToolOK, agentapp.ToolEmpty, agentapp.ToolInvalid, agentapp.ToolDenied,
		agentapp.ToolLimit, agentapp.ToolRateLimited, agentapp.ToolQuota, agentapp.ToolTimeout, agentapp.ToolCanceled,
		agentapp.ToolUnavailable, agentapp.ToolBadResponse, agentapp.ToolUnsupported:
		return true
	}
	return false
}
