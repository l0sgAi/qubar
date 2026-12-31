// Package modelsettings 统一两个平台模型的配置权限、出站校验和凭据处理。
package modelsettings

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	"interestBar/pkg/server/utils"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/modelconfig"
	"interestBar/pkg/util/crypto"
	"interestBar/pkg/util/netguard"

	"github.com/google/uuid"
)

const modelTimeout = 2 * time.Second

type RoleReader interface {
	GetUserRole(context.Context, uuid.UUID) (int, bool, error)
}

type Manager struct {
	Repo    modelconfig.Repository
	Roles   RoleReader
	DataKey string `json:"-"`
}

var (
	ErrAccess  = errors.New("access denied")
	ErrInvalid = errors.New("invalid input")
)

func IsAccessErr(err error) bool  { return errors.Is(err, ErrAccess) }
func IsInvalidErr(err error) bool { return errors.Is(err, ErrInvalid) }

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

func settings(c modelconfig.Config) Settings {
	if c.Protocol == "" {
		c.Protocol = "openai"
	}
	return Settings{Enabled: c.Enabled, Protocol: c.Protocol, BaseURL: c.BaseURL, Model: c.Model, HasAPIKey: c.EncryptedKey != ""}
}

func (s *Manager) adminConfig(ctx context.Context, user uuid.UUID) (modelconfig.Config, error) {
	if s.Roles == nil || user == uuid.Nil {
		return modelconfig.Config{}, ErrAccess
	}
	role, ok, err := s.Roles.GetUserRole(ctx, user)
	if err != nil || !ok || role != 1 {
		return modelconfig.Config{}, ErrAccess
	}
	return s.Repo.Load(ctx)
}

func (s *Manager) Get(ctx context.Context, user uuid.UUID) (Settings, error) {
	c, err := s.adminConfig(ctx, user)
	return settings(c), err
}

func CheckEndpoint(ctx context.Context, c modelconfig.Config, resolve bool) error {
	if (c.Protocol != "openai" && c.Protocol != "anthropic") || c.Model == "" || len(c.Model) > 256 ||
		strings.IndexFunc(c.Model, unicode.IsControl) >= 0 || len(c.BaseURL) > 2048 {
		return ErrInvalid
	}
	u, err := netguard.CheckURL(c.BaseURL, false)
	if err != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(c.BaseURL, "#") || strings.HasSuffix(u.Host, ":") {
		return ErrInvalid
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return ErrInvalid
		}
	}
	if resolve {
		if err = netguard.CheckHostResolves(ctx, nil, u.Hostname(), false); err != nil {
			if errors.Is(err, netguard.ErrUnresolvable) {
				return modelconfig.ErrConnection
			}
			return ErrInvalid
		}
	}
	return nil
}

func (s *Manager) Credentials(c modelconfig.Config) (string, error) {
	key, err := crypto.Decrypt(s.DataKey, c.EncryptedKey)
	if err != nil || !validKey(key) {
		return "", ErrInvalid
	}
	return key, nil
}

func validKey(key string) bool {
	return len(key) > 0 && len(key) <= 4096 && strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) < 0
}

func (s *Manager) Available(ctx context.Context) bool {
	c, err := s.Repo.Load(ctx)
	if err != nil || !c.Enabled || CheckEndpoint(ctx, c, false) != nil {
		return false
	}
	_, err = s.Credentials(c)
	return err == nil
}

// 保存和测试共用一份目标与凭据快照。明确清除或换址不继承原密钥。
func (s *Manager) Prepare(ctx context.Context, user uuid.UUID, in Edit, testing bool) (modelconfig.Config, error) {
	old, err := s.adminConfig(ctx, user)
	if err != nil {
		return modelconfig.Config{}, err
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
				return modelconfig.Config{}, ErrInvalid
			}
			c.EncryptedKey, err = crypto.Encrypt(s.DataKey, key)
			if err != nil {
				return modelconfig.Config{}, err
			}
		}
	}
	c.Enabled = in.Enabled && c.EncryptedKey != ""
	// 旧站点失联时仍允许同地址关闭服务或清除密钥。
	if err := CheckEndpoint(ctx, c, testing || moved || c.Enabled); err != nil {
		return modelconfig.Config{}, err
	}
	if testing || c.Enabled {
		if _, err := s.Credentials(c); err != nil {
			return modelconfig.Config{}, err
		}
	}
	return c, nil
}

func (s *Manager) Save(ctx context.Context, user uuid.UUID, in Edit) (Settings, error) {
	ctx, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()
	c, err := s.Prepare(ctx, user, in, false)
	if err != nil {
		return Settings{}, err
	}
	if c.ID == uuid.Nil {
		c.ID = sharedomain.NewID()
	}
	previous := c.Revision
	c.Revision = sharedomain.NewID()
	if err = s.Repo.Save(ctx, c, previous); err != nil {
		return Settings{}, err
	}
	return settings(c), nil
}
