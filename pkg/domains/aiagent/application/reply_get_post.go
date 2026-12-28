package application

import (
	"context"
	"errors"
	"time"

	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
)

// AllowsPublicPost 用查到的实际圈子核对范围。触发帖即使在全站模式也必须仍属于触发圈。
func (s ReplyScope) AllowsPublicPost(id, circleID uuid.UUID) bool {
	if !s.eligible() || id == uuid.Nil || circleID == uuid.Nil {
		return false
	}
	switch s.Scope {
	case "", domain.ScopeCurrentCircle:
		return circleID == s.CircleID
	case domain.ScopeAllPublic:
		return s.AgentCircleID == nil && (id != s.PostID || circleID == s.CircleID)
	default:
		return false
	}
}

type getPostTool struct{ reader PublicPostReader }

// NewGetPostTool 仅接受可按访客权限重新核验的读取端口。
func NewGetPostTool(reader PublicPostReader) Tool { return &getPostTool{reader: reader} }

func (*getPostTool) Name() domain.ToolName { return domain.ToolGetPost }

func (t *getPostTool) Execute(ctx context.Context, session *ReplySession, in ToolInput) ([]ToolSource, ToolStatus, error) {
	if err := ctx.Err(); err != nil {
		return nil, replyContextStatus(err), err
	}
	if session == nil || !session.Policy().GetPost || !session.CanReadPost(in.PostID) || t.reader == nil {
		return nil, ToolUnavailable, nil
	}
	scope := session.Scope()
	posts, err := t.reader.ReadPublicPosts(ctx, scope, []uuid.UUID{in.PostID})
	if ctx.Err() != nil {
		return nil, replyContextStatus(ctx.Err()), ctx.Err()
	}
	if err != nil {
		return nil, ToolUnavailable, err
	}
	p, ok := posts[in.PostID]
	if !ok || p.ID != in.PostID || !scope.AllowsPublicPost(p.ID, p.CircleID) {
		return nil, ToolUnavailable, nil
	}
	// 会话统一按剩余 rune 预算和正文上限裁剪、标记节选并复用来源编号。
	src := ToolSource{PostID: p.ID, CircleID: p.CircleID, Title: publicPostText(p.Title), Text: publicPostText(p.Content)}
	if !p.CreateTime.IsZero() {
		src.PublishedAt = p.CreateTime.UTC().Format(time.RFC3339)
	}
	if src.Text == "" {
		return nil, ToolEmpty, nil
	}
	return []ToolSource{src}, ToolOK, nil
}

type postSourceReviewer struct{ reader PublicPostReader }

// NewPostSourceReviewer 发布前复核本次提供过的所有站内来源，不依赖模型的引用选择。
func NewPostSourceReviewer(reader PublicPostReader) SourceReviewer {
	return &postSourceReviewer{reader: reader}
}

var errPostSourceUnavailable = errors.New("reply post source unavailable")

func (r *postSourceReviewer) Recheck(ctx context.Context, scope ReplyScope, ids []uuid.UUID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.reader == nil || !scope.AllowsPublicPost(scope.PostID, scope.CircleID) {
		return errPostSourceUnavailable
	}
	posts, err := r.reader.ReadPublicPosts(ctx, scope, ids)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		p, ok := posts[id]
		if !ok || p.ID != id || !scope.AllowsPublicPost(id, p.CircleID) {
			return errPostSourceUnavailable
		}
	}
	return nil
}
