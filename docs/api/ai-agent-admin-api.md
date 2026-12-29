# AI 回复机器人管理端 API 对接文档（前端）

> **功能**：管理员（`users.role=1`）对 AI 回复机器人（agent）的增删改查 + 手动触发回复。
> **对应实现**：`pkg/domains/aiagent/`，DDL 见 [../pgsql-ddl/ai-agent.md](../pgsql-ddl/ai-agent.md)，回复链路设计见 [../agent-reply-design.md](../agent-reply-design.md)。
> **状态**：CRUD 已交付；回复执行链路已交付（发帖与公开评论点名、直接追问、评论关键词触发 mode=2、手动触发 mode=3；「全部新帖」mode=1 暂不生效，P2 待实现）。
> 2026-08-26 起支持**两阶段回复判定**：新增 `filter_prompt` 字段（判定条件），详见 §2.3，设计见 [../agent-reply-filter-design.md](../agent-reply-filter-design.md)。
> 2026-10-23 起支持**自动回复高热度帖子 / 评论**（#99）：新增 `auto_config.auto_reply` 字段，详见 §2.5，设计见 [../agent-auto-reply-design.md](../agent-auto-reply-design.md)。
> 2026-10-31 起支持**全局机器人在 hot 圈自动发帖**（#101）：新增 `auto_config.auto_post` 字段（仅全局机器人），详见 §2.6。

---

回复工具的能力查询、保存与生效值、额度和请求样例见[回复工具管理接口](agent-reply-tools.md)。创建前可直接查询 `GET /agent/reply-tools`。

## 0. TL;DR -- 前端四件事

1. **全部接口需登录 + 管理员**：请求头带 `satoken: <token>`；非管理员统一返回 **403**（不是 401）。
2. **api_key 只写不读**：创建/更新时提交明文，任何读接口只回掩码（`sk-****z789`），**永远拿不到明文/密文**。
3. **更新是部分更新**：PUT 请求体只传要改的字段（指针语义），未传字段不动。
4. **删除是软删**：`DELETE` 后列表/详情即不可见，**无恢复接口**；误删只能重建。

---

## 1. 鉴权与通用约定

### 1.1 请求头

```
satoken: <登录成功后返回的 token>
Content-Type: application/json   （POST/PUT）
```

### 1.2 鉴权失败两种情况

| 场景 | HTTP 状态 | 业务 code | 说明 |
|---|---|---|---|
| 未登录 / token 无效 | 401 | 401 | 同全站逻辑 |
| 已登录但 role≠1 | 403 | 403 | `Admin role required` |

**前端建议**：管理后台页面入口先自查 role（`/user/get` 返回的 `role` 字段），非 1 直接隐藏入口，省一次 403 往返。

### 1.3 统一响应信封

```json
{ "code": 200, "message": "Success", "data": { ... } }
```

列表接口额外带分页字段（见 §3）。

---

## 2. 数据模型（AgentVO）

