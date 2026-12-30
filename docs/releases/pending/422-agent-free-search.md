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
  "manual_steps": "发版后由维护者直接向机器人提问，逐条核对日期、命中、来源和撤权，记录延迟、自然度、扣次及费用。",
  "risks": "放宽合法查询后实际出站量可能增加，模型理解指代和遵守指令的效果需人工核验。",
  "rollback": "关闭联网或全部工具，排干会话，将联网上限恢复为一次后回退应用，保留账本。",
  "verification": "六项确定性回归仍在部署前强制执行。协议替身验证公开权限、两级账本、引用和故障，真实外部效果单列为启用阶段待验。",
  "activation": "经维护者确认，8 条真实抽检调整为发版后由维护者实测复核，当前状态仍为 unverified。"
}
```
