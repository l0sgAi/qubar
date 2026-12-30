# API 与 Pages 统一发布

前端在 `web/`，Go 模块、迁移和部署目录在仓库根。业务提交进 `develop`，发布负责人用 **Create a merge commit** 将 `develop` 合入 `main`。[跨仓交接与验收](https://github.com/l0sgAi/qubar-frontend/issues/62)

## 指定产品版本

发版负责人可将发往 `main` 的 PR 标题写为 `release: v1.1.1 全站综合搜索、智能搜索与机器人检索改进`。版本放在 `release:` 后的第一项，用空白与说明分开。只接受无前导零的三段数字，须大于上一正式版且未被占用。即使包含 `feat`，从 v1.1.0 也可指定 v1.1.1。未填写版本（如 `release: 修复登录`）或没有关联发版 PR 时，沿用原有提交类型推导。只改文档、迁移或基础设施时，沿用原有发布范围选择。

1. 更新完整历史及标签。用下列命令试合并，核对 `prev`、`next`、`source`。实时预演按主仓开放 PR 的两个提交匹配，包括草稿。期望人工定版时，确认来源为 `pr-<发版 PR 号>`。若显示 `auto`，请检查分支是否最新、PR 是否存在以及标题格式。离线的 `preview-title` 只供拟定标题时预览。去掉 `--version-only` 可继续隔离预演。
2. 维护者选择 **Create a merge commit**，保留默认合并消息正文首行的版本。正式运行只采信与本次合并 SHA、同仓 main 和两个父提交一致的已合并 PR，并对照合并消息冻结的版本。合并后改号或删号、来源不明、版本格式错误或已占用时中止。先核对原因，必要时恢复原 PR 版本后重跑全部作业，禁止预打标签。
3. 同版本同 SHA 的完整候选重用已存制品，中断暂存仍由原流程核验。重部署要求同 SHA 正式 Release 以及后续恢复点和制品校验。修改发布工作流本身会触发 `infra=true`，合并前核对 Terraform、Ansible 及 IaC 预检影响。

```bash
git fetch origin develop main --tags
python3 -B scripts/release/rehearse.py --mode isolated --base origin/main --head origin/develop --live --version-only
python3 -B scripts/release/rehearse.py --mode isolated --base origin/main --head origin/develop --title 'release: v1.1.1 修复登录' --version-only
```

## v1.1.1 发版后复核

经维护者确认，#422 第 9 条的 8 条真实抽检调整为发版后由维护者直接调用机器人[逐条实测复核](../agent-reply-web-search.md#v111-真实抽检状态)，当前状态仍为 **unverified**。原 issue 正文和条款摘要保留。#432 的发布前独立回执改造暂缓。缺少实测时，报告的 `external` 和该条款为 `UNVERIFIED`，只阻断 `enable`。历史数据、降级返回和离线替身不能作为本版实测凭证。

`reply_docs`、`verify`、`web_check`、`integration`、`reply_public_topics`、`reply_intent` 每一项仍须在 `deploy` 通过。正式发布继续要求当轮生产冒烟与真人账号审批。#421 默认关闭且仍需真实对照评测，#387 供应商准入与本版回复策略分别核验。发布后按[工作流复核清单](agent-workflow-runbook.md#426-验收与发布后复核)记录真实平台结果。

## 生产变更前的 IaC 预检

涉及生产的运行必须先通过 changes 的 IaC 预检，再允许推送镜像、创建候选或执行生产操作。infra、migrate、deploy 逐作业校验同次归档。先查 `iac-preflight-<attempt>/preflight.json` 的版本、摘要、来源与失败阶段。工具链未就绪时停止，恢复后重跑全部作业。首次启用、配置权限、双源故障和版本回退见 [IaC 工具链手册](iac-toolchain.md)。工具链回退和 API rollback 分开处理。若 apply 已开始，先核对 state 和主机实际状态，禁止直接重放写入或回退数据库。

## 发布范围

`release-prod` 串行处理发布和 Pages 预览。API 与 Web 对比最近发布的产品 tag。基础设施和迁移对比最近成功 release 的 SHA。发布前可在有完整历史的仓库执行 `python3 scripts/release-plan.py <上次运行SHA> <候选SHA> <上个产品tag>` 和 `python3 scripts/test-product-release.py`。

| 变更 | 构建与部署 | 版本与恢复点 |
| --- | --- | --- |
| 仅 Web | Linux 测试、构建并暂存 tar，核实运行中的 API、检查兼容接口，再部署 Pages | 新版本记录运行中 API 的 digest |
| 仅 API | Go 测试、构建镜像，兼容迁移、按 digest 部署、外网检查 | 将当前已发布的静态包按原字节纳入新版本 |
| 两端或共享契约 | 并行测试和构建，固定两份产物，依次执行迁移、API、Pages 和用户流程验收 | 一个产品 tag。共享契约包括 `docs/api/` 和 `*frontend-api.md` |
| 仅迁移或基础设施 | 按改动运行 Terraform / Ansible 或 migrate，重新登记 connector，记录运行镜像、SHA 和部署运行 | 保留已有产品版本 |
| 一般文档或纯导入 | PR 检查上报结果，纯导入构建待切换候选包 | 保留已有产品版本 |

首次合入这组三个 PR 会改动 `release.yml`，按现有规则执行 **changes、web-build、infra、deploy**。其中 deploy 重新登记 connector、读取实际镜像并冒烟。默认跳过 Go 镜像、数据库迁移、生产 Pages 和产品 Release。首次切换由负责人在同一 `main` 上运行 release 并勾选 `force_web`。如混入新的业务改动，应在发布窗口重新执行预演。

## 首次切换

1. 取回旧仓运行 45387861482 的内层 `artifact.tar`。交接时原包已单独留存。在临时目录将其复制为 `pages.tar`，核对 SHA-256 为 `1444231edc98dfad5ede59111a6d1b1fd8cf470bd0a8ecfbf283263164e60a4b`。执行 `python3 scripts/verify-pages.py <pages.tar>`。初始恢复点还记录了 v0.9.0 的生产镜像和两条原部署运行。[基线清单](web-baseline-v0.9.0.json)
2. 发布负责人将基线清单复制为同目录的 `manifest.json`，在主仓持久保存这两个原文件。在该目录执行下列命令，然后从 Release 重新下载并校验摘要。原包不可用时先从维护者取回。重新构建会产生独立摘要，应走新的基线核对流程。

   ```bash
   gh release create web-baseline-v0.9.0 pages.tar manifest.json -R l0sgAi/qubar \
     --target 8828539beb628f4e43379f601d53738744b6397d --latest=false \
     --title 'v0.9.0 Pages 接管恢复点' --notes '接管前的 API 与 Pages 恢复清单。'
   ```

3. 在主仓设置 Pages 来源 **GitHub Actions**，限制 `github-pages` 和 `product-acceptance` environment 到 `main`。为后者设置实际执行账号冒烟的 required reviewer。单维护者仓库需要允许发起人完成此项验收。生产工作流在修改服务之前会检查该验收环境。
4. 将临时子域 `preview.qubar.site` 指向主仓 Pages 并等待 HTTPS 就绪。运行 **pages-preview**，输入首次 main release 的运行 ID。它会核实运行来源、提交和临时域名，取回原 tar，在独立域名根路径验证资源和深链。两次部署共用生产并发组。
5. 在发布窗口冻结旧仓 Pages 部署，记录原 Pages 设置和 DNS。将 `qubar.site` 的自定义域名绑定从旧仓移至主仓，核对 DNS 和 HTTPS，运行 main 的 release / `force_web`。Actions 部署的自定义域名按仓库 Pages 设置生效。[GitHub Pages 配置](https://docs.github.com/en/pages/configuring-a-custom-domain-for-your-github-pages-site/managing-a-custom-domain-for-your-github-pages-site)
6. API 作业先读取容器实际运行的镜像，调用 `/healthz`、`/readyz` 和旧前端使用的 `/category/get`。Pages 自动检查域名根、SPA fallback、落地页、入口静态资源和微软身份 JSON。发布负责人用测试账号完成下表，在环境审核备注中记录结果后放行 Latest。

| 流程 | 验收 |
| --- | --- |
| OAuth | 登录后从 `/success` 回到站内，刷新后身份正常 |
| 关注 | 关注、刷新、取关，关系与计数一致 |
| 私信 / SSE | 从 `/messages/:userId` 首次会话、发消息，对端收到未读更新，读后清零 |
| 分享 | 打开帖子分享深链并直接刷新，正文与静态资源正常 |
| 邀请 | 从 `/invite/:token` 预览并加入，刷新后状态正确 |

## 产物、部分失败与重试

- 每个候选在部署前写入同一产品号的 GitHub Release 草稿。`candidate.json` 固定 SHA、镜像 digest、静态包摘要和上一个恢复点。`pages.tar` 在 Release 中持久保存。API 部署按 digest 拉取。已发布版本可用相同 SHA 的 `force_deploy` 或 `force_web` 重新部署其留存产物。
- API 成功后，如果 Pages 部署、静态冒烟或用户流程验收失败，`recover-pages` 部署已校验的上一份包并再次冒烟。兼容 API 继续运行，草稿保留。若证书或 Pages 控制面故障影响自动恢复，负责人将域名切回旧仓并恢复旧仓部署。数据库执行 forward-only 迁移，紧急 API 回滚沿用 release 的 `rollback`。
- 修复环境后在原运行选择 **Re-run all jobs**。新 runner 从同一草稿取回原镜像 digest 和静态包，跳过重建。发生恢复后，最终发布要求本次 attempt 成功部署相同候选。只重跑失败的末尾步骤不足以发布。如果候选业务代码必须更换，由负责人先确认恢复后的线上组合，保存草稿产物及摘要，再撤回草稿并发起新版本。
- 只有自动冒烟和受保护的账号验收成功后才写入 `manifest.json`、给实际运行的镜像打产品号标签并发布 Latest。清单含产品 SHA、API 镜像、Pages SHA-256、可下载 URL、部署运行和上一份恢复清单。
- 首次统一发布和恢复演练均完成后，在交接单回填链接并归档旧仓。保留历史 PR、review、部署和截图。未发布的 `feature/like-optimization-20260926`（`36ad196`）与 `feature/mobile-compatibility-20260911`（`06886d8`）继续保存在旧仓，归档前由维护者逐一记录移植 issue 或放弃原因。

## v3 候选验收与故障处置（#389）

[项目进度与查询](../releases/README.md) · [需求映射和权限](agent-workflow-runbook.md#发布验收与进度交接) · [报告格式](../templates/workflow/acceptance.md)

### 不访问生产的预演

本地需要完整历史、Go 工具链、Python 3.12+、Node 20.20.2、Docker 及镜像下载能力。第一组只用临时 Git 和本地替身。第二组临时克隆合并树，构建两组本地 API / Pages，所有实测进程共用独立的无外网回环空间。不得把生产 URL、凭据、数据库或压测脚本传给预演。

```bash
python3 -B scripts/test-release-acceptance.py
python3 -B scripts/release/rehearse.py --mode history --from v0.10.0 --to v0.10.1
python3 -B scripts/release/rehearse.py --mode history --from v0.10.1 --to 9d16bf582d2eaf23e2a9eea854061e9ee44a26e0
docker build -t qubar-dev/elasticsearch-ik:8.15.3 deploy/images/elasticsearch-ik
docker build -t custom/cp-kafka-connect-debezium:7.7.1 deploy/images/kafka-connect
python3 -B scripts/release/rehearse.py --mode isolated --base origin/main --head HEAD --cdc --inject-regression
```

输出位于新建的 `tmp/rehearsal-*`。历史模式使用脱敏历史夹具，隔离模式没有真实 PR 或审批的部分明确列缺口。`--inject-regression` 只给隔离候选注入延迟和演练阈值，预期该项为 FAIL；若没有检测到预期回归，演练命令本身失败。演练成功依然禁止发布。不要把演练阈值当作业务服务等级目标。实际发布使用原始 digest 和 tar，前版不能取回时停止。

### 发布负责人的顺序

1. 先处理遗留草稿。旧运行仍按原流程操作，超时先核实真实组件、恢复点和人工检查。不能把历史成功记录移植到新 SHA。工作流文件本身属于 infra 范围，上线前核对 Terraform 和 Ansible 影响。只有人可以推进 main。
2. `changes` 按既有双基线计算版本和范围，先完成 IaC 预检并上传同次归档，再由 `collect` 记录材料。用同一运行和 attempt 的 `iac-preflight-<attempt>/preflight.json` 核对工具链来源和身份。`stage` 在创建草稿时写一次中文说明，后续只允许人工在生成区外补充。生成区缺失或审核期间正文变化时停止，由人核对后重新审核。独立配置下发须由发布负责人在原 `force_infra` 操作同时标记 `config_change`。仅编辑 Secret 不代表已经生效。
3. `exercise` 隔离运行，`verify-acceptance` 重新核对证据再生成双格式报告。`archive-candidate` 在生产操作前将本轮脱敏报告存至草稿。按 `run_id-attempt` 查找。每次必须检查来源、未映射、性能样本、数据收敛及清理结果。失败、意外跳过或必需证据不足时不部署。
4. 自动冒烟后按上表用真实账号检查 OAuth、关注、私信及 SSE、分享和邀请。浏览器测试中的 OAuth 使用回调替身，不能覆盖真实提供商。五组全部通过后，环境审核人在 `product-acceptance` 的审核备注中仅粘贴本轮 smoke 摘要提供的 `qubar/运行号/尝试号/计划短摘要/accounts-v1`。不写账号或请求。缺少本轮记录、旧批准、审核拒绝或回执不符时禁止发布。
5. 正式发布前核对当前镜像、静态包、清单、候选 SHA、审批和每个步骤的尝试号，归档并回读报告。草稿仅修改发布状态和 Latest 标记。已正式发布的同版重部署复核现有组合，不覆盖该版本的附件。不能单靠 Latest 判断现行组合。
6. 缺映射先在受保护 PR 补规则。基础设施失败先核实实际生效范围，数据库只向前修复。Pages 或人工验收失败按原条件恢复并复测。只重跑末尾步骤无法取得本轮全部回执。新 SHA 须先处置原草稿。归档或网络响应失败先回读 Release、标签和附件，已发布时只补记录，不重复部署。取消时检查是否有未回收容器，按本轮随机 `qubar.acceptance` 标签逐个核对，禁止清理共享开发栈。

若 `exercise` 在写入附件前中断，或本轮证据缺失、摘要不符，`verify-acceptance` 保持失败。查看 `unverified-<attempt>` 中的 `report.md / report.json`。这份不完整报告仅列已核实来源的条款和阻断原因，没有可用于放行的 plan_id。等待人工验收时保留采集时间，来源复核忽略仅更新时间变化，正文、关联、契约或用例变化仍须重验。

### v1.0.0 定版与旧版交接（#400）

- 先核对 v0.10.2 已有的业务验收、受保护环境审批和正式版清单。原运行若仍等待，由审核人在原运行登记已经完成的验收。超时或现行组合不同则依照旧手册处理。禁止提前给新版本打标签，已有产品标签会被解释为同版重部署。
- 受审定版标记随本次变更进入候选树。只有从 v0.10.2 对应的首父提交 9d16bf5 合并，且第二父与候选均持有一致标记，才输出 v1.0.0。目标冲突时停止，同一提交重试不变。正式升级后优先使用发版 PR 明确指定的版本，未指定时按提交类型推导。
- 只读预演使用 `python3 -B scripts/release/rehearse.py --mode isolated --base origin/main --head HEAD --live --cdc`。旧版审批尚未归档时可额外指定 `--pending-base v0.10.2`，只在移除远端的临时克隆中按旧候选模拟。它不能收尾旧运行、创建远端标签或提供正式回执。未合并的本地提交须有可归属的片段，演练使用可信工作树。没有 `--live` 时只读有限的历史夹具。
- 受审历史依赖清单仅覆盖 #297、#300、#334 和对应提交，归属本次复核需求 #400。核对同仓、原作者、目标分支、合并与头提交、净变更成员和路径。未登记的变更仍须有真实来源。#384 的耗时比较以原验证段摘要为准，更新后重新审核。
- 分类读取场景 category-read-v1 固定每秒 35 次、32 个虚拟用户、15 秒预热、60 秒采样，交替三轮。每轮至少 1000 个样本且无漏发。候选 P95 必须小于 100 毫秒，错误率小于 1%，相对基线 P95 增幅不超过 20%，吞吐下降不超过 10%。只适用于该场景。样本不足或环境不可比仍阻断，不采用注入延迟的演练阈值。
- 全量 Go 集成与单项证据来自同一轮隔离进程，核对包名、测试名和事件。Web 同时检查覆盖率与生产构建。离线脚本只复核归档的压测、工具链演练和开发阶段证据，不代替真实生产切换。真实账号审核在本轮自动冒烟后进行。真实付费搜索保持单独的启用门槛，须在发布前核对联网实际关闭，在新加坡非生产实测完成前不得启用。
