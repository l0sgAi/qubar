// account 仅供获授权的运维人员使用，不启动 HTTP 或后台任务。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"regexp"
	"strconv"
	"time"

	"interestBar/pkg/composition"
	"interestBar/pkg/conf"
	userapp "interestBar/pkg/domains/user/application"
	userdomain "interestBar/pkg/domains/user/domain"
	"interestBar/pkg/logger"
	"interestBar/pkg/server/auth"
	"interestBar/pkg/server/storage/db/pgsql"
	redispkg "interestBar/pkg/server/storage/redis"

	"github.com/google/uuid"
)

func main() {
	config := flag.String("c", "", "应用使用的本地配置文件路径")
	target := flag.String("id", "", "目标账号 UUID")
	action := flag.String("action", "", "disable 禁用或 delete 软删除")
	ticket := flag.String("ticket", "", "审批工单编号，不含个人信息")
	execute := flag.Bool("execute", false, "实际执行，默认仅检查参数")
	flag.Parse()
	id, err := uuid.Parse(*target)
	op := userdomain.AccountAction(*action)
	if err != nil || id == uuid.Nil || *config == "" || !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(*ticket) ||
		(op != userdomain.DisableAccount && op != userdomain.DeleteAccount) || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}

	log := slog.New(slog.NewJSONHandler(os.Stderr, nil)).With(
		"operation", op, "user_id", id, "ticket", *ticket, "uid", os.Getuid())
	if !*execute {
		log.Info("仅检查参数，未连接任何服务")
		return
	}
	log.Info("开始账号处置")
	if err := run(*config, id, op); err != nil {
		// 不输出底层错误，避免 Redis 键、凭据或令牌进入审计记录。
		switch {
		case errors.Is(err, userdomain.ErrInvalidAccount):
			log.Error("目标不存在或属于机器人，请核对账号")
		case errors.Is(err, userapp.ErrSessionCleanup):
			log.Error("已阻断账号，终端清理未完成，检查 Redis 并以原参数重试")
		default:
			log.Error("处置未确认完成，核对配置、数据库与 Redis 后以原参数重试")
		}
		os.Exit(1)
	}
	log.Info("账号已阻断，缓存和终端清理完成")
}

func run(config string, id uuid.UUID, action userdomain.AccountAction) error {
	conf.InitConfig(config, "")
	logger.InitLogger()
	pgsql.InitDB()
	r := conf.Config.Redis
	if err := redispkg.InitRedis(net.JoinHostPort(r.Host, strconv.Itoa(r.Port)), r.Password, r.D); err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	defer func() { _ = redispkg.CloseRedis() }()
	if err := auth.InitSaToken(); err != nil {
		return err
	}
	defer func() { _ = auth.CloseSaToken() }()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return composition.DeactivateAccount(ctx, pgsql.DB, id, action)
}
