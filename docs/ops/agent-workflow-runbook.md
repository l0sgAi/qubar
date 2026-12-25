# Agent 工作流维护手册（l0sgAi/qubar#67）

规则本身见 [CLAUDE.md](../../CLAUDE.md)，分支规则与标签见 [.github/rulesets/README.md](../../.github/rulesets/README.md)。
本文只记维护者日常要做的操作和排障方法。

## 日常操作

| 要做的事 | 怎么做 |
|---|---|
| 交给 Actions agent | 直接要求“把 #N 交给 Actions 实现”，编排 agent 切到 `agent:ready`。`agent-dispatch` 会在打标签时或每小时第 17 分钟认领（同时最多 3 个 `agent:wip`） |
| 交给本地会话 | 直接要求“实现 #N”，agent 自行切到 `agent:local`，在独立 worktree 开发。开 PR 后改 `agent:review`，由原会话跟进 CI 和 review |
| 批准高风险 PR | 在 PR 的 Conversation 底部发**普通评论** `/approve <head-sha 前 7 位>`，或在终端：`gh pr comment <PR> -R l0sgAi/qubar --body "/approve <sha>"`。不是 Review changes → Approve |
| 让 agent 代合并高风险 PR | 可提前指定 PR 或合并顺序。本人批准当前提交后，agent 等全部必需检查成功再逐个合入 `develop`，无需再次确认 |
| 批准后又有新提交 | head SHA 变了，之前的 `/approve` 自动失效，要对新 SHA 再发一次 |
| 暂停某个 PR 的自动合并 | 打 `hold` 标签；去掉后 `pr-gate` 会重新评估 |
| 发版 | 合并 `develop → main` 的 PR（merge commit）。只改工作流 / 文档时 release 只跑 `changes`，线上不变 |
| 筛选巡检 issue | 查看 `agent:found`，决定做的直接下达实现指令，也可手工分流；不需要的可关闭。巡检本身不授权开发 |
| 查看 / 重置 agent 预算 | 见下文「月度预算」 |
| 看效果指标 | 每月 1 日 `agent-metrics` 自动跑；手动：`gh workflow run agent-metrics.yml -R l0sgAi/qubar -f month=2026-11`，看 run 的 Summary |

### 给本地 agent 的执行入口

从可信的 qubar 工作树根目录运行，使用已登录 GitHub CLI 的账号。不要从待审核的 PR 检出并直接执行其修改过的权限脚本。以下编号只作示例，省略 `--execute` 均只读。人工指令由接收任务的 agent 判断，脚本只检查 GitHub 状态，不会从 issue 文本自动推断授权。

```bash
# 收到“实现 #42”后直接运行
python3 scripts/agent-workflow.py start 42 --execute

# 另一种选择，仅在指定由 Actions 实现时使用
python3 scripts/agent-workflow.py start 42 --actions --execute

# 对已交代合并的高风险 PR 先检查，条件通过后可直接执行
python3 scripts/agent-workflow.py merge 80
python3 scripts/agent-workflow.py merge 80 --execute
```

**开工。** 只对明确指定的开放 issue 逐个处理，保留其他标签。初始为 `agent:triage`、`agent:found` 或尚无分流标签均可。已是目标模式时不重复打标，已有其他分工、`hold`、`agent:wip` 或 `agent:review` 时不接管。一次给出多个任务时由编排会话统一分配。单纯咨询、审查、规划、整理清单或新建 issue 不启动开发。

**合并。** 建议先同步 `develop`，等 CI 和 Claude Review 完成再人工批准，以免解决冲突后重复确认。沿用普通 PR 评论 `/approve <当前 head SHA>`。没有写权限的用户、bot 或 agent 均不能代批。仅聊天确认、旧 SHA、普通 PR 的 `not risk:high` 成功状态都不能满足高风险闸口。

1. 只允许同仓库、目标为 `develop` 的开放高风险 PR。草稿、`hold`、已开自动合并、落后、冲突或状态不确定均停止。
2. 检查实时必需项及仓库规定的九个检查，包含 `web`、`claude-review` 和 `risk-gate`。核对风险状态记录的审批人、仍存在的真人批准评论及其当前写权限。Dependabot 自动豁免不能代替实际审查。
3. 再读 PR，确认 base 与 head 未变化，用完整 head SHA 锁定一次普通 merge commit。不得使用 `--admin`、`--auto`、直接推保护分支或自行写入通过状态。下一张 PR 重新核验。向 `main` 合并和生产发布只由人执行。

