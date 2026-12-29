// keys_user.go：user 领域的 Redis 键名常量与 key 构造函数。

package redis

import "github.com/google/uuid"

const (
	// UserInfoPrefix 用户基础信息缓存key前缀
	// 完整key格式: user:info:{user_id}
	// 包含字段：id, username, email, phone, google_id, github_id, avatar_url, gender, birthdate, status, role, deleted, create_time, update_time
	UserInfoPrefix = "user:info:"

	// UserBlockedPrefix 账号阻断标记，字符串 1，无 TTL。缓存或会话清理失败时仍拒绝访问。
	UserBlockedPrefix = "user:blocked:"
)

// GetUserInfoKey 获取用户基础信息缓存的完整key
func GetUserInfoKey(userID uuid.UUID) string {
	return UserInfoPrefix + userID.String()
}

// GetUserBlockedKey 账号处置、登录、缓存和鉴权共用。
func GetUserBlockedKey(userID uuid.UUID) string {
	return UserBlockedPrefix + userID.String()
}
