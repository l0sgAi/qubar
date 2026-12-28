# Dependabot 依赖兼容性升级

```json
{
  "schema": 1,
  "id": "397-dependencies",
  "issues": [
    397
  ],
  "sprints": [],
  "type": "兼容",
  "components": [
    "api",
    "web",
    "workflow"
  ],
  "contracts": [],
  "impact": "合并通过兼容检查的 Go 和 Web 依赖更新，升级 PR 路径标签工具。用户操作和业务接口保持不变。",
  "config": "无新增业务配置或密钥。沿用 Go 1.26.11 和 Web 构建的 Node 20.20.2。",
  "defaults": "保留现有功能开关、标签规则、覆盖率和审批门槛。",
  "migrations": "无数据库迁移。",
  "compatibility": "保留 Sa-Token 0.2.3、Vite 6、Vitest 3、jsdom 26 和 vue-i18n 9。未切换 checkout 主版本。",
  "manual_steps": "默认分支发布后检查路径标签作业能为高风险 PR 添加风险标签并保留已有暂停标签。",
  "risks": "Labeler v7 已用本地 API 替身验证，线上事件待复核。部分不兼容的依赖安全修复仍需后续处理。",
  "rollback": "经审核回退本次模块、锁文件及标签工具版本，重新构建并核对上一版 API 和 Pages 恢复点。",
  "verification": "Go 模块校验、开发栈集成、前端覆盖率、生产构建、页面包核验、编辑器浏览器冒烟及标签保留演练。",
  "activation": "产品依赖随正式发布生效。标签工具随工作流进入默认分支后生效。"
}
```
