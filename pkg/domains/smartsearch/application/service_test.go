package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"interestBar/pkg/domains/smartsearch/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

// 只代替持久层与模型结果；原子配额和并发更新由真实 PG/Redis 集成验证，效果另需真实模型。
type fixture struct {
	cfg      domain.Config
	admin    uuid.UUID
	allowed  uuid.UUID
	used     map[uuid.UUID]domain.Plan
	calls    []string
	fail     error
	quotaErr error
}

func (f *fixture) Load(context.Context) (domain.Config, error)                { return f.cfg, nil }
func (f *fixture) Save(_ context.Context, c domain.Config, _ uuid.UUID) error { f.cfg = c; return nil }
func (f *fixture) GetUserRole(_ context.Context, id uuid.UUID) (int, bool, error) {
	if f.admin == id {
		return 1, true, nil
	}
	return 0, true, nil
}
func (f *fixture) CanSearch(_ context.Context, _, circle uuid.UUID) (bool, error) {
	return circle == f.allowed, nil
}
func (f *fixture) Reserve(_ context.Context, _, req uuid.UUID) error {
	if f.quotaErr != nil {
		return f.quotaErr
	}
	if _, ok := f.used[req]; ok {
		return domain.ErrDuplicate
	}
	f.used[req] = domain.Plan{}
	return nil
}
func (f *fixture) Store(_ context.Context, req uuid.UUID, p domain.Plan) error {
	f.used[req] = p
	return nil
}
func (f *fixture) Read(_ context.Context, _, req uuid.UUID) (domain.Plan, error) {
	return f.used[req], nil
}
func (f *fixture) BuildQuery(ctx context.Context, _ domain.Config, key, q string) (domain.Terms, error) {
	if _, ok := ctx.Deadline(); !ok || key != "fake-key" {
		return domain.Terms{}, domain.ErrConnection
	}
	f.calls = append(f.calls, q)
	return domain.Terms{Core: []string{"公开帖子"}}, f.fail
}
func newFixture(t *testing.T) (Service, *fixture, Edit) {
	t.Helper()
	f := &fixture{admin: sharedomain.NewID(), allowed: sharedomain.NewID(), used: map[uuid.UUID]domain.Plan{}}
	s := NewService(f, f, f, "test-data-key")
	s.SetAccess(f, f)
	if s.Available(t.Context()) {
		t.Fatal("未配置时不得启用")
	}
	key := "fake-key"
	// 公网 IP 字面量仅用于本地校验，模型替身不发网络请求。
	edit := Edit{Enabled: true, Protocol: "openai", BaseURL: "https://8.8.8.8/v1", Model: "model-a", APIKey: &key}
	got, err := s.Save(t.Context(), f.admin, edit)
	if err != nil || !got.HasAPIKey || !s.Available(t.Context()) {
		t.Fatalf("配置保存失败 %v", err)
	}
	edit.APIKey = nil
	return s, f, edit
}

func TestAdminBoundaryAndCredentialRotation(t *testing.T) {
	t.Parallel()
	s, f, edit := newFixture(t)
	ctx := t.Context()
	other := sharedomain.NewID()
	if _, err := s.Get(ctx, other); !IsAccessErr(err) {
		t.Fatal("普通用户读取配置")
	}
	if _, err := s.Save(ctx, other, edit); !IsAccessErr(err) {
		t.Fatal("普通用户写入配置")
	}
	if _, err := s.Test(ctx, other, edit); !IsAccessErr(err) {
		t.Fatal("普通用户测试模型")
	}
	view, err := s.Get(ctx, f.admin)
	public, _ := json.Marshal(view)
	if err != nil || f.cfg.EncryptedKey == "" || strings.Contains(f.cfg.EncryptedKey, "fake-key") ||
		strings.Contains(string(public), "fake-key") || strings.Contains(string(public), f.cfg.EncryptedKey) {
		t.Fatal("凭据未加密或发生回显")
	}
	for _, endpoint := range []string{"https://127.0.0.1/v1", "https://[::1]", "http://8.8.8.8", "https://8.8.8.8:99999/v1", "https://8.8.8.8:0/", "https://8.8.8.8/v1?key=dummy", "https://user:secret@8.8.8.8"} {
		bad := edit
		bad.BaseURL = endpoint
		if _, err = s.Save(ctx, f.admin, bad); !IsInvalidErr(err) {
			t.Errorf("接受危险地址 %q", endpoint)
		}
		if _, err = s.Test(ctx, f.admin, bad); !IsInvalidErr(err) {
			t.Errorf("允许测试危险地址 %q", endpoint)
		}
	}
	edit.BaseURL = "https://1.1.1.1/v1"
	if _, err = s.Test(ctx, f.admin, edit); !IsInvalidErr(err) {
		t.Fatal("换址测试复用了密钥")
	}
	view, err = s.Save(ctx, f.admin, edit)
	if err != nil || view.Enabled || view.HasAPIKey || f.cfg.EncryptedKey != "" || len(f.calls) > 0 || len(f.used) != 0 {
		t.Fatal("换址应清除密钥并停用，全程没有出站")
	}
}

func TestAdminProbeAndClear(t *testing.T) {
	t.Parallel()
	s, f, edit := newFixture(t)
	old := f.cfg
	for _, tc := range []struct {
		err  error
		want string
	}{{nil, "ok"}, {domain.ErrAuth, "auth"}, {domain.ErrProtocol, "protocol"}, {domain.ErrConnection, "connection"}} {
		f.fail = tc.err
		got, err := s.Test(t.Context(), f.admin, edit)
		if err != nil || got != tc.want || f.cfg != old || f.calls[len(f.calls)-1] != "适合新手的索尼微单" {
			t.Fatalf("错误分类或意外写入配置 %v", err)
		}
	}
	empty := ""
	edit.APIKey = &empty
	got, err := s.Save(t.Context(), f.admin, edit)
	if err != nil || got.HasAPIKey || got.Enabled || s.Available(t.Context()) {
		t.Fatal("清除后仍可调用")
	}
}

