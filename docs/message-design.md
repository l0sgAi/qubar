# 私信（message）设计：会话与消息核心

> 目标：新增 `pkg/domains/message`，落地一对一私信的数据模型、发送、会话列表、消息历史、标记已读与删除会话（issue #238，总览 #30 的第 1 步）；
> 补充按对方用户 ID 查会话（issue #246，见第九节）、未关注发送限制（issue #239，见第十节）、私信未读总数与 SSE 实时推送（issue #241，见第十一节）、发送幂等 client_msg_id（issue #248，见第十二节）、
> 发送频率限制与内容安全（issue #242，见第十三节）、私信权限设置（issue #240，见第十四节）。
> 后续步骤建在这一步之上：群聊（#31）。
>
> 基线：此前没有用户间私信。表结构见 `migrations/20261111134129_add_private_message.up.sql`，字段说明见 [pgsql-ddl/message.md](pgsql-ddl/message.md)，
> 前端对接见 [api/message-api.md](api/message-api.md)。

---

## 一、业务规则（2026-11-11 维护者确认）

| 项 | 规则 |
|---|---|
| 消息类型 | 只有文本（`msg_type=1`）；图片 / 文件、撤回、引用回复、搜索、拉黑不在本期 |
| 正文 | 1–2000 个字符（按 Unicode 字符计，与 PG `varchar` 计数一致；**issue 原文 1000，维护者 2026-11-11 决策改为 2000**）；入库前过 `utils.SanitizeForPg`，清洗后不能为空或只有空白；正文按原样保存，不去首尾空白 |
| 接收方 | 状态正常的普通用户。不能发给自己；不存在 / 已禁用 / 已删除返回 404 |
| 未关注发送限制（#239） | 对方**没关注我**、也**没在会话里发过消息**时，我在该会话累计最多发 5 条，第 6 条 403 `dm limit reached`；对方关注我立即解除，对方回复过一次永久解除。固定 5 条，不可配置。细则见第十节 |
| 私信权限设置（#240） | 接收方设置谁可以给自己发私信：所有人（默认）/ 仅我关注的人 / 仅互相关注 / 关闭；**已有会话同样受约束，对方回复过也不豁免**；先看权限再看 5 条限制。细则见第十四节 |
| 发送频率（#242） | 按发送者计：每分钟 20 条、每天 500 条、每天最多主动开启 20 个新会话（配置 `message.send_rate`，`<=0` 兜底这些默认值），超限 429；正文含外链放行（维护者 2026-11-11 确认）。细则见第十三节 |
| 发送方 | 账号已禁用 / 已删除时不能发送（登录态只校验 token，发送时再查账号状态），403。细则见第十三节 |
| 发送幂等（#248） | 发送可带客户端生成的 `client_msg_id`（可选，1–64 位 `[A-Za-z0-9_-]`）；同一发送人同一取值只落一条，重试返回第一次的那条消息（正文不同也忽略新正文），不改任何计数、不推送。细则见第十二节 |
| AI 机器人账号 | **不能收私信**（维护者 2026-11-11 决策）：发给机器人账号（`users.role=2`，全局 / 圈内）按「不可发送」处理，返回 403 |
| 会话 | 首次发送自动建会话；两人之间只有一个单聊会话（`(user_low, user_high)` 唯一），并发首发不会产生两个 |
| 会话列表 | 对方简要信息、最后一条消息摘要（前 100 个字符）与时间、我的未读数；按最后消息时间倒序，keyset 游标分页 |
| 按对方查会话（#246） | 按对方用户 ID 返回我与他的单聊会话，字段同会话列表单项；没有会话返回 `conversation: null`，不建会话；只读。细则见第九节 |
| 消息历史 | 按会话向上翻旧消息，keyset 游标分页；只有会话双方可读，其他人 404（不区分「会话不存在」与「不是成员」） |
| 标记已读 | 把会话内我的未读清零，最后已读位置前移到当前最新消息 |
| 删除会话 | **只对自己隐藏**；对方（或自己）再发消息时会话重新出现，**只显示删除之后的消息**（维护者 2026-11-11 决策，按「成员行记录隐藏截止位置」实现）；对方不受影响 |
| 对方被禁用 / 删除 | 会话与历史保留，会话列表里 `peer` 为 `null`（`peer_id` 仍在）；不能再给对方发消息 |

「接收方能否收私信」的判定与 `UserService.GetByID` 一致：message 域声明端口 `application.RecipientChecker`，由
`pkg/composition/message_bridges.go` 的 `messageRecipientChecker` 用 `UserService.GetByID` 桥接（缓存优先），`role=2` 判为机器人；
会话列表的对方信息由 `messageUserBriefReader` 经 `UserFacade.GetBriefs` 批量回填（同 notice 列表的 actor 回填），不 import user 域。

## 二、分层与文件布局

```
pkg/domains/message/
  domain/message.go                 实体 Conversation / ConversationMember / Message、类型常量、OrderPair
  domain/repository.go              端口 Repository、ConversationEntry、哨兵错误
  application/service.go            MessageService（由小接口组合）、RecipientChecker / UserBriefReader 端口、常量
  application/send.go               SendService：Send（校验 + 清洗 + 接收方判定 + 未关注发送限制）
  application/send_limit.go         未关注发送限制（#239）：UnfollowedSendLimit、FollowChecker 端口、SendVO
  application/permission.go         私信权限设置（#240）：DMPermission、DMPermissionReader 端口、checkDMPermission、can_send（sendPermission）
  application/send_idempotent.go    发送幂等（#248）：MaxClientMsgIDLen、client_msg_id 校验
  application/conversation.go       ConversationService：会话列表（对方信息回填）/ 按对方查会话（#246）/ 标记已读 / 删除会话；
                                    列表项组装 toConversationItemVO 两处共用
  application/history.go            HistoryService：消息历史
  application/cursor.go             两种列表共用的 keyset 游标（带作用域校验）
  infrastructure/message_repo_pg.go Repository 的 PG 实现
  interfaces/http/handler.go        Handler + 请求 DTO + 错误映射
  interfaces/http/routes.go         路由（全部需登录）
pkg/composition/
  wire_message.go                   构造 + 路由注册
  message_bridges.go                user → message 桥接（接收方状态、对方简要信息、私信权限设置 #240）；follow → message 桥接（关注关系，#239）
```

