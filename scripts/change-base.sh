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
printf '%s\n' "$base"
