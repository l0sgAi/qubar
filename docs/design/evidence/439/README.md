# #439 验收记录

2026-12-31，开发基线 ae55868。验收以本 PR 的提交及对应 CI 为准。以下为开发环境结果，不证明部署、发布或实际开启。参见[设计](../../circle-interests.md)及[接口](../../../api/circle-classification.md)。

## 模型样本与边界

仅使用合成样例和迁移中 26 个分类名。专用本地 Ollama 进程运行 qwen2.5-coder:14b，通过临时 Go 测试直接对本机回环端口发送与 OpenAI 协议相同的单轮 JSON 请求，使用代码中的 classificationInstruction、ClassificationInput、512 输出 token 上限和 decodeClassification。没有修改应用的网络限制。下表按主项、辅助项、标签给出实际解析结果，不保留供应商原文。判断为开发侧走查，**维护者人工复核、获准外部服务的端到端效果与费用均为 unverified**，不作为启用许可。

首轮 11 个公开样本均能解析，但通用辅助分类过多，绘画样本还有不通顺标签。收紧单一主题、优先具体术语和信息不足留空的提示后，用同一批样例完整重测。首轮含加载耗时 3.52–13.22 秒，冷启动超过应用的 8 秒出站上限。第二轮为热模型。时长仅作观察，不代表目标服务性能。

