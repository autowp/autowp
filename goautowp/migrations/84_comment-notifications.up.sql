SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE comment_topic_subscribe ADD COLUMN sent_message_id bigint;

ALTER TABLE comment_message ADD COLUMN deletion_notified boolean NOT NULL DEFAULT false;
