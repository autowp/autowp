SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '30s';

-- Widen both existing keys atomically. The timeouts bound the lock wait and rewrite.
-- squawk-ignore changing-column-type
ALTER TABLE telegram_chat ALTER COLUMN chat_id TYPE bigint,
ADD COLUMN pending_user_id bigint,
ADD COLUMN token_expires_at timestamptz;
-- squawk-ignore changing-column-type
ALTER TABLE telegram_brand ALTER COLUMN chat_id TYPE bigint;

CREATE TABLE achievement_chat_delivery (
    message_id bigint NOT NULL REFERENCES achievement_notification (message_id) ON DELETE CASCADE,
    chat_id bigint NOT NULL,
    PRIMARY KEY (message_id, chat_id)
);

ALTER TABLE message_submission ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
