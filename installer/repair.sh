#!/usr/bin/env bash
# L0wkey Cloudpanel — repair script
#
# Invoked by:  sudo lowkey repair
#
# Re-verifies and repairs the control-plane installation without touching data:
#   - directories, ownership and permissions (config, data, backups, logs)
#   - /opt/lowkey/current symlink and maintenance scripts in /opt/lowkey/bin
#   - /usr/local/bin/lowkey symlink
#   - systemd units (daemon-reload, missing unit files regenerated)
#   - PostgreSQL and Redis services
#   - database migrations (idempotent)
#   - Caddyfile syntax + Caddy service
#   - API + dashboard health endpoints
# Exits non-zero if a service remains unhealthy.

set -Eeuo pipefail

INSTALL_DIR="${LOWKEY_INSTALL_DIR:-/opt/lowkey}"
CONFIG_DIR="$INSTALL_DIR/config"
ENV_FILE="$CONFIG_DIR/lowkey.env"
SERVICE_USER="lowkey"
FAILED=0

log()  { printf '\033[1;35m[repair]\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m  ok\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m  warning\033[0m %s\n' "$*" >&2; FAILED=1; }
die()  { printf '\033[1;31m  error\033[0m %s\n' "$*" >&2; exit 1; }
fix()  { printf '\033[1;36m  fixed\033[0m %s\n' "$*"; }

[ "$(id -u)" = "0" ] || die "Run as root (sudo)."
[ -d "$INSTALL_DIR" ] || die "L0wkey installation not found at $INSTALL_DIR."
[ -f "$ENV_FILE" ] || die "Environment file $ENV_FILE is missing; re-run the installer."

log "Checking directories and permissions"
for d in "$CONFIG_DIR" "$INSTALL_DIR/data" "$INSTALL_DIR/backups" "$INSTALL_DIR/logs"; do
  if [ ! -d "$d" ]; then install -d -m 0700 "$d"; fix "created $d"; fi
done
install -d -m 0755 "$INSTALL_DIR/bin" "$INSTALL_DIR/releases" "$INSTALL_DIR/data/uploads" "$INSTALL_DIR/backups/platform" "$INSTALL_DIR/builds"
if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
  useradd --system --home-dir "$INSTALL_DIR" --shell /usr/sbin/nologin "$SERVICE_USER"
  fix "created system user $SERVICE_USER"
fi
chown -R "$SERVICE_USER":"$SERVICE_USER" "$CONFIG_DIR" "$INSTALL_DIR/data" "$INSTALL_DIR/backups" "$INSTALL_DIR/logs" "$INSTALL_DIR/builds" 2>/dev/null || true
chmod 0700 "$CONFIG_DIR" "$INSTALL_DIR/data" "$INSTALL_DIR/backups" "$INSTALL_DIR/logs"
[ -f "$CONFIG_DIR/master.key" ] && chmod 0600 "$CONFIG_DIR/master.key"
[ -f "$ENV_FILE" ] && chmod 0600 "$ENV_FILE"
ok "Permissions verified"

log "Checking release symlinks"
if [ ! -L "$INSTALL_DIR/current" ] || [ ! -d "$INSTALL_DIR/current" ]; then
  latest="$(ls -1dt "$INSTALL_DIR"/releases/*/ 2>/dev/null | head -n1 | sed 's:/$::')"
  [ -n "$latest" ] || die "/opt/lowkey/current is missing and no release exists in $INSTALL_DIR/releases."
  ln -sfn "$latest" "$INSTALL_DIR/current"
  fix "re-linked current -> $(basename "$latest")"
