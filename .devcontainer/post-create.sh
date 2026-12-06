#!/usr/bin/env bash
# Runs once when the codespace is created: makes your own payd repo next to
# the course, exactly as docs/setup.md does by hand. Safe to re-run.
set -euo pipefail

payd=/workspaces/payd
user=${GITHUB_USER:-you}

if [[ ! -f $payd/go.mod ]]; then
  mkdir -p "$payd"
  cd "$payd"
  git init -q -b main
  go mod init "github.com/$user/payd"
  go get go@1.26.0 toolchain@go1.26.11
  echo "Created $payd (module github.com/$user/payd)."
fi

go version

cat <<MSG

Ready. Your code lives in $payd; the course is in \$COURSE.
Day 1 starts with:   "\$COURSE/scripts/sync-tests.sh" 01 "\$PAYD"
Postgres and Redis are already running for Days 10-14 (TEST_DATABASE_URL is set).
MSG
