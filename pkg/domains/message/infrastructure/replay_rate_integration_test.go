//go:build integration

package infrastructure_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"interestBar/pkg/domains/message/application"
	"interestBar/pkg/domains/message/domain"
	"interestBar/pkg/domains/message/infrastructure"
	messagehttp "interestBar/pkg/domains/message/interfaces/http"
	redispkg "interestBar/pkg/server/storage/redis"
	"interestBar/pkg/shared/appctx/hertzadapter"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func (e *msgEnv) checkPairRows(t *testing.T, a, b uuid.UUID, wantConversations, wantMembers int64) {
	t.Helper()
	low, high := domain.OrderPair(a, b)
	var conversations, members int64
	if err := e.db.Model(&domain.Conversation{}).Where("user_low = ? AND user_high = ?", low, high).Count(&conversations).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.db.Model(&domain.ConversationMember{}).
		Where("(user_id = ? AND peer_id = ?) OR (user_id = ? AND peer_id = ?)", a, b, b, a).Count(&members).Error; err != nil {
		t.Fatal(err)
	}
	if conversations != wantConversations || members != wantMembers {
		t.Errorf("conversation/member rows = %d/%d, want %d/%d", conversations, members, wantConversations, wantMembers)
	}
}

func checkRateCounts(t *testing.T, a uuid.UUID, messages, conversations int64) {
	t.Helper()
	for key, want := range map[string]int64{
		redispkg.GetMessageRateMinuteKey(a.String()):  messages,
		redispkg.GetMessageRateDayKey(a.String()):     messages,
		redispkg.GetMessageRateNewConvKey(a.String()): conversations,
	} {
		if got := rateCount(t, key); got != want {
			t.Errorf("%s = %d, want %d", key, got, want)
		}
	}
}

// #276：走真实 HTTP 处理器、发送服务、PG 和 Redis，注入已登录用户和允许私信的关系。
func TestSend_ReplayNewConversation429(t *testing.T) {
	t.Parallel()
	e := newMsgEnv(t)
	u := e.newUsers(t, 3)
	a, b, c := u[0], u[1], u[2]
	registerRateKeys(t, a)
	h := messagehttp.NewHandler(e.newRateLimitedSvc(t, domain.SendRateLimits{PerMinute: 20, PerDay: 100, NewConversationsPerDay: 1}))
	post := func(to uuid.UUID, key string, status int) application.MessageVO {
		t.Helper()
		rc := &app.RequestContext{}
		rc.Request.Header.SetMethod(http.MethodPost)
		rc.Request.SetRequestURI("/message/send")
		rc.Request.Header.SetContentTypeBytes([]byte("application/json"))
		rc.Request.SetBodyString(fmt.Sprintf(`{"receiver_id":%q,"content":"hi","client_msg_id":%q}`, to.String(), key))
		ac := hertzadapter.New(t.Context(), rc)
		ac.SetLoginID(a.String())
		h.Send(ac)
		var resp struct {
			Message string                `json:"message"`
			Data    application.MessageVO `json:"data"`
		}
		if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil || rc.Response.StatusCode() != status {
			t.Fatalf("send status=%d body=%s err=%v, want %d", rc.Response.StatusCode(), rc.Response.Body(), err, status)
		}
		if status == http.StatusTooManyRequests && !strings.Contains(resp.Message, domain.ErrNewConversationLimited.Error()) {
			t.Errorf("unexpected 429 reason: %s", resp.Message)
		}
		return resp.Data
	}
	key := newKey()
	first := post(b, key, http.StatusOK)
	if first.ID == "" || first.ConversationID == "" {
		t.Fatalf("missing message: %+v", first)
	}
	updated := func() time.Time {
		t.Helper()
		var conv domain.Conversation
		if err := e.db.Where("id = ?", first.ConversationID).Take(&conv).Error; err != nil {
			t.Fatal(err)
		}
		return conv.UpdateTime
	}
	before := updated()
	for _, peer := range []uuid.UUID{c, b} {
		if got := post(peer, key, http.StatusOK); got != first {
			t.Errorf("replay = %+v, want %+v", got, first)
		}
	}
	if after := updated(); !after.Equal(before) {
		t.Errorf("replay changed conversation update_time: %v -> %v", before, after)
	}
	e.checkPairRows(t, a, c, 0, 0)
	post(c, newKey(), http.StatusTooManyRequests)
	if got := e.countSent(t, a); got != 1 {
		t.Errorf("sent = %d, want 1", got)
	}
	checkRateCounts(t, a, 1, 1)
}

