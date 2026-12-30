SET lock_timeout = '5s';

-- cdc: none
-- 新增独立表，旧版本应用无需访问。
CREATE TABLE domains.smart_search_config (
    id uuid PRIMARY KEY,
    scope text UNIQUE NOT NULL,
    revision uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    protocol text NOT NULL,
    base_url text NOT NULL,
    model text NOT NULL,
    encrypted_key text NOT NULL DEFAULT '',
    create_time timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    update_time timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP
);
COMMENT ON TABLE domains.smart_search_config IS '智能搜索改写服务，不创建机器人或检索文档';
COMMENT ON COLUMN domains.smart_search_config.id IS '配置 UUIDv7';
COMMENT ON COLUMN domains.smart_search_config.scope IS '全站唯一配置，固定 platform';
COMMENT ON COLUMN domains.smart_search_config.revision IS '每次更新生成新版本，旧改写计划失效';
COMMENT ON COLUMN domains.smart_search_config.enabled IS '智能入口开关';
COMMENT ON COLUMN domains.smart_search_config.protocol IS '模型协议';
COMMENT ON COLUMN domains.smart_search_config.base_url IS 'HTTPS API 版本前缀';
COMMENT ON COLUMN domains.smart_search_config.model IS '模型标识';
COMMENT ON COLUMN domains.smart_search_config.encrypted_key IS '加密凭据，不返回前端';
COMMENT ON COLUMN domains.smart_search_config.create_time IS '创建时间';
COMMENT ON COLUMN domains.smart_search_config.update_time IS '最后修改时间';
