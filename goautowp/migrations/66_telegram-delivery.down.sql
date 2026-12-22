SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE message_submission DROP COLUMN created_at;
DROP TABLE achievement_chat_delivery;
-- Narrowing fails atomically if a chat already uses a 64-bit ID.
UPDATE telegram_chat SET token = NULL WHERE token IS NOT NULL;
ALTER TABLE telegram_brand ALTER COLUMN chat_id TYPE integer;
ALTER TABLE telegram_chat ALTER COLUMN chat_id TYPE integer,
DROP COLUMN pending_user_id,
DROP COLUMN token_expires_at;
