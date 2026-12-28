# IaC 工具链维护和恢复 · #392

[设计](../design/iac-toolchain.md) · [演练矩阵](iac-392-acceptance.md) · [生产发布](product-release.md) · [依赖清单](../../deploy/iac/) · [独立发布工作流](../../.github/workflows/iac-toolchain.yml)

## 当前使用哪一版

唯一入口为受保护分支中的 `deploy/iac/active.json`。CI 和 release 都执行 `python3 deploy/iac/toolchain.py`。看运行中的 `iac-preflight-<attempt>/preflight.json`，核对候选 SHA、run、attempt、version、digest、identity、source、locks 和 result。仅 PASS 才通过。source 为 bootstrap 时没有远程 digest。ghcr 和 r2 应得到相同 identity。rollback_from 由回退 PR 写入。将 JSON 连同运行链接交给 #389，发布状态另行确认。

| 阶段 | 获取时需要 | 获取后 |
|---|---|---|
| 首版 bootstrap-1 | Git 中约 14 MiB 离线包、Docker Hub 两个固定基础 digest、HashiCorp Releases 和 GitHub Releases 的已锁二进制 | BuildKit 禁网安装，静态检查无外网、无 SSH、无 backend |
| 切换 release 后 | 只读 GHCR digest，仓库不可达时只读 R2 工具桶 | 校验平台、层和配置指纹、版本及 revision 后按本机 ID 运行，禁止隐式拉取 |

独立构建不使用 active.json，也不需要旧工具镜像。两阶段均不依赖 Actions Cache。生产作业从同一次 changes 下载短期归档，独立比对 job output 中的 SHA-256 和 identity 并再次预检。归档只留 3 天。过期后从相同提交重跑全部作业。仅工作流中转使用该归档，长期恢复点在 Git、GHCR 和独立 R2 桶。

## 首次上线清单（均由维护者另行授权）

1. 审核离线包、许可证、镜像来源和扫描。核对迁移、API、Pages 变更范围。维护者发布 main 时，deploy 和工作流改动将触发 infra，须安排窗口。首版 bootstrap 不增加密钥。首次生产写入前应出现预检 PASS。
2. 为 GHCR 的 `ghcr.io/l0sgai/qubar-iac` 配置公开只读，发布身份只允许管理该包，禁止普通仓库工作流写包或继承写权限。首推新包若默认私有，推完再公开并匿名按 digest 拉取。不要在普通 PR 配置登录。
3. 手工新建独立 R2 桶 `qubar-iac`，配置只读 HTTPS 自定义域名，关闭目录列举，禁止公开写。不向此桶写入业务数据。只保存可公开的工具归档、测试、扫描和清单。新建仅限此桶的对象读写令牌，禁止使用 `qubar-tfstate`、`qubar-backup` 的凭据。对保留版本设置对象锁或保留策略，至少保留当前版和上一可用版。此桶不在生产 Terraform 管理范围内。
4. 在 GitHub Settings → Environments 建 `iac-publish`，仅允许受保护 main，设 required reviewers。以下全部放在该环境。不要写到仓库级 Secret 或 production。
5. main 上手动运行 **iac-toolchain**，输入全新 vX.Y.Z，先不选 publish。核对实际构建的提交、依赖、测试、扫描及归档摘要。确认风险可接受后，再以新版本号选 publish，审核**本次**候选后批准环境。扫描失败、无结果或有可修复 CRITICAL 时阻断。高危与未修复项由审核人逐项评估。环境批准与 PR 的风险批准分开。
6. 取 `iac-reviewed-input/manifest.json`，独立核对 GHCR digest、源码和构建运行、R2 四个对象及摘要，执行下文双源验收。不要只信同源校验文件。按高风险 PR 保存原 active 为 previous.json、将已核清单写入 active.json，连同对应锁一起评审。维护者另行发布 main，确认预检来源变为 ghcr，并保留首个运行链接。任何一步不通过均保留原引用。

| 配置项 | 类型 | 最小用途 |
|---|---|---|
| IAC_GHCR_USER | Variable | GHCR 登录账号 |
| IAC_GHCR_TOKEN | Secret | 有权发布目标包的专用身份，read:packages 与 write:packages，无删除、仓库或生产权限 |
| IAC_R2_ENDPOINT | Variable | `https://<32位账号ID>.r2.cloudflarestorage.com`，S3 写入端点 |
| IAC_R2_PUBLIC | Variable | 仅工具桶的 HTTPS 只读域名，无路径和尾斜线，进入审核清单 |
| IAC_R2_ACCESS_KEY_ID | Secret | 仅工具桶 S3 凭据 ID |
| IAC_R2_SECRET_ACCESS_KEY | Secret | 对应 Secret，配合条件创建，拒绝覆盖版本 |

## 离线包维护和自救

在仓库根执行，使用 Python 3.11+、Git、curl、支持 BuildKit 和 linux/amd64 的 Docker。Apple Silicon 需要 amd64 模拟。命令均不调用生产。下载目录与输出放在仓库外。

```bash
work=$(mktemp -d)
python3 deploy/iac/test_toolchain.py
python3 deploy/iac/outage.py
python3 deploy/iac/build.py --target ansible --cold
python3 deploy/iac/prepare.py assets --dir "$work/assets"
python3 deploy/iac/toolchain.py --probe --handoff --assets "$work/assets" --out "$work/ci"
python3 deploy/iac/release.py candidate --version v1.0.0 --assets "$work/assets" --out "$work/candidate"
docker pull registry:2@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373
python3 deploy/iac/drill.py --assets "$work/assets" --out "$work/drill"
```

