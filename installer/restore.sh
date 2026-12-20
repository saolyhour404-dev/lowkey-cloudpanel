#!/usr/bin/env bash
# L0wkey Cloudpanel — offline platform restore
#
# Invoked by:  sudo lowkey restore /opt/lowkey/backups/platform/lowkey-platform-<ts>.tar.gz
#
# Restores a platform backup archive (format lowkey-platform-backup/v1, as
# produced by the dashboard/API or by `lowkey backup`):
#   1. Validates the archive and extracts it to a private temp directory.
#   2. Stops lowkey-web and lowkey-api.
#   3. Replaces the schema in the platform PostgreSQL database from database.dump.
#   4. Restores /opt/lowkey/config from config/ (backing up the current config first).
#   5. Starts lowkey-api and lowkey-web and waits for health checks.

set -Eeuo pipefail

INSTALL_DIR="${LOWKEY_INSTALL_DIR:-/opt/lowkey}"
CONFIG_DIR="$INSTALL_DIR/config"
ENV_FILE="$CONFIG_DIR/lowkey.env"
BACKUPS_DIR="$INSTALL_DIR/backups"
SERVICE_USER="lowkey"
ARCHIVE=""
ASSUME_YES=0

log()  { printf '\033[1;35m[restore]\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m  ok\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m  warning\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31m  error\033[0m %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --yes|-y) ASSUME_YES=1; shift ;;
    -h|--help) echo "Usage: restore.sh <archive.tar.gz> [--yes]"; exit 0 ;;
    -*) die "Unknown option: $1" ;;
    *) [ -z "$ARCHIVE" ] || die "Only one archive may be given."; ARCHIVE="$1"; shift ;;
  esac
done

[ "$(id -u)" = "0" ] || die "Run as root (sudo)."
[ -n "$ARCHIVE" ] || die "Usage: restore.sh <archive.tar.gz> [--yes]"
[ -f "$ARCHIVE" ] || die "Archive not found: $ARCHIVE"
[ -f "$ENV_FILE" ] || die "Environment file $ENV_FILE not found. Is L0wkey installed at $INSTALL_DIR?"
command -v pg_restore >/dev/null 2>&1 || die "pg_restore not found. Install postgresql-client."
command -v jq >/dev/null 2>&1 || die "jq not found."

if [ "$ASSUME_YES" != "1" ]; then
  if [ -r /dev/tty ]; then
    printf 'Restore %s? This REPLACES the platform database and configuration. [y/N] ' "$ARCHIVE" > /dev/tty
    IFS= read -r reply < /dev/tty || reply=""
    case "$reply" in y|Y|yes|YES) ;; *) die "Restore cancelled." ;; esac
  else
    die "Refusing to restore without --yes in non-interactive mode."
  fi
fi

# Validate the archive before touching anything.
gzip -t "$ARCHIVE" 2>/dev/null || die "Archive is not a valid gzip file."
LISTING="$(tar -tzf "$ARCHIVE" 2>/dev/null)" || die "Archive is corrupted."
echo "$LISTING" | grep -qx 'database.dump' || die "Archive has no database.dump."
echo "$LISTING" | grep -q '^config/' || warn "Archive has no config/ directory (only the database will be restored)."
if echo "$LISTING" | grep -qx 'manifest.json'; then
  tar -xzOf "$ARCHIVE" manifest.json | jq -e '.format == "lowkey-platform-backup/v1"' >/dev/null || die "Unsupported backup format in manifest.json."
fi
echo "$LISTING" | grep -qE '(^|/)\.\.(/|$)' && die "Archive contains suspicious paths."

umask 077
TMP="$(mktemp -d /tmp/lowkey-restore.XXXXXX)"
cleanup() { rm -rf "$TMP" 2>/dev/null || true; }
trap cleanup EXIT
tar -xzf "$ARCHIVE" -C "$TMP" || die "Could not extract archive."
[ -s "$TMP/database.dump" ] || die "Archived database dump is empty."

# shellcheck disable=SC1090
set -a; . "$ENV_FILE"; set +a
[ -n "${LOWKEY_DATABASE_URL:-}" ] || die "LOWKEY_DATABASE_URL is not set in $ENV_FILE."

TS="$(date -u +%Y%m%d-%H%M%S)"
log "Stopping services ..."
systemctl stop lowkey-web 2>/dev/null || true
systemctl stop lowkey-api 2>/dev/null || true
sleep 1

# Keep a copy of the current configuration before it is replaced.
install -d -m 0700 "$BACKUPS_DIR"
SAFETY="$BACKUPS_DIR/config-before-restore-${TS}.tar.gz"
tar -czf "$SAFETY" -C "$INSTALL_DIR" config 2>/dev/null && chmod 0600 "$SAFETY" && ok "Current configuration saved to $SAFETY" || warn "Could not back up current configuration."

log "Restoring PostgreSQL database ..."
if ! pg_restore --list "$TMP/database.dump" >/dev/null 2>&1; then
  die "database.dump is not a valid pg_dump custom-format archive."
fi
psql "$LOWKEY_DATABASE_URL" -v ON_ERROR_STOP=1 -q -c 'DROP SCHEMA IF EXISTS public CASCADE; CREATE SCHEMA public;' || die "Could not reset the database schema."
pg_restore --no-owner --no-privileges --exit-on-error -d "$LOWKEY_DATABASE_URL" "$TMP/database.dump" || die "pg_restore failed. The database may be partially restored; fix the error and retry."
ok "Database restored from archive"

if [ -d "$TMP/config" ]; then
  log "Restoring configuration ..."
  mkdir -p "$CONFIG_DIR"
  # Replace files but never delete update.conf / release.pub that the archive lacked.
  cp -a "$TMP/config/." "$CONFIG_DIR/"
  if id -u "$SERVICE_USER" >/dev/null 2>&1; then chown -R "$SERVICE_USER":"$SERVICE_USER" "$CONFIG_DIR"; fi
  chmod 0700 "$CONFIG_DIR"
  find "$CONFIG_DIR" -type f -exec chmod 0600 {} +
  ok "Configuration restored to $CONFIG_DIR"
else
  warn "Archive contained no configuration; keeping the existing $CONFIG_DIR."
fi

log "Starting services ..."
systemctl daemon-reload
systemctl start lowkey-api
up=0
for _ in $(seq 1 60); do
  if curl -fsS --max-time 2 http://127.0.0.1:8080/api/v1/healthz >/dev/null 2>&1; then up=1; break; fi
  sleep 1
done
if [ "$up" != "1" ]; then
  journalctl -u lowkey-api -n 40 --no-pager || true
  die "lowkey-api did not become healthy after restore. Inspect: journalctl -u lowkey-api -n 100"
fi
ok "lowkey-api healthy"
systemctl start lowkey-web || warn "lowkey-web did not start; check: journalctl -u lowkey-web"
log "Restore complete. Sign in again and verify applications, databases and nodes."
