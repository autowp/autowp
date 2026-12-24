-- CONCURRENTLY must run alone, outside a transaction.
-- squawk-ignore require-lock-timeout, require-statement-timeout
CREATE INDEX CONCURRENTLY IF NOT EXISTS item_notification_delivery_order
ON item_notification_recipient (notification_id, attempts, user_id);
