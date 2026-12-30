package application

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"interestBar/pkg/domains/search/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

// 这里只控制召回顺序和可见性；真实索引、会话及数据库撤权由 composition 集成测试覆盖。
type fixture struct {
	ids     map[domain.Kind][]uuid.UUID
	rows    map[domain.Kind]map[uuid.UUID]Item
	fail    map[domain.Kind]bool
	windows map[uuid.UUID]domain.Window
}

func makeFixture(posts, circles, users int) (*Service, *fixture) {
	f := &fixture{ids: map[domain.Kind][]uuid.UUID{}, rows: map[domain.Kind]map[uuid.UUID]Item{}, fail: map[domain.Kind]bool{}, windows: map[uuid.UUID]domain.Window{}}
	shared := sharedomain.NewID()
	for kind, n := range map[domain.Kind]int{domain.Post: posts, domain.Circle: circles, domain.User: users} {
		f.rows[kind] = map[uuid.UUID]Item{}
		for i := range n {
			id := sharedomain.NewID()
			if i == 0 {
				id = shared
			}
			item := Item{Title: "风光摄影"}
			if kind == domain.Post {
				item.Title = "构图教程"
				item.Summary = "也谈风光摄影"
			}
			if kind == domain.Post && i == 1 {
				item.Title = "风光摄影教程"
			}
			f.ids[kind] = append(f.ids[kind], id)
			f.rows[kind][id] = item
		}
	}
	svc := NewService(f, f)
	svc.SetCatalog(f)
	return svc, f
}

func (f *fixture) CanSearch(context.Context, uuid.UUID, uuid.UUID) (bool, error) { return true, nil }
func (f *fixture) Read(_ context.Context, k domain.Kind, _ Query, _ []uuid.UUID) (map[uuid.UUID]Item, error) {
	return f.rows[k], nil
}
func (f *fixture) Recall(_ context.Context, k domain.Kind, _ Query, _ int) ([]uuid.UUID, error) {
	if f.fail[k] {
		return nil, ErrUnavailable
	}
	return f.ids[k], nil
}
func (f *fixture) Save(_ context.Context, id uuid.UUID, w domain.Window) error {
	f.windows[id] = w
	return nil
}
func (f *fixture) Load(_ context.Context, id uuid.UUID) (*domain.Window, error) {
	w, ok := f.windows[id]
	if !ok {
		return nil, nil
	}
	return &w, nil
}

func TestUnifiedSearchWindow(t *testing.T) {
	t.Parallel()
	svc, f := makeFixture(13, 2, 4)
	f.ids[domain.Post] = append(f.ids[domain.Post], f.ids[domain.Post][0])
	q := Query{Keyword: "风光摄影", Viewer: sharedomain.NewID()}
	collect := func(size int) []domain.Key {
		t.Helper()
		var keys []domain.Key
		cursor := ""
		for range 20 {
			page, err := svc.Search(t.Context(), q, size, cursor)
			if err != nil || (page.Cursor != "") != page.HasMore || len(page.Items) != min(size, 19-len(keys)) {
				t.Fatalf("续页异常：%+v %v", page, err)
			}
			if cursor != "" {
				again, err := svc.Search(t.Context(), q, size, cursor)
				if err != nil || !reflect.DeepEqual(again, page) {
					t.Fatal("重试改变了结果")
				}
			}
			for _, item := range page.Items {
				if slices.Contains(keys, item.Key) {
					t.Fatal("重复项", item.Key)
				}
				keys = append(keys, item.Key)
			}
			cursor = page.Cursor
			if !page.HasMore {
				return keys
			}
		}
		t.Fatal("翻页未停止")
		return nil
	}
	full := collect(19)
	if len(full) != 19 || full[0].Type == domain.Post || full[1].Type == domain.Post || full[6].ID != f.ids[domain.Post][1] {
		t.Fatalf("同名与标题包含应排在仅摘要命中之前：%v", full)
	}
	for _, size := range []int{3, 5, 1, 20} {
		if !slices.Equal(full, collect(size)) {
			t.Fatalf("size=%d 序列不一致", size)
		}
	}
	for kind, ids := range f.ids {
		for _, id := range ids {
			if !slices.Contains(full, domain.Key{Type: kind, ID: id}) {
				t.Fatalf("漏项 %s", id)
			}
		}
	}
}

