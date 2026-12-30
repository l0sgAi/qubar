package application

import (
	"context"
	"errors"
	"html"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
)

// SiteSearchCircle 从服务端权限快照得到检索范围。仅全局机器人显式授权时才用空 ID 搜全站。
func (s ReplyScope) SiteSearchCircle() (uuid.UUID, bool) {
	if !s.eligible() {
		return uuid.Nil, false
	}
	switch s.Scope {
	case "", domain.ScopeCurrentCircle:
		return s.CircleID, true
	case domain.ScopeAllPublic:
		return uuid.Nil, s.AgentCircleID == nil
	default:
		return uuid.Nil, false
	}
}

type siteSearchTool struct {
	search PublicPostSearch
	reader PublicPostReader
}

// NewSiteSearchTool 将访客候选检索和公开帖批量复核分离。即使没开启 get_post 也必须复核摘要。
func NewSiteSearchTool(search PublicPostSearch, reader PublicPostReader) Tool {
	return &siteSearchTool{search: search, reader: reader}
}

func (*siteSearchTool) Name() domain.ToolName { return domain.ToolSiteSearch }

func (t *siteSearchTool) Execute(ctx context.Context, session *ReplySession, input ToolInput) ([]ToolSource, ToolStatus, error) {
	if err := ctx.Err(); err != nil {
		return nil, replyContextStatus(err), err
	}
	if session == nil || !session.Policy().SiteSearch {
		return nil, ToolDenied, nil
	}
	scope, policy := session.Scope(), session.Policy()
	if input.CurrentCircle {
		scope.Scope = domain.ScopeCurrentCircle
	}
	circle, ok := scope.SiteSearchCircle()
	if !ok || policy.MaxResults <= 0 || policy.MaxResults > 5 {
		return nil, ToolDenied, nil
	}
	query := strings.TrimSpace(input.Query)
	if input.PostID != uuid.Nil || query == "" || !utf8.ValidString(query) || utf8.RuneCountInString(query) > policy.MaxQueryChars {
		return nil, ToolInvalid, nil
	}
	if t.search == nil || t.reader == nil {
		return nil, ToolUnavailable, nil
	}

	// 一次有界召回为原帖和失效候选留余量，不按过滤数量反复翻页。
	size := 2*policy.MaxResults + 1
	hits, err := t.search.Search(ctx, scope, query, size)
	if err != nil || ctx.Err() != nil {
		return siteSearchFailure(ctx, err)
	}
	ids := make([]uuid.UUID, 0, size)
	seen := map[uuid.UUID]bool{scope.PostID: true, uuid.Nil: true}
	for _, id := range hits[:min(size, len(hits))] {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, ToolEmpty, nil
	}
	posts, err := t.reader.ReadPublicPosts(ctx, scope, ids)
	if err != nil || ctx.Err() != nil {
		return siteSearchFailure(ctx, err)
	}

	// 仅使用复核后的字段，按候选顺序投影。编号、按 rune 裁剪和详情授权统一在会话登记时完成。
	out := make([]ToolSource, 0, policy.MaxResults)
	for _, id := range ids {
		post, ok := posts[id]
		if !ok || post.ID != id || post.CircleID == uuid.Nil || circle != uuid.Nil && post.CircleID != circle {
			continue
		}
		title, summary := siteSearchText(post.Title), siteSearchText(post.Summary)
		if summary == "" {
			continue
		}
		src := ToolSource{PostID: id, CircleID: post.CircleID, Title: title, Text: summary}
		if !post.CreateTime.IsZero() {
			src.PublishedAt = post.CreateTime.UTC().Format(time.RFC3339)
		}
		out = append(out, src)
		if len(out) == policy.MaxResults {
			break
		}
	}
	if len(out) == 0 {
		return nil, ToolEmpty, nil
	}
	return out, ToolOK, nil
}

// 不把可能包含原始查询或响应体的底层错误传给模型和日志。
func siteSearchFailure(ctx context.Context, err error) ([]ToolSource, ToolStatus, error) {
	if ctx.Err() != nil {
		return nil, replyContextStatus(ctx.Err()), ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, ToolTimeout, context.DeadlineExceeded
	}
	if errors.Is(err, context.Canceled) {
		return nil, ToolCanceled, context.Canceled
	}
	return nil, ToolUnavailable, nil
}

// 标题和摘要都先清洗完整文本，再交由会话按字符预算截断，避免泄露部分联系方式或凭据。
var siteSearchMarkup = regexp.MustCompile(`<[^>]*>`)

const siteSearchMobile = `(?:\+?86[ -]?)?1[3-9](?:[ -]?\d){9}`

var siteSearchSensitive = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://|www\.|data:|mailto:|tel:)[^\s<>，。！？]+|` +
	`[\w.%+\-]+@[\w.\-]+\.[a-z]+|` + siteSearchMobile + `|` +
	`(?:微信号?|wechat|qq|手机|电话|邮箱)\s*[:：=]?\s*(?:` + siteSearchMobile + `|[a-z0-9@.%_+\-]+)|` +
	`(?:bearer\s+|(?:password|cookie|api[_-]?key|access[_-]?key(?:[_-]?id)?|secret(?:[_-]?access[_-]?key)?|token|signature)\s*["']?\s*[:：=]\s*(?:bearer\s+)?)` +
	`(?:"[^"]*"|'[^']*'|[^\s，。！？]+)`)

func siteSearchText(s string) string {
	// 还原实体后再去掉标签并统一空白，覆盖标签包裹的值和不换行空格。
	plain := siteSearchMarkup.ReplaceAllString(html.UnescapeString(s), "")
	plain = strings.Join(strings.Fields(plain), " ")
	return strings.Join(strings.Fields(siteSearchSensitive.ReplaceAllString(plain, " ")), " ")
}
