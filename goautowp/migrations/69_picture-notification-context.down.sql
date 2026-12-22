SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE telegram_picture_delivery
DROP COLUMN recipient_user_id,
DROP COLUMN event_status,
DROP COLUMN picture_id;
