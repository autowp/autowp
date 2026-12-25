SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE picture
ADD COLUMN was_replaced boolean NOT NULL DEFAULT false;
