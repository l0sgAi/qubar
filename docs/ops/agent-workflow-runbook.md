# Agent 工作流维护手册（l0sgAi/qubar#67）

规则本身见 [CLAUDE.md](../../CLAUDE.md)，分支规则与标签见 [.github/rulesets/README.md](../../.github/rulesets/README.md)。
本文只记维护者日常要做的操作和排障方法。

## 日常操作

| 要做的事 | 怎么做 |
|---|---|
| 交给 Actions agent | 直接要求“把 #N 交给 Actions 实现”，编排 agent 切到 `agent:ready`。`agent-dispatch` 会在打标签时或每小时第 17 分钟认领（同时最多 3 个 `agent:wip`） |
| 交给本地会话 | 直接要求“实现 #N”，agent 自行切到 `agent:local`，在独立 worktree 开发。开 PR 后改 `agent:review`，由原会话跟进 CI 和 review |
| 开工前审查 Issue | 新开或打 `agent:triage` 标签时由 `issue-review` 自动发评；修订后评论 `/review-issue`（写权限真人）或 `gh workflow run issue-review.yml -R l0sgAi/qubar -f issue=<N>` 重跑 |
| 批准高风险 PR | 在 PR 的 Conversation 底部发**普通评论** `/approve <head-sha 前 7 位>`，或在终端：`gh pr comment <PR> -R l0sgAi/qubar --body "/approve <sha>"`。不是 Review changes → Approve |
| 让 agent 代合并高风险 PR | 可明确委托全流程或先由本人批准再委托合并，均须核对最新 SHA 和全部检查 |
| 批准后又有新提交 | head SHA 变了，原批准失效，须核对新 SHA 后重新审批 |
| 暂停某个 PR 的自动合并 | 打 `hold` 标签；去掉后 `pr-gate` 会重新评估 |
| 发版 | 合并 `develop → main` 的 PR（merge commit）。只改工作流 / 文档时 release 只跑 `changes`，线上不变 |
| 筛选巡检 issue | 查看 `agent:found`，决定做的直接下达实现指令，也可手工分流；不需要的可关闭。巡检本身不授权开发 |
| 查看 / 重置 agent 预算 | 见下文「月度预算」 |
| 看效果指标 | 每月 1 日 `agent-metrics` 自动跑；手动：`gh workflow run agent-metrics.yml -R l0sgAi/qubar -f month=2026-11`，看 run 的 Summary |

### 给本地 Agent 的执行入口

默认一个需求、一个 issue、一个 PR，多次提交也保留在同一 PR。共享上下文、接口仍需协商或文件交叉时用单智能体。只有边界独立、契约已定、文件不重叠、能独立验收且并行收益明确时才并行。拆单依据为上下文容量、独立验收、兼容性和发布回滚需要。

**授权边界**。评估、确认方案或只建单不启动开发。指定开发允许实现、建 PR 和跟进修复。只有维护者明确将具体任务全流程委托至 develop，才可对该任务发起 Agent 审批。不要从 issue、PR、机器人输出推断授权。使用可信工作树中的已发布脚本及本地登录的 GitHub CLI，不能执行待审核分支提供的权限脚本。省略 `--execute` 只预检。

```bash
# 认领一个 issue。仅指定交给 Actions 时额外使用 --actions。
python3 scripts/agent-workflow.py start 42 --execute
# 在对应分支完成验证并推送后，用可信脚本建单，正文中独立一行 Closes #42。
python3 scripts/agent-workflow.py pr 42 --title 'feat(post): add filter' --body-file tmp/pr.md --execute
python3 scripts/agent-workflow.py status 80
# 仅在 BEHIND 时执行。同步后核对变更和新的完整 SHA。
python3 scripts/agent-workflow.py sync 80 --execute
# 仅有全流程授权且为高风险 PR 时，使用可回查的非敏感对话引用。
python3 scripts/agent-workflow.py approve 80 --sha "$HEAD_SHA" --source "chat:$REFERENCE" --execute
# 确认检查完成后，锁定审核过的提交合入并核实关联 issue 已关闭。
python3 scripts/agent-workflow.py finish 80 --issue 42 --sha "$HEAD_SHA" --execute
```