func TestUnifiedSearchCursor(t *testing.T) {
	t.Parallel()
	s, f := makeFixture(8, 0, 0)
	q := Query{Keyword: "Go 1.26", Viewer: sharedomain.NewID()}
	page, err := s.Search(t.Context(), q, 2, "")
	if err != nil || !page.HasMore {
		t.Fatal(err)
	}
	for _, change := range []func(*Query){
		func(x *Query) { x.Viewer = sharedomain.NewID() }, func(x *Query) { x.Keyword = "C++" }, func(x *Query) { x.CircleID = sharedomain.NewID() },
		func(x *Query) { x.Mode = "smart" }, func(x *Query) { x.Tab = "post" },
	} {
		other := q
		change(&other)
		if _, err := s.Search(t.Context(), other, 2, page.Cursor); !errors.Is(err, ErrInvalid) {
			t.Errorf("接受了跨上下文游标：%v", err)
		}
	}
	tampered := []byte(page.Cursor)
	tampered[len(tampered)-3] ^= 1
	if _, err := s.Search(t.Context(), q, 2, string(tampered)); !errors.Is(err, ErrInvalid) {
		t.Fatal("接受篡改游标")
	}
	delete(f.rows[domain.Post], f.ids[domain.Post][2])
	next, err := s.Search(t.Context(), q, 5, page.Cursor)
	if err != nil || len(next.Items) != 5 || next.HasMore || next.Items[0].ID != f.ids[domain.Post][3] {
		t.Fatalf("失效候选未跳过并补足：%+v %v", next, err)
	}
	clear(f.windows)
	if _, err := s.Search(t.Context(), q, 2, page.Cursor); !errors.Is(err, ErrInvalid) {
		t.Fatal("接受过期游标")
	}
}

func TestUnifiedSearchFailures(t *testing.T) {
	t.Parallel()
	s, f := makeFixture(3, 1, 0)
	q := Query{Keyword: "摄影", Viewer: sharedomain.NewID()}
	f.fail[domain.Circle] = true
	page, err := s.Search(t.Context(), q, 1, "")
	if err != nil || !slices.Equal(page.FailedTypes, []domain.Kind{domain.Circle}) || len(page.Items) != 1 || page.HasMore || page.Cursor != "" {
		t.Fatal(page, err)
	}
	f.fail[domain.Post] = true
	f.fail[domain.User] = true
	if _, err := s.Search(t.Context(), q, 1, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatal("全路失败误报成功")
	}
	clear(f.fail)
	clear(f.ids)
	page, err = s.Search(t.Context(), q, 1, "")
	if err != nil || page.Items == nil || len(page.Items) > 0 || len(page.FailedTypes) > 0 {
		t.Fatal("空结果误报失败")
	}
}

func TestUnifiedSearchEverydayQueries(t *testing.T) {
	t.Parallel()
	s, _ := makeFixture(101, 101, 101)
	for _, word := range []string{"风光摄影", "Go 1.26", "C++", "RTX 5090", "小米 15 12800 毫安", "API Key 配置教程", "如何找回邮箱", "@小明，多少钱？", "C#", "GPT-5"} {
		q := Query{Keyword: word, Viewer: sharedomain.NewID()}
		var cursor string
		for i := range 3 {
			p, err := s.Search(t.Context(), q, 100, cursor)
			if err != nil || len(p.Items) != 100 || p.HasMore != (i < 2) {
				t.Fatal(word, p.HasMore, len(p.Items), err)
			}
			cursor = p.Cursor
		}
	}
}