func (e *msgEnv) seedEmptyConversation(t *testing.T, a, b uuid.UUID, withMembers bool) uuid.UUID {
	t.Helper()
	low, high := domain.OrderPair(a, b)
	conv := domain.Conversation{ID: sharedomain.NewID(), Type: domain.ConversationTypeDirect, UserLow: &low, UserHigh: &high}
	if err := e.db.Create(&conv).Error; err != nil {
		t.Fatal(err)
	}
	if withMembers {
		for _, pair := range [][2]uuid.UUID{{a, b}, {b, a}} {
			member := domain.ConversationMember{ID: sharedomain.NewID(), ConversationID: conv.ID, UserID: pair[0], PeerID: &pair[1]}
			if err := e.db.Create(&member).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	return conv.ID
}

// 外层事务正常提交时，重放创建的行仍应回滚到保存点，且不影响同一事务内的真实发送。
func TestSend_ReplayInOuterTransaction(t *testing.T) {
	t.Parallel()
	e := newMsgEnv(t)
	u := e.newUsers(t, 3)
	a, b, c := u[0], u[1], u[2]
	key := newKey()
	err := e.db.Transaction(func(tx *gorm.DB) error {
		repo := infrastructure.NewRepository(tx)
		first, err := repo.SendDirect(t.Context(), a, b, domain.MessageTypeText, "first", testLimit, &key)
		if err != nil {
			return err
		}
		retry, err := repo.SendDirect(t.Context(), a, c, domain.MessageTypeText, "retry", testLimit, &key)
		if err != nil {
			return err
		}
		if !retry.Replayed || retry.Created || retry.Message.ID != first.Message.ID || retry.Remaining == nil || *retry.Remaining != testLimit {
			return fmt.Errorf("unexpected replay in nested transaction: %+v", retry)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e.checkPairRows(t, a, b, 1, 2)
	e.checkPairRows(t, a, c, 0, 0)
}

// #276：旧版本重放可能只留下会话行。第一条真实消息必须消耗名额。
func TestSend_EmptyConversationCountsOnFirstMessage(t *testing.T) {
	t.Parallel()
	e := newMsgEnv(t)
	u := e.newUsers(t, 3)
	a, b, c := u[0], u[1], u[2]
	registerRateKeys(t, a)
	svc := e.newRateLimitedSvc(t, domain.SendRateLimits{PerMinute: 20, PerDay: 100, NewConversationsPerDay: 1})
	convID := e.seedEmptyConversation(t, a, b, false)
	e.seedEmptyConversation(t, a, c, true)
	if sent, err := svc.Send(t.Context(), a, b, "first"); err != nil || sent.ConversationID != convID.String() {
		t.Fatalf("first send = %+v, err = %v", sent, err)
	}
	e.checkPairRows(t, a, b, 1, 2)
	checkRateCounts(t, a, 1, 1)
	if _, err := svc.Send(t.Context(), a, c, "next"); !errors.Is(err, domain.ErrNewConversationLimited) {
		t.Errorf("next peer err=%v, want new conversation limit", err)
	}
	// 双方都隐藏会话，历史消息仍在，继续对话不再占名额。
	for _, user := range []uuid.UUID{a, b} {
		if err := svc.DeleteConversation(t.Context(), user, convID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Send(t.Context(), a, b, "again"); err != nil {
		t.Fatal(err)
	}
	checkRateCounts(t, a, 2, 1)
}

// 同键并发投递至不同接收方，只允许一条消息、一个会话；不同键并发首发至同一旧空会话，只占一个新会话名额。
func TestSend_ConcurrentReplayRate(t *testing.T) {
	t.Parallel()
	e := newMsgEnv(t)
	const n = 8
	u := e.newUsers(t, n+2)
	a, b := u[0], u[1]
	registerRateKeys(t, a)
	svc := e.newRateLimitedSvc(t, domain.SendRateLimits{PerMinute: 20, PerDay: 100, NewConversationsPerDay: 20})
	e.seedEmptyConversation(t, a, b, true)
	key := newKey()
	results := make([]*application.SendVO, 2*n)
	errs := make([]error, 2*n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range results {
		wg.Go(func() {
			var peer uuid.UUID
			var k string
			if i < n {
				peer, k = u[i+2], key
			} else {
				peer, k = b, newKey()
			}
			<-start
			results[i], errs[i] = svc.SendWithClientMsgID(t.Context(), a, peer, "hi", k)
		})
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		if i < n && results[i].ID != results[0].ID {
			t.Errorf("send %d id=%s, want %s", i, results[i].ID, results[0].ID)
		}
	}
	if sent := e.countSent(t, a); sent != n+1 {
		t.Errorf("sent = %d, want %d", sent, n+1)
	}
	winner := e.member(t, results[0].ConversationID, a)
	if winner.PeerID == nil {
		t.Fatal("missing peer on direct conversation")
	}
	for _, peer := range u[2:] {
		if peer == *winner.PeerID {
			e.checkPairRows(t, a, peer, 1, 2)
		} else {
			e.checkPairRows(t, a, peer, 0, 0)
		}
	}
	e.checkPairRows(t, a, b, 1, 2)
	checkRateCounts(t, a, n+1, 2)
}

// 在消息 INSERT 后触发发送方计数溢出，验证事务整体回滚，Redis 的三项预占全部退还。
func TestSend_TransactionFailureRefund(t *testing.T) {
	t.Parallel()
	e := newMsgEnv(t)
	u := e.newUsers(t, 3)
	a, b, c := u[0], u[1], u[2]
	registerRateKeys(t, a)
	svc := e.newRateLimitedSvc(t, domain.SendRateLimits{PerMinute: 1, PerDay: 1, NewConversationsPerDay: 1})
	conv := e.seedEmptyConversation(t, a, b, true)
	if err := e.db.Model(&domain.ConversationMember{}).Where("conversation_id = ? AND user_id = ?", conv, a).
		Update("sent_count", math.MaxInt32).Error; err != nil {
		t.Fatal(err)
	}
	key := newKey()
	_, err := svc.SendWithClientMsgID(t.Context(), a, b, "failed", key)
	var pgErr interface{ SQLState() string }
	if !errors.As(err, &pgErr) || pgErr.SQLState() != "22003" {
		t.Fatalf("send err = %v, want PG numeric overflow", err)
	}
	if got := e.countSent(t, a); got != 0 {
		t.Errorf("sent = %d, want 0 after rollback", got)
	}
	checkRateCounts(t, a, 0, 0)
	if _, err := svc.SendWithClientMsgID(t.Context(), a, c, "retry", key); err != nil {
		t.Fatal(err)
	}
	checkRateCounts(t, a, 1, 1)
}
