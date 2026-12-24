SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '10s';

-- Existing subscriptions and queued recipients share generation zero.
CREATE SEQUENCE catalogue_subscription_generation;

ALTER TABLE user_item_subscribe
ADD COLUMN generation bigint NOT NULL DEFAULT 0;

ALTER SEQUENCE catalogue_subscription_generation OWNED BY user_item_subscribe.generation;

ALTER TABLE user_item_subscribe
ALTER COLUMN generation SET DEFAULT nextval('catalogue_subscription_generation');

ALTER TABLE item_notification_recipient
ADD COLUMN generations bigint[] NOT NULL DEFAULT ARRAY[0]::bigint[];

ALTER TABLE item_notification
ADD COLUMN rendered jsonb NOT NULL DEFAULT '{}';
