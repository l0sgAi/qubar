package application

import (
	"context"
	"time"

	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// ReplyToolAccess 只读权威数据，不能依赖角色、私密圈集合缓存或系统评论身份。
type ReplyToolAccess interface {
	RoleReader
	IsPublicCircle(context.Context, uuid.UUID) bool
	IsActiveBot(context.Context, uuid.UUID) bool
}

// ReplyToolDeps 在装配根注入。配置随请求重读，联网适配器仅在本次回复内使用。
type ReplyToolDeps struct {
	Config       func() conf.AiAgent
	Access       ReplyToolAccess
	Comments     ReplyThreadReader
	Model        ReplyModel
	Site, Detail Tool
	Web          func(ReplySearchConfig) (Tool, bool)
	Reviewer     SourceReviewer
	Finalizer    ReplyFinalizer
}

func (s *replyServiceImpl) SetReplyTools(d ReplyToolDeps) { s.tools = d }

// replyToolRun 记录一次已授权回复的边界。权限变化后即使模型继续作答，也不再发布。
type replyToolRun struct {
	s        *replyServiceImpl
	run      *replyRun
	agent    *domain.AiAgent
	post     *PostBrief
	session  *ReplySession
	search   ReplySearchConfig
	deadline time.Time
	cancel   context.CancelFunc
	revoked  bool
	usage    Usage
}

// 公开目标未开通工具时沿用普通生成；授权检查失败不得回退。
func (s *replyServiceImpl) prepareTools(ctx context.Context, a *domain.AiAgent, post *PostBrief, run *replyRun, start time.Time) (*replyToolRun, error) {
	d := s.tools
	if run.source == domain.TriggerSourceAuto || run.source == domain.TriggerSourceKeyword && run.trigger == nil ||
		d.Config == nil || d.Access == nil || d.Model == nil || d.Finalizer == nil || d.Reviewer == nil || post.CircleID == uuid.Nil {
		return nil, nil
	}
	cfg := d.Config()
	if !cfg.ReplyTools.Enabled {
		return nil, nil
	}
	saved, err := a.AutoConfig.ReplyTools()
	limits := resolveReplyToolSettings(cfg.ReplyTools, saved, a.CircleID != nil, true)
	if err != nil || !limits.Enabled() {
		return nil, nil
	}
	// 从进入执行链计时。权限查询与后续生成共享截止时间，超时不能另起一轮普通生成。
	deadline := start.Add(min(replyTimeout(), time.Duration(limits.TimeoutSec)*time.Second))
	check, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if !d.Access.IsPublicCircle(check, post.CircleID) || check.Err() != nil {
		return nil, errPostNotReplyable
	}
	scope := ReplyScope{AgentID: a.ID, AgentCircleID: a.CircleID, PostID: post.ID, CircleID: post.CircleID, Trigger: run.source, Public: true}
	if run.trigger != nil {
		if !s.threadVisible(check, a, post, run) {
			return nil, errPostNotReplyable
		}
		scope.CommentID = run.trigger.CommentID
	}
	var web Tool
	var ready bool
	search := ResolveReplySearch(cfg)
	if d.Web != nil && limits.WebSearch && search.Provider != "" {
		web, ready = d.Web(search)
	}
	p := ResolveReplyPolicy(cfg.ReplyTools, saved, scope, ready && web != nil)
	if !p.Enabled() {
		return nil, nil
	}
	var tools []Tool
	for _, t := range []Tool{d.Site, d.Detail, web} {
		if t != nil && p.Allows(t.Name()) {
			tools = append(tools, t)
		}
	}
	session, err := NewReplySession(scope, p, tools...)
	if err != nil {
		return nil, nil
	}
	return &replyToolRun{s: s, run: run, agent: a, post: post, session: session, search: search, deadline: deadline}, nil
}

// 无工具、直接澄清、查询已关闭的入口也要检查机器人、发起人、目标与最新权限。
func (s *replyServiceImpl) authorizedReply(ctx context.Context, initial *domain.AiAgent, post *PostBrief, run *replyRun) *domain.AiAgent {
	access := s.tools.Access
	if access == nil || post.CircleID == uuid.Nil || ctx.Err() != nil {
		return nil
	}
	// 定时回复不使用工具，也不得向分类器或普通模型提供私密内容。
	if run.source == domain.TriggerSourceAuto {
		current, err := s.postReader.GetPostBrief(ctx, post.ID)
		if err != nil || current == nil || *current != *post || !access.IsPublicCircle(ctx, post.CircleID) {
			return nil
		}
		if e := run.trigger; e != nil {
			if s.tools.Comments == nil || e.PostID != post.ID || e.PostCircleID != post.CircleID {
				return nil
			}
			if _, ok := s.tools.Comments.ReadThread(ctx, *e); !ok {
				return nil
			}
		}
		return initial
	}
	if run.operatorID == uuid.Nil {
		return nil
	}
	a, err := s.agentRepo.GetByID(ctx, initial.ID)
	if err != nil || a == nil || a.ID != initial.ID || a.Status != domain.AgentStatusEnabled || a.Deleted != 0 ||
		a.LinkedUserID != initial.LinkedUserID || (a.CircleID == nil) != (initial.CircleID == nil) ||
		!agentInScope(a, post.CircleID) || !a.UpdateTime.Equal(initial.UpdateTime) ||
		a.APIProtocol != initial.APIProtocol || a.BaseURL != initial.BaseURL || a.Model != initial.Model || a.APIKeyEnc != initial.APIKeyEnc ||
		!access.IsActiveBot(ctx, a.LinkedUserID) {
		return nil
	}
	role, ok, err := access.GetUserRole(ctx, run.operatorID)
	if err != nil || !ok || role != 0 && role != roleAdmin {
		return nil
	}
	switch {
	case run.source == domain.TriggerSourceManual:
		if a.TriggerMode != domain.TriggerModeManual || a.CircleID == nil && role != roleAdmin ||
			a.CircleID != nil && s.requireCircleOwnerForReply(ctx, *a.CircleID, run.operatorID) != nil {
			return nil
		}
	case run.trigger != nil:
		if !s.threadVisible(ctx, a, post, run) {
			return nil
		}
	case post.AuthorID != run.operatorID || a.LinkedUserID == post.AuthorID:
		return nil
	}
	latest, err := s.postReader.GetPostBrief(ctx, post.ID)
	if err != nil || latest == nil || *latest != *post || latest.Status != 1 || latest.IsLock != 0 ||
		!access.IsPublicCircle(ctx, post.CircleID) {
		return nil
	}
	return a
}

func (r *replyToolRun) authorized(ctx context.Context) bool {
	if r.revoked || ctx.Err() != nil {
		return false
	}
	d, scope, p := r.s.tools, r.session.Scope(), r.session.Policy()
	a := r.s.authorizedReply(ctx, r.agent, r.post, r.run)
	if a == nil {
		return false
	}
	cfg := d.Config()
	saved, err := a.AutoConfig.ReplyTools()
	return err == nil && ctx.Err() == nil && cfg.AllowPrivateBaseURL == r.search.AllowPrivate &&
		(!p.WebSearch || ResolveReplySearch(cfg) == r.search) && ResolveReplyPolicy(cfg.ReplyTools, saved, scope, p.WebSearch) == p
}

// 调用前阻止越权读取、扣费或外发，回填前再核验所有已读站内材料，包括模型没有引用的帖子。
func (r *replyToolRun) Execute(ctx context.Context, call ToolCall) (ToolResult, error) {
	if r.authorized(ctx) && r.sourcesVisible(ctx) {
		res, err := r.session.Execute(ctx, call)
		if r.authorized(ctx) && r.sourcesVisible(ctx) {
			return res, err
		}
	}
	if ctx.Err() != nil {
		return ToolResult{CallID: call.ID, Status: replyContextStatus(ctx.Err())}, ctx.Err()
	}
	r.revoked = true
	r.cancel()
	return ToolResult{CallID: call.ID, Status: ToolDenied}, context.Canceled
}

func (r *replyToolRun) sourcesVisible(ctx context.Context) bool {
	var ids []uuid.UUID
	for _, src := range r.session.Sources() {
		if src.PostID != uuid.Nil {
			ids = append(ids, src.PostID)
		}
	}
	return len(ids) == 0 || r.s.tools.Reviewer.Recheck(ctx, r.session.Scope(), ids) == nil
}

func (r *replyToolRun) generate(ctx context.Context, req LLMRequest) (string, ToolStatus) {
	if !r.authorized(ctx) {
		return "", ToolDenied
	}
	// 模型每轮都会重放历史；上轮结束后若有转私密或撤回，不能再传出。
	req.BeforeRound = func(ctx context.Context) bool {
		if r.authorized(ctx) && r.sourcesVisible(ctx) {
			return true
		}
		r.revoked = ctx.Err() == nil
		return false
	}
	if r.session.Policy().GetPost {
		req.SystemPrompt += "\n以下是服务端提供的当前帖标识，仅供 get_post 使用。\ntrigger_post_id=" + r.post.ID.String()
	}
	draft, usage, err := r.s.tools.Model.GenerateWithTools(ctx, req, r.session.Policy(), r)
	r.usage = usage
	if r.revoked {
		r.usage.Fallback = ToolDenied
		return "", ToolDenied
	}
	if ctx.Err() != nil || err != nil {
		return "", ToolUnavailable
	}
	// 生成网页链接前会校验来源域名。若模型生成期间撤销联网授权，连这一步也不再执行。
	if r.session.Policy().WebSearch && !r.authorized(ctx) {
		return "", ToolDenied
	}
	if len(r.session.Sources()) == 0 && draft.UsedSources == nil && r.usage.Fallback != "" && r.usage.Fallback != ToolUnsupported {
		if !r.authorized(ctx) {
			return "", ToolDenied
		}
		return replyLimitation(r.usage.Fallback), ToolOK
	}
	content, err := r.s.tools.Finalizer.Finalize(ctx, r.session, draft)
	if err != nil {
		return "", ToolBadResponse
	}
	if !r.authorized(ctx) {
		return "", ToolDenied
	}
	return content, ToolOK
}

// 日志只接受固定枚举，模型提供的未知工具名、调用 ID、原始参数及错误一律不透传。
func safeToolStatus(s ToolStatus) string {
	switch s {
	case "", ToolOK, ToolEmpty, ToolInvalid, ToolDenied, ToolLimit, ToolRateLimited, ToolQuota, ToolTimeout, ToolCanceled, ToolUnavailable, ToolBadResponse, ToolUnsupported:
		return string(s)
	default:
		return string(ToolInvalid)
	}
}

func (r *replyToolRun) logTo(base *zap.Logger, start time.Time, status ToolStatus) {
	log := base.With(zap.String("agent_id", r.agent.ID.String()), zap.String("post_id", r.post.ID.String()))
	for i, call := range r.usage.Calls {
		name := call.Name
		if !name.Valid() {
			name = ""
		}
		log.Info("agent reply tool", zap.String("tool", string(name)), zap.Int("attempt", i+1),
			zap.String("status", safeToolStatus(call.Status)), zap.Int64("duration_ms", call.Duration.Milliseconds()))
	}
	log.Info("agent reply session", zap.String("status", safeToolStatus(status)), zap.String("fallback", safeToolStatus(r.usage.Fallback)),
		zap.Int("calls", len(r.usage.Calls)), zap.Int("rounds", r.usage.Rounds), zap.Int64("duration_ms", time.Since(start).Milliseconds()),
		zap.Int("prompt_tokens", r.usage.PromptTokens), zap.Int("completion_tokens", r.usage.CompletionTokens))
}

// 不能将失败后的自由文本当作查证结果。只发布与本轮实际状态对应的说明。
func replyLimitation(status ToolStatus) string {
	switch status {
	case ToolQuota:
		return "今天的联网额度已用完，暂时无法核实。"
	case ToolRateLimited:
		return "搜索服务限流，请稍后再试，暂时无法核实。"
	case ToolTimeout:
		return "搜索服务超时，暂时无法核实。"
	case ToolEmpty:
		return "没有找到可用的公开资料，暂时无法核实。"
	case ToolUnsupported:
		return "当前模型不支持工具调用，无法检索核实。"
	case ToolDenied, ToolInvalid:
		return "这次没能查到可靠资料。可以补充想了解的时间或具体对象吗？"
	case ToolLimit:
		return "现有资料还不足以核实，可以稍后再试。"
	default:
		return "检索服务暂不可用，无法核实。"
	}
}
