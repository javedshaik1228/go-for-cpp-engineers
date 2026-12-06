#!/usr/bin/env bash
# Copy one day's tests (and, optionally, provided starter files) from the
# course into your payd repo.
#
#   scripts/sync-tests.sh [--dry-run] DAY DEST [PATH...]
#   scripts/sync-tests.sh 01 ~/code/payd
#   scripts/sync-tests.sh 08 ~/code/payd internal/obs internal/sim cmd/payd api
#
# Always copies the *_test.go files and testdata/ directories from
# solutions/dayDAY, keeping their paths. Each extra PATH (a file or a
# directory, relative to the solution root) is copied in full: day pages
# list these "provided" files when a day has boilerplate you shouldn't have
# to type. Go files get the course module path (example.com/payd) rewritten
# to the module path in DEST/go.mod. Files outside the copied set are never
# touched or deleted.
set -euo pipefail

usage() { echo "usage: $0 [--dry-run] DAY DEST [PATH...]   e.g. $0 01 ~/code/payd" >&2; exit 2; }

dry_run=0
if [[ ${1:-} == "--dry-run" ]]; then dry_run=1; shift; fi
[[ $# -ge 2 ]] || usage

day=$(printf '%02d' "$((10#$1))") || usage
dest=${2%/}
shift 2
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
src="$root/solutions/day$day"
course_module="example.com/payd"

[[ -d $src ]] || { echo "no solutions for day $day: $src" >&2; exit 1; }
[[ -f $dest/go.mod ]] || { echo "$dest/go.mod not found; run 'go mod init' in your repo first" >&2; exit 1; }

module=$(awk '$1 == "module" { print $2; exit }' "$dest/go.mod")
[[ -n $module ]] || { echo "could not read the module path from $dest/go.mod" >&2; exit 1; }

for extra in "$@"; do
  case $extra in
    /*|*..*) echo "provided paths must be relative to the solution root: $extra" >&2; exit 2 ;;
  esac
  [[ -e $src/$extra ]] || { echo "day $day has no $extra" >&2; exit 1; }
done

copy() {
  local file=$1 rel=${1#"$src"/}
  local target="$dest/$rel"
  if (( dry_run )); then
    echo "would copy $rel"
    return
  fi
  mkdir -p "$(dirname "$target")"
  if [[ $file == *.go ]]; then
    sed "s#\"$course_module/#\"$module/#g; s#\"$course_module\"#\"$module\"#g" "$file" > "$target"
  else
    cp "$file" "$target"
  fi
  echo "copied $rel"
}

copied=0
while IFS= read -r -d '' file; do
  copy "$file"
  copied=$((copied + 1))
done < <(
  {
    find "$src" \( -name '*_test.go' -o -path '*/testdata/*' \) -type f -print0
    for extra in "$@"; do find "$src/$extra" -type f ! -name '.DS_Store' -print0; done
  } | sort -zu
)

(( dry_run )) && verb="would copy" || verb="copied"
echo "$verb $copied file(s) for day $day into $dest (module $module)"
if (( $# > 0 && ! dry_run )); then
  echo "provided files may need new dependencies: run 'go mod tidy'"
fi
