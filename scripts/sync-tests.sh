#!/usr/bin/env bash
# Copy one day's tests from the course into your payd repo.
#
#   scripts/sync-tests.sh [--dry-run] DAY DEST
#   scripts/sync-tests.sh 01 ~/code/payd
#
# Copies only *_test.go files and testdata/ directories from solutions/dayDAY,
# keeping their paths, and rewrites the course module path (example.com/payd)
# to the module path in DEST/go.mod. Your non-test code is never touched.
# Test files that already exist in DEST are overwritten with the day's
# version (the tests are the spec).
set -euo pipefail

usage() { echo "usage: $0 [--dry-run] DAY DEST   e.g. $0 01 ~/code/payd" >&2; exit 2; }

dry_run=0
if [[ ${1:-} == "--dry-run" ]]; then dry_run=1; shift; fi
[[ $# -eq 2 ]] || usage

day=$(printf '%02d' "$((10#$1))") || usage
dest=${2%/}
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
src="$root/solutions/day$day"
course_module="example.com/payd"

[[ -d $src ]] || { echo "no solutions for day $day: $src" >&2; exit 1; }
[[ -f $dest/go.mod ]] || { echo "$dest/go.mod not found; run 'go mod init' in your repo first" >&2; exit 1; }

module=$(awk '$1 == "module" { print $2; exit }' "$dest/go.mod")
[[ -n $module ]] || { echo "could not read the module path from $dest/go.mod" >&2; exit 1; }

copied=0
while IFS= read -r -d '' file; do
  rel=${file#"$src"/}
  target="$dest/$rel"
  if (( dry_run )); then
    echo "would copy $rel"
  else
    mkdir -p "$(dirname "$target")"
    if [[ $file == *.go ]]; then
      sed "s#\"$course_module/#\"$module/#g; s#\"$course_module\"#\"$module\"#g" "$file" > "$target"
    else
      cp "$file" "$target"
    fi
    echo "copied $rel"
  fi
  copied=$((copied + 1))
done < <(find "$src" \( -name '*_test.go' -o -path '*/testdata/*' \) -type f -print0 | sort -z)

(( dry_run )) && verb="would copy" || verb="copied"
echo "$verb $copied file(s) for day $day into $dest (module $module)"
