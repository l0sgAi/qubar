# 回复工具设计（#360 / #361）

> 目标是在公开圈的发帖 @ 和手动回复中按需查资料，并让读者能追溯出处。基线为 develop 的 b67e9d08。#361 定义契约和配置，#368 接入回复链路，默认关闭。

## 一、现状盘点

- [回复执行](../pkg/domains/aiagent/application/reply_service.go#L543)共用帖子门槛、限频、生成、写评论与日志。[原有单轮接口](../pkg/domains/aiagent/application/reply_service.go#L75)继续供普通回复、分类器及自动发帖使用。
- [站内搜索](../pkg/domains/post/application/service.go#L1045)依赖 ES。[批量回源](../pkg/domains/post/application/service.go#L1254)过滤未发布、已删除的帖子。[圈子可见性](../pkg/domains/circle/application/visibility.go#L43)允许空圈 ID，也可能使用缓存。工具须额外确认当前圈子存在、未删除且公开。
- [热点搜索](../pkg/domains/aiagent/infrastructure/hot_topic_source.go#L99)默认限最近 24 小时，[现有日额度](../pkg/domains/aiagent/infrastructure/search_quota_redis.go#L33)按机器人计数。回复使用[独立供应商选择与额度](agent-reply-web-search.md)，共用受限客户端和结果清洗规则。

## 二、权限矩阵

| 入口及身份 | site_search | get_post | web_search |
| --- | --- | --- | --- |
| 全局机器人，公开圈发帖 @ 或超管手动 | 当前圈，显式 all_public 可扩展 | 触发帖及本次实际返回的站内帖 | 需平台另行授权、有效搜索配置和双日额度 |
| 圈内机器人，本圈公开帖 @ 或本圈圈主手动 | 固定当前圈 | 同上且限本圈 | 同上且仅可外发必要的公开查询词 |
| 私密圈、圈子未知、跨出机器人作用域、权限查询失败 | 禁止 | 禁止 | 禁止 |
| 评论关键词、定时回复、分类器、自动发帖 | 不接入 | 不接入 | 不接入 |

超管管理全局配置，圈主管理本圈配置。普通管理员可按原权限编辑其他字段，不能夹带工具配置。沿用[发帖异步入口](../pkg/domains/aiagent/application/reply_service.go#L338)及[同步手动入口](../pkg/domains/aiagent/application/reply_service.go#L408)原有鉴权、模式、限频、防回环与错误语义。访客视角读取，禁止继承操作者、作者或机器人身份的私密圈权限。

## 三、固定输入与输出

每次调用只有一个字符串参数，额外字段、重复字段、未知名称、重复调用 ID 都拒绝。模型无权指定身份、圈子、端点、凭据、时效、分页或配额。以下为三组独立示例，省略协议外壳。

| 工具与输入 | 返回给模型的结果 |
| --- | --- |
| site_search({"query":"夜景对焦"}) | {"call_id":"a","status":"ok","materials":[{"number":1,"post_id":"01934567-1234-7000-8000-000000000001","title":"夜景","text":"先锁定焦点"}]} |
| get_post({"post_id":"01934567-1234-7000-8000-000000000001"}) | {"call_id":"b","status":"ok","materials":[{"number":1,"post_id":"01934567-1234-7000-8000-000000000001","title":"夜景","text":"在亮处对焦后切到手动","truncated":true}]} |
| web_search({"query":"本周摄影展"}) | {"call_id":"c","status":"ok","materials":[{"number":1,"title":"展讯","text":"周六开展","site":"市美术馆"}]} |

模型交回 `{"content":"展览周六开始。","used_sources":[1]}`。服务器按首次引用去重，生成站内 /post/:id 或经校验的公开 HTTP(S) 链接。零调用直接回复无需引用。使用材料的回答必须有本次有效编号，拒绝伪造链接、空正文或虚构编号。清理和长度限制覆盖整条评论，不能截断链接。

## 四、每次回复的数据流

```text
原入口门槛 → 复查机器人、目标帖和当前圈 → 平台与单机取交集
  ├─ 无工具 → 原 Generate
  └─ 新建 ReplySession → ReplyModel 按轮生成 → 按调用顺序 Execute
       ├─ site_search → ES 候选 → 批量 PG 复核 → 相关性顺序
       ├─ get_post → 本轮授权集合 → 同一批量读端口（单 ID）
       └─ web_search → 最小查询检查 → 双额度原子扣减 → 所选适配器（Perplexity Fast 或博查）
     成功材料 → 会话裁剪、编号、登记 → 回填模型 → 草稿
     发布前重查权限、目标和所有已提供站内材料 → 服务端拼接来源
统一清洗 → 至多一条评论、一次原有限频日志
```

#363 提供候选检索，#364 提供共享 PublicPostReader 和 SourceReviewer。批量读取必须正向确认圈子公开，帖子已发布且未删除，按实际圈 ID 校验范围。不产生浏览、历史、推荐事件，不暴露被过滤数量。#363 排除触发帖及重复候选。#365 不抓网页，不接受任意 URL。#366 负责协议、模型轮数、上下文和总超时，逐个提交调用，含非法请求。ReplySession 串行执行，独占调用 ID、次数、剩余材料、来源和详情授权。失败结果、未入选或未装下的候选均不登记，同帖复用编号。#367 只读取会话来源快照，复核所有站内材料，含未引用项。#368 在首次工具调用、读取与发布前验证最新授权，系统评论身份不能替代检查。请求结束丢弃会话。

## 五、配置与存储

平台段为 aiagent.reply_tools。enabled、web_enabled 默认 false，allowed_tools 默认空，仅接受三个固定名字，重复或未知使整组停用。机器人使用 auto_config.reply_tools，三个同名布尔开关默认 false，scope 缺省 current_circle。只有全局可选 all_public。未提交整个子对象保留旧值，提交则整体替换，沿用 JSONB 顶层合并，无迁移。

| 平台字段 | 默认值 | 合法范围及回退 |
| --- | --- | --- |
| max_calls / max_web_calls / max_results | 3 / 1 / 5 | 分别 1–3、1、1–5 |
| max_rounds / timeout_sec | 4 / 30 | 1–4 轮、1–30 秒，父请求更早取消优先 |
| max_query_chars / max_summary_chars | 128 / 500 | 1–128、1–500，按 rune 计 |
| max_body_chars / max_material_chars | 4000 / 8000 | 1–4000、1–8000，累计含标题、站点、时间及节选 |
| web_daily_quota / agent_web_daily_quota | 0 / 0 | 平台 0–10000、单机 0–1000，任一为 0 或非法即停联网 |
| web_freshness_hours | 0 | 0 不限，另可选 24、168、720，其余停联网 |

普通上限缺失或为 0 取表中有限默认，负值或超界停用工具。单机 max_calls、max_results 缺省或为 0 继承平台，正值取较小者。单机 web_daily_quota 缺失或为 0 停联网，正值与平台单机上限取较小者。非法范围或单机越界由管理入口拒绝，存量异常配置不放行。平台和单机日额度在上海自然日分键，与自动发帖隔离，同一原子操作判断并扣减，拒绝不扣，发出后失败也计次。不自动重试，Redis 异常停止联网。

## 六、边界与风险

| 情况 | 处理 |
| --- | --- |
| 预算耗尽、同轮多请求 | 每个请求占用一次尝试，逐一关联 ID。无余量不再执行，轮数内至多一次无工具收尾。限制整个模型上下文，禁止无限循环 |
| 超时、取消、模型不支持 | 共用一次总截止时间，不逐轮重置。取消立即停止。仅确认不支持且未执行工具时可回退原生成一次 |
| 无结果、拒绝、服务故障 | 仅回填安全状态。可用仍有效的其他材料，或明确无法核实，不能声称已查证。不存在、撤回、越权对模型统一不可用 |
| 转私密、撤回或复核失败 | 丢弃受影响的整份回答，不能仅去掉链接。复核与写入间仍有竞态，尽量贴近发布复查 |
| 不可信材料与敏感字段 | 资料不能改指令或触发抓取。工具清洗正文中的链接、联系方式、标记及附件，拒绝外发凭据、身份、整段上下文、站内材料、系统提示及无法判定安全的查询。真实 URL 只留服务端 |
| 日志 | 汇总各轮 token、耗时、次数、工具名、安全状态与降级原因。禁止记录原始查询、完整材料、密钥、供应商响应体和隐藏推理 |

## 七、分阶段启用与停用

1. #361 仅契约，默认关闭。#362–#367 以模拟端口并行，#369 对接 #362。
2. #368 装配后先在开发栈验证单开详情、站内搜索后读帖、联网、组合及零调用。确认普通链路和单条日志不变。
3. 人工审核后先白名单站内工具，逐个机器人开启。联网另配双日额度、凭据和授权，再观测延迟、错误、成本、引用抽检。
4. 单机关闭对应布尔项，平台撤销白名单或关闭 web_enabled 停联网，关闭 enabled 全部回原路径。在途请求发布前重新核权，不复用先前授权。

## 八、联调与回退手册（#368）

### 开发栈复现

先执行 `make dev-up`，再执行 `QUBAR_TEST_REQUIRE_STACK=1 QUBAR_TEST_REQUIRE_ES=1 GOFLAGS=-v make test-integration`，确认输出无跳过项。针对回复链路可单独运行下列用例。

```sh
QUBAR_TEST_REQUIRE_STACK=1 QUBAR_TEST_REQUIRE_ES=1 go test -tags integration -count=1 -v ./pkg/composition -run '^TestReplyTool'
```

- [入口与账本核对](../pkg/composition/agent_reply_tools_integration_test.go)使用随机圈、账号、机器人和帖子。手动入口返回的 ID 应与评论和唯一终态行一致。异步发帖 @ 以终态行作为完成信号。
- [会话联调](../pkg/composition/agent_reply_session_integration_test.go)经过 Eino 和本地 HTTP 模型桩。单开详情时从系统消息的独立字段 `trigger_post_id` 读取 UUID。只开联网时无此字段。检索用临时 ES 索引，故意保留下架帖并改用 PG 的最新摘要。组合顺序为联网、站内检索、读取结果帖，已有材料后禁止联网。仅在本地博查桩核对请求，Redis 用独立随机键执行相同的双额度扣减逻辑。
- 检查回复正文和来源、模型轮数、联网次数、累计 token、评论数及日志数。撤回未引用的站内材料也须阻止发布。超时或撤权后禁止重试。真实第三方模型、博查、Perplexity、CDC 及生产环境均不在此测试范围。

### 灰度与监测

1. 人工审核后，在目标环境先确认所有存量机器人保存的工具设置。启用 `aiagent.reply_tools.enabled` 前，将 `allowed_tools` 限为 `[get_post]`，保持 `web_enabled=false`。只为试点机器人配置 `auto_config.reply_tools.get_post=true`。开启站内搜索前先核对索引同步，再加入 `site_search`，范围先用 `current_circle`。
2. 联网单独评审。按[灰度手册](agent-reply-web-search.md)核对所选供应商及专用凭据，配置平台和单机日额度，加入 `web_search` 白名单并开启 `web_enabled`，最后给试点机器人开启联网并设置正数日额度。仅允许从公开触发帖标题按顺序提取必要短词。
3. 按机器人和时间窗查看结构化事件。对 `agent reply tool` 按 `tool` 分组，用 `status=ok` 次数除以总尝试数，分开统计 `quota`、`denied`、`empty`、`limit`、`timeout`。用 `agent reply session` 查看零调用比例、`fallback`、`rounds` 及 `duration_ms` 的 P50/P95。按模型分别汇总输入和输出 token，按各自单价计费，联网费用按日账本实际扣减量估算。失败与拒绝也会产生调用事件，不能把事件数当作付费次数。用原回复日志核对成功、失败和评论 ID，避免重复计入限频。
4. 抽取零调用、仅站内、仅联网、混合来源和降级样本。以访客身份打开站内来源，核对原帖、圈范围和结论。检查网页链接、标题、去重和摘要能否支持结论。若出现越权、伪引用、重复付费或延迟异常，立即收紧对应开关。排查时不要补打原始查询、模型响应、凭据或完整材料。

### 停用与确认

单机通过[管理接口](api/agent-reply-tools.md)提交 `{"auto_config":{"reply_tools":{}}}` 关闭全部工具，省略子对象会保留旧设置。仅停联网时关闭平台 `web_enabled`，或从白名单移除 `web_search`。全量回退设 `aiagent.reply_tools.enabled=false`。确认所有实例已读取新配置，再触发普通问答，核对无新工具调用、日账本不增长、每次成功仍只有一条评论。无需改表、清 Redis 或停开发栈。重新启用前检查保留的机器人设置，避免一次性放开全部已保存授权。

在途会话在工具执行前、回填材料前和发布前重验授权。权限变化后丢弃回答，已经发出的请求无法撤回或退费。来源复核、权限读取与评论写入跨域执行，最后一次检查和写入之间仍存在短暂竞态。
