package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type runAccess struct {
	fakeUserRoleReader
	public bool
}

func (a *runAccess) IsActiveBot(context.Context, uuid.UUID) bool { return true }

func (a *runAccess) IsPublicCircle(context.Context, uuid.UUID) bool { return a.public }

type runModel func(context.Context, LLMRequest, EffectivePolicy, ToolExecutor) (ReplyDraft, Usage, error)

func (f runModel) GenerateWithTools(ctx context.Context, req LLMRequest, p EffectivePolicy, x ToolExecutor) (ReplyDraft, Usage, error) {
	return f(ctx, req, p, x)
}

type runReviewer struct{ revoked bool }

func (v *runReviewer) Recheck(context.Context, ReplyScope, []uuid.UUID) error {
	if v.revoked {
		return errors.New("撤回的敏感材料")
	}
	return nil
}

type runFixture struct {
	*replyFixture
	cfg      conf.AiAgent
	bot      *domain.AiAgent
	post     *PostBrief
	roles    *fakeCircleRoles
	access   *runAccess
	detail   *contractTool
	reviewer *runReviewer
}

func newRunFixture(t *testing.T, model ReplyModel) *runFixture {
	t.Helper()
	f := &runFixture{replyFixture: newReplyFixture(), roles: newFakeCircleRoles(), access: &runAccess{public: true, fakeUserRoleReader: fakeUserRoleReader{role: roleAdmin, ok: true}},
		post: &PostBrief{ID: postInCircleA, Status: 1, Title: "公开问题", CircleID: circleAID, AuthorID: memberID}, reviewer: &runReviewer{}}
	f.cfg.ReplyTools = conf.AiAgentReplyTools{Enabled: true, AllowedTools: []string{"get_post"}}
	f.bot = seedManualCircleBot(f.repo)
	f.bot.AutoConfig = domain.AutoConfigJSON{domain.AutoConfigKeyReplyTools: json.RawMessage(`{"get_post":true}`)}
	f.detail = &contractTool{name: domain.ToolGetPost, items: []ToolSource{{PostID: f.post.ID, CircleID: f.post.CircleID, Title: "原帖", Text: "正文"}}}
	f.svc.SetCircleRoleReader(f.roles)
	f.svc.SetRoleReader(&fakeUserRoleReader{role: roleAdmin, ok: true})
	f.svc.SetPostReader(&fakePostReader{post: f.post})
	f.svc.SetReplyTools(ReplyToolDeps{Config: func() conf.AiAgent { return f.cfg }, Access: f.access, Model: model,
		Detail: f.detail, Reviewer: f.reviewer, Finalizer: NewReplyFinalizer(f.reviewer)})
	return f
}

func (f *runFixture) manual(ctx context.Context) (uuid.UUID, error) {
	if f.bot.CircleID == nil {
		return f.svc.ManualReply(ctx, adminID, f.bot.ID, f.post.ID)
	}
	return f.svc.CircleManualReply(ctx, ownerID, f.bot.ID, f.post.ID)
}

func TestReplyToolsRevocation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		revoke func(*runFixture)
	}{
		{"平台关停", func(f *runFixture) { f.cfg.ReplyTools.Enabled = false }},
		{"机器人关停", func(f *runFixture) { f.bot.Status = domain.AgentStatusDisabled }},
		{"机器人撤销详情", func(f *runFixture) { f.bot.AutoConfig = nil }},
		{"更换模型端点", func(f *runFixture) { f.bot.BaseURL = "https://changed.invalid" }},
		{"模式变更", func(f *runFixture) { f.bot.TriggerMode = domain.TriggerModeKeyword }},
		{"转私密", func(f *runFixture) { f.access.public = false }},
		{"换圈", func(f *runFixture) { f.post.CircleID = circleBID }},
		{"材料撤回", func(f *runFixture) { f.reviewer.revoked = true }},
		{"锁帖", func(f *runFixture) { f.post.IsLock = 1 }},
		{"下架", func(f *runFixture) { f.post.Status = 0 }},
		{"圈主失权", func(f *runFixture) { delete(f.roles.members[circleAID], ownerID) }},
		{"超管失权", func(f *runFixture) { f.access.role = 0 }},
	} {
		for _, before := range []bool{true, false} {
			t.Run(tc.name+map[bool]string{true: "/调用前", false: "/发布前"}[before], func(t *testing.T) {
				var f *runFixture
				f = newRunFixture(t, runModel(func(ctx context.Context, req LLMRequest, _ EffectivePolicy, x ToolExecutor) (ReplyDraft, Usage, error) {
					if before {
						tc.revoke(f)
					}
					_, id, ok := strings.Cut(req.SystemPrompt, "trigger_post_id=")
					if !ok || id != postInCircleA.String() || strings.Contains(req.SystemPrompt, ownerID.String()) {
						t.Fatal("触发帖受信字段异常")
					}
					result, _ := x.Execute(ctx, ToolCall{ID: "call1", Name: domain.ToolGetPost, Args: json.RawMessage(`{"post_id":"` + id + `"}`)})
					if before && (result.Status != ToolDenied || ctx.Err() == nil || len(result.Materials) != 0) {
						t.Fatal("失权后仍继续提供资料")
					}
					if !before {
						if result.Status != ToolOK {
							t.Fatal(result.Status)
						}
						tc.revoke(f)
					}
					return ReplyDraft{Content: "根据原帖", UsedSources: []int{1}}, Usage{PromptTokens: 31, CompletionTokens: 7}, nil
				}))
				if tc.name == "超管失权" {
					f.bot.CircleID = nil
				}
				id, err := f.manual(t.Context())
				if !IsLLMCallErr(err) || id != uuid.Nil || f.comments.callCount() != 0 || f.llm.calls.Load() != 0 || len(f.logRepo.created) != 1 {
					t.Fatalf("撤权后未安全结束：%v", err)
				}
				row := f.logRepo.created[0]
				if row.Status != domain.ReplyStatusFailed || row.PromptTokens != 31 || row.CompletionTokens != 7 || f.detail.calls != map[bool]int{true: 0, false: 1}[before && tc.name != "材料撤回"] {
					t.Fatalf("调用或用量错误：%+v", row)
				}
			})
		}
	}
}