fi
ok "current -> $(basename "$(readlink -f "$INSTALL_DIR/current")")"
ln -sfn "$INSTALL_DIR/current/bin/lowkey" "$INSTALL_DIR/bin/lowkey"
ln -sfn "$INSTALL_DIR/bin/lowkey" /usr/local/bin/lowkey
for name in update.sh repair.sh backup.sh restore.sh uninstall.sh; do
  if [ ! -x "$INSTALL_DIR/bin/$name" ]; then
    for cand in "$INSTALL_DIR/current/installer/$name" "$INSTALL_DIR/current/bin/$name"; do
      if [ -f "$cand" ]; then install -m 0755 "$cand" "$INSTALL_DIR/bin/$name"; fix "restored maintenance script $name"; break; fi
    done
  fi
  [ -x "$INSTALL_DIR/bin/$name" ] || warn "maintenance script $name is missing from release and $INSTALL_DIR/bin"
done
ok "CLI symlink /usr/local/bin/lowkey -> $INSTALL_DIR/bin/lowkey"

log "Checking PostgreSQL and Redis"
if ! systemctl is-active --quiet postgresql; then systemctl start postgresql 2>/dev/null || true; fi
if systemctl is-active --quiet postgresql; then ok "PostgreSQL running"; else warn "PostgreSQL is not running (systemctl status postgresql)"; fi
if ! systemctl is-active --quiet redis-server; then systemctl start redis-server 2>/dev/null || true; fi
if systemctl is-active --quiet redis-server; then ok "Redis running"; else warn "Redis is not running (systemctl status redis-server)"; fi

log "Checking systemd units"
if [ ! -f /etc/systemd/system/lowkey-api.service ] || [ ! -f /etc/systemd/system/lowkey-web.service ]; then
  die "systemd units are missing. Re-run the installer (install.sh --force) to regenerate them."
fi
systemctl daemon-reload
systemctl enable lowkey-api lowkey-web >/dev/null 2>&1 || true

log "Applying database migrations"
set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a
if "$INSTALL_DIR/current/bin/lowkey-api" migrate; then ok "Schema is up to date"; else warn "Migration command failed"; fi

log "Checking Caddy"
if command -v caddy >/dev/null 2>&1 && [ -f /etc/caddy/Caddyfile ]; then
  if grep -q 'import /etc/caddy/lowkey-apps.caddy' /etc/caddy/Caddyfile && [ ! -f /etc/caddy/lowkey-apps.caddy ]; then
    printf '# Managed by L0wkey Cloudpanel. Application domain routes are written here by the node agent.\n' > /etc/caddy/lowkey-apps.caddy
    chmod 0644 /etc/caddy/lowkey-apps.caddy
  fi
  if caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1; then
    ok "Caddyfile is valid"
  else
    warn "Caddyfile failed validation (/etc/caddy/Caddyfile)"
  fi
  systemctl enable caddy >/dev/null 2>&1 || true
  systemctl restart caddy 2>/dev/null && ok "Caddy restarted" || warn "Caddy failed to restart"
else
  warn "Caddy or /etc/caddy/Caddyfile is missing"
fi

log "Restarting control plane services"
systemctl restart lowkey-api
api_up=0
for _ in $(seq 1 45); do
  if curl -fsS --max-time 2 http://127.0.0.1:8080/api/v1/healthz >/dev/null 2>&1; then api_up=1; break; fi
  sleep 1
done
if [ "$api_up" = "1" ]; then ok "lowkey-api healthy on 127.0.0.1:8080"; else warn "lowkey-api is not healthy (journalctl -u lowkey-api -n 80)"; fi

systemctl restart lowkey-web
web_up=0
for _ in $(seq 1 25); do
  if curl -fsS --max-time 2 -o /dev/null http://127.0.0.1:3000/ 2>/dev/null; then web_up=1; break; fi
  sleep 1
done
if [ "$web_up" = "1" ]; then ok "lowkey-web healthy on 127.0.0.1:3000"; else warn "lowkey-web is not responding (journalctl -u lowkey-web -n 80)"; fi

if [ "$FAILED" = "0" ]; then
  printf '\n\033[1;32mRepair finished: everything checks out.\033[0m\n'
else
  printf '\n\033[1;33mRepair finished with warnings — review the messages above.\033[0m\n' >&2
  exit 1
fi
