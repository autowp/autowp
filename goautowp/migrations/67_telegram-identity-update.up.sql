SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

CREATE TABLE telegram_identity_update (
    update_id bigint PRIMARY KEY,
    chat_id bigint NOT NULL,
    reply text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX telegram_identity_update_created_at ON telegram_identity_update (created_at);
