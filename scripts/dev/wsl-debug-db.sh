#!/usr/bin/env bash
echo "--- backups ---"
sudo -n -u postgres psql -d lowkey_e2e -c "select type, status, verified, left(coalesce(error,''), 160) as error, file_name from backups order by created_at desc limit 4" 2>&1 | head -10
echo "--- notifications ---"
sudo -n -u postgres psql -d lowkey_e2e -c "select type, title, left(message, 140) as message from notifications order by created_at desc limit 6" 2>&1 | head -12
echo "--- agent log ---"
tail -n 12 /tmp/lowkey-e2e/logs/agent.log
echo "--- backups dir ---"
ls -la /tmp/lowkey-e2e/agent-backups 2>/dev/null | head -10
