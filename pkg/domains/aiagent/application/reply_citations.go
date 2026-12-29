package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"interestBar/pkg/server/utils"
	"interestBar/pkg/util/netguard"

	"github.com/google/uuid"
)

var errReplyRecheck = errors.New("reply source recheck failed")

type replyFinalizer struct {
	reviewer SourceReviewer
	resolver netguard.Resolver
}

// NewReplyFinalizer 不持有会话或来源。调用者须在落库前另行复核机器人授权及目标帖可回复性。
func NewReplyFinalizer(reviewer SourceReviewer) ReplyFinalizer {
	return &replyFinalizer{reviewer: reviewer}
}

// Finalize 只消费本次会话成功回填的材料。任何失败都不返回部分正文，也不透传包含材料的错误。
func (f *replyFinalizer) Finalize(ctx context.Context, session *ReplySession, draft ReplyDraft) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if session == nil {
		return "", errInvalidReplyDraft
	}
	body, err := replyBody(draft.Content)
	if err != nil {
		return "", err
	}
	sources := session.Sources()
	if len(sources) == 0 && session.calls > 0 && len(draft.UsedSources) == 0 {
		// 不尝试从自然语言判断模型有没有声称查证成功。
		return "未找到可用资料，暂时无法核实。", nil
	}
	if len(sources) > 0 && len(draft.UsedSources) == 0 {
		return "", errInvalidReplySource
	}

	// 即使没有列入 used_sources，已读的帖子也可能影响正文，必须一并复核。
	byNumber := make(map[int]ToolSource, len(sources))
	var postIDs []uuid.UUID
	for _, src := range sources {
		byNumber[src.Number] = src
		if src.PostID != uuid.Nil {
			postIDs = append(postIDs, src.PostID)
		}
	}

	var b strings.Builder
	b.WriteString(body)
	seen := make(map[int]bool)
	for _, n := range draft.UsedSources {
		src, ok := byNumber[n]
		if !ok || n <= 0 {
			return "", errInvalidReplySource
		}
		if seen[n] {
			continue
		}
		if len(seen) == 0 {
			b.WriteString("\n\n来源：\n")
		} else {
			b.WriteByte('\n')
		}
		seen[n] = true
		kind, target := "站内帖子", "/post/"+src.PostID.String()
		if src.PostID == uuid.Nil {
			kind = "网页"
			target, err = replyWebURL(ctx, f.resolver, src.URL)
			if err != nil {
				return "", err
			}
		}
		title := strings.Join(strings.Fields(cleanReplyText(src.Title)), " ")
		if title == "" || replyLinkPattern.MatchString(title) {
			title = "查看原文"
		}
		fmt.Fprintf(&b, "- %s：[%s](%s)", kind, escapeReplyText(truncateRunes(title, 120)), target)
		if published, err := time.Parse(time.RFC3339, src.PublishedAt); err == nil {
			fmt.Fprintf(&b, "（%s）", published.Format(time.DateOnly))
		}
	}
	comment := utils.SanitizeForPg(b.String())
	if utf8.RuneCountInString(comment) > maxReplyCommentChars {
		return "", errInvalidReplyDraft
	}
	// 放到链接检查后，尽量缩短复核到发布的时间窗口。缺少复核实现时禁止发布站内材料。
	if len(postIDs) > 0 {
		if f.reviewer == nil || f.reviewer.Recheck(ctx, session.Scope(), postIDs) != nil {
			return "", errReplyRecheck
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return comment, nil
}
