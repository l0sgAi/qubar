// Package application 提供 share 领域的应用服务层。
//
// 职责（#232）：
//   - 分享帖子：校验可分享（已发布、未删除、对当前用户可见）→ post_share 去重插入（影响行数即「是否首次」）
//   - 首次分享：同步发布分享事件（失败回滚记录、返回可重试错误）→ 分享数落库标记 + 热度（best-effort）→ 按分享明细刷新缓存
//   - 重复分享：幂等成功，不发事件、不加计数与热度
package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"interestBar/pkg/domains/share/domain"
	"interestBar/pkg/logger"
	sharedomain "interestBar/pkg/shared/domain"

	"github.com/google/uuid"
)

// ShareResult 分享结果（供 handler 序列化）。
type ShareResult struct {
	ShareCount int64 `json:"share_count"` // 分享后的分享数（去重后的分享人数）
	FirstShare bool  `json:"first_share"` // 本次是否为该用户对该帖的首次分享（重复分享为 false，不重复计数）
}

// ShareService 是 share 领域的应用服务接口。
type ShareService interface {
	// SharePost 记录一次帖子外部分享。帖子不可分享（不存在 / 未发布 / 已删除 / 不可见）返回 domain.ErrPostNotFound；
	// 分享事件投递失败返回 domain.ErrEventPublishFailed（已回滚，可重试）。
	SharePost(ctx context.Context, userID, postID uuid.UUID) (*ShareResult, error)

	// SetPostTarget 注入帖子查询端口（可分享校验 + 作者 / 圈子）。
	SetPostTarget(t domain.PostTarget)
}

type shareServiceImpl struct {
	repo       domain.PostShareRepository
	cache      domain.ShareCountCache
	publisher  domain.ShareEventPublisher
	postTarget domain.PostTarget
}

// NewShareService 构造 ShareService。postTarget 是跨领域依赖，通过 setter 注入。
func NewShareService(repo domain.PostShareRepository, cache domain.ShareCountCache, publisher domain.ShareEventPublisher) ShareService {
	return &shareServiceImpl{repo: repo, cache: cache, publisher: publisher}
}

func (s *shareServiceImpl) SetPostTarget(t domain.PostTarget) { s.postTarget = t }

// SharePost 记录一次帖子外部分享。
//
//  1. 可分享校验：不可分享一律 ErrPostNotFound，不写记录、不产生计数与热度；
//  2. post_share 去重插入：唯一索引 (user_id, post_id) 保证并发同一用户只有一个请求插入成功；
//  3. 重复分享：直接返回当前分享数；
//  4. 首次分享：同步发布分享事件。投递失败则删除刚插入的记录并返回 ErrEventPublishFailed，
//     否则声望等下游永久漏掉这次分享；成功和回滚后都按当前明细行数刷新缓存。
func (s *shareServiceImpl) SharePost(ctx context.Context, userID, postID uuid.UUID) (*ShareResult, error) {
	if s.postTarget == nil {
		return nil, errors.New("post target is not configured")
	}
	post, err := s.postTarget.GetShareable(ctx, userID, postID)
	if err != nil {
		return nil, err
	}
	if post == nil {
		return nil, domain.ErrPostNotFound
	}

	share := &domain.PostShare{ID: sharedomain.NewID(), UserID: userID, PostID: postID}
	created, err := s.repo.Create(ctx, share)
	if err != nil {
		return nil, fmt.Errorf("failed to persist post share: %w", err)
	}
	if !created {
		if count, ok, err := s.cache.Get(ctx, postID); err != nil {
			logger.Log.Error("Failed to get post share count from cache: " + err.Error())
		} else if ok && count > 0 {
			return &ShareResult{ShareCount: count}, nil
		}
	} else if err := s.publisher.PublishPostShare(ctx, share, post); err != nil {
		s.rollback(ctx, share)
		return nil, fmt.Errorf("%w: %v", domain.ErrEventPublishFailed, err)
	}

	count, err := s.refreshCount(ctx, share)
	if err != nil {
		return nil, err
	}
	return &ShareResult{ShareCount: count, FirstShare: created}, nil
}

// 发布完成后客户端可能已经离开，给补偿和回填各自有限的收尾时间。
const shareCleanupTimeout = 3 * time.Second

func (s *shareServiceImpl) rollback(ctx context.Context, share *domain.PostShare) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shareCleanupTimeout)
	defer cancel()
	if err := s.repo.Delete(ctx, share.ID); err != nil {
		logger.Log.Error("Failed to roll back post share row: " + err.Error())
		return
	}
	// 并发请求可能已经把刚撤销的行算进缓存，必须再按明细刷新。
	if _, err := s.refreshCount(ctx, share); err != nil {
		logger.Log.Error("Failed to refresh post share count after rollback: " + err.Error())
	}
}

// refreshCount 刚插入的分享可能已被重复请求、另一位分享者或统计消费者计入缓存，不能再自增。
// 回源前登记本次请求生成的唯一 ID（重复请求也有独立 ID），使较晚完成的旧查询无法覆盖新增或撤销。
func (s *shareServiceImpl) refreshCount(ctx context.Context, share *domain.PostShare) (int64, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shareCleanupTimeout)
	defer cancel()
	postID := share.PostID
	if err := s.cache.BeginRefresh(ctx, postID, share.ID); err != nil {
		logger.Log.Error("Failed to begin post share count refresh: " + err.Error())
		// 即使 Redis 超时耗尽本次缓存操作的时间，仍给数据库降级查询独立的期限。
		dbCtx, cancelDB := context.WithTimeout(context.WithoutCancel(ctx), shareCleanupTimeout)
		defer cancelDB()
		return s.repo.CountByPost(dbCtx, postID)
	}
	count, err := s.repo.CountByPost(ctx, postID)
	if err != nil {
		return 0, fmt.Errorf("failed to count post shares: %w", err)
	}
	if applied, err := s.cache.FinishRefresh(ctx, postID, share.ID, count); err != nil {
		logger.Log.Error("Failed to refresh post share count: " + err.Error())
	} else if !applied {
		// 已有更新的请求接管回填，此前的行数可能已因撤销而过期。
		return s.repo.CountByPost(ctx, postID)
	}
	return count, nil
}
