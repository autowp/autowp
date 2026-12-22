SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE telegram_picture_delivery
ADD COLUMN picture_id bigint,
ADD COLUMN event_status text,
ADD COLUMN recipient_user_id bigint;
