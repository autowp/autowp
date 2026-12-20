SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

CREATE TABLE telegram_subscription_update (
    update_id bigint PRIMARY KEY,
    enabled boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX telegram_subscription_update_created_at ON telegram_subscription_update (created_at);
