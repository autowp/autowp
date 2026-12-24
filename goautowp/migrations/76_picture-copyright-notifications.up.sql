SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

CREATE TABLE picture_copyright_notification (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  picture_id bigint NOT NULL REFERENCES picture (id) ON DELETE CASCADE,
  editor_id bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  recipient_id bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  published boolean NOT NULL DEFAULT false,
  lease_until timestamptz,
  attempts bigint NOT NULL DEFAULT 0
);