func TestReplyToolsOriginalPath(t *testing.T) {
	for _, name := range []string{"平台关闭", "单机关闭", "未授权", "私密或未知", "关键词", "定时", "小时上限", "间隔", "越圈事件"} {
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t, runModel(func(context.Context, LLMRequest, EffectivePolicy, ToolExecutor) (ReplyDraft, Usage, error) {
				t.Fatal("不应进入工具模型")
				return ReplyDraft{}, Usage{}, nil
			}))
			run := &replyRun{source: domain.TriggerSourceManual, operatorID: ownerID}
			var want error
			switch name {
			case "平台关闭":
				f.cfg.ReplyTools.Enabled = false
			case "单机关闭":
				f.bot.AutoConfig = nil
			case "未授权":
				f.cfg.ReplyTools.AllowedTools = nil
			case "私密或未知":
				f.access.public = false
				want = errPostNotReplyable
			case "关键词":
				run.source = domain.TriggerSourceKeyword
				run.trigger = &CommentEvent{CommentID: memberID, UserID: ownerID, PostID: f.post.ID, PostCircleID: circleAID, Content: "关键词评论"}
				f.access.public = false
				want = errPostNotReplyable
			case "定时":
				run.source = domain.TriggerSourceAuto
			case "小时上限":
				f.logRepo.count = 30
				want = errRateLimited
			case "间隔":
				f.logRepo.last = &domain.ReplyLog{CreateTime: time.Now()}
				want = errRateLimited
			case "越圈事件":
				run.source = domain.TriggerSourceMention
				f.post.CircleID = circleBID
				want = errPostNotReplyable
			}
			svc := f.svc.(*replyServiceImpl)
			_, err := svc.executeReply(t.Context(), f.bot, f.post.ID, run)
			if !errors.Is(err, want) || f.detail.calls != 0 || f.llm.calls.Load() != map[bool]int64{true: 1, false: 0}[want == nil] {
				t.Fatalf("原路径不符：%v", err)
			}
		})
	}
}

func TestReplyToolLogsAndCancellation(t *testing.T) {
	const sensitive = "secret-request-material"
	core, events := observer.New(zap.InfoLevel)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := newRunFixture(t, runModel(func(ctx context.Context, _ LLMRequest, _ EffectivePolicy, _ ToolExecutor) (ReplyDraft, Usage, error) {
		cancel()
		<-ctx.Done()
		return ReplyDraft{}, Usage{PromptTokens: 17, CompletionTokens: 2, Fallback: sensitive, Calls: []ToolUsage{{Name: sensitive, Status: sensitive}}}, errors.New(sensitive)
	}))
	_, err := f.manual(ctx)
	if !IsLLMCallErr(err) || strings.Contains(err.Error(), sensitive) || len(f.logRepo.created) != 1 || f.comments.callCount() != 0 || f.llm.calls.Load() != 0 {
		t.Fatal("取消后重试或泄露")
	}
	row := f.logRepo.created[0]
	if row.ErrorMsg != "reply tools: canceled" || row.PromptTokens != 17 || row.CompletionTokens != 2 {
		t.Fatalf("日志异常：%+v", row)
	}
	r := &replyToolRun{agent: f.bot, post: f.post, usage: Usage{Fallback: sensitive, Calls: []ToolUsage{{Name: sensitive, Status: sensitive}}}}
	r.logTo(zap.New(core), time.Now(), ToolCanceled)
	got := events.All()
	if len(got) != 2 || got[0].ContextMap()["tool"] != "" || got[0].ContextMap()["status"] != "invalid" || got[1].ContextMap()["fallback"] != "invalid" {
		t.Fatal("日志包含模型提供的字段")
	}
}
