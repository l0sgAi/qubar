//go:build integration

package infrastructure_test

import (
	"encoding/json"
	"sync"
	"testing"

	"interestBar/pkg/domains/aiagent/domain"
	"interestBar/pkg/domains/aiagent/infrastructure"
	"interestBar/pkg/shared/testkit"
)

// 同一机器人三个表单分组同时提交时，每个补丁只覆盖对应的顶层键。
func TestAgentRepo_ConcurrentReplyTools(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	repo := infrastructure.NewAgentRepository(db)
	agent := newAgent(t, db, repo, func(a *domain.AiAgent) {
		a.AutoConfig = domain.AutoConfigJSON{domain.AutoConfigKeyReplyTools: json.RawMessage(`{"web_search":true,"web_daily_quota":1}`)}
	})
	start := make(chan struct{})
	var wg sync.WaitGroup
	for key, raw := range map[string]string{
		domain.AutoConfigKeyAutoReply:  `{"enabled":false,"window_hours":12}`,
		domain.AutoConfigKeyAutoPost:   `{"enabled":false,"daily_max":2}`,
		domain.AutoConfigKeyReplyTools: `{"get_post":true,"max_calls":1}`,
	} {
		wg.Go(func() {
			<-start
			patch := domain.AutoConfigPatch{key: json.RawMessage(raw)}
			if err := repo.UpdateFields(t.Context(), agent.ID, map[string]any{"auto_config": patch}); err != nil {
				t.Errorf("更新 %s 失败: %v", key, err)
			}
		})
	}
	close(start)
	wg.Wait()
	got, err := repo.GetByID(t.Context(), agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := got.AutoConfig.ReplyTools()
	if err != nil || tools != (domain.ReplyToolsConfig{SiteSearch: true, WebSearch: true, WebDailyQuota: 1, GetPost: true, MaxCalls: 1, Scope: domain.ScopeCurrentCircle}) {
		t.Fatalf("工具未保留原值及缺省字段: %+v, %v", tools, err)
	}
	if ar, err := got.AutoConfig.AutoReply(); err != nil || ar.WindowHours != 12 {
		t.Fatalf("自动回复配置丢失: %+v, %v", ar, err)
	}
	if ap, err := got.AutoConfig.AutoPost(); err != nil || ap.DailyMax != 2 {
		t.Fatalf("自动发帖配置丢失: %+v, %v", ap, err)
	}
}
