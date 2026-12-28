# 回复工具管理接口（#362 / #369）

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
- `enabled` 表示平台总开关有效。各工具状态为 `available`（已允许）、`disabled`（平台关闭、未授权或无预算）、`not_configured`（已允许联网但未配置可用的回复搜索服务）。不返回供应商端点或凭据。
- 三个数字为单机器人可填的上限，日额度不是剩余次数。联网每条回复最多一次，另受平台总预算限制。管理端允许预存平台暂未开放的工具，保存不代表可执行。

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

全部关闭可提交 `{"auto_config":{"reply_tools":{}}}`。未传子对象时创建默认全关，编辑保留原值。显式传入则整体替换该子对象，其他顶层子对象如 `auto_reply` 和 `auto_post` 不受影响。前端只在修改时提交完整子对象。

- 三个开关均为布尔值，默认 false，可任意组合。只开详情也可读取当前帖。多个开关共用调用上限，允许只调用部分工具或零次调用。
- `scope` 缺省为 `current_circle`，仅全局机器人可选 `all_public`。
- `max_calls`、`max_results` 为 0 至能力上限的整数，缺省或 0 继承平台限制。`web_daily_quota` 为 0 至能力上限的整数，缺省或 0 不联网，开启联网必须填正数。关闭联网可保留合法额度。
- 未知工具或字段（包括端点、密钥）、非法类型、null、越界或组合冲突返回 400。普通管理员即使提交全关，或混合提交 `{"name":"新名字","auto_config":{"reply_tools":{}}}`，也会整单 403，不保存其他字段。全局与圈内机器人 ID 跨接口访问返回 404。

创建、更新、详情及列表项均返回以下 AgentVO 字段（节选，示例为保存后平台收紧调用上限并关闭站内搜索）。

```json
{
  "auto_config":{"reply_tools":{"site_search":true,"get_post":true,"web_search":false,"scope":"current_circle","max_calls":2,"max_results":3,"web_daily_quota":0}},
  "effective_reply_tools":{"site_search":false,"get_post":true,"web_search":false,"scope":"current_circle","max_calls":1,"max_results":3,"web_daily_quota":0}
}
```

普通圈管理员越权修改时返回 HTTP 403，响应为 `{"code":203,"message":"Circle owner privileges required"}`。

表单以 `auto_config.reply_tools` 的保存值回显，旧响应缺失时默认全关。`effective_reply_tools` 为当前平台与机器人配置交集，仅供展示，禁止回传。实际执行还需公开圈发帖 @ 或已有手动入口，并检查最新授权、帖子可见性和剩余额度。详情仅可读取当前帖及本次站内检索返回的帖子。联网会向第三方发送查询词并消耗配额，资料不足时可能无引用。
