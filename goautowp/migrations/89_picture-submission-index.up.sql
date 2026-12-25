-- CONCURRENTLY must run alone, outside a transaction.
-- squawk-ignore require-lock-timeout, require-statement-timeout
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS picture_submission
ON picture (owner_id, request_id) WHERE request_id IS NOT NULL;
