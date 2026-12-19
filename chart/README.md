# Helm chart upgrades

The chart rejects unknown keys in application values. Before upgrading, remove the
unused top-level sections `auth`, `google`, `facebook`, `vk`, and `twitter`, along with
`s3.endpoints`, `goautowp.sentry`, and `goautowp.postgres` from existing values files.
Keep `rabbitmq.auth` and `valkey.auth` settings for the respective subcharts.
The PostgreSQL user and password come from `traffic.postgres`, and the hostname and
port come from `postgres`.

The backend validates the YAML embedded in the Secret against its Go configuration
before startup. Omit the obsolete `log-level`, `sentry` and `feedback.captcha` keys
from custom backend configurations. The top-level `captcha` setting remains supported.

The application chart uses `cloudpirates/common` 2.2.1 for names, labels, images
and pull secrets, sharing the same library version as RabbitMQ and Valkey.
Images use the CloudPirates format: to pin an
image by digest, set `image.tag` to `tag@sha256:…` (for example,
`goautowp.image.tag: v6.21.2@sha256:…`). Move any existing `image.digest`
overrides into `image.tag` and remove the separate `image.digest` field.

When Valkey is enabled, `helm upgrade` runs a Job that applies any pending PostgreSQL
migrations before rebuilding the index caches. Helm waits for the Job to finish. Use
`--timeout 20m` for manual upgrades, as in the deploy pipeline, to allow for both steps.
