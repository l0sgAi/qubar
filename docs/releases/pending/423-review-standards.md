# 真实输入与审查规则

```json
{
  "schema": 1,
  "id": "423-review-standards",
  "issues": [
    423
  ],
  "sprints": [],
  "type": "流程",
  "components": [
    "workflow",
    "docs"
  ],
  "contracts": [
    "docs/ops/agent-workflow-runbook.md"
  ],
  "impact": "补录原实现对可用性、数据隔离、参数自愈、用户旅程、成对测试及三维审查的约束。",
  "config": "PR 审查模型随受保护开发分支策略读取，派发、修复和巡检保持显式模型配置。",
  "defaults": "保留现有权限、预算、审批与默认开关。",
  "migrations": "无。",
  "compatibility": "不变更业务接口或数据库。保留历史需求原文与实现关联。",
  "manual_steps": "维护者在入口同步后检查首个 PR 的实际模型、反误杀结论、评论和状态。",
  "risks": "缺少实际调用时不能确认模型行为。",
  "rollback": "通过受审变更回退对应规则，复核策略和版本并重新验收，不复用旧回执。",
  "verification": "离线核对工作流、模板、技能、审查规则与操作说明，执行工作流回归与全仓校验。",
  "activation": "unverified。真实模型效果及平台重审待默认分支同步后验证。"
}
```
