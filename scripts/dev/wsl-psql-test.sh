#!/usr/bin/env bash
# Dev helper: reset lowkey_test schema and apply the initial migration.
set -euo pipefail
export PGPASSWORD=lowkey_dev_pw
PSQL="psql -h 127.0.0.1 -U lowkey -v ON_ERROR_STOP=1 -q"
$PSQL -d lowkey_test -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public;"
$PSQL -d lowkey_test -f /mnt/c/Users/ok/Downloads/FINN/web-panel/services/api/migrations/0001_init.sql
$PSQL -d lowkey_test -tAc "select count(*) || ' tables created' from information_schema.tables where table_schema = 'public'"