## 三、数据模型

三张表，全部 `-- cdc: none`（只在 PG 内读写，不进 ES）。

| 表 | 作用 | 唯一键 / 索引 |
|---|---|---|
| `conversation` | 会话。`type` 1=单聊 / 2=群聊（#31 预留）；单聊用 `user_low` / `user_high`（双方 UUID 按字节序排好）定位 | `uk_conversation_pair (user_low, user_high)`（群聊两列为 NULL，NULL 互不相等，不受约束） |
| `conversation_member` | 每个会话每个成员一行：最新消息位置、已读位置、未读数、隐藏截止位置、发送统计 | `uk_conversation_member (conversation_id, user_id)`；`idx_conversation_member_list (user_id, last_message_id DESC) WHERE deleted = 0` |
| `message` | 消息，只追加 | `idx_message_conversation (conversation_id, id DESC) WHERE deleted = 0`；`uk_message_sender_client_msg (sender_id, client_msg_id) WHERE client_msg_id IS NOT NULL`（#248 发送幂等） |

**位置一律用消息 ID 表示**：消息主键是 UUIDv7，时间序 = 字节序 = PG `uuid` 比较序，所以「最新消息」「已读到哪」「从哪开始隐藏」都存消息 ID，
比较即先后，不需要再冗余时间列；会话列表的排序键就是成员行的 `last_message_id`（单列唯一，keyset 不需要复合键）。

**最后一条消息不冗余正文**：成员行只存 `last_message_id`，会话列表一次查询按主键 JOIN `message` 取摘要（`left(content, 100)`）和 JOIN `conversation` 取类型，
没有 N+1，也不用在发送时多写一份正文。

## 四、数据流

```
POST /message/send
  handler ─ 校验 receiver_id ─▶ Send
    ├─ 自己？→ 400
    ├─ SanitizeForPg → 空 / 只有空白 → 400；> 2000 字符 → 400
    ├─ client_msg_id（可选，#248）：> 64 位或含 [A-Za-z0-9_-] 以外的字符 → 400；空串 = 不提供
    ├─ RecipientChecker（UserService.GetByID）→ 不存在/禁用/删除 404；role=2 → 403
    ├─ checkSender（#242）→ 禁用 / 删除 403；checkDMPermission（#240）→ 拒绝且未命中重放 403
    ├─ FollowChecker（FollowService.GetRelations）：对方关注了我 → limit=0（不限制），否则 limit=5（#239）
    ├─ acquireSendRate（#242）：超限且未命中重放 → 429；发送后按事务结果结算，详见 13.4
    └─ Repository.SendDirect(limit, client_msg_id)（一个事务）
         1. INSERT conversation … ON CONFLICT (user_low, user_high) DO UPDATE SET update_time … RETURNING id
            └─ 冲突时也返回已有 ID，并锁住会话行：同一会话的发送串行
         1''. 带 client_msg_id（#248）：锁后按 (sender_id, client_msg_id) 查原消息 → 命中即回滚并返回（Replayed，不查 5 条限制）
         1'. limit > 0：锁后读 我的 sent_count、对方成员行 first_sent_time
             └─ 对方发过消息 → 不限制；sent_count ≥ limit → 403 dm limit reached（回滚）；否则剩余 = limit − sent_count − 1
         2. 在锁内生成消息 ID（NewID）→ INSERT message
            └─ 带 client_msg_id 时 ON CONFLICT (sender_id, client_msg_id) DO NOTHING；冲突 → 查回原消息，回滚并返回（Replayed，跳过 3、4）
         3. 发送方成员行 upsert：last_message_id 前移、sent_count+1、first_sent_time 首次写入，按旧 last_message_id 判断是否为首条消息
         4. 接收方成员行 upsert：last_message_id 前移、unread_count+1
         （删除过会话的成员：cleared_message_id 不动，新消息 ID 大于它 → 会话自然重现）

GET /message/conversations
  conversation_member m（idx_conversation_member_list）
    WHERE m.user_id = 我 AND m.last_message_id > COALESCE(m.cleared_message_id, -∞) [AND m.last_message_id < 游标]
    JOIN message ON id = m.last_message_id、JOIN conversation
    ORDER BY m.last_message_id DESC LIMIT size+1
  → UserFacade.GetBriefs(对方 ID) 回填 peer

GET /message/conversations/with/:user_id（#246，只读）
  自己？→ 400
  conversation c（uk_conversation_pair：OrderPair(我, 对方)）JOIN 我的成员行（uk_conversation_member，m.last_message_id IS NOT NULL）
    LEFT JOIN message ON id = m.last_message_id AND m.last_message_id > COALESCE(m.cleared_message_id, -∞)
  ─ 没有行 → conversation: null
  → UserFacade.GetBriefs([对方 ID]) 回填 peer → toConversationItemVO（与会话列表同一个函数）

GET /message/conversations/:id/messages
  GetMember(会话, 我) ─ 不是成员 → 404
  message（idx_message_conversation）WHERE conversation_id = ? [AND id > cleared] [AND id < 游标] ORDER BY id DESC LIMIT size+1

POST /message/conversations/:id/read     UPDATE 成员行 SET last_read = last_message_id, unread = 0
DELETE /message/conversations/:id        UPDATE 成员行 SET cleared = last_read = last_message_id, unread = 0
```

## 五、游标

两种列表共用一种游标：URL 安全的 base64(JSON)，对前端不透明。

```json
{"v":1,"list":"messages","scope_id":"<会话ID 或 当前用户ID>","id":"<上一页最后一条消息ID>"}
```

`list` + `scope_id` 是游标所属的列表：解析时必须与本次请求一致（会话列表的作用域是当前用户，消息历史的作用域是会话），
否则 400（做法同关注列表游标）。`has_more=false` 时 `next_cursor` 为空串。页大小不传或 ≤0 取 20，超过 50 按 50。

## 六、一致性 / 边界 / 风险

