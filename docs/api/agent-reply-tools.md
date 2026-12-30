# 回复工具管理接口（#362 / #369 / #404）

## 创建前查询能力

登录后请求 `GET /agent/reply-tools`（平台超管）或 `GET /circle/agent/reply-tools?circle_id=<UUID>`（本圈正常管理员及圈主）。独立于机器人列表，列表为空时也可查询。示例响应如下，数值仅为示例。

```json
{
  "code": 200, "message": "Success",
  "data": {
    "can_edit": true,
    "enabled": true,
    "tools": {
      "site_search": "available",
      "get_post": "available",
      "web_search": "not_configured"
    },
    "max_calls": 3, "max_results": 5, "web_daily_quota": 20
  }
}
```

- `can_edit` 表示操作人有权修改。普通圈管理员为 false，新建和编辑都只读，不提交工具字段。查询失败、旧版服务无此接口时也不要提交。
- `enabled=false` 表示平台总开关关闭或整体配置无效。平台开启后各工具状态为 `available`（已允许）、`disabled`（工具未获平台授权或未启用）、`no_quota`（平台联网日限额或单机日上限为零）、`not_configured`（供应商或凭据缺失或无效）。不返回供应商端点或凭据。
- 三个数字为单机器人可填的上限，日额度不是剩余次数。每条回复的联网次数由平台 `max_web_calls` 控制（默认 1，最多 3），仍受总调用数和两级日额度限制。模型可根据公开上文改写查询，自选工具顺序。本地参数错误只计总尝试，不占联网次数和日额度。管理端允许预存平台暂未开放的工具，保存不代表可执行。

## 保存与回显

`POST /agent` 示例。圈主调用 `POST /circle/agent` 时额外传顶层 `circle_id`，范围只能是 `current_circle`。

```json
{
  "name":"摄影助手","api_protocol":"openai","model":"example","trigger_mode":3,
  "auto_config":{"reply_tools":{
    "site_search":true,"get_post":true,"web_search":false,
    "scope":"current_circle","max_calls":2,"max_results":3,"web_daily_quota":0
  }}
}
```

`PUT /agent/:id` 和 `PUT /circle/agent/:id` 都只传变化的字段。例：切换为仅联网（需当前日额度上限 ≥ 1）。

```json
{"auto_config":{"reply_tools":{"site_search":false,"get_post":false,"web_search":true,"scope":"current_circle","max_calls":1,"max_results":1,"web_daily_quota":1}}}
```

圈内创建示例（`POST /circle/agent`，调用者是圈主）。

```json
{"circle_id":"01934567-1234-7000-8000-000000000001","name":"圈助手","api_protocol":"openai","model":"example","trigger_mode":3,"auto_config":{"reply_tools":{"get_post":true}}}
```

全部关闭可提交 `{"auto_config":{"reply_tools":{"site_search":false,"web_search":false,"get_post":false}}}`。省略的字段在编辑保留原值，空对象不修改任何工具。服务端按字段原子合并，同级 `auto_reply` 和 `auto_post` 保持各自原语义。前端只提交改动字段，不能回写推算出的默认值。

- 全局和圈内机器人新建与存量未配置时，`site_search` 和 `web_search` 默认开启，`get_post` 默认关闭。显式 false 保留。只开详情也可读取当前帖。多个开关共用调用上限，允许只调用部分工具或零次调用。
- `scope` 缺省为 `current_circle`，仅全局机器人可选 `all_public`。
- `max_calls`、`max_results` 为 0 至能力上限的整数，缺省或 0 继承平台限制。`web_daily_quota` 为 0 至能力上限的整数，未配置默认每天 3 次，取平台单机上限与 3 的较小者。显式 0 不联网，即使开关为 true 也不扣费。平台收紧不重写已有保存值。关闭联网可保留合法额度。
- 未知工具或字段（包括端点、密钥）、非法类型、null、越界或组合冲突返回 400。普通管理员即使提交全关，或混合提交 `{"name":"新名字","auto_config":{"reply_tools":{}}}`，也会整单 403，不保存其他字段。全局与圈内机器人 ID 跨接口访问返回 404。

创建、更新、详情及列表项均返回以下 AgentVO 字段（节选，示例为保存后平台收紧调用上限并关闭站内搜索）。

```json
{
  "auto_config":{"reply_tools":{"site_search":true,"get_post":true,"web_search":false,"scope":"current_circle","max_calls":2,"max_results":3,"web_daily_quota":0}},
  "effective_reply_tools":{"site_search":false,"get_post":true,"web_search":false,"scope":"current_circle","max_calls":1,"max_results":3,"web_daily_quota":0}
}
```

普通圈管理员越权修改时返回 HTTP 403，响应为 `{"code":203,"message":"Circle owner privileges required"}`。

表单以 `auto_config.reply_tools` 的保存值回显，缺失字段按上述默认值展示。`effective_reply_tools` 为当前平台与机器人配置交集，仅供展示，禁止回传。实际执行还需公开圈发帖 @、评论 @、直接追问、命中规则的评论或已有手动入口，并检查最新授权、帖子可见性和剩余额度。详情仅可读取当前帖及本次站内检索返回的帖子。联网会向第三方发送查询词并消耗配额，资料不足时可能无引用。
