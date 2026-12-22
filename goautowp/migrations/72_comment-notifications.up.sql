SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

CREATE TABLE comment_notification (
    comment_id bigint PRIMARY KEY REFERENCES comment_message (id) ON DELETE CASCADE,
    published boolean NOT NULL DEFAULT false,
    lease_until timestamptz,
    attempts bigint NOT NULL DEFAULT 0
);

CREATE INDEX comment_notification_pending ON comment_notification (comment_id) WHERE NOT published;

CREATE TABLE comment_notification_recipient (
    comment_id bigint NOT NULL REFERENCES comment_notification (comment_id) ON DELETE CASCADE,
    user_id bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    reply boolean NOT NULL,
    PRIMARY KEY (comment_id, user_id)
);

CREATE INDEX comment_notification_user ON comment_notification_recipient (user_id);
