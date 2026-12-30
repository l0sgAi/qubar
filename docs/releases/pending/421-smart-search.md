# 用户主动选择的智能搜索

```json
{
  "schema": 1,
  "id": "421-smart-search",
  "issues": [421],
  "sprints": [],
  "type": "新增",
  "components": ["api", "web", "db", "docs"],
  "contracts": ["docs/api/smart-search.md", "docs/smart-search-design.md", "docs/pgsql-ddl/smart-search.md"],
  "impact": "用户主动选择智能搜索后，单轮模型补充帖子检索词，圈子和用户继续按原词搜索，翻页复用原计划。",
  "config": "独立全站管理员配置，密钥使用已有数据加密配置保护，换地址或协议不继承旧密钥。",
  "defaults": "初始停用。限时两秒，每人每日三十次、全站每日三千次，计划有效期十分钟。",
  "migrations": "新增智能搜索配置表，不接入同步链路，旧应用不读取。",
  "compatibility": "普通搜索、原有机器人和提及选人保持现状，不可用时登录用户使用普通搜索。",
  "manual_steps": "启用前由维护者在获准非生产环境按设计固定语料比较普通与智能模式，核对权限、费用和模型效果。",
  "risks": "开启后主动查询会发送至模型服务，需复核供应商、费用预算和隐私边界。",
  "rollback": "关闭智能搜索，确认旧计划失效，回退应用并保留新增表。",
  "verification": "自动回归涵盖敏感格式与公开教程、凭据防回显、模型故障分类、型号联合匹配、权限恢复、原计划重试、配置修改和桌面移动交互。",
  "activation": "unverified。真实模型、真实索引同步及对照效果未验证，尚不满足启用条件。"
}
```
