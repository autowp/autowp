SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE image_formatted
    DROP COLUMN reservation_id,
    DROP COLUMN retry_at;
