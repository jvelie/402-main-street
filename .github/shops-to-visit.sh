#!/usr/bin/env bash
# Says which shops the customers should visit, as a JSON list. If there is a commit in $1, that's only the shops that
# have changed since then. A change to the page or to a text doesn't concern any shop, and everything else, such as a
# new customer, concerns them all.
set -euo pipefail

texts='^(page|docs|\.github/ISSUE_TEMPLATE)/|^(\.github/)?[^/]+\.md$|^LICENSE$|^shops/empty-lots\.json$|^\.github/dependabot\.yml$'

all=$(printf '%s\n' shops/*/shop.json | cut -d/ -f2)
shops=$all
if [ -n "${1:-}" ]; then
  changed=$(git diff --name-only --no-renames "$1" HEAD)
  changed=$(grep -vE "$texts" <<< "$changed" || true)
  if ! grep -qvE '^shops/[^/]+/|^$' <<< "$changed"; then
    shops=$(cut -d/ -f2 <<< "$changed" | sort -u | grep -Fx "$all" || true)
  fi
fi
jq --raw-input --null-input --compact-output '[inputs | select(. != "")]' <<< "$shops"
