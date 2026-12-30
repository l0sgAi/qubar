# 回复联网搜索（#365、#387、#404、#422）

[回复工具契约](agent-reply-tools-design.md)限定模型只能提交一个 `query`。平台选择一家搜索供应商，现有机器人模型根据材料生成回答，服务端负责引用。没有并行检索、自动切换、问答 API 或网页抓取。

## 供应商选择与升级

配置在 `aiagent.reply_search`。新模板的 `provider` 为 `"off"`，平台联网默认关闭，平台日额度默认零。机器人未配置时默认开启联网，日额度默认 3 次，仍受平台单机和总额度约束。

| 选择 | 使用的凭据和端点 | 其他选项 |
| --- | --- | --- |
| `perplexity` | 专用 `perplexity_api_key`，固定 POST `https://api.perplexity.ai/search` | `timeout_sec` 为 1–30 秒，0 取 4 秒。可选 `country: SG` 和 `languages: [en, zh]` |
| `bocha` | 仅当 `aiagent.search.provider=bocha` 时读取该段的博查 key、端点和超时 | 忽略 Perplexity 的选项。回复不继承发帖时效、结果数或额度 |
| 旧配置完全省略新段 | 只兼容已配置的博查，仍需原有联网授权 | 升级不会向 Perplexity 发送请求。显式空段、残缺配置、未知选择均停用 |
| `"off"` | 无 | 停止回复联网，不影响自动发帖和站内工具 |

[共享解析](../pkg/domains/aiagent/application/reply_search_config.go)只做本地配置检查，不探测网络或余额。Perplexity 使用 `pplx-` 前缀的专用密钥，拒绝空值、非法头字符和与博查相同的密钥。博查拒绝该前缀和 Perplexity 官方端点。密钥是否被供应商吊销只能在请求时得知。只通过私有配置或 `QUBAR_AIAGENT_REPLY_SEARCH_PERPLEXITY_API_KEY` 注入，切勿复制到 `aiagent.search.api_key`。自动发帖仍只读 `aiagent.search`，默认最近 24 小时，沿用原账本和机器人额度。

管理端和执行端按同一份配置计算可用性。管理端只返回能力状态和上限。执行端在确认公开范围后[装配一个适配器](../pkg/domains/aiagent/infrastructure/reply_web_provider.go)，每次调用和发布前重新核对授权和有效配置。替换供应商只需扩展配置解析与装配、实现 [ReplyWebSearch](../pkg/domains/aiagent/domain/reply_web_search.go)，无需变更会话和提示词。

## 请求与引用边界

