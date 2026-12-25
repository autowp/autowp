-- CONCURRENTLY must run alone, outside a transaction.
-- squawk-ignore require-lock-timeout, require-statement-timeout
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS content_report_submission
ON content_report (request_id) WHERE request_id IS NOT NULL;
