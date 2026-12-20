SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

ALTER TABLE yoomoney_operation ADD COLUMN review_reason text;
