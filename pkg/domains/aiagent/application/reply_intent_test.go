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
	agent := &domain.AiAgent{Name: "miemie", LinkedUserID: sharedomain.NewID()}
	thread := &ReplyThread{Mentions: []uuid.UUID{agent.LinkedUserID}}
	thread.Parents[0] = ReplyTurn{ID: sharedomain.NewID(), Author: agent.LinkedUserID, Text: "前面讨论的是价格。"}
	post := &PostBrief{Title: "RTX 5090", Summary: "显卡"}
	for _, q := range []string{"@miemie 总结最近的大新闻。", "Go 1.26 有什么新特性", "C++ 内存模型怎么理解", "如何防范密码泄露", "微信昨晚崩了吗", "如何关闭私信通知", "多少钱？", "只看本圈", "不用查"} {
		prompt := buildUserPrompt(agent, post, &CommentEvent{Content: q, thread: thread})
		if !strings.Contains(prompt, q) || !strings.Contains(prompt, post.Title) || !strings.Contains(prompt, thread.Parents[0].Text) || strings.Contains(prompt, agent.LinkedUserID.String()) {
			t.Errorf("用户问题或公开上文缺失，或包含账号 ID：%s", q)
		}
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
