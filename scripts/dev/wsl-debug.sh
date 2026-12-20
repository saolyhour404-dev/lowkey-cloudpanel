#!/usr/bin/env bash
export PGPASSWORD=lowkey_dev_pw
echo "--- db state ---"
psql -h 127.0.0.1 -U lowkey -d lowkey_e2e -c "select email, created_at from administrators" 2>&1 | head -6
psql -h 127.0.0.1 -U lowkey -d lowkey_e2e -c "select id, name, deleted_at from nodes" 2>&1 | head -6
psql -h 127.0.0.1 -U lowkey -d lowkey_e2e -c "select id, name, deleted_at from projects" 2>&1 | head -6
echo "--- api log tail ---"
tail -n 25 /tmp/lowkey-e2e/logs/api.log
echo "--- processes ---"
pgrep -af lowkey- | grep -v postgres || true
