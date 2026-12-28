package domain

import (
	"context"
	"errors"
)

// ReplyWebSearch 只执行一次搜索，额度在调用前统一扣减。结果与热点共用 TopicItem。
type ReplyWebSearch interface {
	SearchReply(context.Context, ReplyWebQuery) ([]TopicItem, error)
}

// ReplyWebQuery 仅含审核过的短词和服务端策略，不携带身份或会话材料。
type ReplyWebQuery struct {
	Query          string
	MaxResults     int
	FreshnessHours int // 0 不限，24 / 168 / 720 分别对应日、周、月。
}

var (
	ErrWebResponse    = errors.New("invalid search response")
	ErrWebRateLimited = errors.New("search rate limited")
	ErrWebUnavailable = errors.New("search unavailable")
)
