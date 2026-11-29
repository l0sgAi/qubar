package application

import (
	"regexp"
	"strings"
	"time"

	"interestBar/pkg/conf"

	"github.com/google/uuid"
)

// 文案与 loadtest/seed-content.js、scenarios.js 对齐。仅允许词表、分隔符和数字组成的原始请求。
const loadtestWord = "(?:性能|缓存|数据库|分布式|推荐|搜索|消息队列|并发|监控|架构)"
const loadtestParagraph = loadtestWord + "(?:，" + loadtestWord + "){19}。"

var (
	loadtestRunID      = regexp.MustCompile("^[A-Za-z0-9_-]{1,32}$")
	loadtestWriteTitle = regexp.MustCompile("^" + loadtestWord + "压测帖$")
	loadtestSeedTitle  = regexp.MustCompile("^(" + loadtestWord + ")实践笔记 (?:0|[1-9][0-9]{0,5})$")
	loadtestSeedBody   = regexp.MustCompile("^(?:" + loadtestParagraph + "){2}$")
)

type loadtestBatch struct {
	prefix     string
	circle     uuid.UUID
	users      map[uuid.UUID]struct{}
	start, end time.Time
}

// 整批校验后构建只读快照。任一字段无效就沿用原审核流程。
func newLoadtestBatch(cfg *conf.LoadtestBatch) *loadtestBatch {
	if cfg == nil || !loadtestRunID.MatchString(cfg.RunID) || len(cfg.UserIDs) == 0 || len(cfg.UserIDs) > 200 {
		return nil
	}
	circle, err := uuid.Parse(cfg.CircleID)
	if err != nil || circle == uuid.Nil {
		return nil
	}
	start, err := time.Parse(time.RFC3339, cfg.StartsAt)
	if err != nil {
		return nil
	}
	end, err := time.Parse(time.RFC3339, cfg.ExpiresAt)
	if err != nil || !start.Before(end) || end.Sub(start) > 2*time.Hour {
		return nil
	}
	users := make(map[uuid.UUID]struct{}, len(cfg.UserIDs))
	for _, raw := range cfg.UserIDs {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil {
			return nil
		}
		users[id] = struct{}{}
	}
	return &loadtestBatch{prefix: "[lt_" + cfg.RunID + "] ", circle: circle, users: users, start: start, end: end}
}

func (b *loadtestBatch) matches(user uuid.UUID, in CreatePostInput, now time.Time) bool {
	if b == nil || in.CircleID != b.circle || now.Before(b.start) || !now.Before(b.end) {
		return false
	}
	if _, listed := b.users[user]; !listed || in.Type != 1 || len(in.MediaExtra) != 0 || len(in.MentionUserIDs) != 0 {
		return false
	}
	title, ok := strings.CutPrefix(in.Title, b.prefix)
	if !ok {
		return false
	}
	if in.Content == "压测内容" && in.Summary == "" {
		return loadtestWriteTitle.MatchString(title)
	}
	match := loadtestSeedTitle.FindStringSubmatch(title)
	return match != nil && in.Summary == match[1]+"相关的压测数据" && loadtestSeedBody.MatchString(in.Content)
}
