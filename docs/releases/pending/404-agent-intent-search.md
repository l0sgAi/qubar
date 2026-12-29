# 机器人按当前问题搜索并引用本轮来源

```json
{
  "schema": 1,
  "id": "404-agent-intent-search",
  "issues": [404],
  "sprints": [],
  "type": "新增",
  "components": ["api", "web", "db", "docs"],
  "contracts": ["docs/api/agent-reply-tools.md", "docs/agent-reply-tools-design.md", "docs/agent-reply-web-search.md", "docs/pgsql-ddl/ai-agent.md"],
  "impact": "公开圈的点名、评论规则、直接追问和手动回复共用工具权限。机器人结合上文选择站内或联网搜索，附本轮核实的来源。",
  "config": "复用平台工具与搜索供应商配置，不修改生产配置。平台白名单、联网开关和两级日限额继续生效。",
  "defaults": "全局和圈内机器人缺省开启两项搜索，默认本圈，详情关闭。联网默认每日三次，受平台上限约束。",
  "migrations": "并发创建回复日志目标普通索引，兼容旧应用，不清理历史数据。",
  "compatibility": "新建和存量未配置字段使用相同默认值。字段级合并保留显式关闭、零额度、原范围和同级配置。",
  "manual_steps": "维护者已确认第 387 号需求的新加坡非生产实测、质量、费用及授权检查。灰度前核对存量授权并显式关停非试点机器人。",
  "risks": "开启平台授权后存量未配置机器人可能新增外部请求。仅外发当前公开问题中的短词。真实费用以供应商账单为准。",
  "rollback": "先关闭平台联网或全部工具，排干在途回复并核对账本，回退旧程序时保留索引。",
  "verification": "真实开发依赖及本地模型与搜索替身核对工具调用、范围、来源、费用计数与评论。管理表单覆盖独立开关与权限。",
  "activation": "本轮不调用真实付费接口，不确认生产启用状态。"
}
```
