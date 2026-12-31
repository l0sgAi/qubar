//go:build integration

package infrastructure_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"interestBar/pkg/domains/circle/application"
	"interestBar/pkg/domains/circle/domain"
	"interestBar/pkg/domains/circle/infrastructure"
	redispkg "interestBar/pkg/server/storage/redis"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/modelconfig"
	"interestBar/pkg/shared/modelsettings"
	"interestBar/pkg/shared/testkit"
	"interestBar/pkg/util/crypto"

	"github.com/google/uuid"
)

func fixtureCategory(t *testing.T) uuid.UUID {
	t.Helper()
	id := sharedomain.NewID()
	testkit.CleanupRows(t, "domains.category", "id", id)
	if err := testkit.PG(t).Exec("INSERT INTO domains.category (id,name) VALUES (?,?)", id, id.String()).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

// 真实 PG/Redis。使用可手动放行的模型替身，确保成功响应不等模型。
type interestFixture struct {
	modelconfig.Repository
	cfg     modelconfig.Config
	release chan struct{}
	started chan application.ClassificationInput
}

func (f *interestFixture) Load(context.Context) (modelconfig.Config, error)    { return f.cfg, nil }
func (f *interestFixture) Reserve(context.Context, uuid.UUID, uuid.UUID) error { return nil }
func (f *interestFixture) Classify(ctx context.Context, _ modelconfig.Config, _ string, in application.ClassificationInput) (application.ClassificationResult, error) {
	select {
	case f.started <- in:
	case <-ctx.Done():
		return application.ClassificationResult{}, ctx.Err()
	}
	select {
	case <-f.release:
		return application.ClassificationResult{Primary: 1, Secondary: []int{2}, Tags: []string{"AI 绘画", "Stable Diffusion"}}, nil
	case <-ctx.Done():
		return application.ClassificationResult{}, ctx.Err()
	}
}

func TestCreateCircleInterests(t *testing.T) {
	t.Parallel()
	ctx, db := t.Context(), testkit.PG(t)
	testkit.Redis(t)
	art, tech := fixtureCategory(t), fixtureCategory(t)
	owner := sharedomain.NewID()
	key, err := crypto.Encrypt("fixture", "demo")
	if err != nil {
		t.Fatal(err)
	}
	f := &interestFixture{cfg: modelconfig.Config{Enabled: true, Protocol: "openai", BaseURL: "https://8.8.8.8/v1", Model: "demo", EncryptedKey: key}, release: make(chan struct{}), started: make(chan application.ClassificationInput)}
	repo, cache := infrastructure.NewCircleRepository(db), infrastructure.NewCircleBaseCache()
	members := infrastructure.NewMemberRepository(db)
	svc := application.NewCircleService(repo, members, cache, infrastructure.NewCircleStatsCache(), infrastructure.NewJoinedCirclesCache(), nil, nil)
	catalog := func(context.Context) ([]application.CategoryOption, error) {
		return []application.CategoryOption{{ID: art, Name: "艺术设计"}, {ID: tech, Name: "科技数码"}}, nil
	}
	svc.SetClassification(application.NewClassification(modelsettings.Manager{Repo: f, DataKey: "fixture"}, catalog, f, f, infrastructure.NewInterestStore(db), cache))
	input := application.CreateCircleInput{Name: "AI 绘画交流" + sharedomain.NewID().String(), Description: "晒作品，互相改构图，也聊 Stable Diffusion 工作流", Rule: "不发无关内容"}
	testkit.CleanupRows(t, "domains.circle", "name", input.Name)
	testkit.CleanupRows(t, "domains.circle_member", "user_id", owner)
	if err := svc.CreateCircle(ctx, owner, input); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-f.started:
		if got.Name != input.Name || got.Description != input.Description || got.Rule != input.Rule || len(got.Categories) != 2 {
			t.Fatal("模型输入与本次提交不一致")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("未在建圈返回后收到异步请求")
	}
	var c domain.Circle
	if err := db.Where("name = ?", input.Name).Take(&c).Error; err != nil || c.CategoryID != nil {
		t.Fatalf("初始分类未落 NULL %v", err)
	}
	member, err := members.GetMember(ctx, c.ID, owner)
	if err != nil || member.Role != domain.MemberRoleOwner {
		t.Fatalf("未保留圈主 %v", err)
	}
	testkit.CleanupKeys(t, redispkg.GetCircleInfoKey(c.ID), redispkg.GetCircleStatsKey(c.ID))
	if err := cache.SetBase(ctx, c.ID, &domain.CircleBaseInfo{ID: c.ID}); err != nil {
		t.Fatal(err)
	}
	close(f.release)
	testkit.Eventually(t, 4*time.Second, 20*time.Millisecond, "未失效建圈缓存", func() bool {
		n, err := redispkg.Client.Exists(ctx, redispkg.GetCircleInfoKey(c.ID)).Result()
		return err == nil && n == 0
	})
	var ok bool
	if err := db.Raw(`SELECT category_id=? AND category_source='auto' AND interest_version=1 AND secondary_category_ids=jsonb_build_array(?::text) AND interest_tags='["AI 绘画","Stable Diffusion"]'::jsonb FROM domains.circle WHERE id=?`, art, tech.String(), c.ID).Scan(&ok).Error; err != nil || !ok {
		t.Fatalf("主辅分类或标签不一致 %v", err)
	}
	detail, err := svc.GetCircleDetail(ctx, uuid.Nil, c.ID)
	if err != nil || detail.CategoryID == nil || *detail.CategoryID != art {
		t.Fatalf("访客读取主分类失败 %v", err)
	}
	body, _ := json.Marshal(detail)
	if strings.Contains(string(body), tech.String()) || strings.Contains(string(body), "interest_tags") || strings.Contains(string(body), "secondary_category") {
		t.Fatal("泄漏内部分类")
	}
	for _, role := range []int16{domain.MemberRoleMember, domain.MemberRoleAdmin} {
		user := sharedomain.NewID()
		if err := db.Create(&domain.CircleMember{ID: sharedomain.NewID(), CircleID: c.ID, UserID: user, Role: role, Status: domain.MemberStatusNormal}).Error; err != nil {
			t.Fatal(err)
		}
		testkit.CleanupRows(t, "domains.circle_member", "user_id", user)
		if err := svc.UpdateCircleProfile(ctx, user, c.ID, application.UpdateCircleProfileInput{CategoryID: &tech}); !application.IsNotCircleOwnerErr(err) && !application.IsNotCircleAdminErr(err) {
			t.Fatal("非圈主编辑分类未被拒绝")
		}
	}
	for _, id := range []uuid.UUID{tech, uuid.Nil} {
		if err := svc.UpdateCircleProfile(ctx, owner, c.ID, application.UpdateCircleProfileInput{CategoryID: &id}); err != nil {
			t.Fatal(err)
		}
		got, err := repo.GetByID(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if id == tech && (got.CategoryID == nil || *got.CategoryID != tech || got.CategorySource != "manual") {
			t.Fatal("人工选择未生效")
		}
		if id == uuid.Nil && (got.CategoryID != nil || got.CategorySource != "cleared") {
			t.Fatal("清除未落 NULL")
		}
		if err := db.Raw("SELECT secondary_category_ids='[]'::jsonb FROM domains.circle WHERE id=?", c.ID).Scan(&ok).Error; err != nil || !ok {
			t.Fatal("主辅重复")
		}
	}
}

func TestCircleInterestConditionalWrite(t *testing.T) {
	t.Parallel()
	ctx, db := t.Context(), testkit.PG(t)
	repo, store := infrastructure.NewCircleRepository(db), infrastructure.NewInterestStore(db)
	a, b := fixtureCategory(t), fixtureCategory(t)
	v := domain.Interests{Primary: a, Secondary: []uuid.UUID{b}, Tags: []string{"构图"}}
	create := func() *domain.Circle {
		c := newCircle(t, "")
		if err := repo.Create(ctx, c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	for _, field := range []string{"name", "description", "rule", "join_type", "deleted", "category_id", "clear", "revert"} {
		c := create()
		var err error
		switch field {
		case "clear":
			id := uuid.Nil
			err = repo.Update(ctx, c.ID, domain.CircleUpdateFields{CategoryID: &id})
		case "revert":
			rule := "新的圈规"
			if err = repo.Update(ctx, c.ID, domain.CircleUpdateFields{Rule: &rule}); err != nil {
				t.Fatal(err)
			}
			err = repo.Update(ctx, c.ID, domain.CircleUpdateFields{Rule: &c.Rule})
		default:
			values := map[string]any{"name": sharedomain.NewID().String(), "description": "更新简介", "rule": "更新圈规", "join_type": 2, "deleted": 1, "category_id": b}
			err = db.Model(&domain.Circle{}).Where("id = ?", c.ID).UpdateColumn(field, values[field]).Error
		}
		if err != nil {
			t.Fatal(err)
		}
		if current, err := store.Current(ctx, *c); err != nil || current {
			t.Fatalf("%s 外发快照仍有效 %v", field, err)
		}
		if saved, err := store.Apply(ctx, *c, v); err != nil || saved {
			t.Fatalf("%s 允许迟到写 %v", field, err)
		}
	}
	c := create()
	if err := db.Model(c).Update("hot", 42).Error; err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	var count atomic.Int32
	for range 5 {
		group.Go(func() {
			ok, err := store.Apply(ctx, *c, v)
			if err != nil {
				t.Error(err)
			}
			if ok {
				count.Add(1)
			}
		})
	}
	group.Wait()
	if count.Load() != 1 {
		t.Fatal("重复任务未做到仅写一次")
	}
	c = create()
	if err := db.Exec("UPDATE domains.category SET status=0 WHERE id=?", b).Error; err != nil {
		t.Fatal(err)
	}
	if ok, err := store.Apply(ctx, *c, v); ok || !errors.Is(err, domain.ErrInactiveCategory) {
		t.Fatal("停用分类仍写入")
	}
	for _, id := range []uuid.UUID{b, sharedomain.NewID()} {
		if err := repo.Update(ctx, c.ID, domain.CircleUpdateFields{CategoryID: &id}); !errors.Is(err, domain.ErrInactiveCategory) {
			t.Fatal("人工设置无效分类")
		}
	}
	got, err := repo.GetByID(ctx, c.ID)
	if err != nil || got.CategoryID != nil {
		t.Fatal("发生部分写入")
	}
}
