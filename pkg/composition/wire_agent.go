// Package composition 的 wire_agent.go：aiagent 领域装配（全局 / 圈内机器人 Service + 回复执行服务构造 + 路由注册）。
package composition

import (
	"interestBar/pkg/conf"
	agentapp "interestBar/pkg/domains/aiagent/application"
	agentdomain "interestBar/pkg/domains/aiagent/domain"
	agentinfra "interestBar/pkg/domains/aiagent/infrastructure"
	agenthttp "interestBar/pkg/domains/aiagent/interfaces/http"
	circledomain "interestBar/pkg/domains/circle/domain"
	commentapp "interestBar/pkg/domains/comment/application"
	commentinfra "interestBar/pkg/domains/comment/infrastructure"
	postapp "interestBar/pkg/domains/post/application"
	userinfra "interestBar/pkg/domains/user/infrastructure"
	"interestBar/pkg/shared/routing"
)

// newAgentService 构造全局机器人 AgentService，并返回其仓储（圈内 Service 与
// circle 的 agent_count 桥接共享同一实例，无状态薄封装）。
// user 跨领域依赖（role 读取 / 机器人账号）通过 setter 注入（见 RegisterDomainRoutes）。
func newAgentService(deps *Deps) (agentdomain.AgentRepository, agentapp.AgentService) {
	agentRepo := agentinfra.NewAgentRepository(deps.DB.Get())
	return agentRepo, agentapp.NewAgentService(agentRepo)
}

// newAgentReplyService 构造机器人回复执行服务（eino LLM + post/comment 跨域桥接 + 自动回复候选，
// 桥接器见 agent_bridges.go；role 读取 setter 注入见 RegisterDomainRoutes）。
func newAgentReplyService(deps *Deps, postSvc postapp.PostService, commentSvc commentapp.CommentService) agentapp.ReplyService {
	agentRepo := agentinfra.NewAgentRepository(deps.DB.Get())
	replyLogRepo := agentinfra.NewReplyLogRepository(deps.DB.Get())
	llm := agentinfra.NewLLMCaller()
	svc := agentapp.NewReplyService(agentRepo, replyLogRepo, llm)
	svc.SetPostReader(&agentPostReader{delegate: postSvc})
	svc.SetCommentCreator(&agentCommentCreator{delegate: commentSvc})
	svc.SetCandidateReader(&agentCandidateReader{post: postSvc, comment: commentSvc})
	return svc
}

// 搜索、来源复核仅取摘要。正文读取单独装配，只有会话已授权的 get_post 可以使用。
func newReplyToolDeps(deps *Deps, circles circledomain.CircleRepository, search agentapp.PublicPostSearch) agentapp.ReplyToolDeps {
	db := deps.DB.Get()
	briefs := NewAgentPublicPostReader(db, false)
	reviewer := agentapp.NewPostSourceReviewer(briefs)
	return agentapp.ReplyToolDeps{
		Config:    conf.ReplyAgentConfig,
		Comments:  agentReplyThread{comments: commentinfra.NewCommentRepository(db)},
		Access:    replyToolAccess{users: userinfra.NewUserRepository(db), circles: circles},
		Model:     agentinfra.NewReplyModel(),
		Site:      agentapp.NewSiteSearchTool(search, briefs),
		Detail:    agentapp.NewGetPostTool(NewAgentPublicPostReader(db, true)),
		Web:       agentinfra.NewWebSearchTool,
		Reviewer:  reviewer,
		Finalizer: agentapp.NewReplyFinalizer(reviewer),
	}
}

// newAgentAutoPostService 构造全局机器人自动发帖服务（#101）：发帖日志 + eino LLM +
// 网络搜索热点来源（平台 key + 每机器人每日配额）+ post 内部发帖桥接。
func newAgentAutoPostService(deps *Deps, postSvc postapp.PostService) agentapp.AutoPostService {
	search := agentinfra.NewHotTopicSource(conf.Config.AiAgent.Search, agentinfra.NewSearchQuota(), conf.Config.AiAgent.AllowPrivateBaseURL)
	svc := agentapp.NewAutoPostService(
		agentinfra.NewAgentRepository(deps.DB.Get()),
		agentinfra.NewPostLogRepository(deps.DB.Get()),
		agentinfra.NewLLMCaller(),
		search,
	)
	svc.SetPostCreator(&agentPostCreator{delegate: postSvc})
	return svc
}

// agentAutonomyScanner 合并自动回复 / 自动发帖两个扫描入口，供同一个定时器每轮依次执行。
type agentAutonomyScanner struct {
	agentapp.ReplyService
	agentapp.AutoPostService
}

// registerAgent 装配 aiagent 领域（全局机器人 CRUD + 圈子级机器人 CRUD + 手动触发回复；
// role=1 / 圈内 admin+ 校验都在 service 层）。
func registerAgent(
	root routing.RouterGroup,
	svc agentapp.AgentService,
	circleAgentSvc agentapp.CircleAgentService,
	replySvc agentapp.ReplyService,
	authCheck routing.HandlerFunc,
) {
	agenthttp.RegisterRoutes(root, svc, circleAgentSvc, replySvc, authCheck)
}
