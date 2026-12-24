SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

CREATE TABLE item_notification (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  editor_id bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  payload jsonb NOT NULL,
  published boolean NOT NULL DEFAULT false,
  lease_until timestamptz
);

CREATE TABLE item_notification_recipient (
  notification_id bigint NOT NULL REFERENCES item_notification (id) ON DELETE CASCADE,
  user_id bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  attempts bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (notification_id, user_id)
);
