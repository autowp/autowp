SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

DROP TABLE telegram_picture_delivery;
ALTER TABLE telegram_chat DROP COLUMN messages_command_id;
