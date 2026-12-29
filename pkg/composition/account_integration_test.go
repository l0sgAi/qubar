//go:build integration

package composition

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"interestBar/pkg/composition/hertzadapter"
	"interestBar/pkg/conf"
	authapp "interestBar/pkg/domains/auth/application"
	authdomain "interestBar/pkg/domains/auth/domain"
	authinfra "interestBar/pkg/domains/auth/infrastructure"
	messagedomain "interestBar/pkg/domains/message/domain"
	noticeapp "interestBar/pkg/domains/notice/application"
	userapp "interestBar/pkg/domains/user/application"
	userdomain "interestBar/pkg/domains/user/domain"
	userinfra "interestBar/pkg/domains/user/infrastructure"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"
	"interestBar/pkg/util/password"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/google/uuid"
	"github.com/sa-tokens/sa-token-go/stputil"
)

func accountFixture(t *testing.T) (*messageEnv, uuid.UUID) {
	t.Helper()
	initStreamSaToken(t)
	e := setupMessage(t)
	id := e.insertUser(t, "it254", 0, 1, 0)
	testkit.CleanupKeys(t, redispkg.GetUserBlockedKey(id), redispkg.GetAuthSessionsKey(id.String()),
		redispkg.GetAuthSessionMetaKey(id.String()), streamSaTokenPrefix+"session:"+id.String())
	return e, id
}

func cleanupTerminal(t *testing.T, id uuid.UUID, device, token string) {
	t.Helper()
	p := streamSaTokenPrefix
	testkit.CleanupKeys(t, p+"token:"+token, p+"token-session:"+token, p+"renew:"+token, p+"account:"+id.String()+":"+device)
}

