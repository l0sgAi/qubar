# 补全工作流验收并区分机器人发布与启用

```json
{
  "schema": 1,
  "id": "431-release-acceptance",
  "issues": [
    431
  ],
  "sprints": [],
  "type": "流程",
  "components": [
    "workflow",
    "docs"
  ],
  "contracts": [
    "docs/ops/agent-workflow-runbook.md",
    "docs/ops/product-release.md",
    "docs/agent-reply-web-search.md"
  ],
  "impact": "补齐需求与 PR 审查规范的十三条映射。本修复单另有四条。机器人八条真实口语改为发布后核验。",
  "config": "保留机器人六项部署前自动回归及启用阶段的外部实测。智能搜索评测与真人账号审批不变。",
  "defaults": "保留现有权限、预算、审批与默认开关。",
  "migrations": "无。",
  "compatibility": "不变更业务接口或数据库。保留历史需求原文与实现关联。",
  "manual_steps": "发布后由维护者向机器人逐条提问，并按手册记录平台工作流的真实运行结果。",
  "risks": "缺失或失效的自动证据仍阻断部署，未完成实测不能认定已验证启用。",
  "rollback": "通过受审变更回退对应规则，复核策略和版本并重新验收，不复用旧回执。",
  "verification": "离线覆盖映射变更、证据校验、审查行为、各阶段阻断与全仓验证。隔离环境实测另见本轮报告。",
  "activation": "unverified。真实机器人抽检和平台生效核验待维护者复核。"
}
```
