#!/usr/bin/env bash
# Dev helper: create the local lowkey database roles used by integration tests.
set -euo pipefail

sudo -n -u postgres psql -v ON_ERROR_STOP=1 <<'SQL'
DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'lowkey') THEN
    CREATE ROLE lowkey LOGIN PASSWORD 'lowkey_dev_pw' CREATEDB;
  END IF;
END
$$;
SQL

for db in lowkey lowkey_test; do
  if ! sudo -n -u postgres psql -tAc "SELECT 1 FROM pg_database WHERE datname='${db}'" | grep -q 1; then
    sudo -n -u postgres createdb -O lowkey "${db}"
  fi
done

PGPASSWORD=lowkey_dev_pw psql -h 127.0.0.1 -U lowkey -d lowkey -tAc 'select version()' | head -1
redis-cli ping
