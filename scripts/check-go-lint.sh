#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
base=$(bash scripts/change-base.sh "$@")
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

# Use the same compiler, linter and settings for both revisions. The historical
# contract can predate --fatal_warnings and must use its own generated stubs.
git archive "$base" goautowp spec.proto | tar -x -C "$work"
cp goautowp/.golangci.yml "$work/goautowp/"
(
  cd "$work"
  mkdir -p goautowp/api/pb
  protoc -I /usr/local/include -I . \
    --go_out=goautowp/api/pb --go_opt=paths=source_relative \
    --go-grpc_out=goautowp/api/pb --go-grpc_opt=paths=source_relative spec.proto
)

report() (
  cd "$1"
  golangci-lint run --timeout 20m --enable-only gocognit,gocyclo,wrapcheck \
    --max-issues-per-linter=0 --max-same-issues=0 --uniq-by-line=false \
    --output.json.path="$2" --output.text.path=/dev/null --issues-exit-code=0 ./...
)

echo "Comparing gocognit, gocyclo and wrapcheck with $base"
report "$work/goautowp" "$work/base.json"
report goautowp "$work/current.json"
cd goautowp
go run ./tools/check-new-lint "$work"