| 场景 | 处理 |
|---|---|
| 并发首发（双方同时发第一条） | 会话 upsert 在唯一索引上串行，只建一个会话；集成测试 `TestSend_ConcurrentFirstSendCreatesOneConversation` 覆盖 |
| 同一会话并发发送的消息顺序 | 会话行锁内生成消息 ID，ID 顺序与提交顺序一致，消息历史按 ID 翻页不会漏掉「晚提交、ID 更小」的消息；`last_message_id` 用 `GREATEST` 前移，多实例时钟偏差下也不回退 |
| 死锁 | 所有写同一会话两条成员行的事务都先锁会话行，串行执行；已读 / 删除是单行 UPDATE |
| 未读与已读位置 | 已读 / 删除是一条 UPDATE，取成员行当前的 `last_message_id`，与并发发送在行锁上串行，未读数与已读位置不会错开 |
| 会话列表翻页时有新消息 | 会话被顶到最前（在游标之前），本轮翻页不会再出现；下拉刷新即可看到（常规 IM 行为）。静态数据下分页无重复无遗漏（集成测试覆盖） |
| 删除后再删除 | 幂等：截止位置等于当前最新消息 |
| 删除方自己再发消息 | 会话同样重现，只显示截止位置之后的消息（包括刚发的这条） |
| 发送方自己的未读 | 发送不改发送方的未读数 / 已读位置（不默认「回复即已读」），由客户端打开会话时调标记已读 |
| 对方被禁用 / 删除 | 会话保留，`peer=null`；再发送 404 |
| 机器人账号 | 403；已有会话不受影响（当前不可能产生） |
| 同一 client_msg_id 并发重复发送（#248） | 发往同一会话时被会话行锁串行，后到者锁后查到原消息；锁覆盖不到的情况（同键发往不同接收方）由唯一索引 + `ON CONFLICT DO NOTHING` 兜底并查回原消息，不会 500；集成测试 `TestIdempotent_ConcurrentSameKey`、`TestIdempotent_KeyScopeAndCrossReceiver` 覆盖 |
| 未关注发送限制的并发（#239） | 判断与 `sent_count+1` 都在会话行锁内，同一会话的发送串行，并发发送不会突破 5 条；集成测试 `TestSendLimit_ConcurrentSendsNeverExceedLimit`、`TestMessageSendLimit_ConcurrentSendsNeverExceedLimit` 覆盖 |

## 七、给后续 issue 预留的位置

| issue | 预留 |
|---|---|
| #239 未关注发送限制 | **已实现**，见第十节 |
| #240 私信权限设置 | **已实现**，见第十四节 |
| #241 未读总数与实时推送 | **已实现，见第十一节** |
| #242 频率限制与内容安全 | **已实现，见第十三节** |
| #31 群聊 | `conversation.type=2`、`user_low/high` 为 NULL；`conversation_member.peer_id` 为 NULL、`deleted` 表示退出群聊；成员行的已读 / 未读 / 隐藏机制直接复用 |

## 八、范围外 / 未做

- 未读总数与实时推送（#241）见第十一节。AI 内容审核、举报私信、拉黑（#242 范围外）。
- 图片 / 文件消息、撤回、引用回复、消息搜索、拉黑、群聊（#31）。
- 进入会话时自动创建空会话（会话仍只在首次发送时创建，#246 范围外）。
- 「能否给对方发私信」（`can_send` / `cannot_send_reason`）由 #240 加到 #246 的接口里（第十四节）；进入会话前预先展示「还能发几条」
  （剩余条数）仍不返回，只在发送响应的 `remaining_count` 里。
- 拉黑 / 屏蔽某个用户、陌生人消息折叠（「消息请求」收件箱）：#240 范围外。

## 九、按对方用户 ID 查会话（#246）

> 前端从用户主页点「私信」进入会话页时，需要与该用户的 `conversation_id` 才能拉消息历史。维护者 2026-11-11 决定另开 #246 跟进。

`GET /message/conversations/with/:user_id`（需登录），响应 `data` 为 `{"conversation": <会话列表单项> | null}`。

| 场景 | 行为 |
|---|---|
| 有会话 | `conversation` 为会话列表单项（`conversation_id` / `type` / `peer_id` / `peer` / `last_message` / `unread_count`），由与会话列表相同的 `toConversationItemVO` 组装，口径一致 |
| 两人之间没有会话 | 200，`conversation: null`；**不建会话**（会话仍只在首次发送时创建） |
| `user_id` 是自己 | 400 `Cannot have a conversation with yourself`（`domain.ErrConversationWithSelf`） |
| `user_id` 不是合法 UUID | 400 `Invalid user id` |
| **对方用户不存在 / 已禁用 / 已删除 / 是机器人** | **不校验对方状态，只看会话是否存在**：没有会话时 `conversation: null`；已有会话（对方后来被禁用 / 删除）时照常返回会话，`peer` 为 `null`、`peer_id` 仍在。理由：与 #238 会话列表口径一致（会话与历史保留，`peer=null`），查询不额外读用户状态；能否发送由 `POST /message/send` 判定（不存在 / 禁用 / 删除 404、机器人 403），前端按主页信息决定是否显示「私信」按钮 |
| **我删除过该会话（隐藏中），之后没有新消息** | 返回会话（`conversation_id`、`type`、`peer_id`、`peer` 照常），**`last_message` 为 `null`**、`unread_count` 为 `0`（删除时已清零）。理由：删除之前的消息对我不可见（与 #238 的隐藏截止位置 `cleared_message_id` 一致），摘要也不能暴露；用这个 `conversation_id` 拉历史只返回删除之后的消息（此时为空）。会话列表里仍然看不到它 |
| 我删除过、之后又有新消息 | 与会话列表单项完全相同（会话已重新出现在列表里） |

- **只读**：一条 SELECT，不改未读数、已读位置、隐藏截止位置（集成测试比对查询前后成员行 `update_time`）。
- `last_message` 在会话列表里一定非 `null`（列表只含有可见消息的会话）；字段类型从对象改为可空对象，对列表的 JSON 没有影响。
- 查询：`conversation` 按 `(user_low, user_high)` 命中 `uk_conversation_pair`，成员行按 `uk_conversation_member`，最后一条消息按主键；不需要新索引或迁移。
- 群聊（#31）不走本接口。

