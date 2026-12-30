package application

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"

	"interestBar/pkg/domains/search/domain"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

// 每个短期窗口独立密钥。游标只携带随机窗口标识、位置和签名，同一位置可重试。
type position struct {
	id     uuid.UUID
	window domain.Window
	offset int
}

func binding(q Query) [32]byte {
	b, _ := json.Marshal(q) // 仅字符串与 UUID，不含分页状态
	return sha256.Sum256(b)
}

func (s *Service) save(ctx context.Context, q Query, p *position) error {
	p.id = sharedomain.NewID()
	p.window.Binding = binding(q)
	p.window.Secret = make([]byte, 32)
	rand.Read(p.window.Secret)
	if err := s.windows.Save(ctx, p.id, p.window); err != nil {
		return ErrUnavailable
	}
	return nil
}

func (p position) cursor(offset int) string {
	raw := binary.BigEndian.AppendUint16(p.id[:], uint16(offset))
	mac := hmac.New(sha256.New, p.window.Secret)
	mac.Write(raw)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(raw))
}

func (s *Service) resume(ctx context.Context, q Query, cursor string) (position, error) {
	const size = 16 + 2 + sha256.Size
	if len(cursor) != base64.RawURLEncoding.EncodedLen(size) {
		return position{}, ErrInvalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil || len(raw) != size {
		return position{}, ErrInvalid
	}
	p := position{id: uuid.UUID(raw[:16]), offset: int(binary.BigEndian.Uint16(raw[16:18]))}
	w, err := s.windows.Load(ctx, p.id)
	if err != nil {
		return position{}, ErrUnavailable
	}
	if w == nil || len(w.Secret) != 32 || w.Binding != binding(q) || len(w.Keys) > 3*domain.PerKind || p.offset <= 0 || p.offset >= len(w.Keys) {
		return position{}, ErrInvalid
	}
	p.window = *w
	if !hmac.Equal([]byte(p.cursor(p.offset)), []byte(cursor)) {
		return position{}, ErrInvalid
	}
	return p, nil
}