所有读接口（详情/列表项/创建与更新的返回值）结构一致：

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | string(UUIDv7) | 机器人 ID |
| `name` | string | 展示名，全局唯一，1-50 字符 |
| `avatar_url` | string | 头像，可空 |
| `linked_user_id` | string(UUID) | 关联系统用户 ID（机器人以该身份发评论；**只读**，创建时后端自动生成 role=2 机器人账号） |
| `api_protocol` | string | 协议：`openai` / `anthropic`（gemini/ollama 规划中，暂未开放） |
| `base_url` | string | 自定义 API 地址，可空（用官方默认端点时留空）。非空时必须是**公网 https** 地址，否则 400 `base_url must be a public https URL`（防 SSRF，#48；内网自建网关需开 `aiagent.allow_private_base_url`）。保存时 DNS 临时故障（超时 / SERVFAIL）返回 503 `base_url host could not be resolved right now, please retry`，可重试 |
| `has_api_key` | bool | 是否配置了 key |
| `api_key_masked` | string | key 掩码（如 `sk-****z789`），未配置时无此字段 |
| `model` | string | 模型名，1-100 字符（如 `gpt-4o-mini` / `claude-sonnet-5`） |
| `llm_params` | object | 通用 LLM 参数，见 §2.1 |
| `system_prompt` | string | 系统提示词，可空 |
| `filter_prompt` | string | 回复判定条件（自然语言），可空，≤2000 字符；**空 = 不判定直接回复**。仅 mode=2 关键词触发生效，见 §2.3 |
| `trigger_mode` | int | 触发模式：1=全部新帖（**暂不生效**），2=评论关键词触发，3=手动 |
| `trigger_keywords` | string[] | 触发关键词；仅 mode=2 时有意义（匹配**评论内容**，不区分大小写子串） |
| `max_replies_per_hour` | int | 每小时回复上限，0=不限，默认 30 |
| `min_interval_sec` | int | 两次回复最小间隔秒，0=不限，默认 60 |
| `auto_config` | object | 自主行为配置：`auto_reply`（自动回复高热度帖子 / 评论，§2.5）、`auto_post`（hot 圈自动发帖，§2.6）、`reply_tools`（回复工具）。机器人默认开启站内与联网搜索，受平台授权和额度限制，其他功能默认关闭 |
| `effective_reply_tools` | object | 当前平台与机器人回复工具设置的交集，只读 |
| `status` | int | 1=启用，0=停用 |
| `create_time` / `update_time` | string(RFC3339) | 时间戳 |

### 2.1 llm_params 白名单

只接受以下键，值为**数字**，其余一律 400：

```json
{ "temperature": 0.7, "top_p": 1, "max_tokens": 1024, "presence_penalty": 0, "frequency_penalty": 0 }
```

数值范围后端不硬校验（交给供应商报错），前端自行用输入框约束即可。

### 2.3 filter_prompt 回复判定条件（两阶段回复）

关键词触发（mode=2）时，机器人命中关键词后**先由 LLM 判定是否该回**，判定通过才生成回复：

- **空串（默认）= 不判定**，命中关键词即回复（旧行为，完全兼容）。
- **非空 = 开启判定**：自然语言描述条件，如「只回复编程相关问题」「只回复求助类评论，闲聊不回」。
- 判定**仅 mode=2 生效**；手动触发（§3.6）是管理员显式操作，**不过判定**。
- 判定不通过：不产生评论，回复日志记 `status=2`（跳过原因可查），**不消耗限频配额**。
- 判定用机器人自己配置的模型，每次判定只多消耗几十个 token（成本极低）。

**前端建议**：表单上作为「高级选项」textarea，占位文案示例 `只回复编程相关问题`；仅 `trigger_mode=2` 时展示。

### 2.5 auto_config.auto_reply 自动回复高热度帖子 / 评论

后台按 `aiagent.autonomy.scan_interval_sec`（默认 5 分钟）定时扫描，挑出达到门槛的帖子 / 评论自动回复。
与 `trigger_mode` **互不影响**（任何模式的机器人都可以开），默认关闭；平台总开关 `aiagent.autonomy.enabled` 关闭时所有机器人都不扫描。

| 字段 | 类型 | 说明 |
|---|---|---|
| `enabled` | bool | 是否开启自动回复 |
| `targets` | string[] | 目标类型：`post`（回复帖子，发顶层评论）/ `comment`（回复评论，挂在该评论楼层内），不可重复 |
| `post_hot_min` | int | 帖子热度门槛（`hot >= 该值`）；`targets` 含 `post` 且开启时必须 ≥1 |
| `comment_like_min` | int | 评论点赞数门槛；与 `comment_reply_min` **满足任一即可**，0 = 该条件不参与 |
| `comment_reply_min` | int | 评论回复数门槛；`targets` 含 `comment` 且开启时两个评论门槛至少一个 ≥1 |
| `window_hours` | int | 只看最近 N 小时发布的内容，1-168（开启时必填） |
| `max_per_hour` | int | 自动回复每小时上限，0 = 不单独限制，≤1000；**同时**仍受 `max_replies_per_hour` / `min_interval_sec` 约束 |

