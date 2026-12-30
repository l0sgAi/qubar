//go:build integration

package composition

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agentapp "interestBar/pkg/domains/aiagent/application"
	agentdomain "interestBar/pkg/domains/aiagent/domain"
	agentinfra "interestBar/pkg/domains/aiagent/infrastructure"
	circleapp "interestBar/pkg/domains/circle/application"
	circledomain "interestBar/pkg/domains/circle/domain"
	circleinfra "interestBar/pkg/domains/circle/infrastructure"
	commentdomain "interestBar/pkg/domains/comment/domain"
	postdomain "interestBar/pkg/domains/post/domain"
	postinfra "interestBar/pkg/domains/post/infrastructure"
	userinfra "interestBar/pkg/domains/user/infrastructure"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// 普通路径只能看到原有标题和摘要。检查意外附带的工具字段及额外材料。
type replyPlainModel struct {
	t     *testing.T
	calls atomic.Int64
}

func (m *replyPlainModel) Generate(_ context.Context, req agentapp.LLMRequest) (*agentapp.LLMResult, error) {
	m.calls.Add(1)
	prompt := req.SystemPrompt + "\n" + req.UserPrompt
	if !strings.Contains(prompt, "公开摘要") || strings.Contains(prompt, "trigger_post_id=") ||
		strings.Contains(prompt, "触发帖正文") || strings.Contains(prompt, "web_search") {
		m.t.Error("普通回复提示词携带了额外材料或工具字段")
	}
	if strings.Contains(req.UserPrompt, "缩成一句") {
		if !strings.Contains(req.UserPrompt, "机器人先前回复：第一条构图，第二条夜景摄影") || !strings.Contains(req.UserPrompt, "有哪些摄影技巧") {
			m.t.Error("缩写请求未收到同楼上下文")
		}
		return &agentapp.LLMResult{Content: "注意构图和夜景摄影。"}, nil
	}
	return &agentapp.LLMResult{Content: "直接回复"}, nil
}

// 每例独占圈、机器人、触发帖及身份。PG/评论链路用真实装配，外部服务只用本地桩。
type replyToolEnv struct {
	db                         *gorm.DB
	agent                      agentdomain.AiAgent
	admin, owner, circle, post uuid.UUID
	access                     replyToolAccess
	svc                        agentapp.ReplyService
	plain                      *replyPlainModel
}

func newReplyToolEnv(t *testing.T, local bool, config string) *replyToolEnv {
	t.Helper()
	db := testkit.PG(t)
	testkit.Redis(t)
	testkit.Redpanda(t)
	e := &replyToolEnv{
		db: db, admin: insertTestUser(t, db, 1), owner: insertTestUser(t, db, 0),
		circle: sharedomain.NewID(), plain: &replyPlainModel{t: t},
		access: replyToolAccess{users: userinfra.NewUserRepository(db), circles: circleinfra.NewCircleRepository(db)},
	}
	c := &circledomain.Circle{ID: e.circle, Name: uniqueName("reply"), Slug: e.circle.String(), CreatorID: e.owner, Status: circledomain.CircleStatusNormal}
	if err := db.Create(c).Error; err != nil {
		t.Fatal(err)
	}
	testkit.CleanupRows(t, "domains.circle", "id", c.ID)
	member := &circledomain.CircleMember{ID: sharedomain.NewID(), CircleID: c.ID, UserID: e.owner, Role: circledomain.MemberRoleOwner, Status: circledomain.MemberStatusNormal}
	if err := db.Create(member).Error; err != nil {
		t.Fatal(err)
	}
	testkit.CleanupRows(t, "domains.circle_member", "id", member.ID)
	e.post = e.createPost(t, "摄影展 开幕时间", "触发帖正文")
	e.agent = agentdomain.AiAgent{
		ID: sharedomain.NewID(), Name: uniqueName("tools"), LinkedUserID: insertTestUser(t, db, 2),
		TriggerMode: agentdomain.TriggerModeManual, Status: agentdomain.AgentStatusEnabled,
		APIProtocol: agentdomain.ProtocolOpenAI, Model: "it-reply",
		AutoConfig: agentdomain.AutoConfigJSON{agentdomain.AutoConfigKeyReplyTools: json.RawMessage(config)},
	}
	if local {
		e.agent.CircleID = &e.circle
	}
	repo := agentinfra.NewAgentRepository(db)
	if err := repo.Create(t.Context(), &e.agent); err != nil {
		t.Fatal(err)
	}
	testkit.CleanupRows(t, "domains.ai_agent", "id", e.agent.ID)
	testkit.CleanupRows(t, "domains.ai_agent_reply_log", "agent_id", e.agent.ID)
	testkit.CleanupRows(t, "domains.comment", "user_id", e.agent.LinkedUserID)

	deps := NewDeps()
	posts, comments := newPostService(deps), newCommentService(deps)
	comments.SetPostLookup(&commentPostLookup{delegate: posts})
	e.svc = agentapp.NewReplyService(repo, agentinfra.NewReplyLogRepository(db), e.plain)
	e.svc.SetRoleReader(e.access)
	e.svc.SetReplyTools(agentapp.ReplyToolDeps{Access: e.access})
	e.svc.SetCircleRoleReader(&circleRoleReaderForAgent{delegate: circleapp.NewCircleMemberRoleReader(circleinfra.NewMemberRepository(db))})
	e.svc.SetPostReader(&agentPostReader{delegate: posts})
	e.svc.SetCommentCreator(&agentCommentCreator{delegate: comments})
	return e
}

