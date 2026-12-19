#!/usr/bin/env bash
set -euo pipefail

# Use the full merge request diff, the pushed range, or the branch point on a first push.
base=${1:-${CI_MERGE_REQUEST_DIFF_BASE_SHA:-${CI_COMMIT_BEFORE_SHA:-}}}
if [[ -z "$base" || "$base" =~ ^0+$ ]]; then
  base=$(git merge-base HEAD "origin/${CI_DEFAULT_BRANCH:-master}")
  if [[ "$base" == "$(git rev-parse HEAD)" ]]; then
    base=$(git rev-parse HEAD^)
  fi
fi
gitleaks git --redact --verbose --log-opts="--diff-merges=first-parent $base..HEAD"
node_modules/.bin/commitlint --from "$base" --to HEAD

# Load the config even when the diff has no forward migrations.
# Squawk silently ignores misspelled keys. Check both project settings are present.
yq -p toml -o json -e 'has("pg_version") and has("assume_in_transaction")' .squawk.toml > /dev/null
echo "SELECT 1;" | node_modules/.bin/squawk check --config .squawk.toml --stdin-filepath=config-check.sql

# Check forward migrations only. Rollbacks intentionally undo schema changes.
git diff --name-only -z --diff-filter=ACMRT "$base" HEAD -- 'goautowp/migrations/*.up.sql' |
  xargs -0 -r node_modules/.bin/squawk check

# Use the same Google API definitions as protoc.sh for both revisions.
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
git show "$base:spec.proto" > "$work/spec.proto"
build_descriptor() {
  protoc -I /usr/local/include -I "$1" "${@:3}" --include_imports --include_source_info \
    --descriptor_set_out="$work/$2.binpb" "$1/spec.proto"
}
# Older revisions may still contain warnings.
build_descriptor . current --fatal_warnings
build_descriptor "$work" previous
node scripts/check-buf-lint.mjs "$work/previous.binpb" "$work/current.binpb"
# Removing a Google import does not delete the upstream API from our contract.
node_modules/.bin/buf breaking "$work/current.binpb" --config buf.yaml --path spec.proto --exclude-imports --against "$work/previous.binpb"
