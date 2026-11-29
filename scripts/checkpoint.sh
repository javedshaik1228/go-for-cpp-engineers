#!/usr/bin/env bash
# Replace the code in your payd repo with the course's complete solution for
# a day, so the next day starts from green. Use it to catch up, not daily.
#
#   scripts/checkpoint.sh [--dry-run] [--force] DAY DEST
#   scripts/checkpoint.sh 06 ~/code/payd
#
# Every file under solutions/dayDAY is copied into DEST with the course module
# path (example.com/payd) rewritten to yours, including go.mod and go.sum.
# Files in DEST that the solution doesn't have are left alone.
#
# This OVERWRITES your versions of those files. It refuses to run if DEST is
# a git repo with uncommitted changes, unless you pass --force. Commit first
# and you can always get your code back with git.
set -euo pipefail

usage() { echo "usage: $0 [--dry-run] [--force] DAY DEST   e.g. $0 06 ~/code/payd" >&2; exit 2; }

dry_run=0 force=0
while [[ ${1:-} == --* ]]; do
  case $1 in
    --dry-run) dry_run=1 ;;
    --force) force=1 ;;
    *) usage ;;
  esac
  shift
done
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

if (( ! dry_run && ! force )) && git -C "$dest" rev-parse --git-dir >/dev/null 2>&1; then
  if [[ -n $(git -C "$dest" status --porcelain) ]]; then
    echo "$dest has uncommitted changes. Commit them first, or pass --force to overwrite anyway." >&2
    exit 1
  fi
fi

count=0
while IFS= read -r -d '' file; do
  rel=${file#"$src"/}
  target="$dest/$rel"
  if (( dry_run )); then
    echo "would write $rel"
  else
    mkdir -p "$(dirname "$target")"
    case $rel in
      *.go)
        sed "s#\"$course_module/#\"$module/#g; s#\"$course_module\"#\"$module\"#g" "$file" > "$target" ;;
      go.mod)
        sed "s#^module $course_module\$#module $module#" "$file" > "$target" ;;
      *)
        cp "$file" "$target" ;;
    esac
  fi
  count=$((count + 1))
done < <(find "$src" -type f ! -name '.DS_Store' -print0 | sort -z)

if (( dry_run )); then
  echo "would write $count file(s) from day $day into $dest (module $module)"
else
  echo "wrote $count file(s) from day $day into $dest (module $module)"
  echo "next: cd $dest && go test -race ./..."
fi