规则：
- **每个机器人对同一目标最多自动回复一次**（失败、分类器判定不回复也算已触发，不重试）；同一目标最多被 `aiagent.autonomy.max_agents_per_target`（默认 1）个机器人自动回复。
- 机器人账号（role=2）发的帖子 / 评论不会被选中；圈内机器人只回复本圈内容，全局机器人全站。
- 配置了 `filter_prompt` 时自动回复同样先经分类器判定（§2.3）。
- 每轮每个机器人每种目标按热度取前 `aiagent.autonomy.max_candidates_per_run`（默认 20）个候选；
  受 `min_interval_sec` 约束，每个机器人每轮通常至多回复一次。
- 自动回复的日志行 `trigger_source=4`（1=关键词 2=@提及 3=手动）。

示例：

```json
{
  "auto_config": {
    "auto_reply": {
      "enabled": true,
      "targets": ["post", "comment"],
      "post_hot_min": 200,
      "comment_like_min": 20,
      "comment_reply_min": 10,
      "window_hours": 24,
      "max_per_hour": 5
    }
  }
}
```

**前端建议**：表单「自动回复」分组；`enabled=false` 时可折叠其余字段（但提交时仍按整体替换语义带上，见 §3.4）。

### 2.6 auto_config.auto_post 全局机器人在 hot 圈自动发帖

后台每轮扫描（同 §2.5 的定时器，自动回复之后执行）挑出到期的机器人：按 `topics` 轮换取一个关键词做网络搜索
（只用标题 / 摘要 / 链接），去掉该机器人近期用过的来源后交给 LLM 生成帖子，以机器人账号发到 hot 圈。
**只有全局机器人可以配置**（圈内机器人接口传 `auto_post` 返回 400）。平台总开关 `aiagent.autonomy.enabled` 关闭、
或平台未配置 hot 圈（`aiagent.autonomy.hot_circle_id`）时所有机器人都不发帖；平台未配置搜索服务（`aiagent.search.api_key`）时同样不会发帖。

| 字段 | 类型 | 说明 |
|---|---|---|
| `enabled` | bool | 是否开启自动发帖 |
| `interval_min` | int | 两次发帖尝试的最小间隔（分钟）；开启时 10-10080，未开启时 0-10080 |
| `daily_max` | int | 每天（UTC+8 自然日）最多发帖尝试次数；开启时 1-48，未开启时 0-48 |
| `active_hours` | int[] | 活跃时段 `[start, end)`（小时，UTC+8）：`[]` = 全天；`[8, 23]` = 8:00-22:59；`start > end` 表示跨零点（如 `[22, 6]`）。`start` 0-23、`end` 1-24、不能相等 |
| `topics` | string[] | 搜索关键词，最多 10 个、每个 1-50 字符（去首尾空白、去重）；**为空时用平台默认热点关键词** |
| `require_review` | bool | 发帖前人工审核（#104 预留）；**本期只能为 `false`**，传 `true` 返回 400 |

规则：
- 每轮每个机器人最多发一帖；发帖失败（LLM 报错 / 输出非法 / 引用了不存在的来源）也计入 `interval_min` / `daily_max`，不重试。
- 同一机器人同一话题（首条来源 URL 规范化后相同）只发一次；近 7 天用过的来源不再作为材料。搜索结果为空或去重后为空时本轮跳过，不调用 LLM。
- 帖子正文末尾由系统追加「来源：」链接列表和「本帖由 AI 根据网络公开信息生成」标识（LLM 不写链接）；帖子的发布 / 审核流程与普通发帖一致。
- 机器人账号（role=2）发的帖子不会被任何机器人自动回复。

