-- CONCURRENTLY must run alone. SET in the same migration would open an implicit transaction.
-- squawk-ignore require-lock-timeout, require-statement-timeout
CREATE INDEX CONCURRENTLY IF NOT EXISTS comment_message_replies
ON comment_message (parent_id, datetime DESC, id DESC)
WHERE parent_id IS NOT NULL;
