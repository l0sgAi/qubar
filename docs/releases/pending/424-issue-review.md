# 需求开工前的只读审查

```json
{
  "schema": 1,
  "id": "424-issue-review",
  "issues": [
    424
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
  "impact": "补录需求审查的四维清单、触发方式、权限、限流与评语去重。",
  "config": "共用需求审查技能，保留独立限流和只读工具权限。",
  "defaults": "保留现有权限、预算、审批与默认开关。",
  "migrations": "无。",
  "compatibility": "不变更业务接口或数据库。保留历史需求原文与实现关联。",
  "manual_steps": "维护者在入口同步后验证自动触发、显式重跑、评语及正文去重。",
  "risks": "未经真实事件核验不能确认平台投递、令牌交换和模型输出。",
  "rollback": "通过受审变更回退对应规则，复核策略和版本并重新验收，不复用旧回执。",
  "verification": "核对原实现对历史需求的四维本地走查，离线执行事件和权限分支、渲染、去重与异常测试。",
  "activation": "unverified。默认分支同步后另行复核平台行为，不自动变更分流。"
}
```
