//go:build integration

package composition

import (
	"context"
	"testing"
	"time"

	circleapp "interestBar/pkg/domains/circle/application"
	circledomain "interestBar/pkg/domains/circle/domain"
	circleinfra "interestBar/pkg/domains/circle/infrastructure"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/testkit"

	"github.com/google/uuid"
)

// 只暂停已经取到 PG 快照的第一个请求，不阻塞建圈、邀请或其他访问者。
type delayedPrivateList struct {
	circledomain.CircleRepository
	ready  chan struct{}
	resume chan struct{}
}

func (r *delayedPrivateList) ListPrivateIDs(ctx context.Context) ([]uuid.UUID, error) {
	ids, err := r.CircleRepository.ListPrivateIDs(ctx)
	close(r.ready)
	select {
	case <-r.resume:
		return ids, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func checkInviteVisibility(t *testing.T, env *emailInviteEnv, viewer uuid.UUID, want bool) {
	t.Helper()
	visible, err := env.vis.CanView(t.Context(), viewer, env.circleID)
	if err != nil || visible != want {
		t.Errorf("单圈可见性 = %v，期望 %v，错误 %v", visible, want, err)
	}
	hidden, err := env.vis.HiddenCircleIDs(t.Context(), viewer)
	if err != nil || containsID(hidden, env.circleID) == want {
		t.Errorf("列表是否隐藏 = %v，期望 %v，错误 %v", containsID(hidden, env.circleID), !want, err)
	}
}

// #414：读取旧集合 → 新私密圈和待接受邀请提交 → 旧查询返回。
// 在途查询可以读到先前的快照，但不能改变任何后续请求的权限。
func TestEmailInvite_ConcurrentVisibility(t *testing.T) {
	t.Parallel()
	db := testkit.PG(t)
	testkit.Redis(t)
	testkit.Redpanda(t)
	r := &delayedPrivateList{circleinfra.NewCircleRepository(db), make(chan struct{}), make(chan struct{})}
	earlier := circleapp.NewCircleVisibility(r, circleinfra.NewMemberRepository(db))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := earlier.HiddenCircleIDs(ctx, uuid.Nil)
		done <- err
	}()
	select {
	case <-r.ready:
	case err := <-done:
		t.Fatalf("未读取快照：%v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	env := setupEmailInvite(t)
	email := sharedomain.NewID().String() + "@it.qubar.local"
	invitee := insertInviteUser(t, db, email)
	other := insertInviteUser(t, db, "")
	if _, err := env.svc.AddInviteEmails(ctx, env.owner, env.circleID, []string{email}); err != nil {
		t.Fatal(err)
	}
	invites, err := env.svc.ListMyInvites(ctx, invitee, 1, 20)
	if err != nil || len(invites.Data) != 1 || invites.Data[0].CircleID != env.circleID {
		t.Fatalf("待接受邀请不符：%v", err)
	}
	close(r.resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	assertRowCount(t, db, "SELECT count(*) FROM domains.circle_member WHERE circle_id = ? AND user_id = ?", 0, env.circleID, invitee)
	checkInviteVisibility(t, env, invitee, false)
	checkInviteVisibility(t, env, other, false)
	checkInviteVisibility(t, env, uuid.Nil, false)
	checkInviteVisibility(t, env, env.owner, true)
	if _, err := env.svc.RespondInviteEmail(ctx, invitee, invites.Data[0].InviteID, true); err != nil {
		t.Fatal(err)
	}
	checkInviteVisibility(t, env, invitee, true)
	checkInviteVisibility(t, env, other, false)
	checkInviteVisibility(t, env, uuid.Nil, false)
}
