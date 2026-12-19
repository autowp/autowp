#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

# The CI Docker daemon is remote. Stream files instead of bind-mounting the checkout.
# Test the router with its normal certificate paths and an offline upstream.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 \
  -subj /CN=localhost -keyout "$work/localhost.key" -out "$work/localhost.crt"
router=$(yq -e '.services.router.image' docker-compose.yml)
tar -cf - router.conf -C "$work" localhost.key localhost.crt |
  docker run --rm -i --network none --add-host goautowp-serve:127.0.0.1 \
    --entrypoint sh "$router" -ec 'tar -xf - -C / && nginx -t -c /router.conf'

# Use the ConfigMap contents and the image from the corresponding rendered Deployment.
check_config_map() {
  local container=$1 image
  shift
  helm template lint chart "$@" > "$work/rendered.yaml"
  image=$(CONTAINER="$container" yq -e -N 'select(.kind == "Deployment") |
    .spec.template.spec.containers[] | select(.name == strenv(CONTAINER)) | .image' "$work/rendered.yaml")
  yq -e -N 'select(.kind == "ConfigMap") | .data."nginx.conf"' "$work/rendered.yaml" > "$work/nginx.conf"
  test -s "$work/nginx.conf"
  echo "Testing $container with $image"
  docker run --rm -i --network none --ulimit nofile=8192:8192 --entrypoint sh "$image" \
    -ec 'cat > /tmp/nginx.conf && nginx -t -c /tmp/nginx.conf' < "$work/nginx.conf"
}

check_config_map frontend-assets -s templates/goautowp/frontend-assets-cm.yaml -s templates/goautowp/serve.yaml
check_config_map static -s templates/static/deployment.yaml
