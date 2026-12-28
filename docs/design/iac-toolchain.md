# #392 · IaC 依赖和执行镜像

> 基线 develop 7233afd，main 9d16bf5。目标是让上游故障与日常检查分离，并在生产首次写入前发现工具问题。首发和生产切换单独授权。

## 一、现状和故障

- [#388 第五次运行](https://github.com/l0sgAi/qubar/actions/runs/52108420018/job/161553173510) 在 Galaxy 发现 API 时收到 HTTP 503。基线 ci.yml:219–258 在离线 lint 前在线解析 pip、Galaxy 和 Terraform Registry。release.yml:219–241 在 prod-access/action.yml:19–55 的 apply 后才安装 Core、Collection，cloudflared 也在 apply 后下载。中断会留下只改云资源的状态。
- 两分支的发布、部署目录相同。develop 已合入 v2，CI 有 scope 和固定结果核验，main 的风险门仍走真人评论。保留九个必需检查、最新基线、Claude 审查、风险标签和当前 SHA 真人审批。
- Terraform 只管 R2 引导和 Cloudflare 资源。两套 lock 都锁 cloudflare 5.27.0。Ansible 管主机、密钥下发、中间件和备份。Compose 管服务组合，迁移、API、Pages 及产品验收沿用各自的发布和恢复步骤。
- 盘点 site、四个角色、handler、模板、库存、配置、lookup 和过滤器后，除内建能力仅 base/tasks/main.yml:10、54、98 用 posix 的 sysctl、mount、authorized_key。上游 2.2.2 的 galaxy.yml 依赖为空。删除未使用的 community.general，不改主机任务。
- 其余联网面包括 Actions、checkout、Go 和 npm 源、lint 与扫描数据库、应用和开发栈镜像、GitHub API、Pages、Cloudflare API、R2 state、Access、SSH、目标机 DNF、Docker CE、镜像及插件下载、rclone、外网冒烟。静态断网保证只覆盖已制备好的 IaC 工具链，不承诺整次发布断网可用。

## 二、分阶段交付

1. 固定 Linux amd64 Python 官方镜像与 pip，使用带 SHA-256 的完整 wheel 锁和 posix 官方提交源码快照。Galaxy 故障期间从上游仓库核对 tag、版本和依赖，离线构建集合。首版离线输入跟随受审 Git 提交，便于新 Runner、旧版本回退及工具链自救。代价是 Git 体积增加。安装时禁止网络、索引和依赖漂移。单独验证 Ansible，再组装完整镜像。
2. 工具制备只从固定来源按哈希取 Terraform、Provider 和辅助程序。只用 filesystem mirror，禁用 direct。使用同一容器执行 CI 静态检查和发布预检，禁网，不挂载 Docker socket、生产变量或真实 state。先准备、校验和运行检查，再允许应用构建推送、草稿或任何生产变更。一次发布在作业间传递已验镜像，使用内容 ID，不按 tag 执行。生产 SSH 和网络只在必要步骤开放。
3. 首次未发布时显式使用 bootstrap 清单，从 Git 离线包、固定基础镜像和校验过的官方二进制构建。仅此模式需访问这些源。受保护的独立手动流程从 main 构建、测试、扫描，产生新版本和证据，不读当前镜像，不自动改引用。维护者核对后通过高风险 PR 切换至固定运行 digest。升级先保留上版清单，回退也走受审 PR。生产仓库空白时不伪造 digest。

## 三、边界和验证

- GHCR 按 manifest digest 拉取。只有不可达时才允许从单独的只读 R2 域恢复，归档 SHA-256 与配置 ID 均来自 Git 清单。损坏、身份不符、双源故障立即停止，无隐式重建或降级。R2 仅公开无密钥的工具制品。写令牌只在受保护发布环境，限专桶，不复用 state 或备份权限。普通 PR 只有只读权限。
- 每次生成脱敏 JSON，绑定候选 SHA、运行及 attempt、版本、来源、摘要和预检结论，供 #389 消费。制品发布、代码合入、生产切换分别记证据。
- 验收包含空缓存、503、索引不可达、缺包和错版、非法 playbook、两套 Terraform 离线校验、Compose、ShellCheck、恢复和回退、模拟写入哨兵、现有工作流回归及本地全量测试。真实发布和审批单列。详见[操作手册](../ops/iac-toolchain.md)和[验收矩阵](../ops/iac-392-acceptance.md)。
