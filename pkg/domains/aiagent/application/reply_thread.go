package application

import (
	"context"
	"slices"
	"strings"

	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
)

type ReplyTurn struct {
	ID, Author uuid.UUID
	Text       string
}

type ReplyThread struct {
	Mentions []uuid.UUID
	Parents  [2]ReplyTurn
}

type ReplyThreadReader interface {
	ReadThread(context.Context, CommentEvent) (ReplyThread, bool)
}

func (t ReplyThread) addressedTo(id uuid.UUID) bool {
	return id != uuid.Nil && (slices.Contains(t.Mentions, id) || t.Parents[0].Author == id)
}

// 触发评论、提及、直接上文或根楼变更时，停止提供材料并放弃本轮回答。
func (s *replyServiceImpl) threadVisible(ctx context.Context, a *domain.AiAgent, post *PostBrief, run *replyRun) bool {
	e := run.trigger
	if e == nil || e.thread == nil || s.tools.Comments == nil || s.tools.Access == nil ||
		post.ID != e.PostID || post.CircleID != e.PostCircleID || run.operatorID != e.UserID ||
		a.LinkedUserID == e.UserID || !s.tools.Access.IsPublicCircle(ctx, post.CircleID) {
		return false
	}
	t, ok := s.tools.Comments.ReadThread(ctx, *e)
	if !ok || t.Parents != e.thread.Parents || !slices.Equal(t.Mentions, e.thread.Mentions) {
		return false
	}
	if run.source == domain.TriggerSourceMention {
		return t.addressedTo(a.LinkedUserID)
	}
	return run.source == domain.TriggerSourceKeyword && a.TriggerMode == domain.TriggerModeKeyword && matchKeyword(e.Content, a.TriggerKeywords)
}

func (t ReplyThread) appendContext(b *strings.Builder, agent uuid.UUID) {
	for i := len(t.Parents) - 1; i >= 0; i-- {
		p := t.Parents[i]
		if p.ID == uuid.Nil {
			continue
		}
		if p.Author == agent {
			b.WriteString("机器人先前回复：")
		} else {
			b.WriteString("同楼上文：")
		}
		text, _, _ := strings.Cut(p.Text, "\n\n来源：")
		b.WriteString(truncateRunes(text, min(1200, maxContentChars())))
		b.WriteByte('\n')
	}
}

// 同一评论按已落库的点名顺序、被直接追问者、关键词依次选择唯一机器人。
// 同时命中多个入口不会让其他关键词机器人额外生成或扣费。
func commentResponder(agents []domain.AiAgent, evt CommentEvent) (*domain.AiAgent, domain.TriggerSource) {
	eligible := make(map[uuid.UUID]*domain.AiAgent, len(agents))
	var keyword *domain.AiAgent
	for i := range agents {
		a := &agents[i]
		if !agentInScope(a, evt.PostCircleID) || a.LinkedUserID == evt.UserID || a.Status != domain.AgentStatusEnabled || a.Deleted != 0 {
			continue
		}
		eligible[a.LinkedUserID] = a
		if keyword == nil && a.TriggerMode == domain.TriggerModeKeyword && matchKeyword(evt.Content, a.TriggerKeywords) {
			keyword = a
		}
	}
	if t := evt.thread; t != nil {
		for _, id := range t.Mentions {
			if a := eligible[id]; a != nil {
				return a, domain.TriggerSourceMention
			}
		}
		if a := eligible[t.Parents[0].Author]; a != nil {
			return a, domain.TriggerSourceMention
		}
	}
	return keyword, domain.TriggerSourceKeyword
}
