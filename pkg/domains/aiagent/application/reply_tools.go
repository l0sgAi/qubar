package application

import (
	"context"
	"encoding/json"
	"time"

	"interestBar/pkg/domains/aiagent/domain"

	"github.com/google/uuid"
)

// ReplyScope 由服务端从实际触发帖、机器人及最新授权构造。Public 仅在确认公开时置真。
type ReplyScope struct {
	AgentID, PostID, CircleID uuid.UUID
	CommentID                 uuid.UUID
	AgentCircleID             *uuid.UUID
	Trigger                   domain.TriggerSource
	Public                    bool
	Scope                     domain.SearchScope
}

// PublicPostSearch 只返回按相关性排列的候选，不据此授权。
type PublicPostSearch interface {
	Search(context.Context, ReplyScope, string, int) ([]uuid.UUID, error)
}

// PublicPostReader 供搜索、详情、复核共用。以访客身份批量读取当前范围内已发布、未删除、所在圈仍公开的帖子。
type PublicPostReader interface {
	ReadPublicPosts(context.Context, ReplyScope, []uuid.UUID) (map[uuid.UUID]PostExcerpt, error)
}

type PostExcerpt struct {
	ID, CircleID            uuid.UUID
	Title, Summary, Content string
	CreateTime              time.Time
}

type SourceReviewer interface {
	Recheck(context.Context, ReplyScope, []uuid.UUID) error
}

// ToolCall 只接收模型给出的调用 ID、名称和原始参数。经会话严格解码后工具只收到 ToolInput。
type ToolCall struct {
	ID   string
	Name domain.ToolName
	Args json.RawMessage
}

type ToolInput struct {
	CurrentCircle bool // 只允许站内检索主动收窄到触发圈。
	Query         string
	PostID        uuid.UUID
}

type ToolStatus string

const (
	ToolOK          ToolStatus = "ok"
	ToolEmpty       ToolStatus = "empty"
	ToolInvalid     ToolStatus = "invalid"
	ToolDenied      ToolStatus = "denied"
	ToolLimit       ToolStatus = "limit"
	ToolRateLimited ToolStatus = "rate_limited"
	ToolQuota       ToolStatus = "quota"
	ToolTimeout     ToolStatus = "timeout"
	ToolCanceled    ToolStatus = "canceled"
	ToolUnavailable ToolStatus = "unavailable"
	ToolBadResponse ToolStatus = "bad_response"
	ToolUnsupported ToolStatus = "unsupported"
)

// ToolSource 是工具清洗后的服务端材料。站内用 PostID，网页用 URL。编号由会话分配。
type ToolSource struct {
	Number                         int
	PostID, CircleID               uuid.UUID
	URL                            string `json:"-"`
	Title, Text, Site, PublishedAt string
	Truncated                      bool
}

// Material 为唯一回填模型的材料格式，站内 ID 供后续 get_post 使用。
type Material struct {
	Number      int    `json:"number"`
	PostID      string `json:"post_id,omitempty"`
	Title       string `json:"title"`
	Text        string `json:"text"`
	Site        string `json:"site,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}

type ToolResult struct {
	WebLimitReached bool       `json:"-"` // 本地会话状态，不发送给模型。
	CallID          string     `json:"call_id"`
	Status          ToolStatus `json:"status"`
	Materials       []Material `json:"materials,omitempty"`
}

// Tool 只返回候选。仅成功时由会话统一裁剪、登记和授权，错误详情不得发给模型。
type Tool interface {
	Name() domain.ToolName
	Execute(context.Context, *ReplySession, ToolInput) ([]ToolSource, ToolStatus, error)
}

type ToolExecutor interface {
	Execute(context.Context, ToolCall) (ToolResult, error)
}

type ReplyModel interface {
	GenerateWithTools(context.Context, LLMRequest, EffectivePolicy, ToolExecutor) (ReplyDraft, Usage, error)
}

type ReplyDraft struct {
	Content     string `json:"content"`
	UsedSources []int  `json:"used_sources"` // 空数组为明确未引用，nil 为未声明。
}

type ToolUsage struct {
	Name     domain.ToolName
	Status   ToolStatus
	Duration time.Duration
}

type Usage struct {
	PromptTokens, CompletionTokens, Rounds int
	Duration                               time.Duration
	Calls                                  []ToolUsage
	Fallback                               ToolStatus
}

type ReplyFinalizer interface {
	Finalize(context.Context, *ReplySession, ReplyDraft) (string, error)
}
