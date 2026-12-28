//go:build integration

package infrastructure

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	agentapp "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
	redispkg "interestBar/pkg/server/storage/redis"
	"interestBar/pkg/shared/testkit"
)

func TestFastSearchBudgetAndAutoPost(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	q := isolatedWebQuota(t, time.Now())
	scope := webScope()
	p := webPolicy(scope)
	p.WebDailyQuota = 1
	day, _ := quotaDay(q.now())
	postKey := redispkg.GetAiAgentSearchQuotaKey(scope.AgentID, day)
	testkit.CleanupKeys(t, postKey)
	var postCalls, replyCalls atomic.Int32
	post := fakeBocha(t, func(w http.ResponseWriter, r *http.Request) {
		postCalls.Add(1)
		var req bochaRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Freshness != "oneDay" || req.Count != 10 || req.Query != "热点" || r.Header.Get("Authorization") != "Bearer "+testSearchKey {
			t.Error("发帖参数或凭据变更")
		}
		jsonHandler(200, `{"data":{}}`)(w, r)
	})
	cfg := fastConfig()
	cfg.Search.Endpoint = post.URL
	cfg.AllowPrivateBaseURL = true
	tool := fastWebTool(t, cfg, func(w http.ResponseWriter, r *http.Request) {
		replyCalls.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	})
	tool.consume = q.consume
	for _, want := range []agentapp.ToolStatus{agentapp.ToolRateLimited, agentapp.ToolQuota} {
		got, err := webSession(t, scope, p, tool).Execute(ctx, webCall("first"))
		if err != nil || got.Status != want || len(got.Materials) > 0 {
			t.Fatal("失败扣次或降级异常", got.Status, err)
		}
	}
	if n, err := redispkg.Client.Exists(ctx, postKey).Result(); err != nil || n != 0 {
		t.Fatal("回复消耗了发帖额度")
	}
	source := NewHotTopicSource(cfg.Search, &searchQuotaRedis{now: q.now}, true)
	if _, err := source.Search(ctx, "热点", domain.SearchOptions{AgentID: scope.AgentID}); err != nil {
		t.Fatal(err)
	}
	if postCalls.Load() != 1 || replyCalls.Load() != 1 {
		t.Fatal("请求次数异常")
	}
	for _, field := range []string{"total", scope.AgentID.String()} {
		if count, err := redispkg.Client.HGet(ctx, q.key(day), field).Int(); err != nil || count != 1 {
			t.Fatal("回复账本错误")
		}
	}
	if err := redispkg.Client.HSet(ctx, q.key(day), "total", "invalid").Err(); err != nil {
		t.Fatal(err)
	}
	got, _ := webSession(t, scope, p, tool).Execute(ctx, webCall("corrupt"))
	if got.Status != agentapp.ToolUnavailable || replyCalls.Load() != 1 {
		t.Fatal("账本异常仍出站")
	}
}
