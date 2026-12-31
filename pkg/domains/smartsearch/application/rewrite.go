package application

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"unicode/utf8"

	"interestBar/pkg/domains/smartsearch/domain"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/modelsettings"

	"github.com/google/uuid"
)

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
	if utf8.RuneCountInString(q.Keyword) > 512 || containsPrivateData(q.Keyword) {
		return normal, nil
	}
	ctx, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()
	cfg, err := s.Repo.Load(ctx)
	if err != nil || !cfg.Enabled || modelsettings.CheckEndpoint(ctx, cfg, true) != nil {
		return normal, nil
	}
	key, err := s.Credentials(cfg)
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
	// 只有确定计划已失效时才让调用方丢弃它。短暂读故障仍须拒绝本次检索，但可原样重试。
	if errors.Is(err, domain.ErrPlanNotFound) {
		return domain.Terms{}, errInvalid
	}
	if err != nil {
		return domain.Terms{}, err
	}
	if p.ID == uuid.Nil || p.ID != uuid.UUID(raw[16:]) {
		return domain.Terms{}, errInvalid
	}
	cfg, err := s.Repo.Load(ctx)
	if err != nil {
		return domain.Terms{}, err
	}
	if !cfg.Enabled || !matches(p, viewer, circle, strings.TrimSpace(keyword), cfg.Revision) {
		return domain.Terms{}, errInvalid
	}
	return p.Terms, nil
}
