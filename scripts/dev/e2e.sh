#!/usr/bin/env bash
# End-to-end test bootstrap: resets an isolated database, starts lowkey-api from
# the Linux build, then runs scripts/dev/e2e.py which enrolls a real agent and
# exercises deployments, proxy, databases, backups, workers and cron against Docker.
set -euo pipefail

ROOT=/mnt/c/Users/ok/Downloads/FINN/web-panel
E2E=/tmp/lowkey-e2e

# Stop previous runs (force) and wait until the API ports are free.
pkill -9 -f "lowkey-agent run" 2>/dev/null || true
pkill -9 -f "lowkey-api serve" 2>/dev/null || true
for _ in $(seq 1 30); do
  if ! ss -ltn 2>/dev/null | grep -qE ':(8080|8443)[[:space:]]'; then break; fi
  sleep 0.5
done
if ss -ltn 2>/dev/null | grep -qE ':(8080|8443)[[:space:]]'; then
  echo "ports 8080/8443 are still in use:"; ss -ltnp 2>/dev/null | grep -E ':(8080|8443)[[:space:]]'; exit 1
fi

# Remove containers created by previous e2e runs (only lowkey-managed ones).
docker ps -aq --filter label=lowkey.managed=true 2>/dev/null | xargs -r docker rm -f >/dev/null 2>&1 || true

# Recreate the isolated database (wait for old connections to drain).
for _ in $(seq 1 20); do
  if sudo -n -u postgres psql -q -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS lowkey_e2e;" >/dev/null 2>&1; then break; fi
  sudo -n -u postgres psql -q -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='lowkey_e2e' AND pid <> pg_backend_pid();" >/dev/null 2>&1 || true
  sleep 0.5
done
sudo -n -u postgres psql -q -v ON_ERROR_STOP=1 -c "CREATE DATABASE lowkey_e2e OWNER lowkey;" >/dev/null

WSL_IP=$(hostname -I | awk '{print $1}')
# Dedicated Redis 7 instance bound to the WSL interface (port 127.0.0.1:6379 is
# intercepted by the Windows host in this environment).
if [ -f /tmp/lowkey-e2e-redis.pid ]; then kill "$(cat /tmp/lowkey-e2e-redis.pid)" 2>/dev/null || true; sleep 0.3; fi
E2E_REDIS_PW=e2e_redis_pw_9f3a
redis-server --bind "$WSL_IP" --port 6380 --save "" --appendonly no --requirepass "$E2E_REDIS_PW" --daemonize yes --pidfile /tmp/lowkey-e2e-redis.pid --logfile /tmp/lowkey-e2e-redis.log
sleep 0.5
REDISCLI_AUTH="$E2E_REDIS_PW" redis-cli -h "$WSL_IP" -p 6380 PING | grep -q PONG || { echo "e2e redis failed to start"; cat /tmp/lowkey-e2e-redis.log; exit 1; }

sudo -n rm -rf "$E2E" 2>/dev/null || rm -rf "$E2E" 2>/dev/null || true
mkdir -p "$E2E/bin" "$E2E/logs"
cp "$ROOT/bin/linux/lowkey-api" "$ROOT/bin/linux/lowkey-agent" "$E2E/bin/"
chmod +x "$E2E/bin/lowkey-api" "$E2E/bin/lowkey-agent"

export LOWKEY_ENV=production
export LOWKEY_INSTALL_DIR="$E2E"
export E2E_HOST=$WSL_IP
export LOWKEY_PUBLIC_URL=http://$WSL_IP:8080
export LOWKEY_DATABASE_URL='postgres://lowkey:lowkey_dev_pw@127.0.0.1:5432/lowkey_e2e?sslmode=disable'
export LOWKEY_REDIS_URL="redis://:$E2E_REDIS_PW@$WSL_IP:6380/0"
export LOWKEY_HTTP_ADDR=0.0.0.0:8080
export LOWKEY_AGENT_GATEWAY_ADDR=0.0.0.0:8443
export LOWKEY_AGENT_GATEWAY_HOST=$WSL_IP
export LOWKEY_AGENT_GATEWAY_IPS=$WSL_IP
export LOWKEY_AUTO_MIGRATE=true
export LOWKEY_ENCRYPTION_KEY='MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY='
export LOWKEY_LOG_LEVEL=info

nohup setsid "$E2E/bin/lowkey-api" serve > "$E2E/logs/api.log" 2>&1 &
APIPID=$!
echo "$APIPID" > "$E2E/api.pid"
sleep 0.2

for _ in $(seq 1 60); do
  if ! kill -0 "$APIPID" 2>/dev/null; then break; fi
  if grep -q "http api listening" "$E2E/logs/api.log" 2>/dev/null; then break; fi
  sleep 0.5
done
if ! curl -fsS http://$WSL_IP:8080/api/v1/healthz >/dev/null 2>&1; then
  echo "API failed to start; log:"; tail -n 40 "$E2E/logs/api.log"; exit 1
fi
echo "API ready (pid $APIPID)"

exec python3 "$ROOT/scripts/dev/e2e.py"
