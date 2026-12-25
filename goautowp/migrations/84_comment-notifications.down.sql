SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE comment_message DROP COLUMN deletion_notified;
ALTER TABLE comment_topic_subscribe DROP COLUMN sent_message_id;
