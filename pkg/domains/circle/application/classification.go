package application

import (
	"context"
	"errors"
	"time"

	"interestBar/pkg/domains/circle/domain"
	"interestBar/pkg/logger"
	sharedomain "interestBar/pkg/shared/domain"
	"interestBar/pkg/shared/modelconfig"
	"interestBar/pkg/shared/modelsettings"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const classificationTimeout = 10 * time.Second

type CategoryOption struct {
	ID   uuid.UUID
	Name string
}

type ActiveCatalog func(context.Context) ([]CategoryOption, error)

type ClassificationQuota interface {
	Reserve(context.Context, uuid.UUID, uuid.UUID) error
}

// ClassificationModel 的输入不含圈子、用户标识及历史。
type ClassificationModel interface {
	Classify(context.Context, modelconfig.Config, string, ClassificationInput) (ClassificationResult, error)
}

type Classification struct {
	modelsettings.Manager
	catalog ActiveCatalog
	model   ClassificationModel
	quota   ClassificationQuota
	store   domain.InterestStore
	cache   domain.CircleBaseCache
	slots   chan struct{}
}

func NewClassification(manager modelsettings.Manager, catalog ActiveCatalog, model ClassificationModel, quota ClassificationQuota, store domain.InterestStore, cache domain.CircleBaseCache) *Classification {
	return &Classification{Manager: manager, catalog: catalog, model: model, quota: quota, store: store, cache: cache, slots: make(chan struct{}, 8)}
}

func (s *circleServiceImpl) SetClassification(c *Classification) { s.classification = c }

// 请求对象会被 Hertz 回收。只传值快照，满载时不排队、不影响建圈。
func (s *Classification) schedule(c domain.Circle) {
	select {
	case s.slots <- struct{}{}:
		go func() {
			defer func() {
				<-s.slots
				if recover() != nil && logger.Log != nil {
					logger.Log.Error("圈子分类任务异常")
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), classificationTimeout)
			defer cancel()
			if reason := s.classify(ctx, c); reason != "" && logger.Log != nil {
				logger.Log.Warn("圈子自动分类未完成", zap.String("reason", reason))
			}
		}()
	default:
		if logger.Log != nil {
			logger.Log.Warn("圈子自动分类未完成", zap.String("reason", "busy"))
		}
	}
}

// 返回固定诊断码。正常跳过（停用、过期快照、信息不足）无需报警，禁止输出底层错误、模型原文或圈子资料。
func (s *Classification) classify(ctx context.Context, c domain.Circle) string {
	if c.JoinType != domain.CircleJoinTypeDirect || c.Deleted != 0 || c.InterestVersion != 0 {
		return ""
	}
	cfg, err := s.Repo.Load(ctx)
	if err != nil {
		return "config"
	}
	if !cfg.Enabled {
		return ""
	}
	if modelsettings.CheckEndpoint(ctx, cfg, true) != nil {
		return "endpoint"
	}
	key, err := s.Credentials(cfg)
	if err != nil {
		return "credentials"
	}
	categories, err := s.catalog(ctx)
	if err != nil || len(categories) == 0 {
		return "catalog"
	}
	input := classificationInput(c.Name, c.Description, c.Rule, categories)
	current, err := s.store.Current(ctx, c)
	if err != nil {
		return "snapshot"
	}
	if !current {
		return ""
	}
	if ctx.Err() != nil {
		return "timeout"
	}
	if err = s.quota.Reserve(ctx, c.CreatorID, c.ID); err != nil {
		if errors.Is(err, modelconfig.ErrDuplicate) {
			return ""
		}
		return "quota"
	}
	result, err := s.model.Classify(ctx, cfg, key, input)
	if err != nil {
		return modelFailure(err)
	}
	if result.Primary == 0 {
		return ""
	}
	interests := result.interests(categories, c.CategoryID)
	changed, err := s.store.Apply(ctx, c, interests)
	if err != nil {
		return "write"
	}
	if changed && s.cache.DeleteBase(ctx, c.ID) != nil {
		return "cache"
	}
	return ""
}

func modelFailure(err error) string {
	switch {
	case errors.Is(err, modelconfig.ErrAuth):
		return "auth"
	case errors.Is(err, modelconfig.ErrProtocol):
		return "protocol"
	default:
		return "connection"
	}
}

type ClassificationPreview struct {
	Result    string   `json:"result"`
	Primary   string   `json:"primary,omitempty"`
	Secondary []string `json:"secondary,omitempty"`
	Tags      []string `json:"tags,omitempty"`
}

// Test 只使用内置虚构样例。草稿即使未启用也可测试，不读圈子表或保存配置。
func (s *Classification) Test(ctx context.Context, user uuid.UUID, in modelsettings.Edit) (ClassificationPreview, error) {
	ctx, cancel := context.WithTimeout(ctx, classificationTimeout)
	defer cancel()
	cfg, err := s.Prepare(ctx, user, in, true)
	if errors.Is(err, modelconfig.ErrConnection) {
		return ClassificationPreview{Result: "connection"}, nil
	}
	if err != nil {
		return ClassificationPreview{}, err
	}
	key, err := s.Credentials(cfg)
	if err != nil {
		return ClassificationPreview{}, err
	}
	categories, err := s.catalog(ctx)
	if err != nil || len(categories) == 0 {
		return ClassificationPreview{Result: "catalog"}, nil
	}
	input := classificationInput("AI 绘画交流", "晒作品，互相改构图，也聊 Stable Diffusion 工作流", "", categories)
	if ctx.Err() != nil || s.quota.Reserve(ctx, user, sharedomain.NewID()) != nil {
		return ClassificationPreview{Result: "quota"}, nil
	}
	result, err := s.model.Classify(ctx, cfg, key, input)
	if err != nil {
		return ClassificationPreview{Result: modelFailure(err)}, nil
	}
	if result.Primary == 0 {
		return ClassificationPreview{Result: "empty"}, nil
	}
	preview := ClassificationPreview{Result: "ok", Primary: categories[result.Primary-1].Name, Tags: result.Tags}
	for _, index := range result.Secondary {
		preview.Secondary = append(preview.Secondary, categories[index-1].Name)
	}
	return preview, nil
}
