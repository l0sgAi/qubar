# 圈子兴趣分类接口（#439）

## 创建与人工覆盖

- 登录后 POST /circle/create，名称、简介、圈规和加入方式等沿用原契约。join_type 为 0 公开或 2 私密。可省略 category_id，创建时 null 或全零 UUID 同样按无分类处理。有效非空值保留为人工主分类，失效或不存在返回 400。成功仍返回原 200 信封，重名或短地址冲突为 409。自动分类无须客户端轮询。
- PUT /circle/update 仅圈主可更改 category_id，省略不变，传全零 UUID 表示清除并落 NULL。人工选择若是原辅助项则移出辅助。编辑资料不触发新任务。详情、列表与审核沿用原主分类字段，辅助分类和语义标签仅内部查询。参见[字段说明](../pgsql-ddl/circle.md)。
- 公开圈提交成功才会尝试一次异步推断，开关关闭、空目录、模型失败或超额不影响创建和编辑。私密圈始终跳过。

## 平台管理员

三项接口均须有效会话和主库在用的站点管理员角色。未登录或过期 401，非管理员（含仅有圈主身份）403。配置响应禁止缓存。与智能搜索分开保存和计费。

| 方法与路径 | 契约 |
| --- | --- |
| GET /admin/circle-classification | data 包含 enabled、protocol、base_url、model 和 has_api_key。无配置默认关闭，协议默认 openai。 |
| PUT /admin/circle-classification | 全量提交 enabled、protocol（openai 或 anthropic）、base_url（含版本路径的公网 HTTPS 前缀）、model，api_key 可选。返回同 GET。 |
| POST /admin/circle-classification/test | 传当前表单，可测试停用草稿。只发固定虚构样例和当前启用目录，最多调用一次，不读取或创建圈子，不保存草稿。 |

同协议同地址下，密钥输入框留空时客户端省略 api_key，保留现有密钥。显式传空串清除。换址或换协议不继承旧密钥。无密钥不能启用或测试。输入错误 400，并发配置冲突 409，依赖不可用 503。

示例的名称为「AI 绘画交流」，简介为「晒作品，互相改构图，也聊 Stable Diffusion 工作流」，圈规为空。测试 data.result 为 ok 时，primary 是分类名称，secondary 和 tags 是名称与标签数组，无内容的数组可省略。其他结果只返回原因码，empty 表示兴趣不明确，catalog 表示目录不可用，auth 表示模型认证失败，protocol 表示协议或结果无效，connection 表示连接失败或超时，quota 表示额度不足或不可用。

测试与自动分类共享分类专用额度（北京时间每日全站 3000、每人 30 次）。本地校验通过才预占，出站后不重试。详见[设计](../design/circle-interests.md)与[验收证据](../design/evidence/439/README.md)。