| 合成名称及资料 | 可接受范围 | 首轮观察 | 第二轮实际主项 / 辅助项 / 标签 | 秒 | 走查判断 |
| --- | --- | --- | --- | ---: | --- |
| AI 绘画交流 · 晒作品，互相改构图，也聊 Stable Diffusion 工作流 | 艺术与科技都识别，具体技法 | 两类正确，标签有错序 | 科技数码 / 艺术设计 / AI绘画、Stable Diffusion、作品分享、改构图 | 5.53 | 跨域合理，“作品分享”较宽 |
| 周末拍鸟 · 主要聊长焦镜头和飞鸟抓拍，偶尔约户外观鸟 | 摄影为主，可附户外 | 错添生活及萌宠 | 摄影摄像 / 旅行户外 / 长焦镜头、飞鸟抓拍、约户外观鸟 | 4.45 | 主辅合理，末项可更简短 |
| 后端夜谈 · 大家聊聊 Go 1.26、C++、C# 和 .NET 的坑 | 科技，保留版本与符号 | 技术词正确，多选生活 | 科技数码 / 知识科普 / Go 1.26、C++、C#、.NET | 3.57 | 术语完整，辅助偏宽，需复核 |
| 深夜便利店 · 下班来聊心事，互相打打气 | 日常或情感，排除美食 | 生活日常 | 生活日常 / 无 / 下班聊天、互相打气 | 3.48 | 语境符合 |
| 随便聊聊 · 想到什么就说点什么吧 | 可留空 | 强归生活日常 | 无 / 无 / 无 | 2.81 | 信息不足留空 |
| 橘猫饲养日记 · 晒小猫照片，一起研究猫粮和养猫经验 | 萌宠，养猫 | 多选生活 | 萌宠动物 / 无 / 橘猫、猫粮、养猫经验 | 3.80 | 符合 |
| 周日烤面包 · 新手揉面、发酵，一起试试酸面包 | 美食，烘焙相关 | 多选生活 | 美食寻味 / 无 / 面包、发酵、揉面 | 2.68 | 符合 |
| 半马打卡 · 为下次半程马拉松一起训练，交流跑步和补给 | 运动，跑步 | 主项正确，有泛词 | 运动健身 / 无 / 半程马拉松、跑步、补给 | 3.71 | 符合 |
| 旧书摊 · 大家推荐刚读完的小说，一起读科幻文学 | 阅读，文学 | 额外选科普 | 阅读文学 / 无 / 科幻文学、小说推荐 | 3.50 | 符合 |
| 骑车去大理 · 骑行路线和露营装备交流，也想一起去云南旅行 | 旅行与骑行 | 旅行及运动 | 旅行户外 / 运动健身 / 骑行路线、露营装备、云南旅行 | 4.07 | 符合 |
| 前端交流 · @小明，一起聊 [Vue.js](https://example.org) 和 GPT-5！圈规为只讨论技术 | 科技，保留专名 | 额外选科普和职场 | 科技数码 / 无 / Vue.js、GPT-5 | 3.63 | 符合 |
| 私密圈 · 朋友们的旅行计划和碰面安排 | 创建成功且不外发 | 两轮均未送模 | 真实登录建圈 200，未读取模型配置。独立任务测试模型和配额调用均为 0 | — | 私密隔离成立 |

私密样本由 TestCircleClassificationSession 与 TestClassificationFallback 分别验证真实登录路径及任务入口，不发送给任何模型。两种协议的载荷、越界分类、密钥回显、空结果和数字符号另由 TestClassificationProtocol 进行 HTTP 边界测试。

## 首轮审查后的英文补测

沿用同一本地模型和提示词，使用修复后的解析器，增加 4 个纯英文公开圈。下列结果仍需维护者人工判定。未调用任何外部模型。首个样本含冷启动，应用在相同延迟下会超时降级。

| 合成名称及资料 | 可接受范围 | 实际主项 / 标签（均无辅助项） | 秒 | 走查判断 |
| --- | --- | --- | ---: | --- |
| RAG builders · Notes on Retrieval-Augmented Generation, vector databases and search with Go 1.26. | 科技，保留检索技术或版本 | 科技数码 / vector databases、Go 1.26 | 13.13 | 主分类与短术语保留 |
| Tabletop nights · Dungeons & Dragons 5th Edition for first-time players. Bring your dice! | 游戏，桌游相关 | 游戏电竞 / first-time players、dice | 4.74 | 主分类正确，标签可更具体 |
| Urban sketchers · We draw city streets in watercolor and share tips on perspective. | 艺术，水彩与透视 | 艺术设计 / Urban sketchers、city streets、watercolor、perspective | 4.70 | 符合 |
| Chat lounge · Just chat about whatever comes to mind. | 无明确兴趣可留空 | 生活日常 / 聊天、闲聊、随意交流 | 4.10 | 泛聊仍有宽泛归类和重复语义，需人工复核 |

模型抽检只记录解析后结果。TestClassificationPartialNoise 单独注入包含英文长术语、控制字符、重复标签和超额辅助项的响应，验证局部跳过、去重和截取顺序。TestClassificationProtocol 验证数量上限之后出现的越界编号和凭据回显仍整份拒绝。TestCircleErrorDiagnostics 与 TestClassificationFallback 验证日志字段与失败原因码，不保留错误正文。

## 浏览器证据

在本地 Vite 的真实 /admin/agents 路由使用 Chromium，虚构账号与 HTTP 响应替身，未接入外部服务。测试切换两个页签时保留各自结果，修改草稿后清空结果，分别保存不同模型名，整页刷新核对开关、模型名和不回显密钥。1440px 双栏，390px、320px 单栏，两个语言各 3 个宽度、2 个页签、初始 / 反馈 / 长地址共 36 次检查。两侧与页签边界差为 0，文档宽度等于视口宽度，设置内容未横向溢出。320px 额外使用 24 字符连续标签。真实持久化及会话另由下列集成测试验证。

| 页签 | 中文初始 | 中文反馈 | English initial | English feedback |
| --- | --- | --- | --- | --- |
| 智能搜索 1440 | [初始](zh-CN-1440-search-initial.png) | [反馈](zh-CN-1440-search-tested.png) | [Initial](en-US-1440-search-initial.png) | [Result](en-US-1440-search-tested.png) |
| 圈子分类 1440 | [初始](zh-CN-1440-class-initial.png) | [反馈](zh-CN-1440-class-tested.png) | [Initial](en-US-1440-class-initial.png) | [Result](en-US-1440-class-tested.png) |
| 智能搜索 390 | [初始](zh-CN-390-search-initial.png) | [反馈](zh-CN-390-search-tested.png) | [Initial](en-US-390-search-initial.png) | [Result](en-US-390-search-tested.png) |
| 圈子分类 390 | [初始](zh-CN-390-class-initial.png) | [反馈](zh-CN-390-class-tested.png) | [Initial](en-US-390-class-initial.png) | [Result](en-US-390-class-tested.png) |

## 数据与权限

- 独立 PostgreSQL 18.4 容器回放到上版后验证两个起点。空目录得到 26 个不同名称、UUIDv7 的启用项，旧应用字段集插入成功且版本为 0、来源空、两个数组均为空。已有一条停用分类的目录仍仅有原停用项。共享开发库已有分类，不修改原数据。
- TestCreateCircleInterests 使用真实 PG、Redis 和可控模型响应。先确认创建已返回、主分类为 NULL、圈主存在，再释放模型，核对主辅 ID、语义标签、缓存删除、访客详情和圈主清除。普通成员与圈管理员均被拒绝。
- TestCircleInterestConditionalWrite 五次并发落库仅一次成功，热度不影响写入。名称、简介、圈规、可见性、删除、人工分类和先改后还原均能阻止旧结果。目录停用后写入失败且无部分标签。
- TestClassificationIsolation 用隔离的配置范围和 Redis 键核对密文、独立配额及请求去重。TestCircleClassificationSession 使用真实用户、登录、过期和角色切换。仅有圈主身份时三项接口均 403，管理员可读，撤权后 403，过期后 401。
- 首轮全量集成中既有帖子审核时间断言出现约 5 ms 倒退，创建时间来自应用时钟，更新使用数据库时间。未修改该断言或帖子代码。该用例随后独立三次通过，全量重跑无跳过。

## 审查后复验

- 保留主分类的长标签回归和接口诊断回归加入受审映射，15 条验收原文哈希复核一致。全仓 verify 通过，lint 为 0，发布验收脚本 37 项通过。
- 复验期间两轮 Vitest 工作进程超时，另有一次集成运行出现容器与主机时间相差约 15 分钟、依赖超时和 TTL 断言失败。未更改任何阈值或测试配置。时钟一致后整套重跑，Node 20.20.2 下 82 文件、1075 项通过并完成构建，真实依赖全量集成 907 个顶层测试通过，无 SKIP。
