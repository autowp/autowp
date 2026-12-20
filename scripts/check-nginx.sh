#!/usr/bin/env bash
set -euo pipefail

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

if (($#)); then
  manifest=$1
else
  cd "$(dirname "$0")/.."
  manifest=$work/rendered.yaml
  helm template lint chart > "$manifest"

  # The CI Docker daemon is remote. Stream files instead of bind-mounting the checkout.
  # Test the router with its normal certificate paths and an offline upstream.
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 \
    -subj /CN=localhost -keyout "$work/localhost.key" -out "$work/localhost.crt"
  router=$(yq -e '.services.router.image' docker-compose.yml)
  tar -cf - router.conf -C "$work" localhost.key localhost.crt |
    docker run --rm -i --network none --add-host goautowp-serve:127.0.0.1 \
      --entrypoint sh "$router" -ec 'tar -xf - -C / && nginx -t -c /router.conf'
fi

# Resolve the ConfigMap actually mounted by the container in this release.
check_config_map() {
  local container=$1 image
  jq -se --arg name "$container" '
    . as $docs |
    [ .[] | select(.kind == "Deployment") | .spec.template.spec as $pod |
      $pod.containers[] | select(.name == $name) | .image as $image |
      .volumeMounts[] | select(.mountPath == "/etc/nginx/nginx.conf") | .name as $volume |
      $pod.volumes[] | select(.name == $volume) | .configMap.name as $config |
      $docs[] | select(.kind == "ConfigMap" and .metadata.name == $config) |
      {image: $image, config: .data["nginx.conf"]}
    ] | if length == 1 then .[0] else error("Expected one mounted nginx.conf") end
  ' "$work/resources.json" > "$work/container.json"
  image=$(jq -er '.image | strings | select(length > 0)' "$work/container.json")
  jq -er '.config | strings | select(length > 0)' "$work/container.json" > "$work/nginx.conf"
  echo "Testing $container with $image"
  docker run --rm -i --network none --ulimit nofile=8192:8192 --entrypoint sh "$image" \
    -ec 'cat > /tmp/nginx.conf && nginx -t -c /tmp/nginx.conf' < "$work/nginx.conf"
}

yq -o=json 'select(.kind == "Deployment" or .kind == "ConfigMap")' "$manifest" > "$work/resources.json"
check_config_map frontend-assets
check_config_map static
