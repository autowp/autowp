# Helm chart upgrades

The chart rejects unknown keys in application values. Before upgrading, remove the
unused top-level sections `auth`, `google`, `facebook`, `vk`, and `twitter`, along with
`s3.endpoints`, `goautowp.sentry`, and `goautowp.postgres` from existing values files.
Older values files may also contain the obsolete top-level sections `backend` and `mysql`.
Keep `rabbitmq.auth` and `valkey.auth` settings for the respective subcharts.
The PostgreSQL user and password come from `traffic.postgres`, and the hostname and
port come from `postgres`.

To diagnose a failed production render, use a private terminal and the exact file
from the GitLab `VALUES` file variable. From the chart directory at the release tag,
run the same render with its manifest discarded and Helm diagnostics visible locally:

```bash
helm -n autowp template autowp . --is-upgrade --kube-version "$KUBERNETES_VERSION" \
  -f "$VALUES" --set-string "frontend.image.tag=$CI_COMMIT_TAG,goautowp.image.tag=$CI_COMMIT_TAG" >/dev/null
```

After correcting the values, update the protected file variable and retry the deploy job.

The chart accepts a subset of the Angular production locales. Each language code
must appear only once and match the locale in the production build. Keep the
pairs in `values.schema.json` in sync with `values.yaml` and Angular.

Set `goautowp.postgresPool.maxIdleConns` at or below `maxOpenConns` unless the
latter is zero (unlimited). The price in `yoomoney.price` must be a nonnegative
decimal integer no greater than 2147483647, including when supplied as a string.
PodMonitor durations accept ordered units such as `1m30s`. Leave them empty to
inherit Prometheus settings. An explicit timeout cannot exceed an explicit interval.

Before upgrading, the deploy job runs `nginx -t` in the frontend-assets and static
images using the ConfigMaps mounted by the rendered Deployments. For a local check,
run `bash scripts/check-nginx.sh /path/to/manifest.yaml` from the repository root
with a complete Helm render and Docker access. Treat that file as a secret.

The backend validates the YAML embedded in the Secret against its Go configuration
before startup. Omit the obsolete `log-level`, `sentry` and `feedback.captcha` keys
from custom backend configurations. The top-level `captcha` setting remains supported.

The application chart uses `cloudpirates/common` 2.2.1 for names, labels, images
and pull secrets, sharing the same library version as RabbitMQ and Valkey.
Images use the CloudPirates format: to pin an
image by digest, set `image.tag` to `tag@sha256:…` (for example,
`goautowp.image.tag: v6.21.2@sha256:…`). Move any existing `image.digest`
overrides into `image.tag` and remove the separate `image.digest` field.

## Registry authentication

The chart defaults to anonymous pulls. Before upgrading a release that uses private
images, check which Secrets the workloads need. Helm removes previously managed
Secrets when their credential blocks are omitted on upgrade.

- To use existing Secrets, list their names in `global.imagePullSecrets` for all
  workloads or in the relevant `image.pullSecrets` for specific images.
- To have Helm create Secrets, set `imageCredentials` for `docker.io` or
  `localImageCredentials` for `gitlab-registry`, or both. These are the Secret
  names. Each enabled block requires `registry`, `username` and `password`.
  The `email` field is optional. Supply credentials through protected release
  values and leave unused blocks empty (`{}`).

Application pods automatically reference the generated Secrets. To share them
with RabbitMQ and Valkey, explicitly add the required names to
`global.imagePullSecrets`. The chart no longer adds these names globally by default.

## Upgrade jobs

When Valkey is enabled, `helm upgrade` runs a Job that applies any pending PostgreSQL
migrations before rebuilding the index caches. Helm waits for the Job to finish. Use
`--timeout 20m` for manual upgrades, as in the deploy pipeline, to allow for both steps.