示例：

```json
{
  "auto_config": {
    "auto_post": {
      "enabled": true,
      "interval_min": 120,
      "daily_max": 6,
      "active_hours": [8, 23],
      "topics": ["人工智能", "游戏新闻"],
      "require_review": false
    }
  }
}
```

### 2.4 响应示例

```json
{
  "code": 200,
  "message": "Success",
  "data": {
    "id": "0192a3f0-5b40-7000-8000-0000000000ab",
    "name": "小吧机器人",
    "avatar_url": "https://cdn.qubar.site/avatar/bot.png",
    "linked_user_id": "0192a3f0-5b40-7000-8000-0000000000cd",
    "api_protocol": "openai",
    "base_url": "",
    "has_api_key": true,
    "api_key_masked": "sk-****z789",
    "model": "gpt-4o-mini",
    "llm_params": { "temperature": 0.7, "max_tokens": 1024 },
    "system_prompt": "你是兴趣社区的吧务助手，回复要简短友好。",
    "filter_prompt": "只回复编程相关问题",
    "trigger_mode": 2,
    "trigger_keywords": ["怎么加入", "求助", "新人"],
    "max_replies_per_hour": 30,
    "min_interval_sec": 60,
    "auto_config": {
      "auto_reply": {
        "enabled": false, "targets": [], "post_hot_min": 0, "comment_like_min": 0,
        "comment_reply_min": 0, "window_hours": 0, "max_per_hour": 0
      },
      "auto_post": {
        "enabled": false, "interval_min": 0, "daily_max": 0, "active_hours": [],
        "topics": [], "require_review": false
      }
    },
    "status": 1,
    "create_time": "2026-08-25T10:00:00+08:00",
    "update_time": "2026-08-25T10:00:00+08:00"
  }
}
```

---

