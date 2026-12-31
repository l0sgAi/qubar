package application

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"interestBar/pkg/domains/circle/domain"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/modelconfig"
	"interestBar/pkg/shared/modelsettings"

	"github.com/google/uuid"
)

// 替代配置、目录和模型边界，数据库条件写与额度并发由集成测试覆盖。
type classificationFixture struct {
	cfg               modelconfig.Config
	admin             uuid.UUID
	options           []CategoryOption
	current           bool
	failure, quotaErr error
	calls, reserves   int
	in                ClassificationInput
	saved             domain.Interests
}

func (f *classificationFixture) Load(context.Context) (modelconfig.Config, error) { return f.cfg, nil }
func (f *classificationFixture) Save(_ context.Context, c modelconfig.Config, _ uuid.UUID) error {
	f.cfg = c
	return nil
}
func (f *classificationFixture) GetUserRole(_ context.Context, user uuid.UUID) (int, bool, error) {
	if user == f.admin {
		return 1, true, nil
	}
	return 0, true, nil
}
func (f *classificationFixture) Reserve(context.Context, uuid.UUID, uuid.UUID) error {
	f.reserves++
	return f.quotaErr
}
func (f *classificationFixture) Current(context.Context, domain.Circle) (bool, error) {
	return f.current, nil
}
func (f *classificationFixture) Apply(_ context.Context, _ domain.Circle, v domain.Interests) (bool, error) {
	f.saved = v
	return true, nil
}
func (f *classificationFixture) Classify(ctx context.Context, c modelconfig.Config, key string, input ClassificationInput) (ClassificationResult, error) {
	f.calls++
	f.in = input
	if _, ok := ctx.Deadline(); !ok || key != "fixture-key" || c.Model == "" {
		return ClassificationResult{}, modelconfig.ErrAuth
	}
	return ClassificationResult{Primary: 1, Secondary: []int{2}, Tags: []string{"构图", "Stable Diffusion"}}, f.failure
}

func classifierFixture(t *testing.T) (*Classification, *classificationFixture, modelsettings.Edit) {
	t.Helper()
	f := &classificationFixture{current: true, admin: sharedomain.NewID(), options: []CategoryOption{{sharedomain.NewID(), "艺术设计"}, {sharedomain.NewID(), "科技数码"}}}
	catalog := func(context.Context) ([]CategoryOption, error) { return f.options, nil }
	s := NewClassification(modelsettings.Manager{Repo: f, Roles: f, DataKey: "fixture"}, catalog, f, f, f, fakeBaseCache{})
	key := "fixture-key"
	in := modelsettings.Edit{Protocol: "openai", Model: "example", BaseURL: "https://8.8.8.8/v1", APIKey: &key, Enabled: true}
	if _, err := s.Save(t.Context(), f.admin, in); err != nil {
		t.Fatal(err)
	}
	in.APIKey = nil
	return s, f, in
}

