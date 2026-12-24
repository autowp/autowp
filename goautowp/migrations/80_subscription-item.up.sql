-- CONCURRENTLY must run alone, outside a transaction.
-- squawk-ignore require-lock-timeout, require-statement-timeout
CREATE INDEX CONCURRENTLY IF NOT EXISTS user_item_subscribe_item
ON user_item_subscribe (item_id, user_id);