func (e *replyToolEnv) createPost(t *testing.T, title, content string) uuid.UUID {
	t.Helper()
	p := &postdomain.Post{ID: sharedomain.NewID(), CircleID: e.circle, UserID: e.owner,
		Status: postdomain.PostStatusPublished, Title: title, Content: content, Summary: "公开摘要"}
	if err := postinfra.NewPostRepository(e.db).Create(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	testkit.CleanupRows(t, "domains.post", "id", p.ID)
	testkit.CleanupKeys(t, redispkg.GetPostStatsKey(p.ID), redispkg.GetPostHotCapKey(p.ID))
	return p.ID
}

func (e *replyToolEnv) trigger(t *testing.T, source agentdomain.TriggerSource) (uuid.UUID, error) {
	t.Helper()
	if source == agentdomain.TriggerSourceMention {
		(&postAgentTrigger{delegate: e.svc}).OnPostMentioned(e.post, e.circle, e.owner, []uuid.UUID{e.agent.LinkedUserID})
		testkit.Eventually(t, 8*time.Second, 20*time.Millisecond, "等待异步回复终态", func() bool {
			var n int64
			return e.db.Model(&agentdomain.ReplyLog{}).Where("agent_id = ? AND status <> ?", e.agent.ID, agentdomain.ReplyStatusPending).Count(&n).Error == nil && n > 0
		})
		return uuid.Nil, nil
	}
	if e.agent.CircleID != nil {
		return e.svc.CircleManualReply(t.Context(), e.owner, e.agent.ID, e.post)
	}
	return e.svc.ManualReply(t.Context(), e.admin, e.agent.ID, e.post)
}

func (e *replyToolEnv) outcome(t *testing.T, source agentdomain.TriggerSource, success bool) (agentdomain.ReplyLog, string) {
	t.Helper()
	var logs []agentdomain.ReplyLog
	var comments []commentdomain.Comment
	if err := e.db.Where("agent_id = ?", e.agent.ID).Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.db.Where("user_id = ?", e.agent.LinkedUserID).Find(&comments).Error; err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].TriggerSource != source || logs[0].PostID != e.post {
		t.Fatalf("回复日志不符合预期：%+v", logs)
	}
	row := logs[0]
	if !success {
		if row.Status != agentdomain.ReplyStatusFailed || row.CommentID != nil || len(comments) != 0 {
			t.Fatalf("失败后仍发布：%+v，评论数 %d", row, len(comments))
		}
		return row, ""
	}
	if row.Status != agentdomain.ReplyStatusOK || row.CommentID == nil || len(comments) != 1 || comments[0].ID != *row.CommentID ||
		comments[0].PostID != e.post || comments[0].RootID != nil || comments[0].ReplyToID != nil {
		t.Fatalf("回复异常：%+v，评论数 %d", row, len(comments))
	}
	return row, comments[0].Content
}

func TestReplyToolEntryGates(t *testing.T) {
	t.Parallel()
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "全局", true: "圈内"}[local], func(t *testing.T) {
			t.Parallel()
			e := newReplyToolEnv(t, local, "{}")
			if !e.access.IsPublicCircle(t.Context(), e.circle) {
				t.Fatal("公开圈未通过校验")
			}
			if _, err := e.svc.ManualReply(t.Context(), e.owner, e.agent.ID, e.post); err == nil {
				t.Fatal("非超管越权")
			}
			if _, err := e.svc.CircleManualReply(t.Context(), e.admin, e.agent.ID, e.post); err == nil {
				t.Fatal("非圈主越权")
			}
			id, err := e.trigger(t, agentdomain.TriggerSourceManual)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.trigger(t, agentdomain.TriggerSourceManual); err == nil {
				t.Fatal("最小回复间隔未生效")
			}
			row, _ := e.outcome(t, agentdomain.TriggerSourceManual, true)
			if *row.CommentID != id || e.plain.calls.Load() != 1 {
				t.Fatal("评论 ID 或普通生成次数不符")
			}
			if err := e.db.Model(&circledomain.Circle{}).Where("id = ?", e.circle).Update("join_type", circledomain.CircleJoinTypePrivate).Error; err != nil {
				t.Fatal(err)
			}
			if e.access.IsPublicCircle(t.Context(), e.circle) {
				t.Fatal("未识别转私密")
			}
		})
	}
}
