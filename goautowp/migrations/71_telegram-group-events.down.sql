SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

DROP TABLE telegram_picture_group_recipient;
ALTER TABLE telegram_picture_delivery DROP COLUMN event_id;
DROP TABLE telegram_group_membership;
DROP TABLE telegram_group_migration;