## 十、未关注发送限制（#239）

> 防骚扰：对方没关注我、也没回复过我时，我在这个会话里最多发 5 条。维护者 2026-11-11 决策：**对方关注我，或对方在会话里回复过我**，都解除限制；
> 回复过一次后永久解除；固定 5 条，不做成配置（`application.UnfollowedSendLimit`）。不需要迁移：用 #238 预留的成员行字段。

| 场景 | 行为 |
|---|---|
| 对方没关注我，且对方从未在该会话发过消息 | 我在该会话累计最多 5 条；第 6 条 403 `dm limit reached`（`domain.ErrSendLimitReached`），不写消息、不改任何计数 |
| 对方关注了我 | 立即解除（每次发送实时查关注关系，不缓存） |
| 对方在会话里发过消息（对方成员行 `first_sent_time` 非 NULL） | 永久解除：之后对方取关、删除会话都不再限制 |
| 对方取关我，且从未回复 | 恢复限制，按我在该会话的**累计**已发条数（`sent_count`，包括关注期间发的）计算；已满 5 条则直接拒绝 |
| 对方先给我发消息 | 我天然不受限制（对方发过消息）；对方在我回复前同样受 5 条限制 |
| 我关注了对方 | 不影响（看的是对方是否关注我） |
| 删除会话（隐藏） | 不影响 `sent_count` 与 `first_sent_time` |

**判断时机与并发**：关注关系在应用层查（`FollowChecker`，桥接 `FollowService.GetRelations`，直接读关系行），决定传给仓储的 `limit`
（关注了 → 0 不限制，否则 5）；「对方是否回复过」和「我已发几条」在 `SendDirect` 事务里**锁住会话行之后**读（`sqlSendLimitState`），
判断与 `sent_count+1` 在同一把锁内，同一会话的并发发送串行，不会突破 5 条。关注关系在事务外读：发送与关注 / 取关并发时，结果按其中任一先后顺序都合理，不需要加锁。

**发送响应**：`POST /message/send` 的 `data` 在原有消息字段（平铺，与 #238 一致）之外新增 `remaining_count`：

- 限制生效时：本条发出后还能再发的条数（`4, 3, 2, 1, 0`；`0` 表示下一条会被拒绝）；
- 不受限制（对方关注了我，或对方回复过）时：`null`。

旧客户端忽略该字段即可，不受影响。被拒时 HTTP 403，`message` 固定为 `dm limit reached`，前端据此展示「对方关注你或回复后可继续发送」
（与机器人账号的 403 `This user cannot receive private messages` 通过 `message` 区分）。

**与 #240 叠加**：#240 的私信权限设置在本限制之前判定（先看权限，再看 5 条），建议放在 `Send` 里 `RecipientChecker` 之后、`sendLimitFor` 之前。

## 十一、私信未读总数与实时推送（#241）

> 维护者 2026-11-11 决策：实时推送复用 `/notice/stream`（SSE），不引入 WebSocket；新消息到达时同时推摘要（发送人、会话 ID、摘要），
> 多端与断线重连后以拉取为准。推送通道侧的设计见 [design/sse-notification-design.md](design/sse-notification-design.md) 第八节，
> 前端对接见 [api/message-api.md](api/message-api.md) §2.6、§3 与 [notice-stream-frontend-api.md](notice-stream-frontend-api.md)。

### 11.1 未读总数

- 口径：`SUM(conversation_member.unread_count) WHERE user_id = 我 AND deleted = 0`（`Repository.SumUnread`，走 `idx_conversation_member_list` 前缀）。
  删除（隐藏）会话时未读已清零，对方再发消息时会话重现、未读照常累加，所以不需要再按隐藏截止位置过滤；与会话列表各项 `unread_count` 之和一致。
- 接口：`GET /message/unread-count`（需登录）→ `{"unread_count": N}`；`MessageService.GetUnreadTotal` 同时是 SSE `dm-unread` 通道的读取器（同源同值）。

### 11.2 Redis 缓存

| key | 类型 | TTL | 写 | 读 |
|---|---|---|---|---|
| `message:unread:{user_id}`（`redispkg.GetMessageUnreadKey`，`keys_message.go`） | String（整数） | 24h（`MessageUnreadTTL`，回填时设置；INCRBY 不续期） | 发送提交后对**接收方** `INCRBY 1`，**仅 key 存在时**（Lua）；标记已读 / 删除会话成功后 `DEL` | 命中直接返回；miss / 脏值 → DB `SUM` → `SET` 回填 |

- 发送不能用普通 `INCRBY`：key 不存在时会从 0 起算，少计已有未读。自增失败时删 key，让下一次读回源。
- 已读 / 删除用 `DEL` 而不是扣减：一条 UPDATE 清掉的条数不确定；删了下一次读按 DB 重算，顺带校正之前的漂移。
- 已知竞态（软信号，接受）：读 miss 回源与并发写交错时，回填值可能少 / 多一次写的影响，直到下一次已读 / 删除（`DEL`）或 TTL 到期。
  缓存读失败降级查 DB；DB 失败返回 500。

### 11.3 推送

写路径都在 #238 的事务 / 单条 UPDATE **提交之后**调用，尽力而为（失败只记日志，不影响接口结果）：

| 写路径 | 缓存 | 推送（`application.UnreadNotifier`） |
|---|---|---|
| `Send` | 接收方 `IncrIfExists(+1)` | `UnreadChanged(接收方)`（→ `dm-unread`）+ `NewMessage(接收方, 摘要)`（→ `dm-message`） |
| `MarkRead` | 我 `Invalidate` | `UnreadChanged(我)` |
| `DeleteConversation` | 我 `Invalidate` | `UnreadChanged(我)` |

- `UnreadNotifier` 由 composition 的 `messageStreamNotifier` 桥接到 notice 的 `StreamHub`（进程内，非阻塞），message 域不 import notice；
  `notice_stream.enabled=false` 时 `/notice/stream` 路由不注册，hub 仍然装配但没有连接，推送都是空操作；`GET /message/unread-count` 不受影响。
