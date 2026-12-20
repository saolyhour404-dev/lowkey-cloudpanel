#!/usr/bin/env bash
# L0wkey Cloudpanel — platform update / rollback script
#
# Invoked by:  sudo lowkey update [--check] [--channel stable|beta]
#              sudo lowkey rollback            (update.sh --rollback)
#
# Flow (update):
#   1. Read current release + /opt/lowkey/config/update.conf (base URL, channel, public key).
#   2. Fetch manifest.json (+ manifest.json.sig), verify the Ed25519 signature.
#   3. Download the release tarball for this architecture and verify its SHA-256.
#   4. Take a pre-update PostgreSQL custom-format dump.
#   5. Extract the new release into /opt/lowkey/releases/<version> (immutable).
#   6. Run migrations with the new binary, atomically switch /opt/lowkey/current, restart services.
#   7. Verify /api/v1/healthz; on failure automatically roll back to the previous release.
#
# Every step is appended to /opt/lowkey/logs/update.log.

set -Eeuo pipefail

INSTALL_DIR="${LOWKEY_INSTALL_DIR:-/opt/lowkey}"
CONFIG_DIR="$INSTALL_DIR/config"
RELEASES_DIR="$INSTALL_DIR/releases"
BACKUPS_DIR="$INSTALL_DIR/backups"
LOGS_DIR="$INSTALL_DIR/logs"
BIN_DIR="$INSTALL_DIR/bin"
ENV_FILE="$CONFIG_DIR/lowkey.env"
UPDATE_CONF="$CONFIG_DIR/update.conf"
LOG_FILE="$LOGS_DIR/update.log"

MODE="update"
CHANNEL=""
BUNDLE=""
RELEASE_URL=""
PUBLIC_KEY=""
ALLOW_UNSIGNED=0

mkdir -p "$LOGS_DIR" 2>/dev/null || true
log()  { printf '\033[1;35m[update]\033[0m %s\n' "$*"; echo "$(date -u +%FT%TZ) $*" >> "$LOG_FILE" 2>/dev/null || true; }
ok()   { printf '\033[1;32m  ok\033[0m %s\n' "$*"; echo "$(date -u +%FT%TZ) ok: $*" >> "$LOG_FILE" 2>/dev/null || true; }
warn() { printf '\033[1;33m  warning\033[0m %s\n' "$*" >&2; echo "$(date -u +%FT%TZ) warning: $*" >> "$LOG_FILE" 2>/dev/null || true; }
die()  { printf '\033[1;31m  error\033[0m %s\n' "$*" >&2; echo "$(date -u +%FT%TZ) error: $*" >> "$LOG_FILE" 2>/dev/null || true; exit 1; }

WORK_DIR=""
cleanup() { [ -n "$WORK_DIR" ] && rm -rf "$WORK_DIR" 2>/dev/null || true; }
trap cleanup EXIT

usage() {
  cat <<'EOF'
Usage: update.sh [--check] [--rollback] [--channel stable|beta]
                 [--release-url URL] [--bundle PATH|URL] [--public-key PATH] [--allow-unsigned]
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --check) MODE="check"; shift ;;
    --rollback) MODE="rollback"; shift ;;
    --channel) CHANNEL="${2:-}"; shift 2 ;;
    --channel=*) CHANNEL="${1#*=}"; shift ;;
    --release-url) RELEASE_URL="${2:-}"; shift 2 ;;
    --release-url=*) RELEASE_URL="${1#*=}"; shift ;;
    --bundle) BUNDLE="${2:-}"; shift 2 ;;
    --bundle=*) BUNDLE="${1#*=}"; shift ;;
    --public-key) PUBLIC_KEY="${2:-}"; shift 2 ;;
    --public-key=*) PUBLIC_KEY="${1#*=}"; shift ;;
    --allow-unsigned) ALLOW_UNSIGNED=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "Unknown option: $1" ;;
  esac
done

[ "$(id -u)" = "0" ] || die "This command must be run as root (use sudo)."
[ -d "$INSTALL_DIR" ] || die "L0wkey is not installed at $INSTALL_DIR."
[ -f "$ENV_FILE" ] || die "Environment file $ENV_FILE is missing."

