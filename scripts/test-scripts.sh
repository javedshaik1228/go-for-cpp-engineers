#!/usr/bin/env bash
# Self-test for sync-tests.sh and checkpoint.sh: for each solutions/dayNN,
# build a fresh module with a different path, copy the day's code with
# checkpoint.sh, re-sync the tests with sync-tests.sh, and run them.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for dir in "$root"/solutions/day*/; do
  day=$(basename "$dir"); day=${day#day}
  repo="$work/day$day/payd"
  mkdir -p "$repo"
  printf 'module github.com/learner/payd\n\ngo 1.26.0\n' > "$repo/go.mod"

  "$root/scripts/checkpoint.sh" "$day" "$repo" >/dev/null
  grep -q '^module github.com/learner/payd$' "$repo/go.mod" || { echo "day $day: module path not rewritten" >&2; exit 1; }
  if grep -rq '"example.com/payd' --include='*.go' "$repo"; then
    echo "day $day: course import path left in the copy" >&2; exit 1
  fi

  # A learner's own (non-test) file must survive a sync.
  echo "package scratch" > "$repo/scratch.go"
  "$root/scripts/sync-tests.sh" "$day" "$repo" >/dev/null
  [[ -f $repo/scratch.go ]] || { echo "day $day: sync-tests removed a non-test file" >&2; exit 1; }
  rm "$repo/scratch.go"

  (cd "$repo" && go test -count=1 ./... >/dev/null) || { echo "day $day: tests fail in the copied module" >&2; exit 1; }
  echo "day $day: ok"
done