- 摘要 `NewMessageEvent`：`id / conversation_id / sender_id / sender / msg_type / content / truncated / create_time`。
  `content` 截取前 `PushPreviewChars = 100` 个字符（同会话列表摘要），超出时 `truncated=true`；`sender` 经 `UserBriefReader` 读取，失败为 `null`。
  只推给接收方；发送方自己的未读不变，不推。

### 11.4 文件

| 文件 | 内容 |
|---|---|
| `domain/unread.go` | 端口 `UnreadCache` |
| `domain/repository.go` | `Repository.SumUnread` |
| `application/unread.go` | `UnreadService`（`GetUnreadTotal` / setter）、`UnreadNotifier`、`NewMessageEvent`、提交后钩子 |
| `application/send.go`、`conversation.go` | 写路径提交后调钩子（各一处追加） |
| `infrastructure/unread_cache_redis.go`、`message_repo_pg.go` | Redis 缓存、`SumUnread` |
| `interfaces/http/handler.go`、`routes.go` | `GET /message/unread-count` |
| `pkg/composition/wire_message.go`、`message_bridges.go` | 注入缓存；`wireMessageStream`、`messageStreamNotifier` |

## 十二、发送幂等 client_msg_id（#248）

> 弱网下客户端超时重试会把同一条消息发两次、对方看到两条。维护者 2026-11-11 决定另开 #248，在前端接入发送接口前补上：
> 发送带可选的客户端幂等键，同一发送人同一键只落一条。迁移 `migrations/20261111193813_add_message_client_msg_id.up.sql`。

**请求字段**：`POST /message/send` 新增可选 `client_msg_id`（string）。

| 项 | 规则 |
|---|---|
| 取值 | 客户端为每条**新**消息生成一次（建议 UUID），超时 / 失败重试时**原样带上**；同一个键不要用于另一条消息 |
| 长度 / 字符集 | 1–64 个字符（`application.MaxClientMsgIDLen`，列宽 `varchar(64)`），只允许 `[A-Za-z0-9_-]`（UUID、ULID 都满足）；超长或含其他字符 400 `invalid client_msg_id: …`（`domain.ErrInvalidClientMsgID`）。白名单全是 ASCII，不需要 `SanitizeForPg`；原样比较，不做大小写归一 |
| 不传 / 空串 | 不启用幂等，行为与 #238 / #239 完全一致（列为 NULL，不受唯一索引约束） |
| 作用域 | **按发送人**：`(sender_id, client_msg_id)` 唯一（部分唯一索引 `uk_message_sender_client_msg … WHERE client_msg_id IS NOT NULL`）。不同用户用同一个键互不影响 |

**重放语义**（维护者 2026-11-11 确认）：同一发送人再次用同一个键请求时——

| 项 | 行为 |
|---|---|
| 响应 | 200，**第一次创建的那条消息**，结构与正常发送相同（`id` / `conversation_id` / `content` / `create_time` 都是原值）；响应里不标记是否重放（前端不需要区分） |
| 正文不同 | 仍返回原消息，**忽略新正文** |
| 接收方不同（客户端误用同一个键） | 同样按「同一发送人同一键」返回原消息（`conversation_id` 是原会话），不在新会话里落消息。判断只看 `(sender_id, client_msg_id)`，与唯一索引一致 |
| 写入 | 不插入会话、成员或消息，不改会话的 `update_time`，不累加对方 `unread_count`、我的 `sent_count`；不移动双方 `last_message_id`（会话最后消息） |
| 推送（#241） | 不推送：`SendResult.Replayed=true` 时应用层不调用发送后的钩子（`afterSend`），对方不会再收到 `dm-message` / `dm-unread` |
| #239 5 条限制 | **重放判断在限制之前**：已发满 5 条后用同一个键重试（例如第 5 条超时），返回原消息而不是 403；新键仍 403 |
| `remaining_count` | 按会话**当前**状态重新计算：限制生效时 = `5 − sent_count`（重放的那条已计入 `sent_count`，不再减 1，最小 0）；不受限制（对方关注了我 / 对方回复过）时 `null` |

**`remaining_count` 口径的理由**：发送接口里它的含义是「这条发出后在该会话还能再发几条」。重放的那条已经发出并计入 `sent_count`，
所以「现在还能发几条」= `limit − sent_count`；没有其他消息插进来时与第一次响应的值相同（第 5 条重放仍是 `0`），
期间又发过别的消息或对方关注 / 回复过时反映的是最新状态，前端据此展示的剩余条数不会过期。返回 `null` 会被前端理解为「不受限制」，与实际不符，故不采用。
接收方不同的误用场景按当前请求的这对用户计算。

**判断位置与并发**（`infrastructure/message_repo_pg.go` 的 `SendDirect`）：

1. 会话行 upsert 加锁之后、`checkSendLimit` 之前，`findByClientMsgID` 按 `(sender_id, client_msg_id)` 查（走唯一索引）；命中则按请求双方的当前状态计算剩余条数，**回滚本次发送事务**，撤销会话插入或 `update_time` 更新，再返回原消息（#276）。
2. 未命中：照常检查 5 条限制 → 生成消息 ID → `INSERT … ON CONFLICT (sender_id, client_msg_id) WHERE client_msg_id IS NOT NULL DO NOTHING RETURNING create_time`。
   没有返回行（并发的同键请求先提交了）→ 再按键查回原消息，走同一个重放回滚流程，跳过成员行更新。
3. 同一会话的同键请求被会话行锁串行：后到者拿到锁时前一个已提交，第 1 步（READ COMMITTED，每条语句新快照）就能查到。
   锁覆盖不到的情况只有「同键发往不同接收方」（锁的是不同会话行），由第 2 步唯一索引兜底：`DO NOTHING` 会等冲突事务提交，不报唯一冲突，不会 500。

**应用层**：`SendService.SendWithClientMsgID(ctx, sender, receiver, content, clientMsgID)`；原 `Send` 等于 `clientMsgID=""`，签名不变。
校验顺序：发给自己 → 正文 → `client_msg_id` 格式 → 接收方状态 → 发送方状态 / #240 权限 → 关注关系 → `SendDirect`。重放请求同样要先通过接收方状态判定：
原消息发出后对方被禁用 / 删除，重试得到的是 404，而不是原消息。**#240 私信权限设置的拒绝例外**：原消息发出后对方改了设置（关闭 / 取关），
同一个 `client_msg_id` 重试仍返回原消息（维护者 2026-11-24 确认，**覆盖本节原写法**「关闭了私信后重试得到 403」，见第十四节 14.2）。即重放只绕过权限判定，不绕过接收方状态判定。

