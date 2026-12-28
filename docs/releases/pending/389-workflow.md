# 需求驱动的发布验收

```json
{
  "schema": 1,
  "id": "389-workflow",
  "issues": [
    389
  ],
  "sprints": [],
  "type": "流程",
  "components": [
    "workflow",
    "infra"
  ],
  "contracts": [
    "docs/design/agent-workflow-v3.md",
    "docs/ops/product-release.md",
    "docs/ops/agent-workflow-runbook.md"
  ],
  "impact": "维护者可查询项目进度、按需求核对发布说明和逐条测试证据",
  "config": "无新增业务配置。隔离验收读取受审策略",
  "defaults": "默认无模型和外部付费调用",
  "migrations": "无新增数据库迁移",
  "compatibility": "保留版本算法、原候选包、恢复点和旧版清单读取",
  "manual_steps": "发布负责人核实旧草稿，按本次运行提示填写账号验收备注",
  "risks": "发布工作流修改会触发基础设施检查。缺条款映射或阈值会阻断相应候选",
  "rollback": "暂停新候选，保留报告和恢复点，经正常回退 PR 恢复原流程",
  "verification": "执行脚本回归、隔离候选、跨版本迁移和真实依赖测试",
  "activation": "由负责人发布到 main 后生效，禁止代替高风险审批"
}
```
