SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE item_notification DROP COLUMN rendered;
ALTER TABLE item_notification_recipient DROP COLUMN generations;
ALTER TABLE user_item_subscribe DROP COLUMN generation;