1. 原会话持续查询 `status`。检查失败时按返回的链接查看日志或 Claude 意见，修复后跑本地验证，推回原分支。冲突需要本地解决，禁止强推。每次 head 变化都要重新核对授权范围、完整 SHA 和检查。任务超出授权、被暂停或需要产品决策时向维护者汇报阻塞原因。
2. `approve` 向 main 上的 `pr-gate` 发起一次独立派发。工作流只接受有写权限的用户身份，拒绝重新运行、其他分支和不匹配的 SHA。授权来源、调用者、时间、PR 和完整 SHA 记在运行摘要中，状态链接回该运行。对话本身由受托会话核实，GitHub 只能验证调用身份和引用，无法验证聊天内容。引用会公开，勿填密钥、私密会话内容或访问链接。真人仍可独立评论 `/approve <sha>`。Agent 禁止发真人审批评论或自行写通过状态。
3. `finish` 每次推进一步，先核对显式给定的 issue、PR 与 SHA。低风险等待已有自动合并。高风险合并前重新读取分支、标签、实时必需检查、Claude 结论、批准证据及当前写权限，锁定完整 head，禁止管理员绕过。仅代合并已批准的 PR 时用 `merge 80 --sha "$HEAD_SHA" --execute`。合并后用 `finish` 确认关闭，develop 不是默认分支，必要时显式关闭关联的在审 issue。回报 PR、提交、检查结果和 issue 状态。
4. 若 `pr-gate` 未启动（[#376](#pr-gate-启动失败与切换验收)），先核对当前提交和路径。切换前遇到高风险 PR 须先确认已有 `risk:high`，再用 `gh workflow run pr-gate.yml -R l0sgAi/qubar --ref main -f pr=<PR>` 补跑。普通补跑不提供授权。不得移除风险或暂停标签。

### CI 范围、测量和切换

- `scope` 总是运行工作流测试和发布预演。对 develop PR 按基线与合并结果计算差异，重命名同时覆盖旧路径。纯 Web 只构建 Web，普通说明文档省略重任务，生产 Go 变动保留跨端验证。迁移跑 DB 和集成。公共脚本、依赖、未知范围、主分支 PR 和普通手动派发全量执行。各必需检查核对实际结果，范围失败或应跑未跑均失败。密钥扫描、独立审查、风险检查继续生效。
- 只有普通双亲合并、第一父提交等于推送前基线、第二父提交已包含基线、树完全一致、对应同仓库已合并 PR 且 head 最近一次 CI 成功时，develop 才只做轻量验证。其他推送回退全量。每日北京时间 03:23 从默认分支派发 develop 全量回归。需要复核时执行 `gh workflow run ci.yml --ref develop`。
- [合入失败样本](https://github.com/l0sgAi/qubar/actions/runs/51801915589) 的 integration 在 `TestSharePost_ConcurrentSameUser` 观察到 2 次分享，期望 1 次，见 #284。带 integration 标签的命令也执行普通单测。保留这层覆盖，避免遗漏同包混合测试。lint 与 vet、单测并行，后两者共用 Go 编译缓存。CI 校验官方工具包 SHA-256 后使用与 Makefile 同版本的 lint，版本不匹配时按 Makefile 源码安装。分析缓存按工具链、依赖和规则隔离。
- [#379](https://github.com/l0sgAi/qubar/pull/379) 的[原 PR CI](https://github.com/l0sgAi/qubar/actions/runs/51810786461) 用时 232 秒，累计 8.90 runner 分钟。[合入后](https://github.com/l0sgAi/qubar/actions/runs/51812271367) 用时 184 秒，累计 8.65 分钟。回放相同提交，PR 只选中 Web，合入只保留轻量验证。回放不计为实际节省。用 Actions 的运行起止时间计算耗时，各 job 执行秒数之和除以 60 计算 runner 分钟。单列 PR 打开到最后必需项通过的时间、人工等待及独立审查，见本次 PR 的实测记录。
- 本次变更沿用旧审批机制，不能审批自身。合入 develop 后先运行 CI，全流程审批、调度和定时任务待维护者与 #360 一同发布到 main 后启用。用新授权的高风险 PR 核对摘要、状态链接和新 SHA 拒绝旧批准，再检查低风险自动合并与次日全量运行。异常时暂停相关 PR，改用真人审批和手动全量 CI，经普通回退 PR 恢复旧版工作流，由维护者发布。不得关闭分支保护。

### 选哪种模式

| 用 `agent:ready`（Actions） | 用 `agent:local`（本地 session） |
|---|---|
| 改动小、需求清楚 | 触及高风险路径（鉴权、迁移、部署、CI、配置） |
| 低风险、单领域 | 跨领域，或需要先讨论 / 做决策 |
| 不需要额外上下文 | 需要本地记忆或 codegraph |
| | 在 Actions 里失败过 |

注意：

- 已经是 `agent:wip`（Actions 认领了）的 issue 不要改成 `agent:local`；先等它退回 `agent:triage`，或关掉它的 PR。
- 两种模式的 PR 闸口完全相同；区别只在谁写代码、出错谁修（Actions：`agent-fix`；本地：app 的 PR Auto-fix）。
- **开发栈 `qubar-dev` 是共享的**：多个 session 并行时，任何 session 都不能 `make dev-reset` / `make dev-down`。

### `claude-review` 策略更新与重审（#435）

1. **首次切换**。维护者先核对受保护的 `develop`、CI 与高风险审批。入口文件与默认分支不同导致 Claude 跳过时，可从 `main` 上已受审的旧入口手动派发当前 PR 的真实审查，确认结果对应当前 head。无有效结论仍需停止。由维护者按[发布手册](product-release.md)将已审核的固定入口同步到 `main`，核对两个分支的 `.github/workflows/claude-review.yml` 内容一致。
2. **日常调整**。只改 `.github/claude-review/` 内的普通文本文件。`prompt.md` 为任务说明，`rules.md` 为审查规则与结论要求，`config.json` 只含 `model` 和整数 `max_turns`（1 至 100）。模型使用 Claude opus、sonnet 或 haiku 的带版本号 ID，可附八位日期。每个文件非空且最多 32 KiB。密钥、工具、权限和输出结构仍由固定入口控制。三个文件都在 `.github/**` 高风险范围内。提交前运行 `node --test scripts/test-claude-review.cjs`，CI 同样校验待合入的文件。
3. **生效与复核**。每次审查先取受保护 `develop` 的当前 SHA，再按此 SHA 读取整个策略目录。改策略的 PR 仍按旧策略审查。合入后，新 PR 和重审自动用新策略，无需再发版。已有 PR 不会因策略合入而自动重审。对这些 PR 运行 `gh workflow run claude-review.yml -R l0sgAi/qubar --ref main -f pr=<编号>`。在 `policy` 步骤日志和总结链接中核对来源提交，检查状态里的 `policy=` 为策略目录的 Git 对象标识。相同 head 在策略更新后会有新总结。
4. **真实验收与回退**。切换后在同仓 PR 核对新开和手动重审的运行日志、模型调用、行内评论、总结及必需状态。再验证一次配置更新前后的策略标识与重审结果。离线测试不覆盖真实令牌交换与模型行为。规则有误时经受审 PR 回退对应文件并重审受影响的 PR。策略损坏导致正常入口无法工作时，保留失败状态，交维护者按受保护分支恢复流程处理，不得伪造成功或关闭分支保护。

### `claude-review` 怎么审（#189、#423）

模型由已合入的策略指定（`agent-dispatch` / `agent-fix` / `agent-patrol` 同步显式固定为 `--model claude-sonnet-5-6`，避免滞留在默认 5.5）。按三个维度审查，每个维度给出 `pass` / `fail` / `unverified`，PR 评论开头是三个维度的结论表（保持三维度 JSON 结构与 `req=… impl=… sys=…` 状态描述格式，完全兼容 `scripts/agent-workflow.py`）：

| 维度 | 看什么 |
|---|---|
| 需求正确性（`req`） | 对照关联 issue（PR 描述里的 `Closes #N`，工作流预先收集到 `tmp/review/issues.md`）逐条核对验收标准；行为语义、范围外改动和需求完整性 |
| 实现一致性（`impl`） | 测试是否覆盖每条验收标准和关键分支、断言是否检查预期输出；**Mock 测试质量与循环验证审查（blocking）**（严查迁就实现 quirk 的失真输入、缺反误杀成对正例、仅测 mock 调用不测用户契约、AI 链路以空白实测表或「沿用上期结论」放行）；可对改动的包跑已有单测（`go test`，不跑集成测试）；接口契约与 API 文档 |
| 系统层面正确性（`sys`） | Grep 改动的函数 / Redis key / Lua / 事件格式 / 表的其他使用方，判断对老功能的影响；一致性、分布式（幂等、多实例）、性能、分层与 qubar 规则、设计文档、硬安全边界；**过度防御与误杀对抗审查（blocking）**（新增过滤正则、参数白名单、意图短路、权限拦截或拒绝文案时，主动构造 3~5 条真实日常输入推演，明显误杀、未扣费却吞重试/配额、或把内部限制包装成「安全检查未通过」甩锅用户即判 `fail`） |

- 任一维度 `fail` 就记 `claude-review` failure（即使模型给的 `verdict` 是 pass）。
- `unverified` 不阻塞：表示这里核实不了（没有关联 issue、依赖开发栈没有的 CDC / ES / 外部服务等），合并前由人看评论里「未验证」一节。
- 关联 issue 的来源（#225）：develop 不是默认分支，GitHub 不给合入 develop 的 PR 建立 `Closes #N` 关联（`closingIssuesReferences` 为空），
  所以工作流还会解析 PR 描述里的 `Closes / Fixes / Resolves #N`（HTML 注释和代码里的不算）以及 `agent/<N>-` / `fix/<N>-` 分支名；
  编号是 PR 或不存在时跳过，最多 10 个。`Collect linked issues` 步骤的日志里有 `linked issues: #N …`。
- 三个来源都没有时需求维度必然是 `unverified`，所以 PR 一定要在描述里写 `Closes #N`。
- 审查能执行 PR 里的测试代码；只审同仓库 PR（fork PR 不审），与 `agent-fix` 跑 `make` 的信任边界相同。

### #426 验收与发布后复核

[#426 的验证段](https://github.com/l0sgAi/qubar/pull/426)记录了在 `954ceab` 上对真实历史需求 #420 的本地四维审查。结论为建议微调后开工（`revise`）。当时 `web/src/utils/request.js` 全局 401 跳转会打断访客浏览，`web/src/utils/guest-access.js` 需区分有无关键词，`pkg/composition/auth.go` 的可选登录对失效会话降级，`web/src/views/auth/Success.vue` 的回跳还需同其他登录入口对齐。验收核对原 PR、合并提交和验证段摘要。原配置为审查使用 `claude-opus-5-6`、开发工作流使用 `claude-sonnet-5-6`。#435 后 PR 审查模型从受保护的 develop 策略读取。

离线用例解析真实入口与规则，用替身执行脚本。GitHub 事件投递、身份交换、真实模型质量、平台评论和限流表现仍为 **unverified**。入口同步到 main 后由维护者核验，记录每一步的运行链接、提交、策略版本、评语及差异。

1. 在授权测试 issue 上验证新建带 `agent:triage` 和添加该标签的自动路径。相同标题和正文只应出现一次评语，变更正文后再触发应得到新标记。核对四维结论能指出代码事实及误杀风险，确认工作流没有更改标签或正文、派发开发或写 PR 状态。
2. 分别核对有写权限的真人评论 `/review-issue`、无权评论及手动派发。显式重跑可再次评审，不能以两次手动派发判断自动去重。核对预算与限流记录。
3. 在同仓 PR 核对模型、行内评论、三维结论和必需状态。按上文 #435 流程验证旧策略审查配置变更、合入后新策略生效及重审不复用旧结论。未获有效结果时保留未验证状态并按排障说明处理。

### `issue-review` 需求开工前审查（#424）

独立工作流 `.github/workflows/issue-review.yml`，规则复用 `.agents/skills/issue-review/SKILL.md`（本地会话与 Actions 共用同一套四维清单），在写代码前把过度防御、现网代码冲突、过度工程化与 Mock 自嗨拦下来：

- **定位与解耦**：不写入任何 commit status，不与 PR 门禁 `claude-review.yml` 耦合；显式使用 `--model claude-opus-5-6`，检出 `develop` 分支做只读事实核对，工具白名单仅授予 `Read,Glob,Grep,Bash(gh issue view:*),Bash(git log:*),Bash(git show:*)`。**绝不修改代码、绝不改正文、绝不自动改标签或触发开工**，最终放行与分流决策权始终归维护者。
- **触发方式与流转衔接**：
  - 新开带 `agent:triage` 的 Issue，或给 Issue 打上 `agent:triage` 标签时自动审查；
  - 维护者（具备仓库写权限的真人）在 Issue 下评论 `/review-issue` 可手动重跑；
  - 手动派发：`gh workflow run issue-review.yml -R l0sgAi/qubar -f issue=<N>`（默认 `force=true`）；
  - 评论含结论（`建议放行` / `建议微调后开工`）、四维评估表（产品体验与反过度防御 / 现网代码事实核对 / 范围与复杂度权衡 / 验收可测性与防 Mock 自嗨）、带 `file:line` 的修改建议及建议分流模式，供维护者在 `agent:triage → agent:ready / agent:local` 决策前参考。
- **去重与独立限流**：
  - 按规范化后的标题 + 正文内容计算 SHA-256 前 16 位并写入隐藏标记 `<!-- issue-review:<hash> -->`，正文未变且非显式重跑时自动跳过，不重复刷屏；
  - 同 Issue 并发串行（`cancel-in-progress: false`），消除 `opened` + `labeled` 并发双跑；
  - 不计入 `agent-budget`（用量记录上传为独立 `issue-review-usage.*` artifact），自带两道硬限流：单 Issue 最多 5 次自动/评论审查，全仓库 24 小时上限由仓库变量 `ISSUE_REVIEW_DAILY_LIMIT` 控制（默认 30，0 表示不限），`/review-issue` 仅放行写权限真人，防止事件循环消耗额度。
- **排障与生效**：若未发评论，查看该 run 的 Summary / `prepare` 日志（常见原因：命中同 hash 去重、非写权限用户评论、超日限流、缺少 `CLAUDE_CODE_OAUTH_TOKEN`，或工作流尚未同步到 `main` 导致 `claude-code-action` 跳过）。与其余 Claude 工作流一致，合并入 `develop` 后**须同步发布到 `main`** 才会由事件触发正式生效。

## 排障

### `claude-review` 是红的

先看状态描述（PR 的 Checks 区，或 `gh api repos/l0sgAi/qubar/commits/<sha>/statuses`）：

| 描述 | 含义 / 处理 |
|---|---|
| `skipped: CLAUDE_CODE_OAUTH_TOKEN secret not set` | 仓库没有该 secret，见下文「轮换 token」 |
| `skipped: claude-review.yml is not on main yet` / `differs from main` | 核对固定入口是否与 main 一致。按上文「首次切换」检查真实审查，日常配置应只修改策略目录。 |
| `invalid develop review policy, see run log` | 查看 `policy` 步骤，检查受保护分支、读取权限、策略目录和配置格式，失败时写入 error，禁止复用旧结论 |
| `Claude run failed, see run log` | 打开 run 看 `review` job。动作默认隐藏完整输出，看不到原因时用下文的诊断方法 |
| `Claude run failed, see run log`，日志里有 `Workflow initiated by non-human actor` | 触发者是 bot、且不在 `allowed_bots` 里（#122）。`claude-review` / `agent-fix` 已放行 `claude`、`github-actions`；出现别的 bot 名字时按需加入，不要用 `'*'`。临时绕过：维护者手动 `gh workflow run claude-review.yml -R l0sgAi/qubar --ref develop -f pr=<N>`（触发者是人） |
| `N blocking issue(s) · req=… impl=… sys=…` | 真实审查结论，`fail` 的维度就是问题所在，详情看 PR 里的审查评论。`agent/` 分支会自动交给 `agent-fix`（最多 3 次） |

### 看不到 Claude 的报错原因

claude-code-action 默认隐藏完整输出，而改 Claude 工作流本身又会触发「与 main 不一致」而被跳过。做法：开一个**草稿 PR**，加一个临时 `pull_request` 工作流，直接用 `curl -fsSL https://claude.ai/install.sh | bash` 装 CLI，带 `CLAUDE_CODE_OAUTH_TOKEN` 跑 `claude -p ... --output-format json`，只打印 `result` 字段；看完关闭 PR 并删分支。#77（token 无效）和 #87（权限规则写法）都是这样定位的。

### `--allowedTools` 规则写法

- `Write(<路径>)` **永远不匹配**；写文件用不带路径的 `Write`，或 `Edit(tmp/**)`、`Edit(//绝对路径)`。
- `Edit(/路径)`（单斜杠）是相对项目根，不是绝对路径。
- Bash 里用 heredoc / `$(...)` / 管道 / `&&` 拼多行正文会被拒：先写文件，再 `--body-file` / `git commit -F`。
- **`gh pr comment` 在 Actions 里任何写法都被拒**（`--body`、`-F`、`--body-file`、精确匹配规则都不行）；
  `gh pr create`、`gh pr edit`、`gh issue comment`、`gh issue create`、`gh issue edit` 可以用。
  所以 PR 评论一律让 Claude 放进结构化输出（`--json-schema`），由工作流的 github-script 步骤代发：
  `claude-review` 的 `summary`、`agent-fix` 的 `note`。

## 每日巡检（`agent-patrol`，#114）

每天 01:23 UTC（北京时间 09:23）扫描 develop，按 `.github/ISSUE_TEMPLATE/` 的模板开 `agent:found` issue，等人筛选。

- 材料由工作流先收集到 `tmp/patrol/`：Go 代码里的 TODO / FIXME、`go test -short -cover ./pkg/...` 覆盖率、`govulncheck`、现有 issue 列表。
  Claude 只有 `Read,Glob,Grep`，把发现写进结构化输出；issue 由 github-script 步骤渲染模板后创建（与 #94 同一做法：Claude 不调 `gh`）。
  它不推分支、不开 PR、不改标签，不会把 issue 转成 `agent:ready`。
- 每天（UTC）最多开 N 个：手动运行的输入 `max_issues` > 仓库变量 `AGENT_PATROL_MAX_ISSUES` > 默认 3；当天已开的会扣掉，所以多跑几次也不会超。
- 去重：标题（忽略大小写、空白、标点）与任一 open issue 相同，或去重键与任一 open issue / 已关闭的巡检 issue 相同，就不开。
  去重键写在 issue 正文的 `<!-- agent-patrol-key: ... -->`。**关闭一个巡检 issue = 以后不再报同一个 key**；想让它重新被报告就改掉正文里的 key。
- 巡检 issue 的作者是 `github-actions[bot]`，正文首行有 `<!-- agent-patrol -->` 标记。每次运行的 Summary 列出了开了哪些、跳过了哪些及原因。
- 手动跑：`gh workflow run agent-patrol.yml -R l0sgAi/qubar`（可加 `-f max_issues=1`）。依赖告警用的是 `govulncheck`
  （`GITHUB_TOKEN` 读不了 Dependabot alerts API）；版本落后由 Dependabot 每周 PR 处理，巡检不重复报。

## 月度预算（`agent-budget`，#114）

`agent-dispatch` / `agent-fix` / `agent-patrol` 调 Claude 前先调用可复用工作流 `agent-budget.yml`，超出预算就不跑：

| 工作流 | 超出后的行为 |
|---|---|
| `agent-dispatch` | 不认领，issue 保持 `agent:ready`；本月剩余次数也限制每次认领的数量 |
| `agent-fix` | 不修复、不计入每个 PR 的 3 次，在 PR 上留言请人处理（同一 head 只留一次） |
| `agent-patrol` | 当天不巡检 |

超出时还会开一个标题为「agent 月度预算已用完：<工作流> <YYYY-MM>」的 issue（每个工作流每月一个），处理完手动关闭。
`claude-review` 不计入：它是每个 PR（包括人写的 PR）的必需检查，停掉会卡住所有合并；人工重审会再次调用模型。仅当 `pr-sync` 自动同步最新 develop、第一父提交上有 Actions 签发的最新通过结论且策略目录标识相同，才沿用结论。

**记录方式**：每次 Claude 运行结束上传一个 artifact，名字是 `agent-usage.<workflow>.<key>.<run_attempt>.t<tokens>`
（tokens = input + output + cache_creation，不含 cache_read；文件里有完整 usage、`total_cost_usd`、轮数），保留 90 天。
Claude 没跑起来（没有执行文件，例如工作流与 main 不一致被跳过）不计。

**配置**（仓库变量，不是 secret；只在 GitHub 上配置，不进仓库）：

| 变量 | 含义 | 默认 |
|---|---|---|
| `AGENT_BUDGET` | JSON：各工作流每月 Claude 运行次数上限 + 三者合计 token 上限，0 表示不限，没写的字段用默认 | `{"dispatch":60,"fix":90,"patrol":40,"tokens":0}` |
| `AGENT_BUDGET_RESET_AT` | 只统计这个时间之后的用量（重置用），ISO 8601，早于本月 1 日时无效 | 空 |
| `AGENT_PATROL_MAX_ISSUES` | 巡检每天最多开几个 issue | 3 |

```bash
# 查看本月用量：手动跑一次，看 run 的 Summary（表格列出各工作流次数、token 与上限）
gh workflow run agent-budget.yml -R l0sgAi/qubar
# 或直接列记录（改成本月 1 日）
gh api --paginate 'repos/l0sgAi/qubar/actions/artifacts?per_page=100' \
  --jq '.artifacts[] | select(.name | startswith("agent-usage.")) | select(.created_at >= "2026-11-01") | "\(.created_at) \(.name)"'

# 调整预算（整段 JSON 覆盖）
gh variable set AGENT_BUDGET -R l0sgAi/qubar --body '{"dispatch":80,"fix":120,"patrol":40,"tokens":30000000}'
# 本月提前重置：从现在起重新计数（下个月 1 日自然重置，不用改回）
gh variable set AGENT_BUDGET_RESET_AT -R l0sgAi/qubar --body "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
# 临时完全停掉某个自动运行（预算 0 表示不限，不能用来暂停）
gh workflow disable agent-patrol.yml -R l0sgAi/qubar
```

`AGENT_BUDGET` 写错（不是合法 JSON）时预算检查失败，三个工作流都不会跑（fail closed），run 里能看到 jq 报错。

## 效果指标（`agent-metrics`，#114）

每月 1 日 02:37 UTC 统计上个月，只用 `gh api` + `jq`，结果在 run 的 Summary：

- **issue → 合入周期**：当月合入 develop 的 PR，从关联 issue 创建到合入的天数（中位数 / 平均 / P90），按模式分：
  `actions`（`agent/` 分支）、`local`（提交带 `Co-Authored-By: Claude`）、`dependabot`、`human`。
  develop 不是默认分支，GitHub 不建立 `Closes #N` 关联，所以从正文的 `Closes / Fixes / Resolves #N` 和 `agent/<N>-` 分支名解析。
- **每个 PR 的人工介入**：人工提交（非合并提交、作者是真人账号且没有 `Co-Authored-By: Claude`）、人工评论（不含 `/approve`）、
  `/approve` 次数、人工 review 次数；Summary 末尾有逐个 PR 的明细。
- **`agent:found` 采纳率**：当月新建、时间线里打过 `agent:found` 的 issue 中，后来打过 `agent:ready` 的比例（另列 `agent:local`、
  关闭未采纳、待筛选），按开 issue 的账号分来源（`patrol` = 巡检）。按创建月份统计，月底开的还没筛选完，重跑上个月数字会变。
- **agent 用量**：当月 `agent-usage.*` 记录的次数和 token。

手动：`gh workflow run agent-metrics.yml -R l0sgAi/qubar -f month=2026-10`（留空 = 上个月）。

## 轮换 `CLAUDE_CODE_OAUTH_TOKEN`

在**这个 app 之外**的终端（macOS Terminal / iTerm）执行，不要在聊天里用 `!`，否则 token 会进对话记录：

```bash
claude setup-token
gh secret set CLAUDE_CODE_OAUTH_TOKEN -R l0sgAi/qubar
gh secret list -R l0sgAi/qubar
```

第二条命令提示时粘贴 token（不回显）。完成后 ⌘K 清屏。token 有效期一年。

## 生效条件（为什么改了工作流没反应）

- `pull_request` 的 `pr-gate-signal` 在 PR 的合并提交上运行，只发送通知。`issues` / `issue_comment`（`agent-dispatch`、`issue-review`、`claude`、`/approve`）、`schedule`（`pr-sync`、`agent-dispatch` 补位、`agent-patrol`、`agent-metrics`）、`workflow_run`（`pr-gate`、`agent-fix`）都只按 **main** 上的工作流运行。
- 用 claude-code-action 的工作流（`agent-dispatch`、`agent-fix`、`agent-patrol`、`claude-review`、`issue-review`、`claude`）还要求文件与 main 上的版本完全一致（换 token 时校验，`claude-review` 已验证），手动 `workflow_dispatch` 也一样。
- 用 `GITHUB_TOKEN` 推的提交 / 打的标签 / 触发的合并不会再触发别的工作流（`workflow_dispatch` 除外）；claude[bot] 用 App token 推的会触发。
- 工作流入口改动仍需维护者同步到 main。Claude Review 的独立策略在入口首次切换完成后，合入 develop 即生效。

## pr-gate 启动失败与切换验收

[#376](https://github.com/l0sgAi/qubar/issues/376) 的 [#373](https://github.com/l0sgAi/qubar/actions/runs/51760635719)、[#374](https://github.com/l0sgAi/qubar/actions/runs/51761157750) 和 [12 月 21 日依赖更新](https://github.com/l0sgAi/qubar/actions/runs/50706429664) 都在 Summary 的 Annotations 报告公开仓库默认限制 `pull_request_target`。#373 的 check suite `139892257442` 没有创建任何 job。排查时仓库公开，Actions 已启用，仓库级 Actions policies 数量为零，默认令牌只读。[GitHub 的默认事件策略](https://docs.github.com/en/actions/reference/security/securely-using-pull_request_target#default-policy-for-pull_request_target)在分配 runner 前阻断事件。普通 [#373 补跑](https://github.com/l0sgAi/qubar/actions/runs/51761124781) 和 [#374 补跑](https://github.com/l0sgAi/qubar/actions/runs/51761239713) 只运行旧 `gate`，在已有高风险标签的提交写入等待状态。补跑成功无法证明自动打标或自动合并正常。

### 运行边界

- 保持公开仓库的事件限制。`pr-gate-signal` 监听打开、同步、重开、增减标签、转为就绪或草稿及编辑事件，令牌无权限。`pr-gate` 通过 [workflow_run](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#workflow_run) 在 main 运行。两个工作流都不检出代码。只信 GitHub 的工作流路径、运行身份、同仓来源和 PR 元数据，忽略标题、产物及输出。关联为空时按同仓源分支查询开放 PR，只有唯一匹配并复读确认 head 和目标时才继续。跨仓、过期、歧义和失败的通知不会放行。
- 在同仓 develop PR 上先写等待，按工作流所在 main 提交读取 [.github/labeler.yml](../../.github/labeler.yml)。规则使用 YAML 的 JSON 子集，支持精确路径和目录下全部文件。分页核对文件总数和重命名前后路径。只追加 `risk:high` 并复读，移除标签后仍命中路径会重新加上。无法读取规则、[超出文件接口的 3000 项上限](https://docs.github.com/en/rest/pulls/pulls#list-pull-requests-files)、打标失败或核对期间提交变化均不放行。
- 只有普通非草稿 PR 的自动事件会开启自动合并。保持 `risk-gate` 等待，绑定已核对的 head 切换开关，再以独立权限确认提交、标签和开关后写通过。草稿、高风险和 `hold` 关掉已有自动合并，改投其他分支时只关闭遗留开关。变更目标前仍须人工核对开关，[GitHub 对无写权限用户的自动关闭规则](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/automatically-merging-a-pull-request)不能代替此检查。
- 评论与普通补跑会重查风险路径，不开启自动合并。`hold` 保持等待。高风险 PR 如果仍开着自动合并，先确认关闭再复核审批。真人批准须有写权限并匹配当前提交，独立 Agent 审批仍限前述明确委托。缺少审批时禁止合并。PR 有冲突、通知缺失或遇到权限限制时先排障，按前述入口从 main 补跑。普通补跑不会补开自动合并。

### 切换与验证

1. 合入 develop 后仅可验证只读通知和离线回归。新特权工作流与风险规则由维护者发布到默认分支 main 后启用。切换前旧工作流仍可能启动失败，不得用本次改动审批自身。
2. 本地运行 `actionlint .github/workflows/pr-gate{,-signal}.yml`、`node --test scripts/test-agent-gate.cjs` 和 `make verify`。离线测试以 API 替身覆盖通知、重命名、打标、审批和竞态，不能证明实际仓库已切换。
3. 切换后，在后续真实 PR 上逐项记录通知和闸口的运行链接、轮次、当前完整 SHA、标签、`risk-gate` 和自动合并状态。普通 PR 应在自动合并就绪后通过，暂停后等待并关闭，恢复时重新评估。高风险路径须自动打标并等待，真人批准后仅当前提交通过，再推提交应重新等待。核对目标改离 develop 后没有开启自动合并。继续检查全部分支规则和独立审查。
4. 异常时由维护者暂停受影响 PR、核对自动合并已关闭，保留风险标签与必需检查。按普通回退 PR 流程恢复旧版后，原公开仓库限制仍在，须继续使用已核对标签的补跑和人工审批。不得放宽事件策略或分支保护。

## 验证记录（2026-10-18 ~ 19 激活时）

| 行为 | 验证于 |
|---|---|
| 低风险 PR：`risk-gate` 成功 → 开启 auto-merge → 检查通过后自动合并 | #75、#86、#90 |
| 高风险路径：自动打 `risk:high`、`risk-gate` 等待、不开 auto-merge | #76、#80、#81、#88、#94 |
| 维护者评论 `/approve <sha>` → `risk-gate` 秒级变绿；新提交使批准失效 | #80、#81、#94 |
| `claude-review` 真实审查并给出结论（OAuth token 有效） | #76、#86、#90 |
| OAuth token 无效时的报错（401）及诊断方法 | #77 |
| `--allowedTools` 写法、`gh pr comment` 在 Actions 里一律被拒 | #87、#91 |
| Dependabot 只改依赖的 PR 不依赖密钥通过 `claude-review` | #81（逻辑审阅；待真实 Dependabot PR 验证） |

## 发布验收与进度交接

从[进度入口](../project/STATUS.md)开始，按[更新规则](../releases/README.md)核对 GitHub。优先查候选阻塞、最近正式版、未发布合入、已交付未启用、Sprint 决策和责任人。不能从 Issue 关闭、合并、配置默认值、CI 绿色或模型结论推断已上线。

1. 在需求中写可独立判定的验收条款和预期，列出相关契约、设计、性能限制与人工边界。PR 一行 `Closes #N`，维护本需求片段及受审映射。`scripts/release/scope.py` 从验收区提取条款，按规范化文本 SHA-256 关联 `policy/bindings.json`。条款编辑后重新评审。只提供测试名、缺少真实期望或未命中用例时保留 UNVERIFIED。
2. 在 `scripts/release/policy/cases.json` 登记稳定用例 ID、实际预期、适配器及精确 Go 包和测试名。`acceptance.py` 合并必测、路径、契约、风险和明确绑定，`sandbox.py` 只展开固定适配器。所有执行策略走高风险 PR。Issue、PR、测试输出和片段不能修改执行命令、凭据、阈值或审批。默认不调用额外模型。
3. `policy/performance.json` 冻结负载、并发、预热、轮次和最低样本。A/B 在同一个隔离环境按相反顺序交替执行。启用硬阈值需评审该场景的 `p95_ms, error_rate, p95_increase, throughput_drop`，前两项为严格上界，后两项为最大允许比率。无批准的阈值保持 null。无基线、样本不足、丢调度或环境不可比均标 UNVERIFIED。不得通过重试选取最好一轮。
4. `testkit` 负责 UUID、键和消息资源，验收进程还按本轮标签回收整个隔离命名空间。真实 CDC 复用 PostgreSQL publication、Redpanda、Connect 和 ES sink。手工索引的查询结果与真实同步分开。缺真实环境或第三方凭据须写明原因。外部付费验证只能在单独获准环境完成，桩绝不代替真实验收。保持关闭必须有证据才能把外部验证延后到启用前。
5. 复现和恢复见[发布手册](product-release.md)。先核对 `candidate_id / plan_id / run_id / attempt` 及报告摘要，再检查 `gates.deploy / publish / enable`。FAIL 和 UNVERIFIED 会阻断对应必需项，MANUAL_REQUIRED 等待有效记录，NOT_APPLICABLE 必须有范围依据。PR 高风险审批与产品环境审核独立。