configured_channel="stable"
configured_url=""
configured_key=""
if [ -f "$UPDATE_CONF" ]; then
  # shellcheck disable=SC1090
  . "$UPDATE_CONF"
  configured_channel="${UPDATE_CHANNEL:-stable}"
  configured_url="${UPDATE_BASE_URL:-}"
  configured_key="${UPDATE_PUBLIC_KEY:-}"
fi
[ -n "$CHANNEL" ] || CHANNEL="$configured_channel"
[ -n "$RELEASE_URL" ] || RELEASE_URL="${UPDATE_MANIFEST_URL:-${configured_url%/}}"
[ -n "$PUBLIC_KEY" ] || PUBLIC_KEY="$configured_key"
if [ -n "$PUBLIC_KEY" ] && [ ! -r "$PUBLIC_KEY" ]; then warn "Configured public key $PUBLIC_KEY is missing; signature verification will fail."; fi

current_version() {
  local m="$INSTALL_DIR/current/manifest.json"
  if [ -f "$m" ]; then jq -r '.version // empty' "$m" 2>/dev/null || true; fi
}

load_env() {
  set -a
  # shellcheck disable=SC1090
  . "$ENV_FILE"
  set +a
}

health_ok() {
  local tries=0
  while [ "$tries" -lt 45 ]; do
    if curl -fsS --max-time 3 http://127.0.0.1:8080/api/v1/healthz >/dev/null 2>&1; then return 0; fi
    tries=$((tries + 1)); sleep 1
  done
  return 1
}

restart_services() {
  systemctl daemon-reload
  systemctl restart lowkey-api
  health_ok || return 1
  systemctl restart lowkey-web || return 1
  local tries=0
  while [ "$tries" -lt 25 ]; do
    if curl -fsS --max-time 2 -o /dev/null http://127.0.0.1:3000/ 2>/dev/null; then return 0; fi
    tries=$((tries + 1)); sleep 1
  done
  return 1
}

switch_current() {
  ln -sfn "$1" "$INSTALL_DIR/current"
}

install_scripts_from() {
  local dir="$1" name
  for name in update.sh repair.sh backup.sh restore.sh uninstall.sh; do
    [ -f "$dir/$name" ] && install -m 0755 "$dir/$name" "$BIN_DIR/$name"
  done
}

# ---------------------------------------------------------------------------
# Rollback to previous release
# ---------------------------------------------------------------------------

