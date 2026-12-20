SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

-- NULL allows a retry of unfinished formats created before this migration.
ALTER TABLE image_formatted
    ADD COLUMN retry_at timestamptz,
    ADD COLUMN reservation_id uuid;