func TestAccountInvalidation(t *testing.T) {
	t.Parallel()
	for _, action := range []userdomain.AccountAction{userdomain.DisableAccount, userdomain.DeleteAccount} {
		t.Run(string(action), func(t *testing.T) {
			t.Parallel()
			e, id := accountFixture(t)
			ctx, uid := t.Context(), id.String()
			other := e.insertUser(t, "it254 peer", 0, 1, 0)
			otherToken := globalLogin(t, other.String(), "web")
			hash, err := password.Hash("fixture-password")
			if err != nil {
				t.Fatal(err)
			}
			store := NewUserSessionStore(e.db)
			if err := store.UpdatePassword(uid, hash); err != nil {
				t.Fatal(err)
			}
			svc := authapp.NewAuthService(authinfra.NewSaTokenSession(), store, nil, nil, nil, nil, authinfra.NewSessionIndex())
			input := authapp.LoginInput{Email: uid + "@it.qubar.local", Password: "fixture-password"}
			users := newUserService(NewDeps())
			h := server.New(server.WithDisablePrintRoute(true))
			registerUser(hertzadapter.ForEngine(h), users, RequireLogin, OptionalLogin)
			checkGet := func(token string, status int) {
				t.Helper()
				w := ut.PerformRequest(h.Engine, http.MethodGet, "/user/get", nil, ut.Header{Key: conf.Config.SaToken.TokenName, Value: token})
				if w.Code != status {
					t.Fatalf("GET /user/get = %d, want %d", w.Code, status)
				}
			}

			// 两台新终端、一台旧设备（仅账号映射，没有索引）。
			tokens := []string{globalLogin(t, uid, "web")}
			for _, device := range []string{"web", "mobile"} {
				input.Terminal = authapp.TerminalInput{Device: device, DeviceID: sharedomain.NewID().String()}
				login, err := svc.Login(ctx, input)
				if err != nil {
					t.Fatal(err)
				}
				cleanupTerminal(t, id, authdomain.TerminalDevice(device, login.DeviceID), login.Token)
				tokens = append(tokens, login.Token)
				checkGet(login.Token, http.StatusOK)
			}
			stale, err := userinfra.NewUserCache().GetUser(ctx, id)
			if err != nil || stale == nil {
				t.Fatalf("missing warm cache: %v", err)
			}
			if err := DeactivateAccount(ctx, e.db, id, action); err != nil {
				t.Fatal(err)
			}
			for _, token := range tokens {
				checkGet(token, http.StatusUnauthorized)
				assertRejected(t, token)
				if _, err := stputil.GetTokenInfo(token); err == nil {
					t.Fatal("token still valid in sa-token")
				}
			}
			checkGet(otherToken, http.StatusOK)
			if _, err := svc.Login(ctx, input); !authapp.IsAccountDisabledErr(err) && !authapp.IsInvalidCredentialsErr(err) {
				t.Fatalf("login after deactivation: %v", err)
			}
			if err := userinfra.NewUserCache().SetUser(ctx, id, stale); !errors.Is(err, userdomain.ErrAccountBlocked) {
				t.Fatalf("late refill: %v", err)
			}
			n, err := redispkg.Client.Exists(ctx, redispkg.GetUserInfoKey(id), redispkg.GetAuthSessionsKey(uid),
				redispkg.GetAuthSessionMetaKey(uid), streamSaTokenPrefix+"session:"+uid).Result()
			if n != 0 || err != nil {
				t.Fatalf("stale keys: %d, %v", n, err)
			}
			// 旧实例晚写的资料也不能从缓存进入私信授权或会话摘要。
			if err := redispkg.SetJSONCompressed(redispkg.GetUserInfoKey(id), stale, time.Minute); err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.Send(ctx, id, other, "denied"); !errors.Is(err, messagedomain.ErrSenderUnavailable) {
				t.Fatalf("send as blocked user: %v", err)
			}
			if _, err := e.svc.Send(ctx, other, id, "denied"); !errors.Is(err, messagedomain.ErrRecipientNotFound) {
				t.Fatalf("send to blocked user: %v", err)
			}
			briefs, err := userapp.NewUserFacade(users).GetBriefs(ctx, []string{uid, other.String()})
			if err != nil || len(briefs) != 1 || briefs[other.String()].ID != other.String() {
				t.Fatalf("unexpected visible user set: %v", err)
			}
			var old, current userdomain.SysUser
			if err := e.db.First(&old, "id = ?", id).Error; err != nil {
				t.Fatal(err)
			}
			if err := DeactivateAccount(ctx, e.db, id, action); err != nil {
				t.Fatal(err)
			}
			if err := e.db.First(&current, "id = ?", id).Error; err != nil {
				t.Fatal(err)
			}
			if !old.UpdateTime.Equal(current.UpdateTime) || current.Status != 0 || (current.Deleted == 1) != (action == userdomain.DeleteAccount) {
				t.Fatal("unexpected state after repeated action")
			}
		})
	}
}

