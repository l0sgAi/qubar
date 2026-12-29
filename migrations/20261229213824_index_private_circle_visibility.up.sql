-- squawk-disable-assume-in-transaction
-- 可见性列表直接读取私密圈 ID。保留软删除的圈子以过滤尚未从 ES 移除的内容，兼容旧应用。
-- squawk-ignore require-lock-timeout
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_circle_private_visibility ON domains.circle (id) WHERE join_type = 2;
