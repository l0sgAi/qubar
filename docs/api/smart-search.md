# 智能搜索接口（#421）

统一响应信封见 `pkg/shared/httputil/response.go:159`。以下仅描述 data，所有写请求为 JSON。凭证走原会话头。

| 路径 | 授权与契约 |
|---|---|
| GET /search/smart/status | 公开，仅返回 available 布尔值，未配置、不可用时为 false，不调用模型 |
| POST /search/smart/rewrite | RequireLogin。传 keyword、可选 circle_id、每次主动点击唯一的 UUID request_id。返回 mode=normal（本次降级）或 mode=smart、rewrite_id 和三组词数组 |
| POST /search/unified | #420 增加 mode=smart 与 rewrite_id，保留 keyword、circle_id、tab=all 或 post、size、cursor。本圈只返回帖子。改写不匹配、失效或串游标返回 400，需重搜。范围不可见返回 403。计划存储或配置暂时不可读、全部检索失败返回 503，可携原计划和游标重试。仅使用已存在计划，不触发模型 |
| GET /admin/smart-search | RequireLogin 且主库有效平台管理员。返回 enabled、protocol、base_url、model、has_api_key，密钥无任何片段 |
| PUT /admin/smart-search | 同权限，整表单更新。协议 openai 或 anthropic。Base URL 为不带查询串的 HTTPS API 前缀（含版本，如 /v1）。api_key 省略表示同地址同协议保留，空串清除；换址或换协议不传新密钥会清除并停用。未配置密钥不可启用 |
| POST /admin/smart-search/test | 同权限，传同一表单，仅以固定例句“适合新手的索尼微单”测试，不保存。返回 result 为 ok、connection、auth、protocol 或 quota。地址校验失败返回 400。响应体超时或中断归为 connection，超长或格式错误归为 protocol |

受保护接口先校验身份，401 无任何降级、出站或计费，非管理员无配置权限。每人每日 30 次，全站每日 3000 次（上海自然日，含管理测试）。每次真实尝试前 Redis 同一脚本检查并扣减两项，失败不补发。幂等占位和加密计划保留 10 分钟，只对指定账号、原词、范围和配置版本有效，失效后需重新主动选择。请求中勿附查询历史、账号、用户资料或已有结果。

单轮 JSON 对象要求 core_terms、phrases、expanded_terms 均为字符串数组，上限分别为 4、3、5 个，每个最多 48 个字符。核心词作为一组共同匹配，即使含原词也保留联合约束。去重优先保留核心组，其次短语和扩展词。未知字段、嵌套 DSL、空计划、仅原词或候选词包含已配置的完整密钥时均回退普通。响应原文不得记日志。协议与效果检查见[设计](../smart-search-design.md)。
