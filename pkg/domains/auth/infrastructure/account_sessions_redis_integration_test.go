//go:build integration

package infrastructure_test

import (
	"testing"
	"time"

	"interestBar/pkg/domains/auth/domain"
	"interestBar/pkg/domains/auth/infrastructure"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"
)

func TestRevokeAccountSessions(t *testing.T) {
	t.Parallel()
	initSaToken(t)
	ctx, id := t.Context(), sharedomain.NewID()
	uid := id.String()
	idx := infrastructure.NewSessionIndex()
	session := infrastructure.NewSaTokenSession()
	indexed := login(t, session, uid, "web")
	unindexed := login(t, session, uid, "mobile")
	other := login(t, session, sharedomain.NewID().String(), "web")
	indexKey := redispkg.GetAuthSessionsKey(uid)
	testkit.CleanupKeys(t, indexKey, redispkg.GetAuthSessionMetaKey(uid))
	if err := idx.Add(ctx, uid, indexed, domain.TerminalMeta{}, time.Minute); err != nil {
		t.Fatal(err)
	}
	// 一个终端仅剩索引，另一个仅有映射。再制造一个读失败的映射，验证不会提前丢掉重试线索。
	if err := redispkg.Client.Del(ctx, saTokenPrefix+"account:"+uid+":web").Err(); err != nil {
		t.Fatal(err)
	}
	bad := saTokenPrefix + "account:" + uid + ":broken"
	testkit.CleanupKeys(t, bad)
	if err := redispkg.Client.HSet(ctx, bad, "wrong", "type").Err(); err != nil {
		t.Fatal(err)
	}
	if err := infrastructure.RevokeAccountSessions(ctx, id); err == nil {
		t.Fatal("expected mapping read failure")
	}
	if len(listIndex(t, idx, uid)) != 1 {
		t.Fatal("failed cleanup lost index")
	}
	if err := redispkg.Client.Del(ctx, bad).Err(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := infrastructure.RevokeAccountSessions(ctx, id); err != nil {
			t.Fatal(err)
		}
		if session.IsTokenAlive(indexed) || session.IsTokenAlive(unindexed) || !session.IsTokenAlive(other) ||
			tokenCount(t, uid) != 0 || len(listIndex(t, idx, uid)) != 0 {
			t.Fatal("incorrect terminal cleanup")
		}
	}
}
