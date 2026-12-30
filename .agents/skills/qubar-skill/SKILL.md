---
name: qubar-skill
description: >
  How to build and modify the qubar (interestBar) backend — a Go modular-monolith
  interest-community platform using DDD layered domains, Hertz, GORM/Postgres, Redis,
  Elasticsearch, and Redpanda. Use whenever the user asks to add/change/implement
  features, endpoints, domains, services, caches, search, or background jobs in the
  qubar codebase — even if they don't name the framework. Covers architecture rules,
  coding conventions, and the exact step-by-step for adding a new domain.
---

# qubar-skill — qubar 项目实施约束与指南

qubar（Go module `interestBar`）是一个 DDD 模块化单体的兴趣社区后端。本 skill
是该项目所有实施工作的**强制性前置阅读**：它告诉你架构怎么分层、命名怎么定、跨域怎么调、
配置怎么加。**写任何代码前先读这里的"开工检查清单"，再按需翻 references/**。

> 一句话架构：`pkg/domains/<name>/{domain,application,infrastructure,interfaces/http}` 四层 DDD，
> 跨域只走 Facade 接口（setter 注入，在 `pkg/composition` 装配），业务层绝不 import 兄弟域或 hertz。

## 何时触发本 skill

当用户在 qubar 仓库里要求做以下任何一件事时，**先读本 SKILL.md 全文**，再决定翻哪个 reference：
- 新增/修改一个领域（domain）、接口（endpoint）、Service 方法
- 涉及数据库、Redis 缓存、ES 搜索、Redpanda 消息、后台定时任务
- 改配置、加配置项、改启动流程
- 任何写 Go 代码的任务

## 渐进式披露：按需读 references/

不要一次性读全部 reference。**先看下面的"开工检查清单"和"核心红线"，判断任务类型，
再只读相关的那份 reference。**

| 任务类型 | 先读这份 reference |
|---|---|
| 新建一个领域（最大改动） | `references/add-domain.md`（分步清单 + 完整模板） |
| 不确定某层该放什么 / 跨域怎么调 / 怎么装配 | `references/architecture.md` |
| 涉及具体中间件（GORM/Redis/ES/Redpanda）或配置/启动 | `references/tech-stack.md` |
| 写实体/缓存/分页/错误/ID/响应格式 等编码细节 | `references/domain-conventions.md` |
| 需要查某域有哪些路由/方法/缓存键（避免重复造轮子） | `references/domain-guide.md` |

## 进度与需求验收

先从 [STATUS](../../../docs/project/STATUS.md) 核对当前正式版、候选和 Sprint。按[发布记录规范](../../../docs/releases/README.md)更新本需求片段与受审检查。区分代码合入、部署、正式发布与真实启用。报告必须绑定 SHA、运行轮次、产物和断言，依赖不可用、缺证据、无映射和 SKIP 均不得判定通过。参见[本地预演与回退](../../../docs/ops/product-release.md)。

## 开工检查清单（每次实施前过一遍）

默认一个完整需求、一个 issue、一个 PR，允许多个 commit，描述写 `Closes #N`。不按行数拆单。仅因上下文容量、独立交付验收、兼容性或独立发布回滚需要才拆分。共享上下文或需边做边对齐的工作一律由单智能体完成。只有边界完全解耦、接口契约已锁定、改动文件互不重叠、可独立验证且收益明确时才允许并行，优先由主智能体统一集成。
评估或建单不启动开发。普通开发授权止于 PR 和修复。仅明确委托全流程时按 [维护手册](../../../docs/ops/agent-workflow-runbook.md) 核验当前 SHA、审批和合入 develop。

1. **有没有现成的？** 先翻 `references/domain-guide.md` 或 grep，确认要加的能力不是某个域已实现的方法（如 `circleRepo.GetByIDs`、`UserFacade.GetBriefs`）。**复用优先于新建。**
2. **改动落在哪一层？** 每层职责固定（见"四层职责"）。别把 infra 接口写进 application，别把 ES/Redis import 进 domain。
3. **要不要跨域？** 跨域必须走 Facade/Port 接口 + composition 桥接器，**禁止** import 兄弟域包。
4. **新配置项？** 同步改 `configs/config.example.yaml`（模板，入库）+ `pkg/conf/conf_<段名>.go` 结构体（新段再在 `conf.go` 的 `AppConfig` 加字段），并提供 `<=0` 兜底默认值。
5. **新后台 job？** 仿 `circle_hot_syncer.go`（`{mu,ticker,stopChan,stopped}` + 优雅排干），在 `cmd/apps/pipelines.go`（启动）+ `cmd/apps/shutdown.go`（关停）成对加。
6. **新 Redis key？** 前缀常量 + `GetXxxKey` helper 加到 `pkg/server/storage/redis/keys_<domain>.go`（按领域分文件），写明类型/TTL/语义。
7. **设计文档先写？** 较大改动（新子系统/新聚合接口）参照 `docs/active-circles-design.md` 范式先写设计文档，caveman mode 规划待审。
8. **安全与可用性对称检查**：把「合法用户顺畅完成任务（低误杀）」与「守住安全底线（不越权）」设为同等权重；凡拟新增自然语言意图正则、关键词黑名单或字面限制，先论证为何不能通过架构隔离与结构化协议解决。

## 核心红线（违反即返工）

- ❌ **domain/ 包 import gorm / redis / elasticsearch / hertz / 兄弟 domain 包。** domain 是纯 Go，只放实体、值对象、端口接口。
- ❌ **跨域直接 import。** 如 post 要拿 user 信息：在 `post/application/` 重新声明 `UserFacade` 接口，由 `pkg/composition/post_bridges.go`（按被注入方分文件）写桥接器，setter 注入。
- ❌ **业务层 import hertz/gin。** handler 用 `appctx.AppContext`；响应用 `httputil.Success/BadRequest/...`，**禁止** `c.JSON(...)`。
- ❌ **handler 里写查询逻辑 / domain 里写 DB 操作。** handler 只 bind + 调 service + 映射错误；DB/Redis/ES 只在 `infrastructure/`。
- ❌ **AutoMigrate / 手工到生产执行 DDL。** schema 由 `migrations/`（golang-migrate，forward-only）管理，发布时以 DB-owner 角色自动执行，运行时角色无 ALTER 权限。改表 = `make migrate-new name=xxx` 新增迁移 + 同步 `docs/pgsql-ddl/` 字段说明；规范见 `migrations/README.md`。
- ❌ **GORM 软删除插件。** 用 `deleted = 0` 手动过滤（`Deleted int16`），不用 `gorm.DeletedAt`。
- ❌ **用 `form:` tag 绑 query。** hertz 的 `BindQuery` 只认 `query:` tag（gin 时代用 form，迁移后必须改）。
- ❌ **用户文本直接入库。** 必须先过 `utils.SanitizeForPg`（防 PG UTF8 错误），在 application 层调用。
- ❌ **随机生成主键。** 用 `sharedomain.NewID()`（UUIDv7，时间序=字典序，支撑 keyset 翻页与"最新在前"排序）。

## 四层职责速记

```
domain/            实体（gorm tag + TableName）+ 值对象 + 端口接口（Repository/Cache/EventPublisher）。纯 Go。
application/       Service（接口+impl+NewXxx 构造器）+ 跨域 Facade/Port 接口 + DTO/Input/VO + errors.go。
                   Searcher 接口也在这里（因返回 application DTO）。跨域依赖用 setter 注入。
infrastructure/    *_repo_pg.go / *_cache_redis.go / *_searcher_es.go / *_event_publisher.go 适配器实现。
                   命名后缀即技术。构造器返回 domain/application 接口（编译期保证满足）。
interfaces/http/   handler.go（Handler + Request DTO + writeXxxError）+ routes.go（RegisterRoutes(rg,svc,authCheck)）。
```

包名固定：`domain` / `application` / `infrastructure` / `http`。composition 用别名导入（`circleapp`/`circledomain`/...），
共享内核 `pkg/shared/domain` 别名 `sharedomain` 避免与各域 `domain` 包冲突。

## 响应与错误（写 handler 必看）

- 统一信封 `{code, message, data}`，统一用 `pkg/shared/httputil` 的助手：`Success/Created/BadRequest/Unauthorized/Forbidden/NotFound/Conflict/TooManyRequests/InternalError/ServiceUnavailable/Pagination`。错误助手内部已 `c.Abort()`。
- 错误两层：domain 层哨兵 `ErrXxxNotFound`（`<domain>/domain/`）+ application 层 `errFoo` + 导出 `IsFooErr(err)` 谓词（`<domain>/application/errors.go`）。
- handler 里写 `writeXxxError(c, err)`，`switch application.Is…Err(err)` / `errors.Is(err, domain.Err…)` 映射到对应 httputil 助手，未知错误落到 `InternalError`。
- 鉴权：路由组挂 `authCheck`（= composition.RequireLogin）；handler 内用本地 `requireUserID(c)`（读 `c.LoginID()` → `uuid.Parse`），匿名可读端点用 `requireUserIDAllowAnon`。

## 分页（按数据源选，别发明新风格）

- ES 列表 → `search_after`（不透明 JSON 数组游标，`HasMore = len==size`）
- DB 评论/收藏 → keyset cursor（base64 JSON，复合 `(sort_col, id)`，UUIDv7 序）
- Redis ZSET（已加圈子/历史）→ rank/offset
- 推荐候选池 → `offset + pool_token`（token 不匹配=池重建，回 offset=0）
- ES terms 聚合榜 → `offset`（`bucket_sort`）
- `size` 一律 `normalizeSize`：`<=0 || >100` 回落 20。

## 缓存/统计写法（Write-Behind）

- 读路径：cache-aside（miss → 查 DB → 回填，best-effort 不返回缓存错）。
- 计数（浏览/赞/藏）：**Redis Lua 原子为读路径真值** → 发 Redpanda 事件 → 聚合器批量 `jsonb_to_recordset` 落库。评论数是**例外**（同步落库）。
- 赞/藏是**二元状态**（`docs/design/like-pipeline-fix-design.md`）：用户 ZSET 有 TTL + cap，**miss ≠ 未赞**，必须回源 DB；
  写路径"先解析真实状态 → Lua 设值（非 toggle）→ 状态真变才发事件"；落库/计数由**行状态迁移**推导（幂等），不对事件 ±1 求和。
- 计数 Hash 用 `SeedXxxIfAbsent`（`HSetNX` 逐字段）避免覆盖并发 `HINCRBY`。无分布式锁/单飞（stats 是软信号，接受竞态）。

## 产品可用性与防过度防御约束

「守住安全底线（不越权）」与「合法用户顺畅完成任务（低误杀）」同等优先，禁止通过把功能收口到最死来换取单边安全感。

1. **硬安全边界 vs 软语义逻辑分离**：
   - **硬安全边界（必须 `fail-closed`）**：鉴权、租户与私密圈/私信数据隔离、配额原子扣减、SSRF 防护（`netguard`）、密钥防泄。
   - **软语义逻辑（交由模型与结构化上下文）**：意图理解、查询改写、多轮追问指代、工具调用编排。禁止用字面子串锁、禁用常见技术符号（`.` `-` `+` `#`）、日常词整句黑名单或大段中文意图正则去替代语义理解。
   - **反正则 / 反补丁红旗**：若方案引入自然语言意图正则或词面限制，必须先论证为何不能靠数据域隔离与结构化工具协议解决。
2. **清洗优先于整句连坐**：
   - 对 `@mention`、Markdown 链接、常见标点等站内合法格式或无关噪音优先精确剥离/清洗，禁止因局部格式或附属词直接否决整条合法请求。
3. **容错梯度：自愈 > 优雅降级 > 温和澄清 > 硬拒绝**：
   - 本地参数校验失败且**未触发外部调用/未扣费**时，不得消耗配额或唯一重试次数，应把可修正错误回填给模型允许自愈。
   - 面向用户的提示须区分「系统故障 / 配额耗尽」与「真实越权请求」；禁止把内部实现限制、工具顺序冲突或模型调参失误包装成「安全检查未通过」甩锅用户，且须给出可执行指引。
   - 反例基准：公开讨论中正常提问 `@miemie 总结最近的大新闻。` 因字面锁被拒并回复「检索词或范围未通过安全检查」属于典型过度防御（#404 / #422），应由模型改写或温和澄清，绝非硬拒。

## 测试质量与反 Mock 自嗨规范

打破「只测能拦住、正例迎合代码 quirk」的自嗨闭环，测试必须验证真实用户价值：

1. **反误杀成对测试（Anti-Overblocking Pairing）**：凡新增校验白名单、过滤规则、风控拦截或意图短路，必须成对编写不少于反例数量级（或覆盖核心正常路径）的真实日常必放行正例，禁止只测「拦得住」不测「别误杀」。
2. **真实输入形态约束**：测试夹具必须贴近真实上下游形态（前端真实 `@mention` 文本、真实 Markdown/标点、带 `.` `-` `+` `#` 与数字的技术词、真实 LLM 改写输出），禁止构造「只配合当前实现 quirk 才能通过」的失真样本。
3. **契约 / 行为断言优先**：断言用户可感知的输出结果、权限边界与计费/配额行为，禁止把内部某一种分词、措辞或调用顺序锁死为唯一答案；Mock 桩须显式标注未覆盖的真实外部行为边界。
4. **AI / 非确定性能力分级验收**：改动触发链路、提示词或工具策略时，禁止在发版/集成验收中用空白实测表或「沿用上期结论」跳过抽检；必须附真实样本端到端核验记录，或显式标明 `unverified` 交人工拍板。

## 设计文档范式（大改动先写文档）

复杂子系统/聚合接口参照 `docs/active-circles-design.md` 与 `docs/trending-design.md` 的结构：开篇 blockquote 写目标+基线；
章节用 `## 一、现状盘点` / `## 二、对原始规则评估` / `## 三、优化规则` / `## 四、数据流`（ASCII 图）/
`## 五、Schema/配置变更` / `## 六、一致性/边界/风险`（表格） / `## 七、分阶段交付`（P0/P1 表）。
凡涉及用户交互、AI 工具或内容过滤/风控的改动，设计文档**必须**增加「真实用户旅程走查表」（至少 5 条未经修饰的真实口语输入，覆盖：模糊泛化提问、带符号/数字术语如 `Go 1.26`/`C++`/`GPT-5`、含日常敏感字面的无害问法、多轮追问指代、前端真实提交格式含 `@mention`/标点），逐条推演「输入 → 处理链路 → 最终用户可见结果」。
全程 `file:line` 引用。**先文档后编码（caveman mode），待用户批准再动手。**

## 常用命令

```bash
go build ./...              # 编译
go vet ./...                # 静态检查
go test ./pkg/...           # 单元测试
make test-integration       # 集成测试（先 make dev-up）：真实 PG / Redis / Redpanda，夹具 pkg/shared/testkit；改 infrastructure/ 或 SQL 必跑
go run ./cmd -c configs/config.yaml -b configs/bootstrap.yaml   # 本地启动（-b 空=跳过 Nacos 用本地 yaml）
```

## 速查：关键文件位置

- 入口：`cmd/main.go`（flags `-c` `-b`）、`cmd/apps/server.go`（启动阶段）、`pipelines.go`（异步链路启动序列）、`shutdown.go`（关停）
- 装配根：`pkg/composition/server.go`（RegisterDomainRoutes 顺序清单）、`wire_<domain>.go`（构造 + 路由）、`<domain>_bridges.go`（跨域桥接）、`deps.go`、`auth.go`
- 共享内核：`pkg/shared/domain/base.go`（NewID/BeforeCreate）、`appctx/context.go`、`routing/group.go`、`httputil/response.go`
- 基础设施全局：`pkg/server/storage/{db/pgsql,redis,elasticsearch,redpanda,s3}`
- 配置：`pkg/conf/conf.go`（AppConfig 聚合）+ `conf_<段名>.go`（各段结构体）、`configs/config.example.yaml`（模板；本地 `configs/config.yaml` 已 git-ignore，勿提交密钥）、`configs/bootstrap.yaml`
- schema：`migrations/`（DDL 权威来源，golang-migrate 版本化迁移，规范见 migrations/README.md）；`docs/pgsql-ddl/` 为按领域拆分的设计 / 字段语义说明（入口 README.md；docs/db.md 仅作跳转入口）
- 路由抽象适配：`pkg/composition/hertzadapter/group.go`、`pkg/shared/appctx/hertzadapter/adapter.go`