**与 #242 频率限制的关系**：应用层在 `SendDirect` 前预占额度，重放退还全部预占。已达频率上限时允许已提交消息的重试，见第十三节 13.4 / 13.5。

**迁移**：`ALTER TABLE domains.message ADD COLUMN client_msg_id varchar(64)`（可空，无默认值，不重写表）+ `CREATE UNIQUE INDEX uk_message_sender_client_msg`。
旧版本应用插入消息时不写该列（NULL），不受索引约束，兼容先迁移后发版。索引**不用** `CONCURRENTLY`：`message` 表随 v0.9.0 首次上线，
与建表迁移同一次发布执行，建索引时是空表，锁瞬时释放；与加列放在同一个文件里同事务执行，失败整体回滚，不会留下 INVALID 索引。

**范围外**：其它接口（标记已读、删除会话）的幂等；每用户同步序号与断线补拉；消息历史 / `dm-message` 推送里不返回 `client_msg_id`（发送方用发送响应匹配本地消息即可）。

## 十三、发送频率限制与内容安全（#242）

> 维护者 2026-11-11 确认：每分钟 20 条、每天 500 条、每天最多主动开启 20 个新会话，做成新配置项（`<=0` 兜底默认值），超限 429；
> 正文包含外链放行。项目没有通用限流中间件（#29 / #217 范围外），参考 auth 验证码频控（[design-rate-limit-otp-hardening.md](design/design-rate-limit-otp-hardening.md)）的 Redis 计数写法。

### 13.1 规则

| 项 | 规则 |
|---|---|
| 发送条数 | 每个发送者每分钟最多 `per_minute` 条、每天最多 `per_day` 条；只统计**发送成功**的消息 |
| 新会话数 | 每个发送者每天最多**主动开启** `new_conversations_per_day` 个新会话：只有**双方之间第一条消息成功写入**才计数。此前已有消息（包括对方先发起、双方已隐藏）不计。用完额度后仍可继续已有对话 |
| 窗口 | 固定窗口，**从窗口内第一次计数起算** 1 分钟 / 24 小时，到期整体清零；不是自然日（不依赖时区） |
| 被拒请求 | 不落库、不计入 #239 的 `sent_count`、不触发 #241 的推送、不占频率额度 |
| 内容校验 | 不变（#238 `normalizeContent`）：`SanitizeForPg` 清洗 → 至少一个非空白字符 → 至多 2000 个字符；正文含外链**放行** |
| 发送方状态 | 发送时用 `RecipientChecker`（与接收方同一判定，`UserService.GetByID`）校验发送方：不存在 / 已禁用 / 已删除 → 403 `ErrSenderUnavailable`；AI 机器人账号不在此拦截（行为不变） |
| 接收方状态 | 不变（#238）：不存在 / 已禁用 / 已删除 404，机器人 403 |

### 13.2 配置（`pkg/conf/conf_message.go`，段名 `message`）

| key | 默认 / 兜底 | 说明 |
|---|---|---|
| `message.send_rate.per_minute` | 20 | 每分钟最多发送条数 |
| `message.send_rate.per_day` | 500 | 每天（24h 窗口）最多发送条数 |
| `message.send_rate.new_conversations_per_day` | 20 | 每天（24h 窗口）最多主动开启的新会话数 |

各项 `<=0` 或缺省时兜底为默认值（`PerMinuteOrDefault` 等），生产 Secret 不加这一段也能跑。每次发送时读 `conf.Config`（composition `messageSendRateLimits`），
配置热更新即时生效；调小上限时已占用的计数不变，超出部分直到窗口到期都会被拒。

### 13.3 Redis key（`pkg/server/storage/redis/keys_message.go`）

| key | 类型 | TTL | 语义 |
|---|---|---|---|
| `message:rate:min:{sender_id}` | String 计数 | 60s，自窗口内第一次计数起算 | 每分钟发送条数 |
| `message:rate:day:{sender_id}` | String 计数 | 24h，同上 | 每天发送条数 |
| `message:rate:newconv:{sender_id}` | String 计数 | 24h，自窗口内第一次预占起算 | 每天主动开启的新会话数 |

Lua（`message_rate_lua.go`）：

- **占用** `acquireMessageSendRateScript`：每分钟计数 ≥ 上限 → 返回 1；每天计数 ≥ 上限 → 返回 2（超限什么都不写）；否则两者各 `INCR`，
  新会话计数 < 上限时也 `INCR` 并返回「已预占」。`INCR` 后 key 没有 TTL（第一次计数或异常残留）才 `PEXPIRE`，**不续期**
  （续期会让持续发送时窗口永不到期，见 otp 设计文档 §2.5）。一次 `EVALSHA` 完成「检查 → 占用」，多实例下并发请求不会突破上限。
- **退还** `releaseMessageSendRateScript`：key 存在且 > 0 才 `DECR`，不改 TTL；窗口已过期时不写，避免 `DECR` 建出 -1 且没有 TTL 的 key。

### 13.4 发送流程

