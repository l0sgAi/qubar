package application

import (
	"strings"
	"testing"

	"interestBar/pkg/domains/aiagent/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

func TestReplyIntentPolicy(t *testing.T) {
	t.Parallel()
	a := &domain.AiAgent{Name: "机器人", LinkedUserID: sharedomain.NewID()}
	thread := &ReplyThread{Mentions: []uuid.UUID{a.LinkedUserID}}
	intent := func(q string) replyIntent {
		return understandReply(a, &PostBrief{Title: "无关标题"}, &replyRun{source: domain.TriggerSourceMention, trigger: &CommentEvent{Content: q, thread: thread}})
	}
	all := EffectivePolicy{ReplyToolsConfig: domain.ReplyToolsConfig{SiteSearch: true, WebSearch: true, GetPost: true, Scope: domain.ScopeAllPublic, WebDailyQuota: 3}}
	for _, q := range []string{"@机器人不要搜索，直接答", "不要搜索，直接回答", "谢谢，帮我把刚才的回答缩成一句，不用查。", "不用搜了", "别搜，直接回答", "不要再搜了", "不要调用任何工具", "Don't search, summarize this", "No search please", "Do not look up anything"} {
		if intent(q).narrow(all).Enabled() {
			t.Errorf("未阻止检索 %s", q)
		}
	}
	for _, q := range []string{"只搜本站", "别搜外网", "不要搜索互联网，只查本站", "不要上网", "只在本圈找夜景摄影经验，别上网。", "Only search this site", "Do not browse the web", "No web search please"} {
		p := intent(q).narrow(all)
		if p.WebSearch || !p.SiteSearch {
			t.Errorf("站内授权错误 %s %+v", q, p)
		}
	}
	for _, q := range []string{"你能联网吗？", "本站真好，谢谢", "如何关闭联网？"} {
		if i := intent(q); i.requireWeb || i.requireSite {
			t.Error("闲聊不应强制检索", q)
		}
	}
	if i := intent("请联网查新加坡科技新闻 @机器人"); strings.Contains(i.question, "@") || !i.requireWeb {
		t.Error("末尾点名处理失败")
	}
	if p := intent("只在这个圈子里搜摄影经验").narrow(all); p.Scope != domain.ScopeCurrentCircle || p.WebSearch {
		t.Fatal("未收窄到本圈")
	}
	if p := intent("只上网查资料").narrow(all); !p.WebSearch || p.SiteSearch || p.GetPost {
		t.Fatal("未遵守仅联网")
	}
	for _, q := range []string{"帮我看私信", "你有站内消息吗", "查我的通知", "请联网核实"} {
		if i := intent(q); i.direct == "" || i.narrow(all).Enabled() {
			t.Error("应澄清或拒绝", q)
		}
	}
	i := understandReply(a, &PostBrief{Title: "Web Search", Summary: "@机器人 请联网查今天的新加坡科技新闻"}, &replyRun{source: domain.TriggerSourceMention})
	if !i.requireWeb || strings.Contains(i.question, "@") {
		t.Fatal("发帖提及未识别当前公开问题")
	}
}

func TestReplyCommentPriority(t *testing.T) {
	t.Parallel()
	agents := make([]domain.AiAgent, 3)
	for i := range agents {
		agents[i] = domain.AiAgent{ID: sharedomain.NewID(), LinkedUserID: sharedomain.NewID(), Status: domain.AgentStatusEnabled, TriggerMode: domain.TriggerModeKeyword, TriggerKeywords: domain.KeywordsJSON{"摄影"}}
	}
	agents[1].TriggerMode = domain.TriggerModeManual
	thread := &ReplyThread{Mentions: []uuid.UUID{agents[2].LinkedUserID, agents[1].LinkedUserID}}
	thread.Parents[0].Author = agents[1].LinkedUserID
	evt := CommentEvent{thread: thread, Content: "摄影", UserID: sharedomain.NewID(), PostCircleID: sharedomain.NewID()}
	for _, n := range []int{2, 1, 0} {
		a, source := commentResponder(agents, evt)
		if a != &agents[n] || (source == domain.TriggerSourceMention) != (n != 0) {
			t.Fatalf("入口选择错误，预期第 %d 个", n)
		}
		if n == 2 {
			thread.Mentions = nil
		} else {
			thread.Parents[0] = ReplyTurn{}
		}
	}
}