func TestAccountInvalidationFailure(t *testing.T) {
	t.Parallel()
	e, id := accountFixture(t)
	ctx, uid := t.Context(), id.String()
	token := globalLogin(t, uid, "web")
	repo := userinfra.NewAccountRepository(e.db)
	cache := userinfra.NewUserCache()
	failure := errors.New("injected failure")
	// 阻断写失败，数据库不能提交一个仍然允许旧会话的禁用状态。
	if err := repo.Deactivate(ctx, id, userdomain.DisableAccount, func() error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("missing block error: %v", err)
	}
	assertLoggedIn(t, token, uid)
	// sa-token 客户端仍可读，独立的阻断检查若失败也不应放行。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, ok := authenticate(canceled, stputil.GetManager(), token); ok {
		t.Fatal("accepted token without a successful account check")
	}
	hub := noticeapp.NewStreamHub(5, 50)
	t.Cleanup(hub.Stop)
	hub.SetCountReader(func(context.Context, uuid.UUID) (int64, error) { return 0, nil })
	base := startNoticeStreamServer(t, hub)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	stream := openStream(t, client, base, token)

	// Redis 已阻断，但事务在提交前回滚。数据库仍正常，旧 token、资料及新签发仍须拒绝。
	err := repo.Deactivate(ctx, id, userdomain.DeleteAccount, func() error {
		if err := cache.BlockUser(ctx, id); err != nil {
			return err
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("rollback: %v", err)
	}
	u, err := userinfra.NewUserRepository(e.db).GetByID(ctx, id)
	if err != nil || u == nil || u.Status != 1 {
		t.Fatalf("database not rolled back: %v", err)
	}
	assertRejected(t, token)
	if u, err := newUserService(NewDeps()).GetByID(ctx, id); u != nil || err != nil {
		t.Fatalf("user visible while blocked: %v", err)
	}
	err = NewUserSessionStore(e.db).WhileActive(ctx, uid, func() error { return errors.New("issued") })
	if !authapp.IsAccountDisabledErr(err) {
		t.Fatalf("issue while blocked: %v", err)
	}
	hub.Push(id, sseEventDMMessage, []byte("{}"))
	events := stream.collectUntil(t, 3*time.Second, "auth-expired", func(events []sseEvent) bool {
		_, ok := findEvent(events, "auth-expired")
		return ok
	})
	if _, ok := findEvent(events, sseEventDMMessage); ok || !stream.waitClosed(3*time.Second) {
		t.Fatal("blocked SSE connection still received messages or stayed open")
	}

	// 数据库已提交而终端清理失败，标记仍然阻断未删除的旧 token。再次执行完成补偿。
	err = userapp.DeactivateAccount(ctx, repo, cache, func(context.Context, uuid.UUID) error { return failure }, id, userdomain.DeleteAccount)
	if !errors.Is(err, userapp.ErrSessionCleanup) || !errors.Is(err, failure) {
		t.Fatalf("missing cleanup error: %v", err)
	}
	if _, err := stputil.GetTokenInfo(token); err != nil {
		t.Fatal("fixture expected a surviving token")
	}
	assertRejected(t, token)
	if err := DeactivateAccount(ctx, e.db, id, userdomain.DeleteAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := stputil.GetTokenInfo(token); err == nil {
		t.Fatal("retry did not remove token")
	}
}

// 真实 OAuth 用户存储 + 本地提供方替身，覆盖正常补绑、登录、禁用、软删除和邮箱变化。
type accountOAuth struct {
	authdomain.OAuthProvider
	info authdomain.OAuthUserInfo
}

func (p *accountOAuth) Name() string                                  { return "google" }
func (p *accountOAuth) Get(string) authdomain.OAuthProvider           { return p }
func (p *accountOAuth) UserLookupField() string                       { return "google_id" }
func (p *accountOAuth) Exchange(context.Context, string) (any, error) { return "fixture", nil }
func (p *accountOAuth) FetchUser(context.Context, any) (*authdomain.OAuthUserInfo, error) {
	return &p.info, nil
}

func TestAccountOAuthStatus(t *testing.T) {
	t.Parallel()
	e, id := accountFixture(t)
	ctx, uid := t.Context(), id.String()
	provider := &accountOAuth{info: authdomain.OAuthUserInfo{ProviderID: sharedomain.NewID().String(), Email: uid + "@it.qubar.local"}}
	svc := authapp.NewAuthService(authinfra.NewSaTokenSession(), NewUserSessionStore(e.db), nil, nil, provider, nil, authinfra.NewSessionIndex())
	login := func() (*authapp.OAuthLoginResult, error) {
		return svc.OAuthExchange(ctx, provider.Name(), "fixture", authapp.TerminalInput{})
	}
	result, err := login()
	if err != nil {
		t.Fatal(err)
	}
	cleanupTerminal(t, id, authdomain.TerminalDevice("web", result.DeviceID), result.Token)
	if result.User.ID != uid || result.User.GoogleID != provider.info.ProviderID {
		t.Fatal("OAuth identity was not bound to existing user")
	}
	assertLoggedIn(t, result.Token, uid)
	for _, action := range []userdomain.AccountAction{userdomain.DisableAccount, userdomain.DeleteAccount} {
		if err := DeactivateAccount(ctx, e.db, id, action); err != nil {
			t.Fatal(err)
		}
		assertRejected(t, result.Token)
		provider.info.Email = sharedomain.NewID().String() + "@it.qubar.local"
		testkit.CleanupRows(t, "domains.users", "email", provider.info.Email)
		if res, err := login(); !authapp.IsAccountDisabledErr(err) || res != nil {
			t.Fatalf("OAuth after %s: %v", action, err)
		}
	}
}
