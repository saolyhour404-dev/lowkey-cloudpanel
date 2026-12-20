#!/usr/bin/env bash
# L0wkey Cloudpanel — platform backup (PostgreSQL + configuration)
#
# Invoked by:  sudo lowkey backup [--to s3://bucket/prefix]
#
# Produces the same archive format the control plane writes for platform
# backups (lowkey-platform-backup/v1): a tar.gz containing
#   manifest.json     format/version/created_at/database info
#   database.dump     pg_dump custom-format dump (restore with pg_restore)
#   config/…          /opt/lowkey/config (env file, master key, CA, update config)
#
# The archive contains secrets (master encryption key, CA key) and is written
# with mode 0600 into /opt/lowkey/backups/platform/.

set -Eeuo pipefail

INSTALL_DIR="${LOWKEY_INSTALL_DIR:-/opt/lowkey}"
CONFIG_DIR="$INSTALL_DIR/config"
ENV_FILE="$CONFIG_DIR/lowkey.env"
OUT_DIR="$INSTALL_DIR/backups/platform"
S3_TARGET=""

log()  { printf '\033[1;35m[backup]\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m  ok\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m  warning\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31m  error\033[0m %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --to) S3_TARGET="${2:-}"; shift 2 ;;
    --to=*) S3_TARGET="${1#*=}"; shift ;;
    -h|--help) echo "Usage: backup.sh [--to s3://bucket/prefix]"; exit 0 ;;
    *) die "Unknown option: $1" ;;
  esac
done

[ "$(id -u)" = "0" ] || die "Run as root (sudo)."
[ -f "$ENV_FILE" ] || die "Environment file $ENV_FILE not found. Is L0wkey installed at $INSTALL_DIR?"
command -v pg_dump >/dev/null 2>&1 || die "pg_dump not found. Install postgresql-client."
command -v jq >/dev/null 2>&1 || die "jq not found."

# shellcheck disable=SC1090
set -a; . "$ENV_FILE"; set +a
[ -n "${LOWKEY_DATABASE_URL:-}" ] || die "LOWKEY_DATABASE_URL is not set in $ENV_FILE."

install -d -m 0700 "$OUT_DIR"
umask 077
TMP="$(mktemp -d /tmp/lowkey-backup.XXXXXX)"
cleanup() { rm -rf "$TMP" 2>/dev/null || true; }
trap cleanup EXIT

TS="$(date -u +%Y%m%d-%H%M%S)"
NAME="Platform backup ${TS}"
FILE="lowkey-platform-${TS}.tar.gz"
ARCHIVE="$OUT_DIR/$FILE"

VERSION="unknown"
[ -f "$INSTALL_DIR/current/manifest.json" ] && VERSION="$(jq -r '.version // "unknown"' "$INSTALL_DIR/current/manifest.json" 2>/dev/null || echo unknown)"

log "Dumping PostgreSQL ..."
pg_dump --format=custom --no-owner --no-privileges --file="$TMP/database.dump" "$LOWKEY_DATABASE_URL" || die "pg_dump failed."
DUMP_SIZE="$(stat -c %s "$TMP/database.dump" 2>/dev/null || wc -c < "$TMP/database.dump")"
[ "${DUMP_SIZE:-0}" -gt 0 ] || die "pg_dump produced an empty dump."
ok "Database dump: $DUMP_SIZE bytes"

log "Capturing configuration ..."
mkdir -p "$TMP/config"
if [ -d "$CONFIG_DIR" ]; then
  cp -a "$CONFIG_DIR/." "$TMP/config/"
  find "$TMP/config" -name '*.sock' -delete 2>/dev/null || true
  find "$TMP/config" -name '*.tmp' -delete 2>/dev/null || true
fi
chmod -R go-rwx "$TMP/config" 2>/dev/null || true

CREATED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
jq -n \
  --arg version "$VERSION" \
  --arg created_at "$CREATED_AT" \
  --arg name "$NAME" \
  --argjson size "$DUMP_SIZE" \
  '{format:"lowkey-platform-backup/v1", version:$version, created_at:$created_at, backup_name:$name,
    generator:"lowkey-cli/backup.sh", database:{format:"pg_dump_custom", file:"database.dump", size:$size}}' \
  > "$TMP/manifest.json"

log "Writing archive ..."
tar -czf "$ARCHIVE" -C "$TMP" manifest.json database.dump config
chmod 0600 "$ARCHIVE"

# Verify by reading the archive back (gzip + required entries + non-empty dump).
gzip -t "$ARCHIVE" || die "Archive failed gzip integrity check."
LISTING="$(tar -tzf "$ARCHIVE")"
echo "$LISTING" | grep -qx 'manifest.json' || die "Archive is missing manifest.json."
echo "$LISTING" | grep -qx 'database.dump' || die "Archive is missing database.dump."
echo "$LISTING" | grep -q '^config/' || die "Archive is missing config/."
tar -xzOf "$ARCHIVE" manifest.json | jq -e '.format == "lowkey-platform-backup/v1"' >/dev/null || die "Archive manifest is invalid."
tar -xzOf "$ARCHIVE" database.dump | head -c 1 | grep -q . || die "Archived database dump is empty."

SHA="$(sha256sum "$ARCHIVE" | awk '{print $1}')"
SIZE="$(stat -c %s "$ARCHIVE" 2>/dev/null || wc -c < "$ARCHIVE")"
ok "Verified archive: $ARCHIVE"
printf '  Size:    %s bytes\n  SHA-256: %s\n' "$SIZE" "$SHA"
printf '%s  %s\n' "$SHA" "$FILE" > "$ARCHIVE.sha256"
chmod 0600 "$ARCHIVE.sha256"

if [ -n "$S3_TARGET" ]; then
  case "$S3_TARGET" in s3://*) ;; *) die "--to expects an s3://bucket/prefix destination." ;; esac
  command -v aws >/dev/null 2>&1 || die "The AWS CLI (aws) is required for --to uploads. Install awscli and configure credentials, or copy the archive manually."
  DEST="${S3_TARGET%/}/$FILE"
  log "Uploading to $DEST ..."
  aws s3 cp "$ARCHIVE" "$DEST" --only-show-errors || die "S3 upload failed."
  aws s3 cp "$ARCHIVE.sha256" "${DEST}.sha256" --only-show-errors || warn "Checksum file upload failed."
  ok "Uploaded to $DEST"
fi

log "Restore with: sudo lowkey restore $ARCHIVE"
