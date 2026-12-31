# 智能搜索配置（#421）

`domains.smart_search_config` 供两项平台模型分别保存配置。各范围缺行即停用，不写 CDC。

| 列 | 含义 |
|---|---|
| id | UUIDv7 主键 |
| scope | 唯一配置范围，由服务端固定。platform 为智能搜索，circle-classification 为圈子分类（#439） |
| revision | 每次保存更新 UUIDv7，防止并发覆盖并让旧计划失效 |
| enabled | 是否启用该范围的模型，默认关闭 |
| protocol、base_url、model | 模型协议、HTTPS API 版本前缀与模型名 |
| encrypted_key | 应用层加密的凭据，空串表示未配置，禁止返回前端 |
| create_time、update_time | 创建和最近保存时间 |