- `outage.py` 在基础镜像准备后启用 network none，实测回环 Galaxy 503、PyPI 拒绝连接、无缓存安装、语法和 lint，三模块只写临时文件。drill 的 Registry 仅绑定回环，备份由本地 HTTP 替身提供。其报告是模拟证据，不可用于生产切换。
- Python 3.13.18、pip 26.2.2、Core 2.21.7、Lint 26.11.1。Python slim 和含 OpenSSH 10.0p2、Git 2.47.3 的 Debian trixie-scm 按 amd64 digest 固定。显式升级才改 requirements.in 并运行 `python3 deploy/iac/prepare.py resolve`，复查 PyPI 包元数据、wheel 文件名、版本、许可证和 SHA-256。用 `python3 deploy/iac/prepare.py offline --dir "$work/offline"` 重建完整副本，与锁比较后替换 Git 中 offline 内容。运行时 pip 强制 no-index 和 require-hashes，pip check 检查传递约束。
- Collection 取 [ansible.posix 2.2.2 官方提交](https://github.com/ansible-collections/ansible.posix/tree/e98d9a0756458be1ac710988498000973889075c)。核对官方 tag 指向、源码归档摘要、galaxy.yml、插件和依赖。offline 中同名提交文件为原始 tar.gz。安装脚本本地 build，再用 --offline --no-deps 安装，预检要求依赖为空。升级必须同步 posix.sha256、requirements.yml 与归档，出现新依赖需先扩展锁和测试。禁止临时引入新镜像源。
- Terraform 1.16.4 取官方 SHA256SUMS，Cloudflare Provider 5.27.0 的 linux_amd64 zip 必须同时满足两套 lock 的 zh 和 GitHub 发布摘要。升级时在联网维护环境通过 terraform providers lock 为所需平台生成锁，复核签名和差异。日常只读 filesystem mirror，不设 direct，不改生产 backend。Compose 5.8.1、ShellCheck 0.12.0、jq 1.8.2、cloudflared 2026.10.0 按 GitHub Release 资产摘要锁定。Compose 和 ShellCheck 在容器内执行。SSH 在 Ansible 容器和 Runner 都用到，后者使用 Runner OpenSSH 并记录版本。Runner 从镜像取 jq 和 cloudflared，调度还需要 Runner 的 Docker、Python、curl、Git、gh。发布制品另用 AWS CLI v2 和校验过的 Trivy 0.75.0。
- 如显式制备时上游失效，只能恢复已有受审 Git 副本或按 assets.sha256 核验的本地副本。缺包或摘要变化即停止。重建可用 `build.py --assets`，无需拉取 qubar-iac。上游 tar 重新打包也需要重新审核。定期复查基础系统、工具支持期、CVE、证书和保留策略。

## 升级、故障和回退

1. 升级时先在独立工作树更新候选输入并本地演练。按仓库相对路径将**变动输入**暂存到 `.github/iac-next/`，例如 `.github/iac-next/deploy/iac/requirements.lock`，含所需新 wheel。首次升级 PR 只提交候选，保持当前源码和引用不变。仅独立构建作业和发布作业调用 stage.py，校验白名单并覆盖临时工作树。日常 CI 和 release 继续消费旧版。需要改构建代码时先以兼容方式单独审查。独立构建失败时修复候选后重试，换新版本号。
2. GitHub 工作流以独立归档摘要跨作业传递，验证后用条件写保存 `<version>/{test.json,scan.json,qubar-iac.tar}`，推送 GHCR 并回读，再写 manifest.json。中途失败可能留下未激活对象，不得复用版本号。核验匿名 GHCR 拉取和 R2 归档，检查 scan.json、test.json 和 tar 的 SHA-256 均匹配审核清单。在隔离工作树执行 `python3 deploy/iac/stage.py`、保留 previous、替换 active、清理已消费的候选输入，再运行预检。通过第二个高风险 PR 原子切换。上一版的完整输入应从该 PR 的父提交恢复。
3. GHCR 连接失败时自动从审核清单中的 R2 URL 获取。校验归档后才 docker load，再核对内容、revision 和版本。证书或完整性错误、未知错误、双源不可用一律停止。双源验收时在隔离 Runner 仅阻断 GHCR，确认 source=r2、identity 一致，再阻断备用域，确认没有可执行输出。恢复后重新运行全部作业。禁止通过转 tag、跳过校验或临时联网安装救火。
4. 发布前发现损坏，隔离错误副本，核对 Git 和两处存储，恢复已知版本。回退时用受审 PR 恢复上次切换前的 active、锁、离线包和兼容脚本，在 release 清单补 rollback_from。首版回退使用原始 bootstrap 清单。只有第一阶段时，从 Git 恢复上一版离线输入并重跑 outage。恢复工具损坏时用已知可信提交的 Python、Docker CLI 和离线包重新构建。任何新 digest 都须重新审核。
5. 若已进入 apply 或更晚阶段，先只读核实 state、主机、迁移、实际 API 和 Pages，按[部分失败恢复](product-release.md)处理。工具链回退不撤销云端写入，不自动逆迁移。恢复产品仍使用原 release 的 rollback、候选和 Pages 恢复点。
