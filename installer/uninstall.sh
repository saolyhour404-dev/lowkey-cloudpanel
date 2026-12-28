#!/usr/bin/env bash
# L0wkey Cloudpanel — control-plane uninstaller
#
#   sudo bash /opt/lowkey/bin/uninstall.sh [--yes] [--purge]
#   sudo lowkey uninstall [--yes] [--purge]
#
# Default: stops and removes the L0wkey services, release files and CLI link.
#          Keeps /opt/lowkey/config, data, backups and the databases untouched.
# --purge: additionally deletes /opt/lowkey, /etc/lowkey, the Caddyfile written
#          by the installer and drops the platform PostgreSQL database and role.
#          Installed system packages (PostgreSQL, Redis, Caddy, Node.js) are NOT
#          removed. Worker node workloads and Docker volumes are never touched.

set -Eeuo pipefail

INSTALL_DIR="${LOWKEY_INSTALL_DIR:-/opt/lowkey}"
ASSUME_YES=0
PURGE=0

log()  { printf '\033[1;35m[uninstall]\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m  ok\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m  warning\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31m  error\033[0m %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --yes|-y) ASSUME_YES=1; shift ;;
    --purge) PURGE=1; shift ;;
    -h|--help) echo "Usage: uninstall.sh [--yes] [--purge]"; exit 0 ;;
    *) die "Unknown option: $1" ;;
  esac
done

[ "$(id -u)" = "0" ] || die "Run as root (sudo)."

if [ "$ASSUME_YES" != "1" ]; then
  if [ -r /dev/tty ]; then
    if [ "$PURGE" = "1" ]; then
      printf 'PURGE uninstall: remove services, /opt/lowkey (including configuration, backups, data) AND the platform database? [y/N] ' > /dev/tty
    else
      printf 'Remove the L0wkey services and application files? Configuration, data and backups are kept. [y/N] ' > /dev/tty
    fi
    IFS= read -r reply < /dev/tty || reply=""
    case "$reply" in y|Y|yes|YES) ;; *) die "Uninstall cancelled." ;; esac
  else
    die "Refusing to uninstall without --yes in non-interactive mode."
  fi
fi

log "Stopping and removing services"
for unit in lowkey-web lowkey-api; do
  systemctl disable --now "$unit" >/dev/null 2>&1 || true
  rm -f "/etc/systemd/system/${unit}.service"
done
systemctl daemon-reload
ok "Services removed (lowkey-api, lowkey-web)"

log "Removing application files"
rm -f /usr/local/bin/lowkey
rm -rf "$INSTALL_DIR/releases" "$INSTALL_DIR/current" "$INSTALL_DIR/previous" "$INSTALL_DIR/bin"
ok "Releases, current symlink and CLI removed"

if grep -q 'reverse_proxy 127.0.0.1:8080' /etc/caddy/Caddyfile 2>/dev/null; then
  cp /etc/caddy/Caddyfile "/etc/caddy/Caddyfile.lowkey-removed-$(date -u +%Y%m%d%H%M%S)" 2>/dev/null || true
  printf '# L0wkey Cloudpanel was uninstalled. Site configuration removed.\n' > /etc/caddy/Caddyfile
  rm -f /etc/caddy/lowkey-apps.caddy
  rm -rf /etc/caddy/lowkey-apps-certs
  systemctl reload caddy >/dev/null 2>&1 || systemctl restart caddy >/dev/null 2>&1 || true
  ok "Caddy site configuration removed (previous file kept as backup in /etc/caddy/)"
fi

if [ "$PURGE" = "1" ]; then
  log "Purging platform data (--purge)"
  # Drop only the platform database and role; leave the PostgreSQL server installed.
  if command -v psql >/dev/null 2>&1 && id -u postgres >/dev/null 2>&1; then
    sudo -u postgres psql -q -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='lowkey' AND pid <> pg_backend_pid();" >/dev/null 2>&1 || true
    sudo -u postgres dropdb --if-exists lowkey >/dev/null 2>&1 || warn "Could not drop database 'lowkey'."
    sudo -u postgres psql -q -c "DROP ROLE IF EXISTS lowkey;" >/dev/null 2>&1 || warn "Could not drop role 'lowkey'."
    ok "Platform database and role dropped"
  else
    warn "psql/postgres not available; database was not dropped."
  fi
  for unit in lowkey-agent; do
    systemctl disable --now "$unit" >/dev/null 2>&1 || true
    rm -f "/etc/systemd/system/${unit}.service"
  done
  systemctl daemon-reload
  rm -rf "$INSTALL_DIR" /etc/lowkey
  if id -u lowkey >/dev/null 2>&1; then userdel -r lowkey >/dev/null 2>&1 || userdel lowkey >/dev/null 2>&1 || true; fi
  ok "Purged $INSTALL_DIR, /etc/lowkey and the lowkey user"
  log "Packages (PostgreSQL, Redis, Caddy, Node.js) were left installed. Worker nodes are not affected."
else
  log "Kept: $INSTALL_DIR/config, $INSTALL_DIR/data, $INSTALL_DIR/backups, $INSTALL_DIR/logs"
  log "Run with --purge to delete them as well (download a platform backup first)."
fi

log "Uninstall complete."
