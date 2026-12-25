#!/usr/bin/env bash
# Says which shops the customers should visit, as a JSON list. If every change since the commit in $1 is
# inside the folder of a shop, that's only those shops. Otherwise it's all of them.
set -euo pipefail

all=$(printf '%s\n' shops/*/ | cut -d/ -f2)
shops=$all
if [ -n "${1:-}" ]; then
  changed=$(git diff --name-only "$1...HEAD")
  if ! grep -qvE '^shops/[^/]+/' <<< "$changed"; then
    shops=$(cut -d/ -f2 <<< "$changed" | sort -u | grep -Fx "$all" || true)
  fi
fi
jq --raw-input --null-input --compact-output '[inputs | select(. != "")]' <<< "$shops"