```
Send
 ├─ 发给自己？ → 400
 ├─ normalizeContent（SanitizeForPg / 空白 / 2000 字符）→ 400
 ├─ RecipientChecker(receiver) → 404 / 403（机器人）
 ├─ checkSender：RecipientChecker(sender) 为 NotFound → 403 ErrSenderUnavailable        ← #242
 ├─ checkDMPermission：接收方私信权限设置 → 403（#240，见第十四节；不占频率额度）
 ├─ sendLimitFor：FollowChecker → limit（#239）
 ├─ acquireSendRate                                                                       ← #242
 │    ├─ limiter.Acquire：每分钟 / 每天超限 → 429 ErrSendRateLimited（不占额度）
 │    └─ 新会话名额已用完（未预占）→ repo.GetDirectConversation(sender, receiver)
 │         ├─ 没有首条消息（含只有空会话行或空成员行）→ 退还条数额度，429 ErrNewConversationLimited
 │         └─ 双方已有过消息 → 继续
 ├─ 被频率限制拒绝（上面两种 429）且带 client_msg_id → repo.HasClientMsgID(sender, key)       ← #242 × #248
 │    ├─ 已发过（幂等重放）→ 放行，不占额度，交给 SendDirect 返回原消息
 │    └─ 没发过 / 查询出错 → 429
 ├─ repo.SendDirect（事务：会话 upsert → #248 重放判断 → #239 检查 → 写消息 → 成员行）
 ├─ settleSendRate
 │    ├─ SendDirect 失败（含 #239 的 403）→ 退还条数额度与预占的新会话名额
 │    ├─ res.Replayed = true（#248 重放，事务已回滚）→ 同上，全部退还
 │    └─ 成功但 res.Created = false → 退还预占的新会话名额
 └─ （#241 afterSend：未读缓存 / 推送；重放不触发）
```

**首条消息的判断（#276）**：发送方成员行 upsert 使用 PostgreSQL 18 的 `RETURNING OLD.last_message_id IS NULL`。
第一次插入成员或原先没有消息时返回真，作为 `domain.SendResult.Created`。同一会话的发送由会话行锁串行化，首条消息和双方成员状态在同一个事务内提交。
任一方成功发出首条消息后，双方的 `last_message_id` 就已有值，隐藏会话也保留该标记。旧版本留下的空行在首次实际发送时复用，无须清理或迁移。

**额度结算**：名额尚有余量时先预占，只在成功发出首条消息时保留，不额外查库。名额用完时按 `uk_conversation_pair` 和当前用户的成员行查询，
只有成员的 `last_message_id` 非空才视为已有对话。重放、并发和事务失败回归见 `infrastructure/replay_rate_integration_test.go`。

### 13.5 一致性 / 边界 / 风险

| 场景 | 处理 |
|---|---|
| 多实例 | 计数在 Redis，一次 Lua 原子检查并占用，所有实例共享；集成测试 `TestSendRateLimiter_ConcurrentNeverExceeds`（30 并发、上限 5）覆盖 |
| **Redis 不可用** | **拒绝发送**（`Acquire` 出错 → 返回错误，handler 500 `Failed to process message request`），与 auth 验证码频控一致（`CheckSendRateLimit` 出错直接返回错误）。登录态本身也在 Redis，Redis 不可用时登录接口已不可用，拒绝不会额外降低可用性 |
| 退还失败 | 尽力而为，只记 Warn 日志；代价是该发送者当前窗口少几条额度，窗口到期自愈 |
| 新会话名额边界的并发 | 名额只剩 1 个时，发往已有会话的请求会短暂预占再退还，同时发起的新会话请求可能看到「已用完」而被拒（偏严，不会超发）。只在额度临界、同一发送者并发时出现 |
| 额度用完后的会话查询与新建之间 | 只有查到历史消息标记才放行。删除会话只隐藏历史，保留该标记 |
| 固定窗口边界 | 窗口切换的瞬间最多可连发 2 倍每分钟上限（固定窗口的固有特性）；每天上限兜底 |
| 发送方状态的实时性 | 与接收方同一判定（`UserService.GetByID`，`user:info` 缓存 30 分钟）：在库里禁用 / 删除账号后，缓存过期前仍按旧状态判断。项目目前没有应用内的禁用 / 删除入口（运维直接改库），改库时需同时删除 `user:info:{id}`；登录 token 也不会因禁用失效 |
| 幂等重放（#248 `client_msg_id`） | **不消耗频率配额，也不被频率限制拒绝**（编排会话 2026-11-11 确认口径）：占用配额后 `SendDirect` 返回 `Replayed=true` 时全部退还；已达上限时被拒的请求若带 `client_msg_id`，多一次按 `uk_message_sender_client_msg` 的查询，已发过即放行（不占额度）。只有被拒的请求才多这次查询，正常发送不额外查询。Redis 出错时不放行（仍 500）。边界：同键并发重复且恰好卡在上限时，先到的请求还没提交、后到的被拒请求查不到原消息 → 429（偏严，客户端稍后重试即返回原消息）。集成测试 `TestMessage_ReplayBypassesSendRate` 覆盖 |
| 被 #239 拒绝（403 `dm limit reached`） | `SendDirect` 失败 → 全部退还，不占频率额度 |
| 配置热更新调小上限 | 已有计数不变，超出部分直到窗口到期都被拒 |

### 13.6 错误

| 错误 | HTTP（信封 code） | message |
|---|---|---|
| `domain.ErrSendRateLimited` | 429（208） | `message rate limit exceeded: at most {N} messages per minute` / `... per day` |
| `domain.ErrNewConversationLimited` | 429（208） | `new conversation limit exceeded: at most {N} new conversations per day` |
| `domain.ErrSenderUnavailable` | 403（203） | `Your account cannot send private messages` |

## 十四、私信权限设置（#240）

> 用户设置「谁可以给我发私信」。维护者 2026-11-11 确认：四个选项、存 `user_setting` 新列默认所有人；已有会话同样受约束、对方回复过不豁免；
> 「我能否给对方发私信」放在 `GET /message/conversations/with/:user_id` 的响应里；先看权限再看 #239 的 5 条限制。
> 维护者 2026-11-24 确认：权限检查在 `checkSender` 之后、`sendLimitFor` 之前（不占 #242 频率配额）；#248 幂等重放绕过权限拒绝、返回原消息；
> `can_send` 不反映 #242 频率限制。

### 14.1 选项与存储

`domains.user_setting.dm_permission smallint NOT NULL DEFAULT 0`（迁移 `migrations/20261111194151_add_user_setting_dm_permission.up.sql`，
只加带常量默认值的列，兼容旧版本应用；没有设置行 = 0）。经 `GET / PUT /user/settings` 的 `dm_permission` 读写，非法值 400。

