package composition

import (
	"context"

	"github.com/google/uuid"
	agentapp "interestBar/pkg/domains/aiagent/application"
	commentdomain "interestBar/pkg/domains/comment/domain"
)

// 只读落库后的评论及提及。根楼不可见时整楼不可见，不读取同帖的无关对话。
type agentReplyThread struct {
	comments commentdomain.CommentRepository
}

func (b agentReplyThread) ReadThread(ctx context.Context, evt agentapp.CommentEvent) (agentapp.ReplyThread, bool) {
	var out agentapp.ReplyThread
	read := func(id uuid.UUID) *commentdomain.Comment {
		c, err := b.comments.GetByID(ctx, id)
		if err != nil || !c.Visible() || c.ID != id || c.PostID != evt.PostID {
			return nil
		}
		return c
	}
	c := read(evt.CommentID)
	if c == nil || c.UserID != evt.UserID || c.Content != evt.Content || (c.RootID == nil) != (evt.RootID == nil) {
		return out, false
	}
	mentions, err := b.comments.GetMentionUserIDsByCommentIDs(ctx, []uuid.UUID{c.ID})
	if err != nil {
		return out, false
	}
	out.Mentions = mentions[c.ID]
	if c.RootID == nil {
		return out, c.ReplyToID == nil
	}
	if *c.RootID != *evt.RootID {
		return out, false
	}
	root := read(*c.RootID)
	if root == nil || root.RootID != nil {
		return out, false
	}
	// 最多沿直接回复关系上溯两轮，不按时间猜测机器人上一条发言。
	for i := range out.Parents {
		parent := root
		if c.ReplyToID != nil && *c.ReplyToID != root.ID {
			parent = read(*c.ReplyToID)
			if parent == nil || parent.RootID == nil || *parent.RootID != root.ID {
				return out, false
			}
		}
		out.Parents[i] = agentapp.ReplyTurn{ID: parent.ID, Author: parent.UserID, Text: parent.Content}
		if parent.ID == root.ID {
			break
		}
		c = parent
	}
	return out, true
}