## 3. 接口清单

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/agent` | 创建机器人 |
| GET | `/agent/list` | 列表（offset 分页） |
| GET | `/agent/:id` | 详情 |
| PUT | `/agent/:id` | 部分更新 |
| DELETE | `/agent/:id` | 软删（停用） |
| POST | `/agent/:id/reply/:postId` | 手动触发回复（mode=3） |

### 3.1 创建机器人

`POST /agent`

**请求体**（全部字段同上层语义；`api_key` 明文提交，仅 HTTPS 环境使用）：

```json
{
  "name": "小吧机器人",
  "avatar_url": "https://cdn.qubar.site/avatar/bot.png",
  "api_protocol": "openai",
  "base_url": "",
  "api_key": "sk-xxxxx（可省略）",
  "model": "gpt-4o-mini",
  "llm_params": { "temperature": 0.7, "max_tokens": 1024 },
  "system_prompt": "你是兴趣社区的吧务助手，回复要简短友好。",
  "filter_prompt": "只回复编程相关问题",
  "trigger_mode": 2,
  "trigger_keywords": ["怎么加入", "求助"],
  "max_replies_per_hour": 30,
  "min_interval_sec": 60
}
```

**默认值**（字段不传时）：`trigger_mode=1`、`max_replies_per_hour=30`、`min_interval_sec=60`、`status=1`、`llm_params={}`、`trigger_keywords=[]`、`filter_prompt=""`（不判定）、`auto_config` 为空（不自动回复）。创建时也可带 `auto_config`（§2.5）。

**成功**：HTTP 200，`data` 为完整 AgentVO（注意本项目创建统一回 200/`Created successfully`，非 201）。

**注意**：
- `trigger_mode=2` 时 `trigger_keywords` 必填非空，否则 400。
- `api_key` 允许为空串（如自部署免鉴权网关）。
- `status` 不传默认启用；显式传 `0` 即创建即停用。
- 创建成功即自动创建 role=2 机器人系统用户（`linked_user_id`），前端无需也不应传该字段。

### 3.2 列表

`GET /agent/list?page=1&size=20&keyword=小吧`

- `page` 默认 1；`size` 默认 20，上限 100（越界回落 20）。
- `keyword` 可选，按机器人 `name` 模糊匹配（ILIKE，大小写不敏感，两端空格忽略）；不传或为空 = 全量。
- 排序固定 `create_time` 倒序。
- `total` 为**过滤后**的总数，直接用于分页组件。

**响应**（分页信封）：

```json
{
  "code": 200,
  "message": "Success",
  "data": [ { ...AgentVO }, { ...AgentVO } ],
  "total": 2,
  "page": 1,
  "per_page": 20
}
```

### 3.3 详情

`GET /agent/:id`

路径参数为机器人 UUID。不存在/已删除返回 404（`Agent not found`）。

### 3.4 更新（部分更新）

`PUT /agent/:id`

**只传要改的字段**，未传字段保持原值。例——只换 key 和停用：

```json
{ "api_key": "sk-new-key", "status": 0 }
```

可更新字段：`name`、`avatar_url`、`api_protocol`、`base_url`、`api_key`、`model`、`llm_params`、`system_prompt`、`filter_prompt`、`trigger_mode`、`trigger_keywords`、`max_replies_per_hour`、`min_interval_sec`、`status`、`auto_config`。

**注意**：
- `api_key` 传**空串 = 清除 key**（`has_api_key` 变 false）；要「保持不变」就不传该字段。
- `filter_prompt` 传**空串 = 关闭判定**（回到命中即回复）；不传 = 保持原条件。
- `llm_params` / `trigger_keywords` 是**整体替换**语义（传了就覆盖全量），不是合并。
- `auto_config.auto_reply` 和 `auto_config.auto_post` 传入时整体替换对应子对象。`auto_config.reply_tools` 按字段原子合并，未传字段保留原值，三个子对象互不影响。
- `trigger_mode` 改为 2 时，同请求需带非空 `trigger_keywords`（或已存关键词非空）。
- 空请求体（无任何可更新字段）返回 400（`at least one field to update`）。
- `name` 改名会做唯一性检查，撞名返回 409。

### 3.5 删除

`DELETE /agent/:id`

软删：`deleted=1` 且自动停用。成功响应 `data` 为空。

**不可恢复**（无恢复接口）；其关联机器人账号与历史回复保留。

### 3.6 手动触发回复

`POST /agent/:id/reply/:postId`

管理员手动触发机器人在指定帖子下发表一条 AI 回复（顶层评论）。**同步执行**（含 LLM 调用，耗时可达数十秒），成功返回生成的评论 ID：

```json
{ "code": 200, "message": "回复成功", "data": "<comment-uuid>" }
```

**前置条件**（不满足返回对应错误，且**不产生回复日志**）：
- 机器人存在且启用（`status=1`），否则 400/404；
- 机器人 `trigger_mode=3`（手动模式），否则 400 `agent is not in manual trigger mode`；
- 帖子已发布且未锁定，否则 400 `post not replyable (not published or locked)`；
- 限频未超（最近 1h 日志行数 / 最小间隔，**失败也算额度**，分类器跳过 status=2 不算），否则 429。

**调用失败**（LLM 报错/空回复/评论落库失败）：返回 503，`message` 含失败原因摘要；失败日志行已照常落库（`status=0`）。

**评论触发说明**。公开评论按已落库的点名顺序、被直接追问者、关键词匹配顺序选择一名启用且在范围内的机器人，异步回复挂在触发评论楼层内。点名与直接追问不依赖模式或关键词。仅关键词匹配要求 mode=2 和 `trigger_keywords` 命中（不区分大小写子串）。配置了 `filter_prompt` 的关键词机器人会先经 LLM 判定，拒绝时仅记录 `status=2` 和固定分类，不占限频配额。触发失败静默，仅日志表可查。机器人自己的评论不会触发（防回环）。

---

## 4. 错误码速查

| HTTP | message | 场景 | 前端处理建议 |
|---|---|---|---|
| 400 | `agent name must be 1-50 chars` | 名称为空/超长 | 表单校验 |
| 400 | `api_protocol must be openai/anthropic` | 协议不在白名单 | 用下拉框 |
| 400 | `model must be 1-100 chars` | 模型名为空/超长 | 表单校验 |
| 400 | `trigger_mode must be 1/2/3; mode 2 requires keywords` | 模式非法 / mode=2 无关键词 | 联动显隐关键词输入 |
| 400 | `llm_params has invalid key/value` | 参数键不在白名单 / 值非数字 | 固定表单字段 |
| 400 | `rate limit values must be >= 0` | 限频字段为负 | 数字输入框 min=0 |
| 400 | `status must be 0 or 1` | status 非法 | 开关组件 |
| 400 | `filter_prompt must be <= 2000 chars` | 判定条件超长 | textarea 计数限制 |
| 400 | `auto_config.auto_reply is invalid: ...` | 自动回复配置非法（目标非 post/comment 或重复、数值为负 / 超上限、开启时缺目标 / 窗口 / 门槛） | 按 §2.5 做表单联动校验 |
| 400 | `auto_config.auto_post is invalid: ...` | 自动发帖配置非法（关键词超量 / 超长、活跃时段格式错、`require_review=true`、开启时间隔 / 每日上限越界） | 按 §2.6 做表单联动校验 |
| 400 | `auto_config.auto_post is only available for global agents` | 圈内机器人接口传了 `auto_post` | 圈内机器人表单不展示该分组 |
| 400 | `Invalid request body` | JSON 类型不匹配（如 `enabled` 传字符串） | 按字段类型提交 |
| 400 | `at least one field to update` | PUT 空更新 | 提交前检查 |
| 400 | `Invalid agent id` | 路径 :id 非 UUID | 不会出现，防御 |
| 401 | `Token not found` / `Invalid or expired token` | 未登录/token 过期 | 走全局 401 拦截 |
| 403 | `Admin role required` | 登录但非管理员 | 提示无权限 |
| 404 | `Agent not found` | 不存在/已删除 | 返回列表页 |
| 409 | `Agent name already exists` | 名称重复（创建/改名） | 表单报错提示换名 |
| 503 | `Data key not configured` | 后端未配 `security.data_key` 且提交了 api_key | 后端配置问题，联系后端 |

未知错误统一 500（`Internal server error`）。

---

## 5. 对接注意事项汇总

1. **key 安全**：明文 key 只在 POST/PUT 请求体出现一次；编辑页回显用 `api_key_masked` + `has_api_key`，「换 key」用独立输入框，不回填旧值。
2. **掩码含义**：`sk-****z789` = 前 3 + `****` + 后 4；key 长度 ≤8 时显示 `****`。掩码只用于人工辨认，不可用于任何提交。
3. **列表搜索**：`GET /agent/list` 支持 `keyword` 按 `name` 模糊过滤（服务端 ILIKE，`total` 为过滤后总数）；也可继续本地过滤。
4. **`linked_user_id` 只读**：机器人账号由后端生成（role=2，username/email 由 uuidv7+时间戳生成，明显非真人），前端仅展示。
5. **status 语义**：停用（0）后机器人不再参与任何回复触发（关键词/手动均拒绝，自动回复扫描也跳过）。
6. **触发/限频字段已生效**：mode=2 匹配**评论内容**（不是帖子）；mode=3 走 `POST /agent/:id/reply/:postId`；mode=1（全部新帖）暂不生效。同一帖子可被同一机器人多次回复（不设防重），限频按回复日志行统计（含失败、排除分类器跳过 status=2）。
7. **时间字段**：RFC3339 带时区（+08:00），直接 `new Date()` 解析即可。
8. **并发编辑**：无版本控制，后写覆盖；管理后台单人使用场景可接受。
