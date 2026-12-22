SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE comment_notification_recipient DROP COLUMN attempts;
ALTER TABLE comment_topic_subscribe DROP COLUMN subscribed_at;
