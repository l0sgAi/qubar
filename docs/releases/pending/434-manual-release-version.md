# 发版 PR 指定产品版本

```json
{
  "schema": 1,
  "id": "434-manual-release-version",
  "issues": [434],
  "sprints": [],
  "type": "流程",
  "components": ["workflow", "infra", "docs"],
  "contracts": ["docs/ops/product-release.md"],
  "impact": "发版负责人可在发版 PR 标题开头指定产品版本。未指定时保留按提交类型推导的行为。",
  "config": "发布计划作业增加仓库 PR 只读权限，沿用现有 GitHub 令牌。",
  "defaults": "未指定版本时沿用现有版本算法。非产品变更不创建产品版。",
  "migrations": "无。",
  "compatibility": "保留历史首个正式大版本规则、同一候选重试和已发布版本制品复用。",
  "manual_steps": "合并前核对预演来源、版本和候选范围，使用默认合并消息保留版本，检查基础设施预检与人工验收。",
  "risks": "无效版本、草稿冲突、来源异常和标题在合并后改号均会中止发布。发布工作流的变动会触发基础设施检查。",
  "rollback": "通过受审变更恢复原推导入口，先核实留存草稿与版本占用，不改动已有正式标签或制品。",
  "verification": "用临时仓库、GitHub 元数据替身和真实发版草稿的只读预演核对人工版本、自动推导、错误来源、重试、草稿冲突和历史回放。",
  "activation": "经维护者合入主分支后，在产品发布计划阶段生效。"
}
```
