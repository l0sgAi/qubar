package application

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"interestBar/pkg/domains/smartsearch/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

// 只匹配完整隐私格式。出现“邮箱”“API Key”等话题不影响模型使用。
var privateFormat = regexp.MustCompile("(?i)" + strings.Join([]string{
	`[a-z0-9._%+~-]+@[a-z0-9.-]+\.[a-z]{2,}`,
	`(?:^|[^0-9])(?:\+?86[ -]?)?1[3-9][0-9][ -]?[0-9]{4}[ -]?[0-9]{4}(?:[^0-9]|$)`,
	`\+[1-9][0-9]{9,14}(?:[^0-9]|$)`,
	`\bauthorization["\x27]?\s*[:=：]\s*["\x27]?bearer\s+[a-z0-9._~+/=-]+`,
	`\bbearer\s+(?:[a-z0-9._~+/=-]{20,}|[a-z]*[0-9._~+/=-][a-z0-9._~+/=-]{4,})`,
	`(?:api[_ -]?key|access[_ -]?token)["\x27]?\s*[:=：]\s*["']?[a-z0-9._~+/=-]{6,}`,
	`\b(?:sk-|gh[pousr]_|github_pat_)[a-z0-9_-]{8,}`,
	`\beyJ[a-z0-9_-]+\.eyJ[a-z0-9_-]+\.[a-z0-9_-]+`,
}, "|"))

type Query struct {
	Keyword   string `json:"keyword"`
	CircleID  string `json:"circle_id"`
	RequestID string `json:"request_id"`
}

type Result struct {
	Mode      string `json:"mode"`
	RewriteID string `json:"rewrite_id,omitempty"`
	*domain.Terms
}

func (s *service) Rewrite(ctx context.Context, viewer uuid.UUID, q Query) (Result, error) {
	if viewer == uuid.Nil {
		return Result{}, errAccess
	}
	q.Keyword = strings.TrimSpace(q.Keyword)
	request, err := uuid.Parse(q.RequestID)
	if err != nil || request == uuid.Nil || q.Keyword == "" {
		return Result{}, errInvalid
	}
	var circle uuid.UUID
	if q.CircleID != "" {
		circle, err = uuid.Parse(q.CircleID)
		if err != nil || circle == uuid.Nil {
			return Result{}, errInvalid
		}
		if s.scopes == nil {
			return Result{}, errAccess
		}
		ok, err := s.scopes.CanSearch(ctx, viewer, circle)
		if err != nil {
			return Result{}, err
		}
		if !ok {
			return Result{}, errAccess
		}
	}

	normal := Result{Mode: "normal"}
	if utf8.RuneCountInString(q.Keyword) > 512 || privateFormat.MatchString(q.Keyword) {
		return normal, nil
	}
	ctx, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()
	cfg, err := s.repo.Load(ctx)
	if err != nil || !cfg.Enabled || checkEndpoint(ctx, cfg, true) != nil {
		return normal, nil
	}
	key, err := s.credentials(cfg)
	if err != nil || ctx.Err() != nil {
		return normal, nil
	}
	err = s.ledger.Reserve(ctx, viewer, request)
	if errors.Is(err, domain.ErrDuplicate) {
		p, readErr := s.ledger.Read(ctx, viewer, request)
		if readErr == nil && matches(p, viewer, circle, q.Keyword, cfg.Revision) {
			return smartResult(request, p), nil
		}
		return normal, nil
	}
	if err != nil {
		return normal, nil
	}
	terms, err := s.builder.BuildQuery(ctx, cfg, key, q.Keyword)
	if err != nil {
		return normal, nil
	}
	p := domain.Plan{ID: sharedomain.NewID(), Viewer: viewer, Circle: circle, Keyword: q.Keyword, Revision: cfg.Revision, Terms: terms}
	if s.ledger.Store(ctx, request, p) != nil {
		return normal, nil
	}
	return smartResult(request, p), nil
}

// 标识只含两枚 UUID，不携带查询或用户信息。客户端重复使用 request_id 也不能让旧游标命中新计划。
func smartResult(request uuid.UUID, p domain.Plan) Result {
	raw := append(request[:], p.ID[:]...)
	return Result{Mode: "smart", RewriteID: base64.RawURLEncoding.EncodeToString(raw), Terms: &p.Terms}
}

func matches(p domain.Plan, viewer, circle uuid.UUID, keyword string, revision uuid.UUID) bool {
	return p.ID != uuid.Nil && p.Viewer == viewer && p.Circle == circle && p.Keyword == keyword && p.Revision == revision
}

// Resolve 只读取服务器保存的计划；统一搜索每页另行校验实时可见性。
func (s *service) Resolve(ctx context.Context, viewer, circle uuid.UUID, keyword, rewriteID string) (domain.Terms, error) {
	if viewer == uuid.Nil || len(rewriteID) != 43 {
		return domain.Terms{}, errInvalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(rewriteID)
	if err != nil || len(raw) != 32 {
		return domain.Terms{}, errInvalid
	}
	p, err := s.ledger.Read(ctx, viewer, uuid.UUID(raw[:16]))
	if err != nil || p.ID != uuid.UUID(raw[16:]) {
		return domain.Terms{}, errInvalid
	}
	cfg, err := s.repo.Load(ctx)
	if err != nil || !cfg.Enabled || !matches(p, viewer, circle, strings.TrimSpace(keyword), cfg.Revision) {
		return domain.Terms{}, errInvalid
	}
	return p.Terms, nil
}