func TestPrivacyAndEverydayQueries(t *testing.T) {
	t.Parallel()
	s, f, _ := newFixture(t)
	ctx := t.Context()
	viewer := sharedomain.NewID()
	for _, q := range []string{"找回 abc+foo@example.com", "电话 13800138000", "联系 +86 138-1234-5678", "Bearer example-token-value", "api_key=example-value", "sk-example0123456789", `{"api_key":"example-value"}`, "Authorization: Bearer abc123", "Bearer abc123456"} {
		got, err := s.Rewrite(ctx, viewer, Query{Keyword: q, RequestID: sharedomain.NewID().String()})
		if err != nil || got.Mode != "normal" || got.RewriteID != "" || len(f.used) != 0 || len(f.calls) != 0 {
			t.Fatal("隐私格式必须本地降级且不占额度")
		}
	}
	for i, q := range []string{"风光摄影", "Go 1.26", "C++", "RTX 5090", "小米 15 12800 毫安", "API Key 配置教程", "Bearer tokens 使用方法", "如何找回邮箱", "@小明，最近有啥好看的？", "C# 与 GPT-5", "那这个多少钱？"} {
		got, err := s.Rewrite(ctx, viewer, Query{Keyword: q, RequestID: sharedomain.NewID().String()})
		if err != nil || got.Mode != "smart" || got.RewriteID == "" || len(f.calls) != i+1 || f.calls[i] != q {
			t.Errorf("正常查询被误拦或改写前被修改 %q", q)
		}
	}
}

func TestPlanIsolationAndExpiry(t *testing.T) {
	t.Parallel()
	s, f, edit := newFixture(t)
	ctx := t.Context()
	viewer, request := sharedomain.NewID(), sharedomain.NewID()
	q := Query{Keyword: "适合新手的索尼微单", CircleID: f.allowed.String(), RequestID: request.String()}
	result, err := s.Rewrite(ctx, viewer, q)
	if err != nil || result.Mode != "smart" {
		t.Fatal(err)
	}
	again, err := s.Rewrite(ctx, viewer, q)
	if err != nil || result.RewriteID != again.RewriteID || len(f.calls) != 1 || len(f.used) != 1 {
		t.Fatal("同一意图重复收费")
	}
	for range 3 {
		if terms, err := s.Resolve(ctx, viewer, f.allowed, q.Keyword, result.RewriteID); err != nil || len(terms.Core) == 0 {
			t.Fatal("未能复用改写")
		}
	}
	for _, tc := range []struct {
		viewer, circle uuid.UUID
		key, id        string
	}{
		{sharedomain.NewID(), f.allowed, q.Keyword, result.RewriteID},
		{viewer, uuid.Nil, q.Keyword, result.RewriteID},
		{viewer, f.allowed, "别的词", result.RewriteID},
		{viewer, f.allowed, q.Keyword, result.RewriteID + "+"},
	} {
		if _, err = s.Resolve(ctx, tc.viewer, tc.circle, tc.key, tc.id); err == nil {
			t.Fatal("计划跨账号、范围或原词复用")
		}
	}
	if _, err = s.Save(ctx, f.admin, edit); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Resolve(ctx, viewer, f.allowed, q.Keyword, result.RewriteID); err == nil {
		t.Fatal("配置变更后仍复用")
	}
	delete(f.used, request)
	if _, err = s.Resolve(ctx, viewer, f.allowed, q.Keyword, result.RewriteID); err == nil || len(f.calls) != 1 {
		t.Fatal("过期后不应重算")
	}
}

func TestAccessAndGracefulFallback(t *testing.T) {
	t.Parallel()
	s, f, _ := newFixture(t)
	ctx := t.Context()
	viewer := sharedomain.NewID()
	q := Query{Keyword: "Go 1.26", RequestID: sharedomain.NewID().String()}
	if _, err := s.Rewrite(ctx, uuid.Nil, q); !IsAccessErr(err) {
		t.Fatal("匿名用户得到降级")
	}
	q.CircleID = sharedomain.NewID().String()
	if _, err := s.Rewrite(ctx, viewer, q); !IsAccessErr(err) {
		t.Fatal("越权转全站")
	}
	q.CircleID = "invalid"
	if _, err := s.Rewrite(ctx, viewer, q); !IsInvalidErr(err) {
		t.Fatal("非法范围转全站")
	}
	if len(f.used) != 0 || len(f.calls) != 0 {
		t.Fatal("未通过校验即计费")
	}
	q.CircleID = ""
	f.quotaErr = domain.ErrQuota
	if got, err := s.Rewrite(ctx, viewer, q); err != nil || got.Mode != "normal" || len(f.calls) != 0 {
		t.Fatal("超额仍调用模型")
	}
	f.quotaErr = nil
	for _, cause := range []error{domain.ErrProtocol, context.DeadlineExceeded, domain.ErrConnection, errors.New("upstream secret")} {
		f.fail = cause
		q.RequestID = sharedomain.NewID().String()
		got, err := s.Rewrite(ctx, viewer, q)
		if err != nil || got.Mode != "normal" || got.RewriteID != "" || got.Terms != nil {
			t.Fatal("故障应降级且不传播错误")
		}
	}
}