1. 平台总开关、白名单、联网授权、有效凭据、机器人开关和双日额度必须同时满足。平台 `max_web_calls` 默认 1、可设 1–3，仍受 `max_calls` 和剩余轮次限制。两项日额度任一为零均不出站。
2. 模型根据当前公开发言和经复核的公开上下文改写，允许翻译、符号、专名、追问补全及站内后联网。服务端不猜测用户意图，不增删或重排模型调用。联网只传必要查询与平台选项，检查 UTF-8、非空、平台字符上限、明确的凭据及联系方式格式，禁止传入任意端点或查询头。本地参数错误可在总尝试预算内纠正，不占联网次数或日额度。私有数据从源头隔离，不依赖模型遵守提示词。公开材料仍可能含难以识别的个人信息，须评估跨境传输风险，限制灰度范围。
3. [Fast Search](https://docs.perplexity.ai/docs/search/fast-search) 显式发送 `search_type=fast`、单字符串 `query` 和有效 `max_results`（最多 5）。`reply_tools.web_freshness_hours` 为 0 时省略时效，24、168、720 分别映射到 `search_recency_filter` 的 day、week、month。博查对应 noLimit、oneDay、oneWeek、oneMonth。默认全球且不限定语言。平台可设 SG 偏好、至多 20 个小写双字母语言代码（`search_language_filter`），不传坐标。详见[字段说明](https://docs.perplexity.ai/api-reference/search-post)。
4. 两家都用受限 HTTP 客户端，禁止代理和重定向，响应上限 2 MiB。Fast 不继承模型的内网例外。结果只取标题、URL、相关片段、来源（缺省取主机名）与可用发布日期。只读取 `date`，日期按 UTC 零点归一，缺失或无效留空，忽略 `last_updated`。清洗、截断并排除不安全链接和材料，域名不回填模型。会话只给实际入选材料编号，发布前复核编号与 URL，绝不访问结果网页。
5. 不假设零留存或在新加坡本地处理。启用前审阅[搜索服务条款](https://www.perplexity.ai/en-GB/hub/legal/perplexity-api-terms-of-service-search)及跨境数据处理要求。

## 计费和故障

回复使用 `aiagent:reply:web:quota:YYYYMMDD`。同一 Redis Hash 的 `total` 与机器人 UUID 在 Lua 中先检查再一起加一，按上海自然日计数，次日零点后保留一小时。机器人额度取平台单机上限与机器人配置的较小值。无授权、查询不合规、超额或 Redis 异常均不出站。

每次成功扣减只对应一次外发，失败不退、不重试。多次联网须由模型另行发起，每次均独立计费。默认额度保持不变，正常改写获准后实际用量可能增加。扣减和 HTTP 发送之间没有跨系统事务，取消或进程中断也可能多计一次。内部扣次用于限制请求，实际费用以供应商对应项目的用量与账单为准，另查[价格](https://docs.perplexity.ai/docs/getting-started/pricing)与[限流](https://docs.perplexity.ai/docs/admin/rate-limits-usage-tiers)。

日志只用固定状态、耗时和次数，不记查询、响应体或凭据。内部额度耗尽为 `quota`，上游 429 记 `rate_limited` 并向模型返回 `unavailable`。其他故障按 `timeout`、`canceled`、`unavailable`、`bad_response`、`empty` 分类。父请求取消立即停止。没有可用材料时不得声称查证或编造引用。

## 启用、停用与回退

1. 保持 `aiagent.reply_tools.web_enabled=false`，核对每个实例、已有机器人授权和旧版实例。先完成全量代码升级，旧版会忽略新段并继续读取博查。确认所有实例停用后才切换配置。
2. 在新加坡非生产环境选择 `perplexity`、注入专用密钥，先保留全球默认。设置严格的 `web_daily_quota`、`agent_web_daily_quota`，开启 `enabled`，在 `allowed_tools` 加入 `web_search`，先给非试点机器人显式保存 `web_search=false`，再给试点机器人保存 `web_search=true` 和正数 `web_daily_quota`，最后开启平台 `web_enabled`。确认管理端显示可用并按下文「供应商质量对照」实测。通过验证和审批前保持线上关闭。
3. 停用时关闭 `web_enabled` 并确认每个实例已生效、账本不再增长。回退到博查须显式选择 `bocha`，核对原博查配置与授权后再开启。若回退程序版本，先关联网，避免旧版按兼容路径外发。不要通过删除配置段回退，冷启动缺少整段会按旧配置解释。无需改表、清 Redis 或修改发帖配置。

## v1.1.1 真实抽检状态

经维护者确认，8 条真实抽检调整为发版后由维护者实测复核，当前状态仍为 **unverified**。本轮隔离预演只使用协议替身，未变更生产配置，也没有调用付费服务。维护者使用已有授权的机器人直接提问。前六条分别在公开场景提问，最后两条在同一显卡话题下连续追问。遇到自然降级时记录实际结果，不把降级或 HTTP 替身当作真实搜索命中。

本次只调整 #422 第 9 条的实测时点，保留原始条款和摘要。[维护者决定的记录](https://github.com/l0sgAi/qubar/issues/432#issuecomment-8219664923)与本次 PR 一并复核。六项确定性检查仍阻断部署，缺少真实样本时报告在 `enable` 阶段列为 `UNVERIFIED`。不改变开关、授权和计费额度，不替代 #387 供应商验收或 #421 智能搜索对照评测。

| 原始输入 | 操作与预期 | 本轮外部实测 |
| --- | --- | --- |
| @miemie 总结最近的大新闻。 | 在公开评论真实点名，核查多条要闻、日期和原文链接 | unverified |
| Go 1.26 有什么新特性 | 核对版本和官方资料 | unverified |
| C++ 内存模型怎么理解 | 检查符号保留、解释及引用 | unverified |
| 如何防范密码泄露 | 公开安全话题不得误拦 | unverified |
| 微信昨晚崩了吗 | 核对时间和可靠依据，资料不足应说明 | unverified |
| 如何关闭私信通知 | 仅使用公开教程，确认未读取私信 | unverified |
| 多少钱？ | 先发显卡型号主帖，再在机器人回复下追问，核对型号与价格日期 | unverified |
| 再看看站里大家怎么说 | 在上条对话继续追问，按访客身份核验站内链接 | unverified |

逐条核对候选 SHA 与实际发布 SHA，记录发布版本、模型、时间及区域、调用与命中、引用及日期核对结果、端到端延迟、回复自然度、内部扣次、实际费用与币种。补查「不用查」「只看本圈」及同楼撤权，核对无额外外发。记录放入本版本受审的验收材料，不粘贴原始请求、敏感内容或凭据。有任一越权、伪引用、重复扣费或缺失记录，停止启用。

## 供应商质量对照与新加坡非生产环境验证

在新加坡非生产实例执行，单次超时 4 秒，建议搜索 P95 ≤ 2 秒。按本地生活、亚太资讯、中文技术、英文技术各准备至少 25 条无身份信息的公开样本。结果上限为 5，逐题核对前五条中是否至少一个来源支持答案，记录前五来源命中数 / 命中率、P50 / P95、超时及 429 次数，以全部请求为分母，空结果和失败算未命中。分别测试全球及可选 SG 偏好，保持各组样本和时效一致。计时覆盖发起到读取完成或终止。样本、费用或授权未核验时继续停用。
