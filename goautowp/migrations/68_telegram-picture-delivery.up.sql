SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE telegram_chat ADD COLUMN messages_command_id bigint;

CREATE TABLE telegram_picture_delivery (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    chat_id bigint NOT NULL,
    language text NOT NULL,
    picture_identity text NOT NULL,
    published boolean NOT NULL DEFAULT false,
    lease_until timestamptz
);

CREATE INDEX telegram_picture_delivery_pending ON telegram_picture_delivery (id) WHERE NOT published;
