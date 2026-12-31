package application

import (
	"context"
	"errors"
	"time"

	"interestBar/pkg/domains/smartsearch/domain"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/modelsettings"

	"github.com/google/uuid"
)

const modelTimeout = 2 * time.Second

type RoleReader = modelsettings.RoleReader
type Settings = modelsettings.Settings
type Edit = modelsettings.Edit

var (
	errAccess  = modelsettings.ErrAccess
	errInvalid = modelsettings.ErrInvalid
)

func IsAccessErr(err error) bool  { return modelsettings.IsAccessErr(err) }
func IsInvalidErr(err error) bool { return modelsettings.IsInvalidErr(err) }

type ScopeReader interface {
	CanSearch(ctx context.Context, viewer, circle uuid.UUID) (bool, error)
}

// Builder 只接收查询文本和模型配置，不接受用户信息、圈子、帖子或历史。
type Builder interface {
	BuildQuery(ctx context.Context, cfg domain.Config, key, keyword string) (domain.Terms, error)
}

type Service interface {
	SetAccess(RoleReader, ScopeReader)
	Available(context.Context) bool
	Get(context.Context, uuid.UUID) (Settings, error)
	Save(context.Context, uuid.UUID, Edit) (Settings, error)
	Test(context.Context, uuid.UUID, Edit) (string, error)
	Rewrite(context.Context, uuid.UUID, Query) (Result, error)
	Resolve(ctx context.Context, viewer, circle uuid.UUID, keyword, rewriteID string) (domain.Terms, error)
}

type service struct {
	modelsettings.Manager
	ledger  domain.Ledger
	builder Builder
	scopes  ScopeReader
}

func NewService(repo domain.Repository, ledger domain.Ledger, builder Builder, dataKey string) Service {
	return &service{Manager: modelsettings.Manager{Repo: repo, DataKey: dataKey}, ledger: ledger, builder: builder}
}

func (s *service) SetAccess(roles RoleReader, scopes ScopeReader) { s.Roles, s.scopes = roles, scopes }

func (s *service) Test(ctx context.Context, user uuid.UUID, in Edit) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()
	c, err := s.Prepare(ctx, user, in, true)
	if errors.Is(err, domain.ErrConnection) {
		return "connection", nil
	}
	if err != nil {
		return "", err
	}
	key, err := s.Credentials(c)
	if err != nil {
		return "", err
	}
	if s.ledger.Reserve(ctx, user, sharedomain.NewID()) != nil {
		return "quota", nil
	}
	_, err = s.builder.BuildQuery(ctx, c, key, "适合新手的索尼微单")
	switch {
	case err == nil:
		return "ok", nil
	case errors.Is(err, domain.ErrAuth):
		return "auth", nil
	case errors.Is(err, domain.ErrProtocol):
		return "protocol", nil
	default:
		return "connection", nil
	}
}
