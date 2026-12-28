# 版本和迭代记录

先看[项目入口](../project/STATUS.md)及[Sprint 索引](../project/sprints/README.md)。标签、Issue 关闭、合入、部署、发布和开关实际生效分别核对。历史版本没有结构化报告时只展示可核实的交付记录。

## 分工和查询

- 迭代负责人按业务目标从[模板](../templates/workflow/sprint.md)建 `docs/project/sprints/YYYY/S-YYYY-主需求号-主题.md`。同一目标可以跨多个 Issue、PR 和版本。状态按计划中、进行中、已结束、已归档推进。结束时逐项核销，明确结转去向、责任人和遗留风险。原地归档后只追加发布链接和有日期的勘误。
- 每个工作树只增改本需求的[变更片段](../templates/workflow/change.md)及受审映射。片段 ID 等于文件名去掉扩展名。主需求号在前，`type` 取新增、修复、移除、性能、兼容、配置、迁移、基础设施或流程，`components` 取 api、web、db、infra、workflow 或 docs。缺字段、未对应变更、缺契约均需复核。模板内只写脱敏事实，禁止命令、密钥和真实请求。
- 片段随着候选提交保留，发布不移动文件或反写分支。后续更正另提 PR，注明原版本、证据和订正原因。发布时只消费本轮净变更关联的需求。前版已经单独部署的运维动作在本轮保留来源。
- 项目进度维护者在决策、交接、归档、发布和回退后，从完整历史生成一次快照，通过普通 PR 更新。多人并行时，不手工合并冲突的总表，在最新 develop 重新生成。过期或权限不足只显示最后可信视图。
- 功能负责人在 `docs/project/events/<issue>/<日期>-<id>.json` 经 PR 追加启停事实。字段包括 `id,issue,feature,environment,scope,revision,owner,observed_at,sha,state,evidence`，时间带时区，证据为同仓链接。`state` 取已确认关闭、试点、已启用、已停用、撤销、更正。默认值不能证明运行状态，失效时返回待复核。

```bash
git fetch origin develop main --tags
python3 scripts/release/status.py --live
python3 scripts/release/status.py --issue 315 --json
python3 scripts/release/status.py --version v0.10.1
python3 scripts/release/status.py --sprint S-2026-312
python3 scripts/release/status.py --check
# 仅由本轮进度维护者落盘
python3 scripts/release/status.py --snapshot
```

## 查证和复现

最新正式版以 GitHub 非草稿、非预发布的产品标签及匹配清单为准。用 [Release 列表](https://github.com/l0sgAi/qubar/releases) 查版本，下载 `manifest.json`，核对 `acceptance` 中列出的附件 SHA-256。`delivery.json` 提供提交、Issue、PR、Sprint、先前操作和材料摘要。`acceptance.json` 提供每个条款与用例的关联、每项检查的实测、原因和证据。`acceptance.md`、`release-notes.md` 面向维护者。`evidence.json` 只含脱敏的断言结果及指标。

同 SHA 重部署、配置、迁移、infra 或回滚不新建产品版。查实际提交的 `qubar-operation` 评论和对应的运行、部署、受保护验收记录。评论只是索引，不能作为批准凭证。某次运行未留终态时先对账，再由发布负责人补录。受保护主分支不接受自动写入。

参见[发布手册](../ops/product-release.md)、[Agent 手册](../ops/agent-workflow-runbook.md)与[设计和验收矩阵](../design/agent-workflow-v3.md#matrix)。
