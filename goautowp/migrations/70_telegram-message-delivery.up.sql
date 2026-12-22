SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

CREATE TABLE telegram_message_delivery (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id bigint NOT NULL REFERENCES personal_message (id) ON DELETE CASCADE,
    chat_id bigint NOT NULL,
    published boolean NOT NULL DEFAULT false,
    lease_until timestamptz,
    UNIQUE (message_id, chat_id)
);

CREATE INDEX telegram_message_delivery_pending ON telegram_message_delivery (id) WHERE NOT published;
