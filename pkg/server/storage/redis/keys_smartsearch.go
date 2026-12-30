package redis

import "github.com/google/uuid"

const smartSearchPrefix = "search:{smart}:"

// GetSmartSearchQuotaKey 为上海自然日的全站和用户配额 Hash，次日零点后一小时过期。
func GetSmartSearchQuotaKey(day string) string { return smartSearchPrefix + "quota:" + day }

// GetSmartSearchPlanKey 为主动请求的幂等占位或加密改写计划，保留十分钟。
func GetSmartSearchPlanKey(viewer, request uuid.UUID) string {
	return smartSearchPrefix + viewer.String() + ":" + request.String()
}
