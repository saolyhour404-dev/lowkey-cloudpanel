#!/usr/bin/env bash
# Dev helper: run psql against the local WSL PostgreSQL as the lowkey user.
# usage: wsl-psql.sh <db> [psql args...]
set -euo pipefail
db="$1"; shift
export PGPASSWORD=lowkey_dev_pw
exec psql -h 127.0.0.1 -U lowkey -d "$db" "$@"
