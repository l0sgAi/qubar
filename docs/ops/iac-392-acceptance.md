# #392 验收矩阵

2026-12-28，develop 7233afd 上的独立工作树，macOS arm64 + Docker Desktop linux/amd64 模拟。以下均为本地或隔离验证。命令见[工具链手册](iac-toolchain.md)。GitHub 实时检查、审批与合入状态以对应 PR 为准。

| 条款 | 结论 | 证据与边界 |
|---|---|---|
| 一 1 依赖盘点与模块行为 | PASS | 官方 posix 2.2.2 的 dependencies 为空。移除 community.general。临时 sysctl、fstab、authorized_keys 断言通过，首次 changed=3，重复 changed=0。保留生产任务。 |
| 一 2 可信制备与持久化 | PASS | PyPI 官方 29 个 wheel、posix 上游 commit 和 SHA-256 随 Git 留存。prepare.py 核验，pip --require-hashes、pip check、版本检查通过。 |
| 一 3 空缓存共用安装 | PASS | outage.py 的新容器无缓存、network none，回环 Galaxy 实际返回 503，PyPI 连接被拒。真实安装、site 语法和离线 lint 成功。基础镜像提前准备。 |
| 一 4 首次写入闸口 | PASS | 模拟获取、静态预检、交接失败均无输出。rehearse.py 执行工作流中真实交接脚本，损坏归档在首步阻断，Terraform、SSH、Ansible 和部署调用为 0。 |
| 一 5 回归与非法输入 | PASS | test_toolchain.py 10 项通过。缺包、改字节、错摘要、错误身份和非法清单被拒。probe.sh 拦截无效模块和语法合法但缺任务名的 lint 错误。 |
| 二 1 独立构建与升级 | PASS | release.py candidate 无缓存构建、save/load 和只读运行通过。drill.py 回环 Registry 推送、按 digest 拉取、升级、拒绝错版及回退通过。 |
| 二 2 Provider 与辅助工具 | PASS | Terraform 1.16.4 断网 fmt，bootstrap / prod 用 5.27.0 mirror 和原只读 lock 执行 init -backend=false 与 validate。两份 Compose config、原范围和新增脚本 ShellCheck 通过。 |
| 二 3 制品追溯与安全扫描 | PASS | 两个固定基础 digest，保留 test.json、归档和预检记录。Trivy 0.75.0 用 2026-12-28 数据库扫描本地候选，结果见下。通过仅指完成扫描与现有门槛，不代表无漏洞。 |
| 二 4 双源完整性与权限 | PASS | 本地 Registry 停止后用 HTTP 备份替身恢复，实际比对清单、SHA、镜像身份和标签。损坏、双源失败均停止。单测拒绝 PR 调用发布入口。 |
| 二 5 获取和断网运行 | PASS | 构建输入和下载独立。静态容器 --pull=never --network=none。模拟升级失败后原版仍能执行。实际联网边界见设计。 |
| 二 6 对接 #389 | PASS | primary、upgrade、rollback 各生成 preflight.json，含版本、来源、实际镜像、摘要、结果与回退来源。Actions 注入候选 SHA、run 和 attempt。 |
| 三 1 文档与复现 | PASS | 设计、部署、生产发布和维护手册含首次启用、权限、演练与回退。 |
| 三 2 全量测试 | PASS | make verify 重跑通过，lint 0，18 个迁移文件，空库回放 30 张表，二次无变化。make dev-up && QUBAR_TEST_REQUIRE_STACK=1 make test-integration 重跑通过，无 SKIP。 |
| 三 2 工作流与预演 | PASS | test-agent-workflow.py、test-ci-scope.py、test-agent-gate.cjs、test-product-release.py、test-stage-product.sh、变更工作流 actionlint 通过。无真实 apply。 |
| 三 3 保护规则与合并 | MANUAL_REQUIRED | 未改保护规则、risk-gate 或 Claude Review。由维护者在 PR 针对最新 SHA 真人批准，全部必需项成功后才可合入 develop。 |
| 首次发布和切换 | MANUAL_REQUIRED | 维护者按手册建立受限环境、配置公开只读包和独立桶，复审扫描，授权发布后通过独立高风险 PR 更新 active。当前为 bootstrap。 |
| 真实生产与远程容灾 | UNVERIFIED | 未操作生产主机、backend、GHCR、R2 或 main。未验证实际环境权限、首次上传、生产 SSH、真实切换、真实故障恢复及 #389 后续消费。 |

首次 make verify 遇到维护手册已记录的 #284 分享并发计数异常。首次集成遇到 TestPostRepo_UpdateStatusFromReviewing 时间戳倒退，复查宿主机、容器和 PG 时钟后原样重跑通过。未更改业务测试、开发栈数据或检查范围来放行。ShellCheck 0.12.0 新报两处 SC2337，迁移检查改用 here-string 消除管道提前退出竞态。

## 本地候选证据

- 回环 Registry 的 v0.3.0 digest 为 `sha256:6310290930c7cbb5ad1e7614b2a0bc6eba198316aa4a9c08f1d8691e222f14ff`，归档 SHA-256 为 `2c284fd1ff6faa3ad40182ff4ec452f4a5fae22cf0dd978a2233f64b6b09ef62`。这是隔离演练身份，禁止写入正式引用。
- 本地 Trivy 报告 SHA-256 为 `581e0f9f1c181b9e0ed034aa8e9fb1011251b66b9901e1ce77674366fd487e08`。数据库更新时间 2026-12-28 01:20 UTC，按官方 OCI 层 SHA-256 验证。1 条 CRITICAL、158 条 HIGH，其中 39 条 HIGH 列出修复版本。CRITICAL 为 [Debian OpenSSH CVE-2026-60002](https://security-tracker.debian.org/tracker/CVE-2026-60002)，该版数据库未列 trixie 修复版本。发布前须用新库复扫、评估风险和上游更新。当前策略阻断扫描失败、空结果与有修复版本的 CRITICAL，其他发现均交受保护环境审核。
