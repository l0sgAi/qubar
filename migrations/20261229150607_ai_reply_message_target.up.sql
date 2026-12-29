-- squawk-disable-assume-in-transaction
-- 公开消息跨入口去重按帖子、评论（发帖为 NULL）、来源定位。普通索引兼容旧应用及历史重复记录。
-- squawk-ignore require-lock-timeout
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_ai_reply_message_target ON domains.ai_agent_reply_log (post_id, target_comment_id, trigger_source);
