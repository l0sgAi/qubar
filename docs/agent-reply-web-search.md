# 回复联网搜索（#365、#387、#404）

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

1. 平台总开关、白名单、联网授权、有效凭据、机器人开关和双日额度必须同时满足。每条回复最多联网一次。已有成功材料后拒绝联网，组合查询须先联网再查站内。
2. 只从当前公开问题按原顺序选取至多六个词，总长不超过平台上限且最多 40 字符。只接受汉字、ASCII 字母、数字与空格。评论以本轮可见发言为词源，不依赖原帖标题。发帖和手动入口以已确认公开的帖子标题或摘要为词源。剔除点名前缀后仍有联系方式、凭据、个人信息或指令时拒绝。禁止补入完整对话、正文、作者、历史评论、提示词或站内材料。规则无法可靠识别所有无标记人名，灰度样本须人工排除个人数据。
3. [Fast Search](https://docs.perplexity.ai/docs/search/fast-search) 显式发送 `search_type=fast`、单字符串 `query` 和有效 `max_results`（最多 5）。`reply_tools.web_freshness_hours` 为 0 时省略时效，24、168、720 分别映射到 `search_recency_filter` 的 day、week、month。博查对应 noLimit、oneDay、oneWeek、oneMonth。默认全球且不限定语言。平台可设 SG 偏好、至多 20 个小写双字母语言代码（`search_language_filter`），不传坐标。详见[字段说明](https://docs.perplexity.ai/api-reference/search-post)。
4. 两家都用受限 HTTP 客户端，禁止代理和重定向，响应上限 2 MiB。Fast 不继承模型的内网例外。结果只取标题、URL、相关片段、来源（缺省取主机名）与可用发布日期。只读取 `date`，日期按 UTC 零点归一，缺失或无效留空，忽略 `last_updated`。清洗、截断并排除不安全链接和材料，域名不回填模型。会话只给实际入选材料编号，发布前复核编号与 URL，绝不访问结果网页。
5. 不假设零留存或在新加坡本地处理。启用前审阅[搜索服务条款](https://www.perplexity.ai/en-GB/hub/legal/perplexity-api-terms-of-service-search)及跨境数据处理要求。

## 计费和故障

回复使用 `aiagent:reply:web:quota:YYYYMMDD`。同一 Redis Hash 的 `total` 与机器人 UUID 在 Lua 中先检查再一起加一，按上海自然日计数，次日零点后保留一小时。机器人额度取平台单机上限与机器人配置的较小值。无授权、查询不合规、超额或 Redis 异常均不出站。

扣减后至多请求一次，失败不退、不重试。扣减和 HTTP 发送之间没有跨系统事务，取消或进程中断也可能多计一次。内部扣次用于限制请求，实际费用以供应商对应项目的用量与账单为准，另查[价格](https://docs.perplexity.ai/docs/getting-started/pricing)与[限流](https://docs.perplexity.ai/docs/admin/rate-limits-usage-tiers)。

日志只用固定状态、耗时和次数，不记查询、响应体或凭据。内部额度耗尽为 `quota`，上游 429 记 `rate_limited` 并向模型返回 `unavailable`。其他故障按 `timeout`、`canceled`、`unavailable`、`bad_response`、`empty` 分类。父请求取消立即停止。没有可用材料时不得声称查证或编造引用。

## 启用、停用与回退

1. 保持 `aiagent.reply_tools.web_enabled=false`，核对每个实例、已有机器人授权和旧版实例。先完成全量代码升级，旧版会忽略新段并继续读取博查。确认所有实例停用后才切换配置。
2. 在新加坡非生产环境选择 `perplexity`、注入专用密钥，先保留全球默认。设置严格的 `web_daily_quota`、`agent_web_daily_quota`，开启 `enabled`，在 `allowed_tools` 加入 `web_search`，先给非试点机器人显式保存 `web_search=false`，再给试点机器人保存 `web_search=true` 和正数 `web_daily_quota`，最后开启平台 `web_enabled`。确认管理端显示可用并按下节实测。通过验证和审批前保持线上关闭。
3. 停用时关闭 `web_enabled` 并确认每个实例已生效、账本不再增长。回退到博查须显式选择 `bocha`，核对原博查配置与授权后再开启。若回退程序版本，先关联网，避免旧版按兼容路径外发。不要通过删除配置段回退，冷启动缺少整段会按旧配置解释。无需改表、清 Redis 或修改发帖配置。

## 新加坡非生产环境验证

维护者已确认 #387 的新加坡非生产真实搜索验证、搜索质量验证、费用核对和授权检查均已完成。#404 沿用该结论，没有复测外部服务，没有取得可附录的实测数字，也未变更生产配置。下方仅保留验证方法和空白记录模板，不能据此判断实际调用次数、费用或生产启用状态。

本地 HTTP 桩只验证协议和失败路径。使用独立测试项目和账单窗口，在新加坡非生产实例执行，单次超时 4 秒，建议 P95 ≤ 2 秒。按组准备至少 25 条公开构造、无身份信息的问题，例如“新加坡地铁末班车”“亚太经合组织峰会”“Go 协程调度”“Go context cancellation”。设结果上限为 5，逐题人工核对前五条中是否至少有一个来源支持答案。以全部发出的问题为分母，空结果与失败算未命中。分别记录全球与可选 SG 偏好，保持各组样本和时效一致。

| 组别 | 实发样本量 | 前五来源命中数 / 命中率 | P50 / P95（毫秒） | 超时 / 429 次数 | 实际费用与币种 |
| --- | --- | --- | --- | --- | --- |
| 本地生活 | 未填 | 未填 | 未填 | 未填 | 未填 |
| 亚太资讯 | 未填 | 未填 | 未填 | 未填 | 未填 |
| 中文技术 | 未填 | 未填 | 未填 | 未填 | 未填 |
| 英文技术 | 未填 | 未填 | 未填 | 未填 | 未填 |

从发起请求到完成读取或终止计时，包含超时和失败。记录测试日期、区域、筛选条件、内部扣次与账单差异。样本不足、权限或费用未核实、延迟超标或来源质量未获确认时继续停用。厂商基准不能代替实测。
