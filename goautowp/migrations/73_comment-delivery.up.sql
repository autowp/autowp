SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE comment_topic_subscribe ADD COLUMN subscribed_at timestamptz NOT NULL DEFAULT '-infinity';
ALTER TABLE comment_topic_subscribe ALTER COLUMN subscribed_at SET DEFAULT now();

ALTER TABLE comment_notification_recipient ADD COLUMN attempts bigint NOT NULL DEFAULT 0;
