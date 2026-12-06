#!/usr/bin/env bash
# Runs once when the codespace is created: installs the course command and
# makes your own payd workspace with it, exactly as the local setup does.
# Safe to re-run.
set -euo pipefail

go -C "$COURSE/tools/course" install .
course init /workspaces/payd "github.com/${GITHUB_USER:-you}/payd"

cat <<MSG
Your code lives in \$PAYD; the course is in \$COURSE.
Postgres and Redis are already running for Days 10-14 (TEST_DATABASE_URL is set).
MSG
