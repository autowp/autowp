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

# git grep exits with 1 when there are no directives.
{ git grep -n -o -E '//[[:blank:]]*nolint:[[:blank:]]*[a-zA-Z0-9_,-]+' -- '*.go' || test "$?" -eq 1; } |
  awk -v enabled="$enabled" '
    BEGIN {
      split(enabled, names, "\n")
      for (i in names) active[names[i]] = 1
    }
    {
      split($0, parts, /\/\/[[:blank:]]*nolint:[[:blank:]]*/)
      count = split(parts[2], rules, ",")
      for (i = 1; i <= count; i++) {
        if (rules[i] == "nolintlint" || !(rules[i] in active)) {
          print parts[1] " cannot suppress " rules[i]
          failed = 1
        }
      }
    }
    END { exit failed }
  '
