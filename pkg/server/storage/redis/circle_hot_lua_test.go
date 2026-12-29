package redis

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// 让真实 go-redis 流水线在写出 EVAL 后读取超时。若自动重发成功，首发迟到时
// 可能在 PG 已提交且暂存已清理后，错误领取下一周期增量。
func TestCircleHotClaimNoReplay(t *testing.T) {
	t.Parallel()
	var writes atomic.Int32
	rdb := redis.NewClient(&redis.Options{
		Protocol: 2, DisableIdentity: true, MaxRetries: 2, ReadTimeout: 100 * time.Millisecond,
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			client, server := net.Pipe()
			go func() {
				defer func() { _ = server.Close() }()
				var buf [4096]byte
				for {
					n, err := server.Read(buf[:])
					if err != nil {
						return
					}
					if bytes.Contains(buf[:n], []byte("\r\neval\r\n")) {
						writes.Add(1)
						continue // 不返回响应，等客户端超时关闭连接
					}
					// 拒绝 HELLO，客户端按 RESP2 继续。
					if _, err := io.WriteString(server, "-ERR unknown command 'hello'\r\n"); err != nil {
						return
					}
				}
			}()
			return client, nil
		},
	})
	t.Cleanup(func() { _ = rdb.Close() })
	_, err := claimCircleHot(t.Context(), rdb.Pipeline(), []uuid.UUID{sharedomain.NewID()}, "42")
	if !errors.Is(err, os.ErrDeadlineExceeded) || writes.Load() != 1 {
		t.Fatalf("claim writes = %d, err = %v, want one write and timeout", writes.Load(), err)
	}
}
