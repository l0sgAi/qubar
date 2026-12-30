package application

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	"interestBar/pkg/domains/smartsearch/domain"
	"interestBar/pkg/server/utils"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/util/crypto"
	"interestBar/pkg/util/netguard"

	"github.com/google/uuid"
)

const modelTimeout = 2 * time.Second

type RoleReader interface {
	GetUserRole(context.Context, uuid.UUID) (int, bool, error)
}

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
	repo    domain.Repository
	ledger  domain.Ledger
	builder Builder
	dataKey string
	roles   RoleReader
	scopes  ScopeReader
}

func NewService(repo domain.Repository, ledger domain.Ledger, builder Builder, dataKey string) Service {
	return &service{repo: repo, ledger: ledger, builder: builder, dataKey: dataKey}
}

func (s *service) SetAccess(roles RoleReader, scopes ScopeReader) { s.roles, s.scopes = roles, scopes }

var (
	errAccess  = errors.New("access denied")
	errInvalid = errors.New("invalid input")
)

func IsAccessErr(err error) bool  { return errors.Is(err, errAccess) }
func IsInvalidErr(err error) bool { return errors.Is(err, errInvalid) }

type Settings struct {
	Enabled   bool   `json:"enabled"`
	Protocol  string `json:"protocol"`
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	HasAPIKey bool   `json:"has_api_key"`
}

type Edit struct {
	Enabled  bool    `json:"enabled"`
	Protocol string  `json:"protocol"`
	BaseURL  string  `json:"base_url"`
	Model    string  `json:"model"`
	APIKey   *string `json:"api_key"`
}

func settings(c domain.Config) Settings {
	if c.Protocol == "" {
		c.Protocol = "openai"
	}
	return Settings{Enabled: c.Enabled, Protocol: c.Protocol, BaseURL: c.BaseURL, Model: c.Model, HasAPIKey: c.EncryptedKey != ""}
}

func (s *service) adminConfig(ctx context.Context, user uuid.UUID) (domain.Config, error) {
	if s.roles == nil || user == uuid.Nil {
		return domain.Config{}, errAccess
	}
	role, ok, err := s.roles.GetUserRole(ctx, user)
	if err != nil || !ok || role != 1 {
		return domain.Config{}, errAccess
	}
	return s.repo.Load(ctx)
}

func (s *service) Get(ctx context.Context, user uuid.UUID) (Settings, error) {
	c, err := s.adminConfig(ctx, user)
	return settings(c), err
}

func checkEndpoint(ctx context.Context, c domain.Config, resolve bool) error {
	if (c.Protocol != "openai" && c.Protocol != "anthropic") || c.Model == "" || len(c.Model) > 256 ||
		strings.IndexFunc(c.Model, unicode.IsControl) >= 0 || len(c.BaseURL) > 2048 {
		return errInvalid
	}
	u, err := netguard.CheckURL(c.BaseURL, false)
	if err != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(c.BaseURL, "#") || strings.HasSuffix(u.Host, ":") {
		return errInvalid
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return errInvalid
		}
	}
	if resolve {
		if err = netguard.CheckHostResolves(ctx, nil, u.Hostname(), false); err != nil {
			if errors.Is(err, netguard.ErrUnresolvable) {
				return domain.ErrConnection
			}
			return errInvalid
		}
	}
	return nil
}

func (s *service) credentials(c domain.Config) (string, error) {
	key, err := crypto.Decrypt(s.dataKey, c.EncryptedKey)
	if err != nil || !validKey(key) {
		return "", errInvalid
	}
	return key, nil
}

func validKey(key string) bool {
	return len(key) > 0 && len(key) <= 4096 && strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) < 0
}

func (s *service) Available(ctx context.Context) bool {
	c, err := s.repo.Load(ctx)
	if err != nil || !c.Enabled || checkEndpoint(ctx, c, false) != nil {
		return false
	}
	_, err = s.credentials(c)
	return err == nil
}

// 保存和测试共用一份目标与凭据快照。明确清除或换址不继承原密钥。
func (s *service) prepare(ctx context.Context, user uuid.UUID, in Edit, testing bool) (domain.Config, error) {
	old, err := s.adminConfig(ctx, user)
	if err != nil {
		return domain.Config{}, err
	}
	c := old
	c.Protocol = utils.SanitizeForPg(in.Protocol)
	c.Model = utils.SanitizeForPg(strings.TrimSpace(in.Model))
	c.BaseURL = strings.TrimRight(utils.SanitizeForPg(strings.TrimSpace(in.BaseURL)), "/")
	moved := c.BaseURL != old.BaseURL || c.Protocol != old.Protocol
	if moved {
		c.EncryptedKey = ""
	}
	if in.APIKey != nil {
		key := strings.TrimSpace(*in.APIKey)
		c.EncryptedKey = ""
		if key != "" {
			if !validKey(key) {
				return domain.Config{}, errInvalid
			}
			c.EncryptedKey, err = crypto.Encrypt(s.dataKey, key)
			if err != nil {
				return domain.Config{}, err
			}
		}
	}
	c.Enabled = in.Enabled && c.EncryptedKey != ""
	// 旧站点失联时仍允许同地址关闭服务或清除密钥。
	if err := checkEndpoint(ctx, c, testing || moved || c.Enabled); err != nil {
		return domain.Config{}, err
	}
	if testing || c.Enabled {
		if _, err := s.credentials(c); err != nil {
			return domain.Config{}, err
		}
	}
	return c, nil
}

func (s *service) Save(ctx context.Context, user uuid.UUID, in Edit) (Settings, error) {
	ctx, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()
	c, err := s.prepare(ctx, user, in, false)
	if err != nil {
		return Settings{}, err
	}
	if c.ID == uuid.Nil {
		c.ID = sharedomain.NewID()
	}
	previous := c.Revision
	c.Revision = sharedomain.NewID()
	if err = s.repo.Save(ctx, c, previous); err != nil {
		return Settings{}, err
	}
	return settings(c), nil
}

func (s *service) Test(ctx context.Context, user uuid.UUID, in Edit) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()
	c, err := s.prepare(ctx, user, in, true)
	if errors.Is(err, domain.ErrConnection) {
		return "connection", nil
	}
	if err != nil {
		return "", err
	}
	key, err := s.credentials(c)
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
