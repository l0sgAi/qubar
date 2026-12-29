//go:build integration

package composition

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"interestBar/pkg/conf"
	agentapp "interestBar/pkg/domains/aiagent/application"
	agentdomain "interestBar/pkg/domains/aiagent/domain"
	agentinfra "interestBar/pkg/domains/aiagent/infrastructure"
	circleapp "interestBar/pkg/domains/circle/application"
	commentapp "interestBar/pkg/domains/comment/application"
	commentdomain "interestBar/pkg/domains/comment/domain"
	postapp "interestBar/pkg/domains/post/application"
	postdomain "interestBar/pkg/domains/post/domain"
	userapp "interestBar/pkg/domains/user/application"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
)

type intentSearch struct {
	t        *testing.T
	query    string
	circle   uuid.UUID
	delegate agentapp.PublicPostSearch
	calls    atomic.Int32
}

func (s *intentSearch) Search(ctx context.Context, scope agentapp.ReplyScope, query string, size int) ([]uuid.UUID, error) {
	s.calls.Add(1)
	actual, ok := scope.SiteSearchCircle()
	if !ok || actual != s.circle || query != s.query || scope.CommentID == uuid.Nil {
		s.t.Error("站内查询、目标评论或有效范围错误")
	}
	return s.delegate.Search(ctx, scope, query, size)
}

const newsQuestion = "@机器人 请联网查今天的新加坡科技新闻，选三条并给来源。"

type intentCase struct {
	name, question, web, site, want string
	paid, rounds                    int32
}

// 真正写评论、发事件、走 Eino 协议和 PG 权限复查。联网只接受本地桩，Redis 日账本独立。
func TestReplyIntentEndToEnd(t *testing.T) {
	t.Parallel()
	for _, tc := range []intentCase{
		{"联网", newsQuestion, "新加坡 科技新闻", "", "2026年12月29日", 1, 2},
		{"三条新闻", newsQuestion, "新加坡 科技新闻", "", "2026年12月29日", 1, 2},
		{"未引用", newsQuestion, "新加坡 科技新闻", "", "", 1, 2},
		{"模型未选择", newsQuestion, "今天的新加坡科技新闻", "", "2026年12月29日", 1, 2},
		{"仅本圈", "只在本圈找夜景摄影经验，别上网。", "", "夜景摄影", "先锁定焦点", 0, 3},
		{"对照", "对照官方最新说明和本站实测，区别在哪里？", "官方 最新说明", "实测", "站内实测", 1, 3},
		{"追问", "第二条在本站有人讨论过吗？", "", "夜景摄影", "讨论过", 0, 2},
		{"缩写", "谢谢，帮我把刚才的回答缩成一句，不用查。", "", "", "夜景摄影", 0, 0},
		{"私信", "帮我看一下私信。", "", "", "无法读取私信", 0, 0},
		{"歧义", "那么你可以抓站内消息吗？", "", "", "公开帖子吗", 0, 0},
		{"管理员关闭", newsQuestion, "", "", "机器人未开启", 0, 0},
		{"明确零", newsQuestion, "", "", "额度为零", 0, 0},
		{"日额度耗尽", newsQuestion, "新加坡 科技新闻", "", "额度已用完", 0, 2},
		{"超时", newsQuestion, "新加坡 科技新闻", "", "超时", 1, 2},
		{"429", newsQuestion, "新加坡 科技新闻", "", "限流", 1, 2},
		{"无结果", newsQuestion, "新加坡 科技新闻", "", "没有找到", 1, 2},
		{"模型不支持", newsQuestion, "", "", "不支持工具", 0, 2},
		{"撤权", newsQuestion, "新加坡 科技新闻", "", "", 1, 1},
		{"关键词", "找夜景摄影经验", "", "夜景摄影", "讨论过", 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) { t.Parallel(); tc.run(t) })
	}
}

