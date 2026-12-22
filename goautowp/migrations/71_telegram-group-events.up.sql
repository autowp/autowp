SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

CREATE TABLE telegram_group_migration (
    old_chat_id bigint PRIMARY KEY,
    new_chat_id bigint NOT NULL
);

CREATE TABLE telegram_group_membership (
    chat_id bigint PRIMARY KEY,
    event_date bigint NOT NULL,
    update_id bigint NOT NULL
);

ALTER TABLE telegram_picture_delivery ADD COLUMN event_id uuid;

CREATE TABLE telegram_picture_group_recipient (
    event_id uuid NOT NULL,
    chat_id bigint NOT NULL,
    PRIMARY KEY (event_id, chat_id)
);
