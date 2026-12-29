# 修复 Markdown 解析异常

```json
{
  "schema": 1,
  "id": "345-gomarkdown",
  "issues": [
    345
  ],
  "sprints": [],
  "type": "修复",
  "components": [
    "api"
  ],
  "contracts": [],
  "impact": "更新后端 Markdown 解析库，修复 GO-2026-6803 涉及的链接解析异常。",
  "config": "无新增配置。",
  "defaults": "沿用现有解析选项和摘要长度限制。",
  "migrations": "无数据库迁移。",
  "compatibility": "接口和存储格式保持不变，已有帖子摘要无需重建。",
  "manual_steps": "无。",
  "risks": "解析库升级可能影响部分 Markdown 的文本提取和正文渲染。",
  "rollback": "回退到旧版 API 会重新引入该风险。必要时优先切换到已包含修复的可用版本。",
  "verification": "核对模块版本与校验和，复查 GO-2026-6803 扫描结果，对比升级前后的文章摘要、中文截断、纯文本和 HTML 正文。",
  "activation": "随新版 API 部署生效，无独立开关。"
}
```
