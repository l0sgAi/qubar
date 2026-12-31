// keys_circle.go：circle 领域的 Redis 键名常量与 key 构造函数。

package redis

import (
	"time"

	"github.com/google/uuid"
)

const (
	// CircleInfoPrefix 圈子基础信息缓存key前缀
	// 完整key格式: circle:info:{circle_id}
	// 包含字段：id, name, slug, avatar_url, cover_url, description, rule, creator_id, category_id, join_type, status, deleted, create_time, update_time
	CircleInfoPrefix = "circle:info:"

	// CircleStatsPrefix 圈子统计信息Hash key前缀
	// 完整key格式: circle:stats:{circle_id}
	// 包含字段：member_count, post_count, hot
	CircleStatsPrefix = "circle:stats:"

	// UserJoinedCirclesPrefix 用户已加入圈子 ZSET 缓存key前缀
	// 完整key格式: circle:joined:{user_id}
	// ZSET: member=circle_id, score=加入时间 Unix 毫秒，倒序（最近加入在前）
	// 注：前缀从 user_joined_circles: 改为 circle:joined:，避免旧 string 类型 key
	// 残留导致 ZSET 操作 WRONGTYPE（旧 key 任其 24h TTL 过期）。
	UserJoinedCirclesPrefix = "circle:joined:"
)

// CircleBaseInfo 圈子基础信息（不含统计信息）
type CircleBaseInfo struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Slug        string     `json:"slug,omitempty"`
	AvatarURL   string     `json:"avatar_url,omitempty"`
	CoverURL    string     `json:"cover_url,omitempty"`
	Description string     `json:"description"`
	Rule        string     `json:"rule,omitempty"`
	CreatorID   uuid.UUID  `json:"creator_id"`
	CategoryID  *uuid.UUID `json:"category_id,omitempty"`
	JoinType    int16      `json:"join_type"`
	Status      int16      `json:"status"`
	Deleted     int16      `json:"deleted"`
	CreateTime  time.Time  `json:"create_time"`
	UpdateTime  time.Time  `json:"update_time"`
}

// CircleStatistics 圈子统计信息（用于批量更新和MQ消费等场景）
// 注意：实际读取时直接从3个独立计数器读取，不使用此结构体
type CircleStatistics struct {
	MemberCount int `json:"member_count"` // 成员数量
	PostCount   int `json:"post_count"`   // 帖子数量
	Hot         int `json:"hot"`          // 热度
}

// GetUserJoinedCirclesKey 获取用户已加入圈子ID列表缓存的完整key
func GetUserJoinedCirclesKey(userID uuid.UUID) string {
	return UserJoinedCirclesPrefix + userID.String()
}

// GetCircleInfoKey 获取圈子基础信息缓存的完整key
func GetCircleInfoKey(circleID uuid.UUID) string {
	return CircleInfoPrefix + circleID.String()
}

// GetCircleStatsKey 获取圈子统计信息Hash缓存的完整key
func GetCircleStatsKey(circleID uuid.UUID) string {
	return CircleStatsPrefix + circleID.String()
}

const circleClassPrefix = "circle:{classification}:"

// GetCircleClassQuotaKey 上海自然日分类调用 Hash，全站和个人计数，次日一点过期。
func GetCircleClassQuotaKey(day string) string { return circleClassPrefix + "quota:" + day }

// GetCircleClassRequestKey 圈 ID 或测试请求 ID 的幂等占位，十分钟后过期。
func GetCircleClassRequestKey(_ uuid.UUID, request uuid.UUID) string {
	return circleClassPrefix + "request:" + request.String()
}
