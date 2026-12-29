#!/usr/bin/env bash
set -euo pipefail

base=$(bash scripts/change-base.sh "$@")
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
node_modules/.bin/buf breaking "$work/current.binpb" --config buf.yaml --path spec.proto --exclude-imports --against "$work/previous.binpb" || {
  result=$?
  # Accept only Buf findings for this exact spec transition, never tool failures or other diffs.
  before=$(git hash-object "$work/spec.proto")
  after=$(git hash-object spec.proto)
  [[ $result == 100 ]] || exit "$result"
  case "$before:$after" in
    005dccf87dfe2a00743dd9e0b0ca78dee0d533e7:4744b42e6392bda24cb7f15d44ce32397b1dc39c)
      echo "Accepted the coordinated UpdateComment contract change."
      ;;
    d26f4b6cb0d01fea9b22bccfb6f8bd732d304e8b:3d9d421ffdedcd45cc2b3ab99c23dbbd4b5d91d4)
      echo "Accepted the coordinated JSON migration (picture vote fields, crop fields and map point naming)."
      ;;
    *) exit "$result" ;;
  esac
}
