package application

import (
	"errors"
	"strings"
	"testing"
	"time"

	"interestBar/pkg/conf"
	"interestBar/pkg/domains/post/domain"

	"github.com/google/uuid"
)

func batchConfig(now time.Time) conf.LoadtestBatch {
	return conf.LoadtestBatch{
		RunID: "q1129", CircleID: postCircleID.String(), UserIDs: []string{mentionActor.String()},
		StartsAt: now.Format(time.RFC3339), ExpiresAt: now.Add(time.Hour).Format(time.RFC3339),
	}
}

func TestLoadtestBatchWindow(t *testing.T) {
	now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	cfg := batchConfig(now)
	input := CreatePostInput{CircleID: postCircleID, Type: 1, Title: "[lt_q1129] 架构压测帖", Content: "压测内容"}
	b := newLoadtestBatch(&cfg)
	if !b.matches(mentionActor, input, now) || b.matches(mentionActor, input, now.Add(-time.Nanosecond)) ||
		b.matches(mentionActor, input, now.Add(time.Hour)) {
		t.Fatal("批次只应在 [starts_at, expires_at) 生效")
	}
	for name, edit := range map[string]func(*conf.LoadtestBatch){
		"批次标识":   func(c *conf.LoadtestBatch) { c.RunID = "" },
		"圈子":     func(c *conf.LoadtestBatch) { c.CircleID = "bad" },
		"名单中有坏值": func(c *conf.LoadtestBatch) { c.UserIDs = append(c.UserIDs, "bad") },
		"空名单":    func(c *conf.LoadtestBatch) { c.UserIDs = nil },
		"开始时间":   func(c *conf.LoadtestBatch) { c.StartsAt = "" },
		"缺少到期时间": func(c *conf.LoadtestBatch) { c.ExpiresAt = "" },
		"反向时间窗":  func(c *conf.LoadtestBatch) { c.ExpiresAt = now.Add(-time.Hour).Format(time.RFC3339) },
		"超长时间窗":  func(c *conf.LoadtestBatch) { c.ExpiresAt = now.Add(2*time.Hour + time.Second).Format(time.RFC3339) },
	} {
		t.Run(name, func(t *testing.T) {
			copyCfg := batchConfig(now)
			edit(&copyCfg)
			if newLoadtestBatch(&copyCfg) != nil {
				t.Fatal("无效配置应停用整批例外")
			}
		})
	}
}

func TestCreatePost_LoadtestModeration(t *testing.T) {
	cfg := moderationCfg(true, "key", false)
	batch := batchConfig(time.Now().Add(-time.Minute))
	cfg.LoadtestBatch = &batch
	write := CreatePostInput{CircleID: postCircleID, Title: "[lt_q1129] 性能压测帖", Content: "压测内容", Type: 1}
	seed := write
	seed.Title = "[lt_q1129] 搜索实践笔记 12345"
	seed.Content = strings.Repeat(strings.Repeat("缓存，", 19)+"架构。", 2)
	seed.Summary = "搜索相关的压测数据"

	for _, tc := range []struct {
		name                        string
		in                          CreatePostInput
		edit                        func(*CreatePostInput)
		otherUser, agent, published bool
	}{
		{name: "正式轮", in: write, published: true},
		{name: "种子帖", in: seed, published: true},
		{name: "同圈普通账号", in: write, otherUser: true},
		{name: "机器人", in: write, agent: true},
		{name: "其他圈子", in: write, edit: func(p *CreatePostInput) { p.CircleID = normalUserID }},
		{name: "其他批次", in: write, edit: func(p *CreatePostInput) { p.Title = "[lt_other] 性能压测帖" }},
		{name: "自定义正文", in: seed, edit: func(p *CreatePostInput) { p.Content += "自由文本" }},
		{name: "自定义摘要", in: write, edit: func(p *CreatePostInput) { p.Summary = "自由文本" }},
		{name: "摘要与种子词不同", in: seed, edit: func(p *CreatePostInput) { p.Summary = "推荐相关的压测数据" }},
		{name: "自定义标题", in: write, edit: func(p *CreatePostInput) { p.Title += "其他" }},
		{name: "媒体", in: seed, edit: func(p *CreatePostInput) { p.MediaExtra = []string{"media"} }},
		{name: "提及", in: write, edit: func(p *CreatePostInput) { p.MentionUserIDs = []uuid.UUID{normalUserID} }},
		{name: "类型", in: seed, edit: func(p *CreatePostInput) { p.Type = 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newModerationFixture(cfg)
			user := mentionActor
			if tc.otherUser {
				user = normalUserID
			}
			if tc.edit != nil {
				tc.edit(&tc.in)
			}
			create := f.svc.CreatePost
			if tc.agent {
				create = f.svc.CreateAgentPost
			}
			id, err := create(t.Context(), user, tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if tc.published {
				if f.repo.created[0].Status != domain.PostStatusPublished || len(f.pub.moderation) != 0 || len(f.count.incr) != 1 {
					t.Fatal("压测帖应发布一次且无审核事件")
				}
			} else if f.repo.created[0].Status != domain.PostStatusReviewing || len(f.pub.moderation) != 1 || f.pub.moderation[0] != id || len(f.count.incr) != 0 {
				t.Fatal("对照帖应进入审核队列")
			}
		})
	}
}

func TestLoadtestBatchRequiresCircleMembership(t *testing.T) {
	cfg := moderationCfg(true, "key", false)
	batch := batchConfig(time.Now().Add(-time.Minute))
	batch.UserIDs = []string{normalUserID.String()}
	cfg.LoadtestBatch = &batch
	f := newModerationFixture(cfg)
	f.svc.SetMemberChecker(fakeRoleMembers{})
	_, err := f.svc.CreatePost(t.Context(), normalUserID, CreatePostInput{
		CircleID: postCircleID, Title: "[lt_q1129] 缓存压测帖", Content: "压测内容", Type: 1,
	})
	if !errors.Is(err, errNotMember) || len(f.repo.created) != 0 {
		t.Fatalf("未入圈账号发帖: err=%v created=%d", err, len(f.repo.created))
	}
}