| 值 | 含义（从接收方视角） | 发送方 S 能给接收方 R 发的条件 |
|---|---|---|
| `0` | 所有人（默认） | 总是可以；之后照常走 #239 的 5 条限制 |
| `1` | 仅我关注的人 | R 关注了 S（`IsFollowing(R, S)`） |
| `2` | 仅互相关注 | R 关注了 S **且** S 关注了 R |
| `3` | 关闭 | 不可以 |

未知取值（应用层只写 0–3，理论上不会出现，例如新版本加了选项后回滚）按**关闭**处理。

### 14.2 判断位置与顺序

`application.SendWithClientMsgID`（`Send` 等于不带 `client_msg_id`）：自己 / 正文 / `client_msg_id` 格式校验 →
**接收方状态**（`checkRecipient`：404 / 机器人 403）→ **发送方状态**（`checkSender`，#242）→ **私信权限**（`checkDMPermission`）→
**5 条限制**（`sendLimitFor`）→ **频率配额**（`acquireSendRate`，#242）→ `SendDirect`（事务内 #248 重放判断 → #239 `checkSendLimit` → 写入）。
权限拒绝时直接返回：不再查 5 条限制（「关闭」时连关注关系都不查），**不占用频率配额**（在 `acquireSendRate` 之前），不写库、不推送。

**幂等重放（#248）绕过权限拒绝**（维护者 2026-11-24 确认，覆盖第十二节 #248 原写法「重放同样要先通过权限判定、得到 403」）：第一次发送时权限允许、消息已送达，之后对方改了设置（关闭 / 取关），
同一个 `client_msg_id` 的重试**返回原消息**（不新增消息、不改计数 / 未读 / 最后消息、不推送），新的 `client_msg_id` 才返回 403。
实现同 #242 的 `replayBypassesRateLimit`：只有被权限拒绝（三个权限哨兵错误）**且**带 `client_msg_id` 时，`replayBypassesDMPermission` 用
`repo.HasClientMsgID` 按唯一索引查一次，命中就放行，交给 `SendDirect` 在事务内返回原消息；正常发送不多任何查询；查询出错按拒绝处理并记日志。
**接收方状态的拒绝不放行**：对方被禁用 / 删除（404）或是机器人（403）时重放仍返回对应错误（第十二节原口径不变）。

| 拒绝 | 哨兵错误 | HTTP |
|---|---|---|
| 仅我关注的人，R 没关注 S | `domain.ErrRecipientFollowingOnly` | 403 `This user only accepts private messages from people they follow` |
| 仅互相关注，不是互关 | `domain.ErrRecipientMutualOnly` | 403 `This user only accepts private messages from mutual follows` |
| 关闭 | `domain.ErrRecipientDMClosed` | 403 `This user has turned off private messages` |

- **已有会话同样受约束，对方回复过也不豁免**：权限判断不看会话状态；设置只约束发给设置者的消息，设置者自己仍能给别人发（包括回复已有会话）。
- 选项 1 / 2 放行的发送方一定被 R 关注，`sendLimitFor` 返回 0，5 条限制自然不生效。
- 权限与关注关系都在事务外实时读（不缓存）：与改设置 / 关注 / 取关并发时，按任一先后顺序的结果都合理，不需要加锁（同 #239）。

**跨域**：message 域声明端口 `application.DMPermissionReader`（返回 message 域自己的 `DMPermission` 枚举），由
`pkg/composition/message_bridges.go` 的 `messageDMPermissionReader` 用 user 域 `SettingService.GetSettings` 桥接并映射取值；
`wire_message.go` 的 `wireMessageDMPermission` 在 `server.go` 里用 setter 注入（未注入时不校验，等同所有人）。关注关系复用 #239 的 `FollowChecker`。

### 14.3 can_send

`GET /message/conversations/with/:user_id` 的响应在 `conversation` 之外平铺 `can_send`（bool）与 `cannot_send_reason`（string | null），
**有没有会话都返回**。由 `sendPermission` 按与 `Send` 相同的顺序判断，原因与发送错误一一对应：

| `cannot_send_reason` | 对应发送错误 |
|---|---|
| `recipient_not_found` | 404 `ErrRecipientNotFound` |
| `recipient_unavailable` | 403 `ErrRecipientUnavailable`（机器人） |
| `following_only` | 403 `ErrRecipientFollowingOnly` |
| `mutual_only` | 403 `ErrRecipientMutualOnly` |
| `dm_closed` | 403 `ErrRecipientDMClosed` |
| `dm_limit_reached` | 403 `ErrSendLimitReached`（#239） |

- **计入 5 条限制**（与发送接口同一口径）：所有人模式下对方没关注我、没回复过、我已发满 5 条时 `can_send=false`。
  只读查询 `Repository.GetSendLimitState`（按 `uk_conversation_pair` 定位会话，左连双方成员行，不加锁；口径同事务内的 `sqlSendLimitState`）。
- 接口原先不校验对方状态（#246）；现在为了 `can_send` 会读一次对方状态（`UserService.GetByID`，缓存优先），但仍**不因对方状态报错**，
  `conversation` 的返回规则不变（对方被禁用 / 删除时 `peer=null`、`can_send=false`）。
- `can_send` 是查询时刻的快照，发送仍以 `POST /message/send` 的结果为准。
- **不反映 #242 的发送频率限制**（维护者 2026-11-24 确认：只看接收方状态 + 权限 + #239 未关注上限）：频率是发送方自身的短时额度，与「能不能给这个人发」无关，且会让每次进主页都多读 Redis；超限时发送返回 429。

### 14.4 测试

- 单测：`application/permission_test.go`（四个选项 × 四种关注关系的发送结果、判断顺序、权限拒绝不占频率配额、幂等重放绕过权限拒绝、can_send 各原因与 JSON）、user 域设置校验 / handler。
- 集成：`pkg/composition/message_dm_permission_integration_test.go`（真实设置 + 真实关注：四个选项 × 关注关系组合下发送结果与 `can_send` 一致、
  拒绝不建会话；已有会话且对方回复过不豁免；先权限后 5 条；对方改为关闭后同 `client_msg_id` 重放返回原消息且不改数据、新键 403）、`infrastructure/dm_permission_integration_test.go`（`GetSendLimitState`）、
  `user/infrastructure/user_setting_dm_permission_integration_test.go`（新列按列 upsert）。