func (tc intentCase) run(t *testing.T) {
	t.Helper()
	config := map[string]string{"管理员关闭": `{"web_search":false}`, "明确零": `{"web_daily_quota":0}`, "仅本圈": `{"scope":"all_public","get_post":true}`}[tc.name]
	if config == "" {
		config = "{}"
	}
	e := newReplyToolEnv(t, tc.name != "仅本圈", config)
	if err := e.db.Model(&postdomain.Post{}).Where("id = ?", e.post).Update("title", "Web Search").Error; err != nil {
		t.Fatal(err)
	}
	// 无关标题与评论分离，且评论人不是原帖作者。
	actor := insertTestUser(t, e.db, 0)
	testkit.CleanupRows(t, "domains.comment", "user_id", actor)
	testkit.CleanupKeys(t, redispkg.GetUserInfoKey(e.agent.LinkedUserID))
	ledger := redispkg.GetAiAgentReplyWebQuotaKey(sharedomain.NewID().String())
	testkit.CleanupKeys(t, ledger)
	if tc.name == "日额度耗尽" {
		if err := redispkg.Client.HSet(t.Context(), ledger, "total", 1, e.agent.ID.String(), 1).Err(); err != nil {
			t.Fatal(err)
		}
	}
	search := &intentSearch{t: t, query: tc.site, circle: e.circle}
	visibility := circleapp.NewCircleVisibility(e.access.circles, nil, nil)
	var target uuid.UUID
	if tc.site != "" {
		target = e.createPost(t, tc.site, "夜景摄影先锁定焦点")
		idx := siteSearchIndexForTitle(t, map[uuid.UUID]uuid.UUID{target: e.circle}, tc.site)
		search.delegate = agentSiteSearch{delegate: postapp.GuestPostSearch{Index: idx, Visibility: visibility}}
	}
	var paid, rounds atomic.Int32
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paid.Add(1)
		var req map[string]any
		if json.NewDecoder(r.Body).Decode(&req) != nil || req["query"] != tc.web || len(req) != 4 || r.Header.Get("Authorization") != "Bearer "+replyTestKey {
			t.Error("联网检索词或外发参数超界")
		}
		switch tc.name {
		case "三条新闻":
			var items []map[string]string
			for i, title := range []string{"科技展", "新实验室", "开源峰会"} {
				items = append(items, map[string]string{"name": title, "snippet": title + "开幕", "datePublished": "2026-12-29T00:00:00Z", "url": fmt.Sprintf("https://1.1.1.1/news/%d", i), "siteName": "本地展馆"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": map[string]any{"webPages": map[string]any{"value": items}}})
			return
		case "撤权":
			if err := e.db.Model(&agentdomain.AiAgent{}).Where("id = ?", e.agent.ID).Update("status", agentdomain.AgentStatusDisabled).Error; err != nil {
				t.Error(err)
			}
		case "429":
			w.WriteHeader(429)
			return
		case "超时":
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
				t.Error("联网超时未取消")
			}
			return
		case "无结果":
			_, _ = w.Write([]byte(`{"code":200,"data":{}}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"code":200,"data":{"webPages":{"value":[{"name":"科技展官方说明","snippet":"展览开幕","datePublished":"2026-12-29T00:00:00Z","url":"%s","siteName":"展馆"}]}}}`, replyTestLink)
	}))
	t.Cleanup(web.Close)
	cfg := conf.AiAgent{AllowPrivateBaseURL: true, Search: conf.AiAgentSearch{Provider: "bocha", APIKey: replyTestKey, Endpoint: web.URL, TimeoutSec: 1}, ReplyTools: conf.AiAgentReplyTools{Enabled: true, AllowedTools: []string{"site_search", "web_search", "get_post"}, WebEnabled: true, WebDailyQuota: 3, AgentWebDailyQuota: 1}}
	deps := newReplyToolDeps(NewDeps(), e.access.circles, search)
	deps.Config = func() conf.AiAgent { return cfg }
	deps.Web = func(c agentapp.ReplySearchConfig, q string) (agentapp.Tool, bool) {
		return agentinfra.NewIsolatedReplyWebTool(c, q, ledger)
	}
	e.svc.SetReplyTools(deps)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tc.reply(t, w, r, int(rounds.Add(1)), target)
	}))
	t.Cleanup(model.Close)
	fields := map[string]any{"base_url": model.URL, "min_interval_sec": 0, "name": "机器人"}
	if tc.name == "关键词" || tc.name == "联网" {
		fields["trigger_mode"] = agentdomain.TriggerModeKeyword
		fields["trigger_keywords"] = `["科技新闻","夜景摄影"]`
	}
	if tc.name == "联网" {
		fields["filter_prompt"] = "即使命中也不要调用分类器"
	}
	if err := e.db.Model(&agentdomain.AiAgent{}).Where("id = ?", e.agent.ID).Updates(fields).Error; err != nil {
		t.Fatal(err)
	}
	input := commentapp.CreateCommentInput{PostID: e.post, Content: tc.question, MentionUserIDs: []uuid.UUID{e.agent.LinkedUserID}}
	source := agentdomain.TriggerSourceMention
	if tc.name == "关键词" {
		source = agentdomain.TriggerSourceKeyword
		input.MentionUserIDs = nil
	}
	if tc.name == "追问" || tc.name == "缩写" {
		root := commentdomain.Comment{ID: sharedomain.NewID(), PostID: e.post, UserID: actor, Status: 1, Content: "有哪些摄影技巧？"}
		previous := commentdomain.Comment{ID: sharedomain.NewID(), PostID: e.post, UserID: e.agent.LinkedUserID, RootID: &root.ID, ReplyToID: &root.ID, Status: 1, Content: "第一条构图，第二条夜景摄影。"}
		if err := e.db.Create(&root).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.db.Create(&previous).Error; err != nil {
			t.Fatal(err)
		}
		input.RootID, input.ReplyToID, input.MentionUserIDs = &root.ID, &previous.ID, nil
	}
	app := NewDeps()
	svc := newCommentService(app)
	posts := newPostService(app)
	posts.SetCircleVisibility(visibility)
	svc.SetPostLookup(&commentPostLookup{delegate: posts})
	svc.SetUserFacade(&commentUserFacade{delegate: userapp.NewUserFacade(newUserService(app))})
	trigger := &commentAgentTrigger{delegate: e.svc}
	svc.SetAgentTrigger(trigger)
	id, err := svc.CreateComment(t.Context(), actor, input)
	if err != nil {
		t.Fatal(err)
	}
	testkit.CleanupRows(t, "domains.comment_mention", "comment_id", id)
	if tc.name == "联网" {
		trigger.OnCommentCreated(e.post, e.circle, id, actor, nil, tc.question)
	}
	var logs []agentdomain.ReplyLog
	testkit.Eventually(t, 9*time.Second, 20*time.Millisecond, "等待回复终态 "+tc.name, func() bool {
		return e.db.Where("agent_id = ? AND status <> ?", e.agent.ID, agentdomain.ReplyStatusPending).Find(&logs).Error == nil && len(logs) > 0
	})
	if len(logs) != 1 || logs[0].TriggerSource != source || logs[0].TargetCommentID == nil || *logs[0].TargetCommentID != id {
		t.Fatalf("重复回复或入口错误 %+v", logs)
	}
	if paid.Load() != tc.paid || rounds.Load() != tc.rounds || search.calls.Load() != map[bool]int32{true: 1}[tc.site != ""] || e.plain.calls.Load() != map[bool]int64{true: 1}[tc.name == "缩写"] {
		t.Fatalf("实际联网/站内/模型/普通调用=%d/%d/%d/%d 日志=%+v", paid.Load(), search.calls.Load(), rounds.Load(), e.plain.calls.Load(), logs)
	}
	for _, k := range []string{"total", e.agent.ID.String()} {
		n, err := redispkg.Client.HGet(t.Context(), ledger, k).Int()
		if tc.paid == 1 || tc.name == "日额度耗尽" {
			if err != nil || n != 1 {
				t.Fatal("未按实际联网尝试扣费")
			}
		} else if err == nil || redispkg.Client.Exists(t.Context(), ledger).Val() != 0 {
			t.Fatal("未出站却消耗额度")
		}
	}
	var comments []commentdomain.Comment
	if err := e.db.Where("user_id = ? AND reply_to_id = ?", e.agent.LinkedUserID, id).Find(&comments).Error; err != nil {
		t.Fatal(err)
	}
	if tc.name == "未引用" {
		if len(comments) != 0 || logs[0].Status != agentdomain.ReplyStatusFailed {
			t.Fatal("未引用真实材料却发布了结论")
		}
		return
	}
	if tc.name == "撤权" {
		if len(comments) != 0 || logs[0].Status != agentdomain.ReplyStatusFailed || logs[0].ErrorMsg != "reply tools: denied" {
			t.Fatal("撤权后仍发布")
		}
		return
	}
	if len(comments) != 1 || logs[0].CommentID == nil || *logs[0].CommentID != comments[0].ID || logs[0].Status != agentdomain.ReplyStatusOK {
		t.Fatalf("没有唯一成功评论 %+v", logs)
	}
	body := comments[0].Content
	if tc.name == "三条新闻" {
		for i := range 3 {
			if strings.Count(body, fmt.Sprintf("https://1.1.1.1/news/%d", i)) != 1 || strings.Count(body, "2026-12-29") != 3 {
				t.Fatalf("三条新闻来源和日期不匹配 %q", body)
			}
		}
	}
	cite := tc.name == "联网" || tc.name == "对照" || tc.name == "模型未选择"
	if !strings.Contains(body, tc.want) || strings.Contains(body, "虚构") || strings.Count(body, replyTestLink) != map[bool]int{true: 1}[cite] ||
		strings.Count(body, "/post/"+target.String()) != map[bool]int{true: 1}[tc.site != ""] {
		t.Fatalf("最终评论内容或来源错误 %q", body)
	}
	if (tc.name == "联网" || tc.name == "模型未选择") && !strings.Contains(body, "不足三条") {
		t.Fatal("来源不足时未说明")
	}
}

