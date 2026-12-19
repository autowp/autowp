#!/usr/bin/env bash
set -euo pipefail

# nolintlint skips unused directives for disabled linters. Ask the installed
# version for its active list so defaults and formatters are included.
enabled=$(
  {
    golangci-lint linters --json
    golangci-lint formatters --json
  } | jq -r '.Enabled[].name'
)

git ls-files -z -- '*.go' | xargs -0 go run ./tools/check-nolint "$enabled"
