-- CONCURRENTLY must run alone, outside a transaction.
-- squawk-ignore require-lock-timeout, require-statement-timeout
CREATE INDEX CONCURRENTLY IF NOT EXISTS user_consent_log_created_at
ON user_consent_log (created_at);