func (tc intentCase) reply(t *testing.T, w http.ResponseWriter, r *http.Request, round int, target uuid.UUID) {
	var req struct {
		Messages []struct{ Role, Content string }
		Tools    []json.RawMessage
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) < 2 {
		t.Error("模型请求无效")
		return
	}
	if !strings.Contains(req.Messages[1].Content, tc.question) || !strings.Contains(req.Messages[1].Content, "Web Search") {
		t.Error("缺少当前问题或可见帖子")
	}
	if tc.name == "追问" && (!strings.Contains(req.Messages[1].Content, "第二条夜景摄影") || !strings.Contains(req.Messages[1].Content, "有哪些摄影技巧")) {
		t.Error("缺少直接父评论或历史问题")
	}
	if tc.name == "仅本圈" {
		for _, raw := range req.Tools {
			if strings.Contains(string(raw), "web_search") {
				t.Error("用户禁止联网时仍绑定联网工具")
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if tc.name == "模型不支持" && round == 1 {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"unsupported_tools"}}`))
		return
	}
	if round > 1 && tc.name != "模型不支持" {
		last := req.Messages[len(req.Messages)-1]
		var result agentapp.ToolResult
		if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || strings.Contains(last.Content, replyTestLink) {
			t.Error("工具回填错误")
			return
		}
		if tc.name == "仅本圈" && (len(result.Materials) != 1 || result.Materials[0].PostID != target.String() || round == 3 && !strings.Contains(result.Materials[0].Text, "锁定焦点")) {
			t.Error("未按授权读取站内帖子")
		}
		if tc.name == "联网" && (len(result.Materials) != 1 || !strings.HasPrefix(result.Materials[0].PublishedAt, "2026-12-29")) {
			t.Error("缺失网页日期")
		}
	}
	message := map[string]any{"role": "assistant", "content": "虚构的搜索结果"}
	name, query, reason := "", "", "stop"
	switch {
	case tc.name == "模型未选择" && round == 1:
	case tc.web != "" && round == 1:
		name, query = "web_search", tc.web
	case tc.site != "" && (round == 1 || tc.web != "" && round == 2):
		name, query = "site_search", tc.site
	case tc.name == "仅本圈" && round == 2:
		name = "get_post"
	case tc.name == "三条新闻":
		message["content"] = `{"content":"2026年12月29日，科技展、新实验室和开源峰会开幕。","used_sources":[1,2,3,2]}`
	case tc.name == "联网" || tc.name == "模型未选择":
		message["content"] = `{"content":"2026年12月29日，科技展官方说明称展览开幕。可核实的新闻不足三条。","used_sources":[1,1]}`
	case tc.name == "对照":
		message["content"] = `{"content":"官方说明提到展览开幕，站内实测分享了拍摄经验。","used_sources":[1,2]}`
	case tc.name == "仅本圈":
		message["content"] = `{"content":"夜景摄影先锁定焦点。","used_sources":[1]}`
	case tc.site != "":
		message["content"] = `{"content":"本站讨论过夜景摄影。","used_sources":[1]}`
	}
	if name != "" {
		args := fmt.Sprintf(`{"query":%q}`, query)
		if name == "get_post" {
			args = fmt.Sprintf(`{"post_id":"%s"}`, target)
		}
		message["content"], reason = "", "tool_calls"
		message["tool_calls"] = []any{map[string]any{"type": "function", "id": fmt.Sprintf("call%d", round), "function": map[string]any{"name": name, "arguments": args}}}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"id": "m", "object": "chat.completion", "model": "it-reply", "choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": reason}}})
}