func TestClassificationFallback(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"private", "deleted", "changed", "disabled", "unconfigured", "empty", "quota", "timeout", "invalid", "legacy", "normal"} {
		t.Run(tc, func(t *testing.T) {
			s, f, _ := classifierFixture(t)
			c := domain.Circle{ID: sharedomain.NewID(), CreatorID: sharedomain.NewID(), Name: "AI 绘画交流", Description: "晒作品，互相改构图，也聊 Stable Diffusion 工作流", Rule: strings.Repeat("请文明发言", 451)}
			calls, reserves := 0, 0
			switch tc {
			case "private":
				c.JoinType = 2
			case "deleted":
				c.Deleted = 1
			case "changed":
				f.current = false
			case "disabled":
				f.cfg.Enabled = false
			case "unconfigured":
				f.cfg.EncryptedKey = ""
			case "empty":
				f.options = nil
			case "quota":
				f.quotaErr = modelconfig.ErrQuota
				reserves = 1
			case "timeout":
				f.failure = context.DeadlineExceeded
				calls, reserves = 1, 1
			case "invalid":
				f.failure = modelconfig.ErrProtocol
				calls, reserves = 1, 1
			case "legacy":
				c.CategoryID = &f.options[1].ID
				c.CategorySource = "manual"
				calls, reserves = 1, 1
			case "normal":
				calls, reserves = 1, 1
			}
			ctx, cancel := context.WithTimeout(t.Context(), classificationTimeout)
			defer cancel()
			reason := s.classify(ctx, c)
			wantReason := map[string]string{"quota": "quota", "empty": "catalog", "timeout": "connection", "invalid": "protocol", "unconfigured": "credentials"}
			if reason != wantReason[tc] {
				t.Fatalf("分类原因码 %q", reason)
			}
			if f.calls != calls || f.reserves != reserves {
				t.Fatalf("调用 %d，额度预占 %d", f.calls, f.reserves)
			}
			if tc == "normal" || tc == "legacy" {
				i := 0
				if tc == "legacy" {
					i = 1
				}
				if f.saved.Primary != f.options[i].ID || !slices.Equal(f.saved.Secondary, []uuid.UUID{f.options[1-i].ID}) || len(f.saved.Tags) != 2 || utf8.RuneCountInString(f.in.Rule) != 2000 {
					t.Fatal("主辅归并或输入截断错误")
				}
			} else if f.saved.Primary != uuid.Nil || len(f.saved.Tags) != 0 {
				t.Fatal("失败时不应落库")
			}
		})
	}
}

func TestClassificationDraft(t *testing.T) {
	t.Parallel()
	s, f, edit := classifierFixture(t)
	ctx := t.Context()
	before := f.cfg
	edit.Enabled = false
	edit.Model = "draft"
	got, err := s.Test(ctx, f.admin, edit)
	if err != nil || got.Result != "ok" || got.Primary != "艺术设计" || !slices.Equal(got.Secondary, []string{"科技数码"}) || len(got.Tags) != 2 || f.in.Name != "AI 绘画交流" || f.cfg != before || f.calls != 1 {
		t.Fatalf("测试草稿错误 %v %v", got, err)
	}
	for _, bad := range []modelsettings.Edit{
		{BaseURL: "https://127.0.0.1", Protocol: "openai", Model: "no", APIKey: new("fixture-key")},
		{BaseURL: edit.BaseURL, Protocol: "anthropic", Model: "no"},
		{BaseURL: "https://1.1.1.1/v1", Protocol: "openai", Model: "no"},
	} {
		if _, err := s.Test(ctx, f.admin, bad); !modelsettings.IsInvalidErr(err) {
			t.Fatal("危险地址或密钥移植")
		}
	}
	if f.reserves != 1 || f.calls != 1 {
		t.Fatal("本地参数校验扣费")
	}
	for _, pair := range []struct {
		err  error
		code string
	}{{modelconfig.ErrAuth, "auth"}, {modelconfig.ErrProtocol, "protocol"}, {context.DeadlineExceeded, "connection"}} {
		f.failure = pair.err
		got, err = s.Test(ctx, f.admin, edit)
		if err != nil || got.Result != pair.code || got.Primary != "" || len(got.Tags) != 0 {
			t.Fatal("错误回显不安全")
		}
	}
	f.quotaErr = errors.New("unavailable")
	got, err = s.Test(ctx, f.admin, edit)
	if err != nil || got.Result != "quota" || f.calls != 4 {
		t.Fatal("额度异常仍发请求")
	}
	f.options = nil
	got, err = s.Test(ctx, f.admin, edit)
	if err != nil || got.Result != "catalog" || f.reserves != 5 {
		t.Fatal("空目录仍扣费")
	}
	edit.APIKey = new("")
	cfg, err := s.Save(ctx, f.admin, edit)
	if err != nil || cfg.Enabled || cfg.HasAPIKey {
		t.Fatal("无法清除密钥")
	}
}
