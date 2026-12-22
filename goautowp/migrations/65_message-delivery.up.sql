SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

CREATE TABLE message_submission (
    sender_id bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    request_id uuid NOT NULL,
    recipient_id bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    text_hash bytea NOT NULL,
    PRIMARY KEY (sender_id, request_id)
);

CREATE INDEX message_submission_recipient ON message_submission (recipient_id);

CREATE TABLE achievement_notification (
    message_id bigint PRIMARY KEY REFERENCES personal_message (id) ON DELETE CASCADE,
    published boolean NOT NULL DEFAULT false,
    lease_until timestamptz
);

CREATE INDEX achievement_notification_pending ON achievement_notification (message_id) WHERE NOT published;
