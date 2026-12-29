# 私信重试与新会话额度

```json
{
  "schema": 1,
  "id": "276-message-replay-rate-limit",
  "issues": [276],
  "sprints": [],
  "type": "修复",
  "components": ["api", "docs"],
  "contracts": ["docs/api/message-api.md", "docs/message-design.md"],
  "impact": "重复发送同一幂等键返回原消息，保留会话更新时间，不产生空会话。首条真实消息占用一个主动开启会话的名额。",
  "config": "无配置变更。",
  "defaults": "沿用每分钟二十条、每天五百条和每天二十个新会话的默认上限。",
  "migrations": "无迁移。历史空会话在首次实际发送时复用，不做批量清理。",
  "compatibility": "沿用原有请求、响应、权限和重试规则。双方隐藏历史后继续对话不占新会话名额。",
  "manual_steps": "无新增操作。",
  "risks": "依赖 PostgreSQL 18 返回更新前的成员状态。名额临界时并发请求仍可能因暂时预占而需要重试。",
  "rollback": "回退应用版本即可恢复原逻辑，旧版可能再次留下空会话并少计新会话额度。",
  "verification": "用开发栈验证同键重试、跨接收方并发、旧空会话、额度用尽返回 429、双方隐藏历史、嵌套事务和写库失败后的额度退还。",
  "activation": "随应用版本部署生效，无独立开关。"
}
```
