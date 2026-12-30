# 机器人根据公开上下文自主选择检索

```json
{
  "schema": 1,
  "id": "422-agent-free-search",
  "issues": [422],
  "sprints": [],
  "type": "修复",
  "components": ["api", "web", "docs", "workflow"],
  "contracts": ["docs/api/agent-reply-tools.md", "docs/agent-reply-tools-design.md", "docs/agent-reply-web-search.md"],
  "impact": "机器人可在公开帖子和评论中自主决定是否检索、改写、追查及引用。私有圈和权限未知的目标不能进入模型或普通回复回退。",
  "config": "平台每条回复联网上限可设一至三次，仍受工具总尝试、模型轮次和双日额度约束。",
  "defaults": "平台工具和联网默认关闭，联网上限缺省或零取一次，日额度为零不联网。",
  "migrations": "无。",
  "compatibility": "沿用原配置、授权与账本。无需修改机器人设置。显式配置超过一次前应先完成全量版本升级。",
  "manual_steps": "在获准的非生产环境抽检八条真实问句、日期、来源、撤权和计费，记录延迟、自然度及费用。",
  "risks": "放宽合法查询后实际出站量可能增加，模型理解指代和遵守指令的效果需人工核验。",
  "rollback": "关闭联网或全部工具，排干会话，将联网上限恢复为一次后回退应用，保留账本。",
  "verification": "开发栈测试覆盖模型及搜索协议替身、公开权限、两级账本、引用和故障，真实外部效果未验证。",
  "activation": "unverified，未使用真实付费服务，启用前必须补齐本版抽检。"
}
```