若 `pr-gate` 未启动（#376），先核对涉及路径及 `risk:high` 标签，再用已有入口 `gh workflow run pr-gate.yml -R l0sgAi/qubar --ref develop -f pr=<PR>` 补跑。它只重算闸口，不会代批或启动自动合并。未得到有效状态前不得合并。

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

### `claude-review` 怎么审（#189）

按三个维度审查，每个维度给出 `pass` / `fail` / `unverified`，PR 评论开头是三个维度的结论表：

| 维度 | 看什么 |
|---|---|
| 需求正确性（`req`） | 对照关联 issue（PR 描述里的 `Closes #N`，工作流预先收集到 `tmp/review/issues.md`）逐条核对验收标准；行为语义、范围外改动、~500 行 |
| 实现一致性（`impl`） | 测试是否覆盖每条验收标准和关键分支、断言是否检查预期输出；可对改动的包跑已有单测（`go test`，不跑集成测试）；接口契约与 API 文档 |
| 系统层面正确性（`sys`） | Grep 改动的函数 / Redis key / Lua / 事件格式 / 表的其他使用方，判断对老功能的影响；一致性、分布式（幂等、多实例）、性能、分层与 qubar 规则、设计文档、安全 |

- 任一维度 `fail` 就记 `claude-review` failure（即使模型给的 `verdict` 是 pass）。
- `unverified` 不阻塞：表示这里核实不了（没有关联 issue、依赖开发栈没有的 CDC / ES / 外部服务等），合并前由人看评论里「未验证」一节。
- 关联 issue 的来源（#225）：develop 不是默认分支，GitHub 不给合入 develop 的 PR 建立 `Closes #N` 关联（`closingIssuesReferences` 为空），
  所以工作流还会解析 PR 描述里的 `Closes / Fixes / Resolves #N`（HTML 注释和代码里的不算）以及 `agent/<N>-` / `fix/<N>-` 分支名；
  编号是 PR 或不存在时跳过，最多 10 个。`Collect linked issues` 步骤的日志里有 `linked issues: #N …`。
- 三个来源都没有时需求维度必然是 `unverified`，所以 PR 一定要在描述里写 `Closes #N`。
- 审查能执行 PR 里的测试代码；只审同仓库 PR（fork PR 不审），与 `agent-fix` 跑 `make` 的信任边界相同。

## 排障

### `claude-review` 是红的

先看状态描述（PR 的 Checks 区，或 `gh api repos/l0sgAi/qubar/commits/<sha>/statuses`）：

| 描述 | 含义 / 处理 |
|---|---|
| `skipped: CLAUDE_CODE_OAUTH_TOKEN secret not set` | 仓库没有该 secret，见下文「轮换 token」 |
| `skipped: claude-review.yml is not on main yet` / `differs from main` | 本 PR 改了 `claude-review.yml`，或 develop 上的版本还没发版到 main。claude-code-action 只运行与 main 完全一致的工作流文件，属预期；规则要求它为必需检查时需要 admin 越过规则合并 |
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
`claude-review` 不计入：它是每个 PR（包括人写的 PR）的必需检查，停掉会卡住所有合并；它每个 head 只审一次，`pr-sync` 合入 develop 时沿用结论。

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

- `pull_request_target`（`pr-gate`）、`issues` / `issue_comment`（`agent-dispatch`、`claude`、`/approve`）、`schedule`（`pr-sync`、`agent-dispatch` 补位、`agent-patrol`、`agent-metrics`）、`workflow_run`（`agent-fix`）都只按 **main** 上的工作流运行。
- 用 claude-code-action 的工作流（`agent-dispatch`、`agent-fix`、`agent-patrol`、`claude-review`、`claude`）还要求文件与 main 上的版本完全一致（换 token 时校验，`claude-review` 已验证），手动 `workflow_dispatch` 也一样。
- 用 `GITHUB_TOKEN` 推的提交 / 打的标签 / 触发的合并不会再触发别的工作流（`workflow_dispatch` 除外）；claude[bot] 用 App token 推的会触发。
- 所以：改了工作流 → 合并到 develop → **发版到 main** 才生效。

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
