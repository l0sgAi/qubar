// Package application 负责综合搜索的有界召回、跨类型排序与分页。
package application

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"interestBar/pkg/domains/search/domain"

	"github.com/google/uuid"
)

var (
	ErrInvalid     = errors.New("查询参数或游标已失效")
	ErrScope       = errors.New("圈子不可访问")
	ErrUnavailable = errors.New("检索暂不可用")
)

type Query struct {
	Viewer    uuid.UUID
	Keyword   string
	CircleID  uuid.UUID
	Tab       string
	Mode      string
	RewriteID string `json:",omitempty"`
	// 仅允许从受信计划装配，客户端不能传入。游标按唯一的 RewriteID 绑定。
	Terms *PostTerms `json:"-"`
}

type PostTerms struct {
	Core, Phrases, Expanded []string
}

type RewriteReader interface {
	Resolve(ctx context.Context, viewer, circle uuid.UUID, keyword, rewriteID string) (PostTerms, error)
}

type Item struct {
	domain.Key
	Title     string `json:"title"`
	Summary   string `json:"summary,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
}

type Page struct {
	Items       []Item        `json:"items"`
	Cursor      string        `json:"cursor"`
	HasMore     bool          `json:"has_more"`
	FailedTypes []domain.Kind `json:"failed_types"`
}

type Candidates interface {
	Recall(ctx context.Context, kind domain.Kind, q Query, limit int) ([]uuid.UUID, error)
}

// Catalog 按当前查看者批量复核候选，服务端只采用这里返回的最新展示字段。
type Catalog interface {
	CanSearch(ctx context.Context, viewer, circle uuid.UUID) (bool, error)
	Read(ctx context.Context, kind domain.Kind, q Query, ids []uuid.UUID) (map[uuid.UUID]Item, error)
}

type Service struct {
	index    Candidates
	windows  domain.WindowStore
	catalog  Catalog
	rewrites RewriteReader
}

func NewService(index Candidates, windows domain.WindowStore) *Service {
	return &Service{index: index, windows: windows}
}

func (s *Service) SetCatalog(c Catalog) { s.catalog = c }

func (s *Service) SetRewriteReader(reader RewriteReader) { s.rewrites = reader }

// Search 只在首屏调用 ES。后续按原始窗口位置前进，失效项不会引起偏移。
func (s *Service) Search(ctx context.Context, q Query, size int, cursor string) (Page, error) {
	q.Keyword = strings.TrimSpace(q.Keyword)
	if q.Tab == "" {
		q.Tab = "all"
	}
	if q.Mode == "" {
		q.Mode = "normal"
	}
	if q.Viewer == uuid.Nil || q.Keyword == "" || len(q.Keyword) > 2048 || (q.Mode != "normal" && q.Mode != "smart") || (q.Tab != "all" && q.Tab != "post") {
		return Page{}, ErrInvalid
	}
	if size <= 0 || size > 100 {
		size = 20
	}
	if s.catalog == nil || s.index == nil || s.windows == nil {
		return Page{}, ErrUnavailable
	}
	if q.CircleID != uuid.Nil {
		ok, err := s.catalog.CanSearch(ctx, q.Viewer, q.CircleID)
		if err != nil {
			return Page{}, ErrUnavailable
		}
		if !ok {
			return Page{}, ErrScope
		}
	}
	q.Terms = nil
	if q.Mode == "smart" {
		if q.RewriteID == "" {
			return Page{}, ErrInvalid
		}
		if s.rewrites == nil {
			return Page{}, ErrUnavailable
		}
		terms, err := s.rewrites.Resolve(ctx, q.Viewer, q.CircleID, q.Keyword, q.RewriteID)
		if errors.Is(err, ErrInvalid) {
			return Page{}, ErrInvalid
		}
		if err != nil {
			return Page{}, ErrUnavailable
		}
		q.Terms = &terms
	} else if q.RewriteID != "" {
		return Page{}, ErrInvalid
	}
	var p position
	if cursor != "" {
		var err error
		p, err = s.resume(ctx, q, cursor)
		if err != nil {
			return Page{}, err
		}
	}
	keys := p.window.Keys[p.offset:]
	items, failed, err := s.fetch(ctx, q, keys, cursor == "")
	if err != nil {
		return Page{}, err
	}
	if cursor == "" {
		p.window.Keys = rank(q.Keyword, items)
		keys = p.window.Keys
	}
	page := Page{Items: make([]Item, 0, size), FailedTypes: failed}
	for i, key := range keys {
		item, ok := items[key]
		if !ok {
			continue
		}
		if len(page.Items) == size {
			// 部分失败必须整轮重搜，避免将恢复后的新排序追加到残页。
			if len(failed) == 0 {
				if cursor == "" {
					if err := s.save(ctx, q, &p); err != nil {
						return Page{}, err
					}
				}
				page.HasMore = true
				page.Cursor = p.cursor(i + p.offset)
			}
			break
		}
		page.Items = append(page.Items, item.item)
	}
	return page, nil
}

type hit struct {
	item Item
	rank int
}

// fetch 每路最多一个 ES 请求，一次有界批量回源。子请求超时按该路失败处理。
func (s *Service) fetch(ctx context.Context, q Query, keys []domain.Key, first bool) (map[domain.Key]hit, []domain.Kind, error) {
	kinds := []domain.Kind{domain.Post, domain.Circle, domain.User}
	if q.CircleID != uuid.Nil || q.Tab == "post" {
		kinds = kinds[:1]
	}
	type batch struct {
		ids  []uuid.UUID
		rows map[uuid.UUID]Item
		err  error
	}
	batches := make([]batch, len(kinds))
	var wg sync.WaitGroup
	for i, kind := range kinds {
		b := &batches[i]
		if !first {
			for _, k := range keys {
				if k.Type == kind {
					b.ids = append(b.ids, k.ID)
				}
			}
			if len(b.ids) == 0 {
				continue
			}
		}
		wg.Go(func() {
			req, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if first {
				b.ids, b.err = s.index.Recall(req, kind, q, domain.PerKind)
				if b.err != nil {
					return
				}
				b.ids = b.ids[:min(len(b.ids), domain.PerKind)]
			}
			if len(b.ids) > 0 {
				b.rows, b.err = s.catalog.Read(req, kind, q, b.ids)
			}
		})
	}
	wg.Wait()
	failed := []domain.Kind{}
	items := map[domain.Key]hit{}
	succeeded := false
	for i, kind := range kinds {
		b := batches[i]
		if b.err != nil {
			failed = append(failed, kind)
			continue
		}
		if first || len(b.ids) > 0 {
			succeeded = true
		}
		for r, id := range b.ids {
			item, ok := b.rows[id]
			key := domain.Key{Type: kind, ID: id}
			if _, seen := items[key]; !ok || seen || id == uuid.Nil {
				continue
			}
			item.Key = key
			items[key] = hit{item: item, rank: r}
		}
	}
	if !succeeded {
		return nil, nil, ErrUnavailable
	}
	return items, failed, nil
}

func rank(keyword string, items map[domain.Key]hit) []domain.Key {
	keys := make([]domain.Key, 0, len(items))
	tiers := make(map[domain.Key]int, len(items))
	word := strings.ToLower(keyword)
	for key, h := range items {
		keys = append(keys, key)
		title := strings.ToLower(strings.TrimSpace(h.item.Title))
		switch {
		case title == word:
			tiers[key] = 0
		case strings.Contains(title, word):
			tiers[key] = 1
		default:
			tiers[key] = 2
		}
	}
	slices.SortFunc(keys, func(a, b domain.Key) int {
		return cmp.Or(cmp.Compare(tiers[a], tiers[b]), cmp.Compare(items[a].rank, items[b].rank), cmp.Compare(a.Type, b.Type), slices.Compare(a.ID[:], b.ID[:]))
	})
	return keys
}