do_rollback() {
  local current target prev
  current="$(readlink -f "$INSTALL_DIR/current" || true)"
  prev="$(readlink -f "$INSTALL_DIR/previous" 2>/dev/null || true)"
  if [ -z "$prev" ] || [ ! -d "$prev" ] || [ "$prev" = "$current" ]; then
    # Fall back to newest other release directory.
    prev=""
    while IFS= read -r d; do
      [ "$(readlink -f "$d")" = "$current" ] && continue
      prev="$d"; break
    done < <(ls -1dt "$RELEASES_DIR"/*/ 2>/dev/null | sed 's:/$::')
  fi
  [ -n "$prev" ] && [ -d "$prev" ] || die "No previous release is available to roll back to."
  target="$prev"
  log "Rolling back to $(basename "$target") (from $(basename "${current:-none}"))"
  ln -sfn "$current" "$INSTALL_DIR/previous" 2>/dev/null || true
  switch_current "$target"
  install_scripts_from "$target/installer"
  load_env
  "$INSTALL_DIR/current/bin/lowkey-api" migrate >> "$LOG_FILE" 2>&1 || warn "Migrations for the rolled-back release reported errors; continuing."
  if restart_services; then
    ok "Rolled back to $(basename "$target"); health checks passed"
  else
    warn "Rolled-back release failed health checks; restoring $current"
    switch_current "${current:-$target}"
    restart_services || true
    die "Rollback health check failed. Inspect: journalctl -u lowkey-api -n 100"
  fi
}

# ---------------------------------------------------------------------------
# Resolve a release into $WORK_DIR/src (manifest + binaries + web)
# ---------------------------------------------------------------------------

verify_manifest_signature() {
  local manifest="$1" sig_file="$2" pubkey="$3" sig_bin="$WORK_DIR/manifest.sig.bin"
  [ -s "$sig_file" ] || return 1
  if grep -q 'BEGIN' "$sig_file"; then cp "$sig_file" "$sig_bin"
  else tr -d '\r\n ' < "$sig_file" | base64 -d > "$sig_bin" 2>/dev/null || return 1; fi
  openssl pkeyutl -verify -pubin -inkey "$pubkey" -rawin -in "$manifest" -sigfile "$sig_bin" >/dev/null 2>&1
}

verify_file() {
  local file="$1" manifest="$2" key="$3"
  local want actual
  want="$(jq -r --arg k "$key" '.files[$k] // empty' "$manifest")"
  [ -f "$file" ] || die "Release is missing $key."
  if [ -n "$want" ]; then
    actual="$(sha256sum "$file" | awk '{print $1}')"
    [ "$actual" = "$want" ] || die "Checksum mismatch for $key (expected $want, got $actual)."
  fi
}

unpack_release() {
  local src="$WORK_DIR/src"
  mkdir -p "$src"
  if [ -n "$BUNDLE" ]; then
    if [ -d "$BUNDLE" ]; then cp -a "$BUNDLE/." "$src/"
    else
      local bf="$BUNDLE"
      case "$BUNDLE" in
        http://*|https://*) bf="$WORK_DIR/bundle.tar.gz"; curl -fsSL --retry 3 --max-time 600 "$BUNDLE" -o "$bf" || die "Could not download bundle." ;;
        *) [ -f "$BUNDLE" ] || die "Bundle not found: $BUNDLE" ;;
      esac
      tar -xzf "$bf" -C "$src" || die "Could not extract bundle."
      if [ ! -f "$src/manifest.json" ]; then
        local sub; sub="$(find "$src" -maxdepth 2 -name manifest.json -printf '%h\n' | head -n1 || true)"
        [ -n "$sub" ] || die "Bundle has no manifest.json."
        mkdir -p "$WORK_DIR/nested"; cp -a "$sub/." "$WORK_DIR/nested/"; rm -rf "$src"; mv "$WORK_DIR/nested" "$src"
      fi
    fi
    if [ -n "$PUBLIC_KEY" ] && [ -f "$src/manifest.json.sig" ]; then
      verify_manifest_signature "$src/manifest.json" "$src/manifest.json.sig" "$PUBLIC_KEY" || die "Release manifest signature verification FAILED."
      ok "Manifest signature verified"
    else
      [ "$ALLOW_UNSIGNED" = "1" ] || warn "Local bundle without a verified signature."
    fi
  else
    [ -n "$RELEASE_URL" ] || die "No update source configured. Pass --release-url or set UPDATE_BASE_URL in $UPDATE_CONF."
    RELEASE_URL="${RELEASE_URL%/}"
    curl -fsSL --retry 3 --max-time 60 "$RELEASE_URL/manifest.json" -o "$src/manifest.json" || die "Could not fetch release manifest."
    local sig_ok=0
    if [ -n "$PUBLIC_KEY" ] && [ -r "$PUBLIC_KEY" ]; then
      curl -fsSL --retry 3 --max-time 60 "$RELEASE_URL/manifest.json.sig" -o "$src/manifest.json.sig" || die "manifest.json.sig could not be fetched."
      verify_manifest_signature "$src/manifest.json" "$src/manifest.json.sig" "$PUBLIC_KEY" || die "Release manifest signature verification FAILED."
      sig_ok=1; ok "Manifest signature verified"
    fi
    if [ "$sig_ok" != "1" ]; then
      [ "$ALLOW_UNSIGNED" = "1" ] || die "Refusing unsigned remote update. Configure a release public key or pass --allow-unsigned."
      warn "Proceeding with an UNSIGNED release (--allow-unsigned)."
    fi
    local artifact sha
    artifact="$(jq -r --arg a "linux-${ARCH:-amd64}" '.artifacts[$a].file // empty' "$src/manifest.json")"
    sha="$(jq -r --arg a "linux-${ARCH:-amd64}" '.artifacts[$a].sha256 // empty' "$src/manifest.json")"
    [ -n "$artifact" ] || die "Manifest has no artifact for linux-${ARCH:-amd64}."
    curl -fsSL --retry 3 --max-time 900 "$RELEASE_URL/$artifact" -o "$WORK_DIR/artifact.tar.gz" || die "Could not download release artifact."
    local got; got="$(sha256sum "$WORK_DIR/artifact.tar.gz" | awk '{print $1}')"
    [ -n "$sha" ] && [ "$got" = "$sha" ] || die "Release artifact checksum mismatch."
    ok "Artifact checksum verified"
    # The archive embeds a staged manifest (no self-checksum); keep the verified one.
    cp "$src/manifest.json" "$WORK_DIR/manifest.verified.json"
    rm -f "$src/manifest.json"
    tar -xzf "$WORK_DIR/artifact.tar.gz" -C "$src" || die "Could not extract release artifact."
    cp "$WORK_DIR/manifest.verified.json" "$src/manifest.json"
  fi
  NEW_VERSION="$(jq -r '.version // empty' "$src/manifest.json")"
  [ -n "$NEW_VERSION" ] || die "Release manifest has no version."
  verify_file "$src/lowkey-api" "$src/manifest.json" "lowkey-api"
  verify_file "$src/lowkey" "$src/manifest.json" "lowkey"
  verify_file "$src/lowkey-agent" "$src/manifest.json" "lowkey-agent"
  if [ -f "$src/web.tar.gz" ]; then
    verify_file "$src/web.tar.gz" "$src/manifest.json" "web.tar.gz"
    rm -rf "$src/web"; tar -xzf "$src/web.tar.gz" -C "$src"; rm -f "$src/web.tar.gz"
  fi
  [ -f "$src/web/start.js" ] || die "Release is missing web/start.js."
  chmod 0755 "$src/lowkey-api" "$src/lowkey" "$src/lowkey-agent"
}

# ---------------------------------------------------------------------------
# Check
# ---------------------------------------------------------------------------

do_check() {
  [ -n "$RELEASE_URL" ] || die "No release source configured (UPDATE_BASE_URL / --release-url)."
  WORK_DIR="$(mktemp -d /tmp/lowkey-update.XXXXXX)"
  local cur latest
  cur="$(current_version)"; [ -n "$cur" ] || cur="unknown"
  curl -fsSL --retry 2 --max-time 30 "${RELEASE_URL%/}/manifest.json" -o "$WORK_DIR/manifest.json" || die "Could not fetch release manifest from ${RELEASE_URL%/}/manifest.json"
  if [ -n "$PUBLIC_KEY" ] && [ -r "$PUBLIC_KEY" ]; then
    if curl -fsSL --retry 2 --max-time 30 "${RELEASE_URL%/}/manifest.json.sig" -o "$WORK_DIR/manifest.json.sig" 2>/dev/null; then
      verify_manifest_signature "$WORK_DIR/manifest.json" "$WORK_DIR/manifest.json.sig" "$PUBLIC_KEY" || die "Manifest signature verification FAILED."
    else
      warn "manifest.json.sig could not be fetched; signature not verified."
    fi
  fi
  latest="$(jq -r '.version // empty' "$WORK_DIR/manifest.json")"
  [ -n "$latest" ] || die "Manifest is invalid."
  printf 'Current version:  %s\n' "$cur"
  printf 'Latest version:   %s (channel %s, released %s)\n' "$latest" "$(jq -r '.channel // "stable"' "$WORK_DIR/manifest.json")" "$(jq -r '.released_at // "unknown"' "$WORK_DIR/manifest.json")"
  if [ "$cur" = "$latest" ]; then
    printf 'Status:           up to date\n'
  else
    printf 'Status:           update available (%s -> %s)\n' "$cur" "$latest"
    printf 'Notes:            %s\n' "$(jq -r '.notes // "(none)"' "$WORK_DIR/manifest.json")"
  fi
}

# ---------------------------------------------------------------------------
# Update
# ---------------------------------------------------------------------------

do_update() {
  load_env
  ARCH="$(dpkg --print-architecture 2>/dev/null || echo amd64)"
  [ "$ARCH" = "arm64" ] || ARCH="amd64"
  local current_dir current_ver
  current_dir="$(readlink -f "$INSTALL_DIR/current" || true)"
  current_ver="$(current_version)"; [ -n "$current_ver" ] || current_ver="unknown"
  WORK_DIR="$(mktemp -d /tmp/lowkey-update.XXXXXX)"; chmod 0700 "$WORK_DIR"
  log "Updating L0wkey Cloudpanel (current: $current_ver, channel: $CHANNEL)"
  unpack_release
  if [ "$NEW_VERSION" = "$current_ver" ] && [ "$ALLOW_UNSIGNED" != "2" ]; then
    ok "Already running version $NEW_VERSION; nothing to do."
    return 0
  fi
  log "Release ${NEW_VERSION} downloaded and verified"

  # 1. Pre-update database dump
  install -d -m 0700 "$BACKUPS_DIR" "$BACKUPS_DIR/pre-update"
  local dump="$BACKUPS_DIR/pre-update/pre-update-${NEW_VERSION}-$(date -u +%Y%m%d-%H%M%S).dump"
  if command -v pg_dump >/dev/null 2>&1; then
    log "Backing up the database to $dump"
    pg_dump --format=custom --no-owner --no-privileges --file="$dump" "$LOWKEY_DATABASE_URL" || die "Pre-update database backup failed; aborting update."
    chmod 0600 "$dump"
    ok "Pre-update database backup written ($(du -h "$dump" | awk '{print $1}'))"
  else
    warn "pg_dump not found; skipping the pre-update database backup."
  fi

  # 2. Install new release directory
  local target="$RELEASES_DIR/$NEW_VERSION" stage="$RELEASES_DIR/.staging-${NEW_VERSION}-$$"
  rm -rf "$stage"
  install -d -m 0755 "$stage/bin" "$stage/web"
  install -m 0755 "$WORK_DIR/src/lowkey-api" "$WORK_DIR/src/lowkey-agent" "$WORK_DIR/src/lowkey" "$stage/bin/"
  cp -a "$WORK_DIR/src/web/." "$stage/web/"
  cp "$WORK_DIR/src/manifest.json" "$stage/manifest.json"
  [ -d "$WORK_DIR/src/installer" ] && cp -a "$WORK_DIR/src/installer" "$stage/installer"
  rm -rf "$target"; mv "$stage" "$target"
  ok "Release files installed at $target"

  # 3. Migrate using the new binary (still on the old current symlink)
  log "Running database migrations with lowkey-api ${NEW_VERSION}"
  "$target/bin/lowkey-api" migrate >> "$LOG_FILE" 2>&1 || die "Migrations failed; the current release was not changed."

  # 4. Switch and restart
  local previous_dir="$current_dir"
  [ -n "$previous_dir" ] && ln -sfn "$previous_dir" "$INSTALL_DIR/previous"
  switch_current "$target"
  install_scripts_from "$target/installer"
  if restart_services; then
    ok "Updated to ${NEW_VERSION}; health checks passed"
    log "Update complete: ${current_ver} -> ${NEW_VERSION}"
    return 0
  fi

  warn "New release failed health checks; automatically rolling back to $(basename "${previous_dir:-old}")"
  journalctl -u lowkey-api -n 25 --no-pager >> "$LOG_FILE" 2>&1 || true
  if [ -n "$previous_dir" ] && [ -d "$previous_dir" ]; then
    switch_current "$previous_dir"
    install_scripts_from "$previous_dir/installer"
    "$previous_dir/bin/lowkey-api" migrate >> "$LOG_FILE" 2>&1 || true
    if restart_services; then
      ok "Rolled back to $(basename "$previous_dir"); the platform is healthy again"
      die "Update to ${NEW_VERSION} failed and was rolled back. See $LOG_FILE and: journalctl -u lowkey-api -n 100"
    fi
  fi
  die "Update failed and automatic rollback did not restore health. Manual intervention required (see: journalctl -u lowkey-api)."
}

case "$MODE" in
  check) do_check ;;
  rollback) do_rollback ;;
  update) do_update ;;
esac
