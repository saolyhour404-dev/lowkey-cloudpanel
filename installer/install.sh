#!/usr/bin/env bash
# L0wkey Cloudpanel — Control Plane installer (served as /install.sh)
#
#   curl -fsSL https://YOUR_INSTALLER_DOMAIN/install.sh | sudo bash -s -- \
#       --domain panel.example.com --email admin@example.com
#
# Or from a release bundle / local checkout:
#   sudo bash installer/install.sh --bundle ./dist/lowkey-0.1.0-linux-amd64.tar.gz --domain panel.example.com
#
# Stages: preflight -> dependencies -> release (signature + checksum verified)
# -> PostgreSQL/Redis -> env file -> Caddy -> systemd -> firewall -> migrate -> health.

set -Eeuo pipefail

INSTALL_DIR="${LOWKEY_INSTALL_DIR:-/opt/lowkey}"
CONFIG_DIR="$INSTALL_DIR/config"
DATA_DIR="$INSTALL_DIR/data"
RELEASES_DIR="$INSTALL_DIR/releases"
LOGS_DIR="$INSTALL_DIR/logs"
BACKUPS_DIR="$INSTALL_DIR/backups"
BIN_DIR="$INSTALL_DIR/bin"
ENV_FILE="$CONFIG_DIR/lowkey.env"
UPDATE_CONF="$CONFIG_DIR/update.conf"
SERVICE_USER="lowkey"

DOMAIN="${LOWKEY_DOMAIN:-}"
ACME_EMAIL="${LOWKEY_ACME_EMAIL:-}"
ADMIN_EMAIL="${LOWKEY_SEED_ADMIN_EMAIL:-}"
ADMIN_PASSWORD="${LOWKEY_SEED_ADMIN_PASSWORD:-}"
ADMIN_NAME="${LOWKEY_SEED_ADMIN_NAME:-Administrator}"
BUNDLE="${LOWKEY_BUNDLE:-}"
RELEASE_URL="${LOWKEY_RELEASE_URL:-}"
PUBLIC_KEY="${LOWKEY_RELEASE_PUBLIC_KEY:-}"
CHANNEL="${LOWKEY_UPDATE_CHANNEL:-stable}"
VERSION_OVERRIDE=""
HTTP_ONLY=0
ALLOW_UNSIGNED=0
SKIP_FIREWALL=0
WITH_DOCKER=0
NO_SEED=0
FORCE=0
KEEP_ENV=0
NON_INTERACTIVE=0
UPDATE_MANIFEST_URL=""

log()  { printf '\033[1;35m[install]\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m  ok\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m  warning\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31m  error\033[0m %s\n' "$*" >&2; exit 1; }
step() { printf '\n\033[1m==> %s\033[0m\n' "$*"; }

have_tty() { [ -r /dev/tty ] && { true </dev/tty; } 2>/dev/null; }

prompt_admin_password() {
  local email="$1" p1 p2
  while :; do
    printf 'Password for the initial administrator %s (min 12 characters, hidden): ' "$email" > /dev/tty
    IFS= read -rs p1 < /dev/tty || { printf '\n' > /dev/tty; die "Password entry aborted."; }
    printf '\n' > /dev/tty
    printf 'Repeat password: ' > /dev/tty
    IFS= read -rs p2 < /dev/tty || { printf '\n' > /dev/tty; die "Password entry aborted."; }
    printf '\n' > /dev/tty
    if [ "$p1" != "$p2" ]; then printf 'Passwords do not match, try again.\n' > /dev/tty; continue; fi
    if [ "${#p1}" -lt 12 ]; then printf 'Password must be at least 12 characters, try again.\n' > /dev/tty; continue; fi
    ADMIN_PASSWORD="$p1"
    return 0
  done
}

SCRIPT_PATH="${BASH_SOURCE[0]:-$0}"
SCRIPT_DIR="$(cd -- "$(dirname -- "$SCRIPT_PATH")" 2>/dev/null && pwd || true)"
WORK_DIR=""
cleanup() { [ -n "$WORK_DIR" ] && rm -rf "$WORK_DIR" 2>/dev/null || true; }
trap cleanup EXIT

# Release signing key (Ed25519 public key PEM) used when --public-key and a local
# installer/keys/release.pub are not available — for example when this script is
# piped directly from the repository (curl ... | sudo bash). Override with
# --public-key <pem> to verify releases signed by a different key.
DEFAULT_RELEASE_PUBKEY='-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEAVyEuCrRyuAFurWXwAlf7VlE5Y0Tqo3agxKlAJ43R+0g=
-----END PUBLIC KEY-----'

# Default release source: the newest GitHub release of the project. Its assets
# are manifest.json, manifest.json.sig and lowkey-<version>-linux-<arch>.tar.gz.
# Override with --release-url or LOWKEY_RELEASE_URL (e.g. your own mirror).
DEFAULT_RELEASE_URL="https://github.com/saolyhour404-dev/lowkey-cloudpanel/releases/latest/download"

usage() {
  cat <<'EOF'
L0wkey Cloudpanel control plane installer

Options:
  --domain FQDN            Public domain for the dashboard (Caddy obtains HTTPS automatically)
  --http-only              Serve over HTTP on port 80 instead of HTTPS (not recommended)
  --email ADDRESS          Contact email for Let's Encrypt (ACME), not the panel login
  --admin-email ADDRESS    Panel owner login email (prompted interactively when omitted;
                           leave blank at the prompt to use the browser setup screen)
  --admin-password PASS    Password for the owner login (min 12 chars; prompted interactively
                           when --admin-email is set; generated if non-interactive)
  --admin-name NAME        Display name for the owner account
  --bundle PATH|URL        Release bundle directory, .tar.gz file or URL
  --release-url URL        Base URL serving manifest.json, manifest.json.sig and the release tarball
                           (default: the project's latest GitHub release download URL)
  --public-key PATH        Ed25519 release public key (PEM) used to verify manifest.json.sig
                           (default: the embedded project release key)
  --allow-unsigned         Accept a release without a verified signature (not recommended)
  --channel NAME           Update channel: stable (default) or beta
  --with-docker            Also install Docker Engine + Buildx on this host
  --skip-firewall          Do not modify UFW
  --force                  Reinstall application files over an existing installation, keeping
                           its environment file, master key, CA and database/Redis configuration
  --non-interactive        Never prompt
  -h, --help               Show this help

Environment variables: LOWKEY_DOMAIN, LOWKEY_ACME_EMAIL, LOWKEY_SEED_ADMIN_EMAIL,
LOWKEY_SEED_ADMIN_PASSWORD, LOWKEY_BUNDLE, LOWKEY_RELEASE_URL, LOWKEY_RELEASE_PUBLIC_KEY.
EOF
}

parse_args() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --domain) DOMAIN="${2:-}"; shift 2 ;;
      --domain=*) DOMAIN="${1#*=}"; shift ;;
      --email|--acme-email) ACME_EMAIL="${2:-}"; shift 2 ;;
      --email=*|--acme-email=*) ACME_EMAIL="${1#*=}"; shift ;;
      --admin-email) ADMIN_EMAIL="${2:-}"; shift 2 ;;
      --admin-email=*) ADMIN_EMAIL="${1#*=}"; shift ;;
      --admin-password) ADMIN_PASSWORD="${2:-}"; shift 2 ;;
      --admin-password=*) ADMIN_PASSWORD="${1#*=}"; shift ;;
      --admin-name) ADMIN_NAME="${2:-}"; shift 2 ;;
      --admin-name=*) ADMIN_NAME="${1#*=}"; shift ;;
      --bundle) BUNDLE="${2:-}"; shift 2 ;;
      --bundle=*) BUNDLE="${1#*=}"; shift ;;
      --release-url) RELEASE_URL="${2:-}"; shift 2 ;;
      --release-url=*) RELEASE_URL="${1#*=}"; shift ;;
      --public-key) PUBLIC_KEY="${2:-}"; shift 2 ;;
      --public-key=*) PUBLIC_KEY="${1#*=}"; shift ;;
      --channel) CHANNEL="${2:-}"; shift 2 ;;
      --channel=*) CHANNEL="${1#*=}"; shift ;;
      --version) VERSION_OVERRIDE="${2:-}"; shift 2 ;;
      --version=*) VERSION_OVERRIDE="${1#*=}"; shift ;;
      --http-only) HTTP_ONLY=1; shift ;;
      --allow-unsigned) ALLOW_UNSIGNED=1; shift ;;
      --skip-firewall) SKIP_FIREWALL=1; shift ;;
      --with-docker) WITH_DOCKER=1; shift ;;
      --no-seed) NO_SEED=1; shift ;;
      --force) FORCE=1; shift ;;
      --non-interactive) NON_INTERACTIVE=1; shift ;;
      -h|--help) usage; exit 0 ;;
      *) die "Unknown option: $1 (use --help)" ;;
    esac
  done
}

preflight() {
  step "Preflight checks"
  [ "$(id -u)" = "0" ] || die "This installer must run as root: curl -fsSL ... | sudo bash"
  [ -r /etc/os-release ] || die "Cannot read /etc/os-release; unsupported operating system."
  # shellcheck disable=SC1091
  . /etc/os-release
  OS_ID="${ID:-unknown}"; OS_VER="${VERSION_ID:-unknown}"; OS_PRETTY="${PRETTY_NAME:-$OS_ID $OS_VER}"
  log "Operating system: $OS_PRETTY"
  if [ "$OS_ID" != "ubuntu" ] || { [ "$OS_VER" != "22.04" ] && [ "$OS_VER" != "24.04" ]; }; then
    [ "$FORCE" = "1" ] || die "Unsupported OS: $OS_PRETTY. Supported: Ubuntu 22.04 / 24.04 LTS (use --force to override)."
    warn "Unsupported OS ($OS_PRETTY); continuing because --force was given."
  fi
  case "$(uname -m)" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) die "Unsupported CPU architecture: $(uname -m)" ;;
  esac
  ok "Architecture: $(uname -m) ($ARCH)"

  command -v systemctl >/dev/null 2>&1 || die "systemd is required."
  [ -d /run/systemd/system ] || { [ "$FORCE" = "1" ] || die "systemd is not running as PID 1."; }

  local cpus mem_mb disk_gb
  cpus="$(nproc 2>/dev/null || echo 1)"
  mem_mb="$(awk '/MemTotal/ {printf "%d", $2/1024}' /proc/meminfo 2>/dev/null || echo 0)"
  disk_gb="$(df -Pk / | awk 'NR==2 {printf "%d", $4/1024/1024}' 2>/dev/null || echo 0)"
  log "Resources: ${cpus} vCPU, ${mem_mb} MB RAM, ${disk_gb} GB free on /"
  # Hard minimum (the control plane only runs PostgreSQL, Redis, the API and the
  # dashboard; builds and databases run on worker nodes). The recommended sizing
  # is 2 vCPU / 4 GB RAM / 20 GB free disk; hosts between the hard minimum and
  # the recommendation only get a warning.
  if [ "$cpus" -lt 2 ] || [ "$mem_mb" -lt 1800 ] || [ "$disk_gb" -lt 8 ]; then
    if [ "$FORCE" = "1" ]; then warn "Very low resources for a control-plane host (hard minimum: 2 vCPU, 2 GB RAM, 8 GB free disk)."
    else die "Insufficient resources: need at least 2 vCPU, 2 GB RAM and 8 GB free disk (recommended: 2 vCPU, 4 GB RAM, 20 GB free disk). Use --force to override."; fi
  elif [ "$cpus" -lt 2 ] || [ "$mem_mb" -lt 3500 ] || [ "$disk_gb" -lt 20 ]; then
    warn "Below the recommended sizing (2 vCPU, 4 GB RAM, 20 GB free disk) — continuing; keep builds and databases on worker nodes and add disk space if you plan to store many backups locally."
  fi

  if [ -f "$ENV_FILE" ]; then
    if [ "$FORCE" != "1" ]; then
      die "An installation already exists at $INSTALL_DIR (found $ENV_FILE).
       Use 'sudo lowkey update' to upgrade, 'sudo lowkey repair' to fix problems, or
       re-run with --force to reinstall the application files (the environment file,
       master key, CA and database/Redis configuration are preserved)."
    fi
    KEEP_ENV=1
  fi

  case "$CHANNEL" in stable|beta) ;; *) die "--channel must be stable or beta." ;; esac
  if [ -n "$ADMIN_PASSWORD" ] && [ "${#ADMIN_PASSWORD}" -lt 12 ]; then
    die "--admin-password must be at least 12 characters."
  fi
  if [ "$NO_SEED" = "1" ]; then ADMIN_EMAIL=""; ADMIN_PASSWORD=""; fi

  # Interactive installs can set the first owner login here. Scripted installs
  # (--non-interactive, no TTY) keep the old behaviour: use --admin-email /
  # --admin-password, or create the owner on the browser setup screen.
  if [ "$KEEP_ENV" != "1" ] && [ "$NO_SEED" != "1" ] && [ "$NON_INTERACTIVE" != "1" ] && have_tty; then
    if [ -z "$ADMIN_EMAIL" ]; then
      printf 'Admin email for the first owner (leave blank to use the browser setup screen): ' > /dev/tty
      IFS= read -r ADMIN_EMAIL < /dev/tty || ADMIN_EMAIL=""
      ADMIN_EMAIL="$(printf '%s' "$ADMIN_EMAIL" | tr -d '[:space:]')"
    fi
    if [ -n "$ADMIN_EMAIL" ] && [ -z "$ADMIN_PASSWORD" ]; then
      prompt_admin_password "$ADMIN_EMAIL"
    fi
  fi
  if [ -n "$ADMIN_PASSWORD" ] && [ -z "$ADMIN_EMAIL" ]; then
    warn "--admin-password requires --admin-email; ignoring it (create the owner on the setup screen)."
    ADMIN_PASSWORD=""
  fi
  if [ -n "$ADMIN_EMAIL" ]; then
    if ! printf '%s' "$ADMIN_EMAIL" | grep -Eq '^[^[:space:]@]+@[^[:space:]@]+\.[^[:space:]@]+$'; then
      die "Admin email looks invalid: $ADMIN_EMAIL"
    fi
    if [ -z "$ADMIN_PASSWORD" ]; then
      if [ "$NON_INTERACTIVE" != "1" ] && have_tty; then
        prompt_admin_password "$ADMIN_EMAIL"
      else
        ADMIN_PASSWORD="$(openssl rand -base64 18 | tr -d '/+=' | cut -c1-20)"
        GENERATED_ADMIN_PASSWORD="$ADMIN_PASSWORD"
      fi
    fi
  fi
  if [ -z "$DOMAIN" ] && [ -n "$ACME_EMAIL" ]; then warn "ACME email is ignored without --domain."; fi
  if [ -n "$DOMAIN" ]; then
    case "$DOMAIN" in
      http://*|https://*|*/*) die "--domain must be a bare hostname such as panel.example.com." ;;
    esac
  fi

  # Public URL
  if [ -n "$DOMAIN" ]; then
    if [ "$HTTP_ONLY" = "1" ]; then PUBLIC_URL="http://${DOMAIN}"; else PUBLIC_URL="https://${DOMAIN}"; fi
  else
    local ip
    ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
    [ -n "$ip" ] || ip="127.0.0.1"
    PUBLIC_URL="http://${ip}"
    warn "No --domain given: the panel will be served over plain HTTP at ${PUBLIC_URL}. Use a domain and HTTPS before exposing it to the internet."
  fi
  log "Public URL: $PUBLIC_URL"

  # Port conflicts (skip ports already owned by a previous L0wkey install)
  local port
  for port in 3000 8080 8443; do
    if ss -ltn 2>/dev/null | awk '{print $4}' | grep -qE "[:.]${port}\$"; then
      if systemctl is-active --quiet lowkey-api 2>/dev/null || systemctl is-active --quiet lowkey-web 2>/dev/null; then
        warn "Port ${port} is in use by an existing L0wkey service; it will be restarted."
      else
        [ "$FORCE" = "1" ] || die "Port ${port} is already in use by another process. Free it and re-run (ss -ltnp | grep :${port})."
      fi
    fi
  done
  ok "Preflight passed"
}

install_dependencies() {
  step "Installing system dependencies"
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -qq
  apt-get install -y -qq --no-install-recommends \
    ca-certificates curl gnupg openssl jq git tar gzip rsync ufw iproute2 lsb-release apt-transport-https \
    postgresql postgresql-client redis-server >/dev/null
  ok "Base packages, PostgreSQL and Redis installed"

  # Redis 7 from redis.io when available (Ubuntu 22.04 ships 6.x)
  local redis_major
  redis_major="$(redis-server --version 2>/dev/null | sed -n 's/.*v=\([0-9]*\)\..*/\1/p' || echo 0)"
  if [ "${redis_major:-0}" -lt 7 ]; then
    if curl -fsSL --max-time 20 https://packages.redis.io/gpg | gpg --dearmor --yes -o /usr/share/keyrings/redis-archive-keyring.gpg 2>/dev/null; then
      echo "deb [signed-by=/usr/share/keyrings/redis-archive-keyring.gpg] https://packages.redis.io/deb $(lsb_release -cs) main" > /etc/apt/sources.list.d/redis.list
      if apt-get update -qq && apt-get install -y -qq redis-server >/dev/null 2>&1; then
        redis_major="$(redis-server --version 2>/dev/null | sed -n 's/.*v=\([0-9]*\)\..*/\1/p' || echo 0)"
      else
        rm -f /etc/apt/sources.list.d/redis.list
        apt-get update -qq >/dev/null 2>&1 || true
        warn "Redis 7 repository unavailable; continuing with distro Redis ${redis_major}."
      fi
    fi
  fi
  ok "Redis $(redis-server --version | awk '{print $3}')"

  # Caddy
  if ! command -v caddy >/dev/null 2>&1; then
    if curl -fsSL --max-time 30 https://dl.cloudsmith.io/public/caddy/stable/gpg.key | gpg --dearmor --yes -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg 2>/dev/null \
      && curl -fsSL --max-time 30 https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt -o /etc/apt/sources.list.d/caddy-stable.list; then
      apt-get update -qq
      if ! apt-get install -y -qq caddy >/dev/null 2>&1; then
        rm -f /etc/apt/sources.list.d/caddy-stable.list
        apt-get update -qq && apt-get install -y -qq caddy >/dev/null || die "Could not install Caddy. Install caddy 2.x manually and re-run."
      fi
    else
      apt-get install -y -qq caddy >/dev/null || die "Could not install Caddy (repository unreachable and not in distro). Install caddy 2.x manually and re-run."
    fi
  fi
  ok "Caddy $(caddy version | awk '{print $1}')"

  # Node.js 22 LTS for the Next.js standalone server
  local node_major=0
  if command -v node >/dev/null 2>&1; then node_major="$(node -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0)"; fi
  if [ "${node_major:-0}" -lt 20 ]; then
    if curl -fsSL --max-time 30 https://deb.nodesource.com/setup_22.x | bash - >/dev/null 2>&1; then
      apt-get install -y -qq nodejs >/dev/null || warn "NodeSource install failed."
    fi
    if ! command -v node >/dev/null 2>&1 || [ "$(node -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0)" -lt 20 ]; then
      apt-get install -y -qq nodejs >/dev/null 2>&1 || true
    fi
  fi
  if command -v node >/dev/null 2>&1 && [ "$(node -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0)" -ge 20 ]; then
    ok "Node.js $(node --version)"
  else
    die "Node.js 20+ is required to run the dashboard. Install Node.js 20 or 22 and re-run."
  fi

  if [ "$WITH_DOCKER" = "1" ]; then
    step "Installing Docker Engine (optional worker role)"
    install -m 0755 -d /etc/apt/keyrings
    if curl -fsSL --max-time 30 https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc; then
      chmod a+r /etc/apt/keyrings/docker.asc
      # shellcheck disable=SC1091
      . /etc/os-release
      echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu ${VERSION_CODENAME} stable" > /etc/apt/sources.list.d/docker.list
      apt-get update -qq
      apt-get install -y -qq docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin >/dev/null || apt-get install -y -qq docker.io >/dev/null
    else
      apt-get install -y -qq docker.io >/dev/null
    fi
    systemctl enable --now docker >/dev/null 2>&1 || true
    ok "Docker installed"
  fi
}

# ---------------------------------------------------------------------------
# Release resolution + verification
# ---------------------------------------------------------------------------

sha256_of() { sha256sum "$1" | awk '{print $1}'; }

verify_manifest_signature() {
  local manifest="$1" sig_file="$2" pubkey="$3"
  [ -s "$sig_file" ] || return 1
  local sig_bin="$WORK_DIR/manifest.sig.bin"
  if grep -q 'BEGIN' "$sig_file"; then
    cp "$sig_file" "$sig_bin"
  else
    base64 -d "$sig_file" > "$sig_bin" 2>/dev/null || tr -d '\r\n ' < "$sig_file" | base64 -d > "$sig_bin" 2>/dev/null || return 1
  fi
  openssl pkeyutl -verify -pubin -inkey "$pubkey" -rawin -in "$manifest" -sigfile "$sig_bin" >/dev/null 2>&1
}

verify_release_files() {
  local dir="$1" manifest="$2"
  local missing=0
  for f in lowkey-api lowkey-agent lowkey; do
    local want actual
    want="$(jq -r --arg f "$f" '.files[$f] // empty' "$manifest")"
    [ -f "$dir/$f" ] || die "Release is missing $f"
    if [ -n "$want" ]; then
      actual="$(sha256_of "$dir/$f")"
      [ "$actual" = "$want" ] || die "Checksum mismatch for $f (expected $want, got $actual)."
    fi
    chmod 0755 "$dir/$f"
  done
  if [ -f "$dir/web.tar.gz" ]; then
    local want actual
    want="$(jq -r '.files["web.tar.gz"] // empty' "$manifest")"
    if [ -n "$want" ]; then
      actual="$(sha256_of "$dir/web.tar.gz")"
      [ "$actual" = "$want" ] || die "Checksum mismatch for web.tar.gz."
    fi
    rm -rf "$dir/web"
    tar -xzf "$dir/web.tar.gz" -C "$dir"
    rm -f "$dir/web.tar.gz"
    [ -f "$dir/web/start.js" ] || die "Release web bundle is missing start.js"
  fi
  [ -f "$dir/web/start.js" ] || die "Release is missing the dashboard bundle (web/start.js)."
}

obtain_release() {
  step "Obtaining release"
  WORK_DIR="$(mktemp -d /tmp/lowkey-install.XXXXXX)"
  chmod 0700 "$WORK_DIR"
  local src="$WORK_DIR/src"
  mkdir -p "$src"
  local pubkey=""
  if [ -n "$PUBLIC_KEY" ]; then
    [ -r "$PUBLIC_KEY" ] || die "Public key not readable: $PUBLIC_KEY"
    pubkey="$PUBLIC_KEY"
  elif [ -f "$SCRIPT_DIR/keys/release.pub" ]; then
    pubkey="$SCRIPT_DIR/keys/release.pub"
  elif [ -f "$SCRIPT_DIR/release.pub" ]; then
    pubkey="$SCRIPT_DIR/release.pub"
  else
    pubkey="$WORK_DIR/default-release.pub"
    printf '%s\n' "$DEFAULT_RELEASE_PUBKEY" > "$pubkey"
    chmod 0600 "$pubkey"
  fi

  local resolved_bundle="$BUNDLE"
  if [ -z "$resolved_bundle" ] && [ -z "$RELEASE_URL" ]; then
    # Running from inside a bundle directory?
    if [ -f "$SCRIPT_DIR/manifest.json" ] && [ -f "$SCRIPT_DIR/lowkey-api" ]; then
      resolved_bundle="$SCRIPT_DIR"
    else
      RELEASE_URL="$DEFAULT_RELEASE_URL"
    fi
  fi

  if [ -n "$resolved_bundle" ]; then
    log "Using release bundle: $resolved_bundle"
    if [ -d "$resolved_bundle" ]; then
      cp -a "$resolved_bundle/." "$src/"
    else
      local bundle_file="$resolved_bundle"
      case "$resolved_bundle" in
        http://*|https://*)
          bundle_file="$WORK_DIR/bundle.tar.gz"
          curl -fsSL --retry 3 --max-time 600 "$resolved_bundle" -o "$bundle_file" || die "Could not download release bundle."
          ;;
        *)
          [ -f "$resolved_bundle" ] || die "Release bundle not found: $resolved_bundle"
          ;;
      esac
      tar -xzf "$bundle_file" -C "$src" || die "Could not extract release bundle."
    fi
    # If nested in a single top-level directory, descend into it.
    if [ ! -f "$src/manifest.json" ]; then
      local sub
      sub="$(find "$src" -maxdepth 2 -name manifest.json -printf '%h\n' | head -n1 || true)"
      [ -n "$sub" ] || die "Release bundle does not contain manifest.json."
      cp -a "$sub/." "$WORK_DIR/unpacked/"
      rm -rf "$src"; mv "$WORK_DIR/unpacked" "$src"
    fi
    local sig_ok=0
    if [ -n "$pubkey" ] && [ -f "$src/manifest.json.sig" ]; then
      verify_manifest_signature "$src/manifest.json" "$src/manifest.json.sig" "$pubkey" || die "Release manifest signature verification FAILED."
      sig_ok=1
      ok "Release manifest signature verified"
    fi
    if [ "$sig_ok" != "1" ]; then
      warn "Release manifest is not signed/verified (local bundle without a matching public key and signature)."
    fi
    verify_release_files "$src" "$src/manifest.json"
  else
    [ -n "$RELEASE_URL" ] || die "No release source. Pass --release-url https://releases.example.com/lowkey (or --bundle)."
    RELEASE_URL="${RELEASE_URL%/}"
    log "Fetching release manifest from $RELEASE_URL ..."
    curl -fsSL --retry 3 --max-time 60 "$RELEASE_URL/manifest.json" -o "$src/manifest.json" || die "Could not fetch $RELEASE_URL/manifest.json"
    local sig_ok=0
    if [ -n "$pubkey" ]; then
      curl -fsSL --retry 3 --max-time 60 "$RELEASE_URL/manifest.json.sig" -o "$src/manifest.json.sig" || die "Release is signed but manifest.json.sig could not be fetched."
      verify_manifest_signature "$src/manifest.json" "$src/manifest.json.sig" "$pubkey" || die "Release manifest signature verification FAILED."
      sig_ok=1
      ok "Release manifest signature verified"
    fi
    if [ "$sig_ok" != "1" ]; then
      [ "$ALLOW_UNSIGNED" = "1" ] || die "Refusing to install a remote release without signature verification. Pass --public-key <pem> (or --allow-unsigned to override)."
      warn "Installing an UNSIGNED remote release because --allow-unsigned was given."
    fi
    local channel artifact
    channel="$(jq -r '.channel // "stable"' "$src/manifest.json")"
    if [ "$channel" != "$CHANNEL" ] && [ "$ALLOW_UNSIGNED" != "1" ]; then
      warn "Manifest channel is '$channel' but '$CHANNEL' was requested."
    fi
    artifact="$(jq -r --arg a "linux-${ARCH}" '.artifacts[$a].file // empty' "$src/manifest.json")"
    [ -n "$artifact" ] || die "Release manifest has no artifact for linux-${ARCH}."
    local want_sha
    want_sha="$(jq -r --arg a "linux-${ARCH}" '.artifacts[$a].sha256 // empty' "$src/manifest.json")"
    log "Downloading $artifact ..."
    curl -fsSL --retry 3 --max-time 900 "$RELEASE_URL/$artifact" -o "$WORK_DIR/artifact.tar.gz" || die "Could not download $RELEASE_URL/$artifact"
    local got_sha; got_sha="$(sha256_of "$WORK_DIR/artifact.tar.gz")"
    [ -n "$want_sha" ] && [ "$got_sha" = "$want_sha" ] || die "Artifact checksum mismatch (expected ${want_sha:-<none>}, got $got_sha)."
    ok "Artifact checksum verified (sha256 ${got_sha:0:16}…)"
    # Keep the signed manifest; the archive embeds a staged copy without its own checksum.
    cp "$src/manifest.json" "$WORK_DIR/manifest.verified.json"
    rm -f "$src/manifest.json"
    tar -xzf "$WORK_DIR/artifact.tar.gz" -C "$src" || die "Could not extract release archive."
    cp "$WORK_DIR/manifest.verified.json" "$src/manifest.json"
    verify_release_files "$src" "$src/manifest.json"
  fi

  RELEASE_VERSION="$(jq -r '.version // empty' "$src/manifest.json")"
  [ -n "$RELEASE_VERSION" ] || die "Release manifest has no version."
  [ -z "$VERSION_OVERRIDE" ] || [ "$VERSION_OVERRIDE" = "$RELEASE_VERSION" ] || warn "Manifest version $RELEASE_VERSION differs from --version $VERSION_OVERRIDE; using the manifest version."
  RELEASE_SRC="$src"
  [ -n "$pubkey" ] && RELEASE_PUBKEY_USED="$pubkey" || RELEASE_PUBKEY_USED=""
  ok "Release ${RELEASE_VERSION} ready (channel $(jq -r '.channel // "stable"' "$src/manifest.json"))"
}

install_release() {
  step "Installing release ${RELEASE_VERSION} into $RELEASES_DIR"
  install -d -m 0755 "$INSTALL_DIR" "$RELEASES_DIR" "$BIN_DIR"
  install -d -m 0700 "$CONFIG_DIR" "$DATA_DIR" "$LOGS_DIR" "$BACKUPS_DIR" "$DATA_DIR/uploads" "$BACKUPS_DIR/platform"
  local target="$RELEASES_DIR/$RELEASE_VERSION" stage="$RELEASES_DIR/.staging-${RELEASE_VERSION}-$$"
  rm -rf "$stage"
  install -d -m 0755 "$stage/bin" "$stage/web"
  install -m 0755 "$RELEASE_SRC/lowkey-api" "$stage/bin/lowkey-api"
  install -m 0755 "$RELEASE_SRC/lowkey-agent" "$stage/bin/lowkey-agent"
  install -m 0755 "$RELEASE_SRC/lowkey" "$stage/bin/lowkey"
  cp -a "$RELEASE_SRC/web/." "$stage/web/"
  cp "$RELEASE_SRC/manifest.json" "$stage/manifest.json"
  if [ -d "$RELEASE_SRC/installer" ]; then cp -a "$RELEASE_SRC/installer" "$stage/installer"; fi

  if [ -d "$target" ]; then
    rm -rf "$target.old"; mv "$target" "$target.old"
  fi
  mv "$stage" "$target"; rm -rf "$target.old"
  ln -sfn "$target" "$INSTALL_DIR/current"
  ln -sfn "$INSTALL_DIR/current/bin/lowkey" "$BIN_DIR/lowkey"
  ln -sfn "$BIN_DIR/lowkey" /usr/local/bin/lowkey
  ok "Release active: $INSTALL_DIR/current -> releases/$RELEASE_VERSION"

  # Install maintenance scripts into $BIN_DIR for the CLI host commands.
  local src_scripts="$target/installer"
  [ -d "$src_scripts" ] || src_scripts="$SCRIPT_DIR"
  local name
  for name in update.sh repair.sh backup.sh restore.sh uninstall.sh; do
    if [ -f "$src_scripts/$name" ]; then
      install -m 0755 "$src_scripts/$name" "$BIN_DIR/$name"
    else
      warn "Maintenance script $name not found in release bundle."
    fi
  done
  ok "Maintenance scripts installed in $BIN_DIR"
}

configure_database() {
  step "Configuring PostgreSQL"
  systemctl enable --now postgresql >/dev/null 2>&1 || systemctl restart postgresql
  local pg_major
  pg_major="$(pg_lsclusters -h 2>/dev/null | awk 'NR==1 {print $1}' || true)"
  if [ -n "$pg_major" ]; then
    local pg_state
    pg_state="$(pg_lsclusters -h 2>/dev/null | awk 'NR==1 {print $4}' || true)"
    [ "$pg_state" = "online" ] || pg_ctlcluster "$pg_major" main start || true
  fi
  for _ in $(seq 1 20); do
    sudo -u postgres psql -tAc 'SELECT 1' >/dev/null 2>&1 && break
    sleep 0.5
  done
  DB_PASSWORD="$(openssl rand -hex 24)"
  sudo -u postgres psql -v ON_ERROR_STOP=1 -q <<SQL
DO \$\$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'lowkey') THEN
    CREATE ROLE lowkey LOGIN PASSWORD '${DB_PASSWORD}';
  ELSE
    ALTER ROLE lowkey WITH LOGIN PASSWORD '${DB_PASSWORD}';
  END IF;
END
\$\$;
SQL
  if ! sudo -u postgres psql -tAc "SELECT 1 FROM pg_database WHERE datname='lowkey'" | grep -q 1; then
    sudo -u postgres createdb -O lowkey lowkey
  fi
  ok "Database 'lowkey' and role 'lowkey' configured (loopback only)"
}

configure_redis() {
  step "Configuring Redis"
  REDIS_PASSWORD="$(openssl rand -hex 24)"
  local conf=""
  for c in /etc/redis/redis.conf /etc/redis.conf; do [ -f "$c" ] && { conf="$c"; break; }; done
  [ -n "$conf" ] || die "Redis configuration file not found."
  cp "$conf" "${conf}.lowkey.bak"
  # Bind loopback only and require a password. Remove conflicting directives first.
  sed -i -E '/^[#[:space:]]*bind[[:space:]]/d; /^[#[:space:]]*requirepass[[:space:]]/d; /^[#[:space:]]*protected-mode[[:space:]]/d; /^[#[:space:]]*supervised[[:space:]]/d' "$conf"
  {
    printf '\n# --- L0wkey Cloudpanel ---\n'
    printf 'bind 127.0.0.1 ::1\n'
    printf 'protected-mode yes\n'
    printf 'port 6379\n'
    printf 'requirepass %s\n' "$REDIS_PASSWORD"
    printf 'supervised systemd\n'
    printf 'dir /var/lib/redis\n'
  } >> "$conf"
  mkdir -p /var/lib/redis && chown redis:redis /var/lib/redis 2>/dev/null || true
  systemctl enable redis-server >/dev/null 2>&1 || true
  systemctl restart redis-server || die "Redis failed to start."
  for _ in $(seq 1 20); do
    REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli -h 127.0.0.1 -p 6379 PING 2>/dev/null | grep -q PONG && break
    sleep 0.3
  done
  REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli -h 127.0.0.1 -p 6379 PING 2>/dev/null | grep -q PONG || die "Redis did not accept the configured password."
  ok "Redis bound to loopback with password authentication (backup: ${conf}.lowkey.bak)"
}

write_env() {
  step "Writing environment configuration"
  if [ ! -f "$ENV_FILE" ] || [ "$FORCE" != "1" ]; then
    local enc_key
    enc_key="$(openssl rand -base64 32 | tr -d '\n')"
    umask 077
    cat > "$ENV_FILE" <<EOF
# L0wkey Cloudpanel control-plane environment (mode 0600). Keep this file secret.
LOWKEY_ENV=production
LOWKEY_PUBLIC_URL=${PUBLIC_URL}
LOWKEY_HTTP_ADDR=127.0.0.1:8080
LOWKEY_AGENT_GATEWAY_ADDR=0.0.0.0:8443
LOWKEY_DATABASE_URL=postgres://lowkey:${DB_PASSWORD}@127.0.0.1:5432/lowkey?sslmode=disable
LOWKEY_REDIS_URL=redis://:${REDIS_PASSWORD}@127.0.0.1:6379/0
LOWKEY_INSTALL_DIR=${INSTALL_DIR}
LOWKEY_ENCRYPTION_KEY=${enc_key}
LOWKEY_LOG_LEVEL=info
LOWKEY_TRUSTED_PROXIES=127.0.0.1,::1
LOWKEY_AUTO_MIGRATE=false
LOWKEY_UPDATE_CHANNEL=${CHANNEL}
EOF
    if [ -n "$RELEASE_URL" ]; then
      echo "LOWKEY_UPDATE_MANIFEST_URL=${RELEASE_URL%/}/manifest.json" >> "$ENV_FILE"
    fi
    umask 022
    chmod 0600 "$ENV_FILE"
    ok "Wrote $ENV_FILE (master encryption key and database/redis credentials generated)"
  else
    ok "Keeping existing $ENV_FILE"
    # A reinstall with an explicit --domain switches the public URL (the Caddyfile
    # is re-rendered below). Without --domain the existing public URL is kept.
    if [ -n "$DOMAIN" ]; then
      local old_url
      old_url="$(grep -E '^LOWKEY_PUBLIC_URL=' "$ENV_FILE" | tail -n1 | cut -d= -f2- || true)"
      if [ "$old_url" != "$PUBLIC_URL" ]; then
        sed -i "s|^LOWKEY_PUBLIC_URL=.*|LOWKEY_PUBLIC_URL=${PUBLIC_URL}|" "$ENV_FILE"
        chmod 0600 "$ENV_FILE"
        ok "Updated LOWKEY_PUBLIC_URL: ${old_url:-<unset>} -> ${PUBLIC_URL}"
      fi
    fi
  fi
  if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
    useradd --system --home-dir "$INSTALL_DIR" --shell /usr/sbin/nologin "$SERVICE_USER"
  fi
  chown -R "$SERVICE_USER":"$SERVICE_USER" "$CONFIG_DIR" "$DATA_DIR" "$LOGS_DIR" "$BACKUPS_DIR"
  chmod 0700 "$CONFIG_DIR" "$DATA_DIR" "$LOGS_DIR" "$BACKUPS_DIR"

  # Update configuration consumed by update.sh (root-only).
  {
    echo "# Written by install.sh — consumed by /opt/lowkey/bin/update.sh"
    echo "UPDATE_CHANNEL=${CHANNEL}"
    [ -n "$RELEASE_URL" ] && echo "UPDATE_BASE_URL=${RELEASE_URL%/}"
    [ -n "${UPDATE_MANIFEST_URL:-}" ] && echo "UPDATE_MANIFEST_URL=${UPDATE_MANIFEST_URL}"
  } > "$UPDATE_CONF"
  if [ -n "${RELEASE_PUBKEY_USED:-}" ] && [ -r "$RELEASE_PUBKEY_USED" ]; then
    cp "$RELEASE_PUBKEY_USED" "$CONFIG_DIR/release.pub"
    echo "UPDATE_PUBLIC_KEY=${CONFIG_DIR}/release.pub" >> "$UPDATE_CONF"
  fi
  chmod 0600 "$UPDATE_CONF"
}

configure_caddy() {
  step "Configuring Caddy"
  install -d -m 0755 /etc/caddy
  # The node agent manages application domain routes in this imported file
  # (including on a single-host install where the panel Caddy owns ports 80/443).
  local apps_file="/etc/caddy/lowkey-apps.caddy"
  if [ ! -f "$apps_file" ]; then
    printf '# Managed by L0wkey Cloudpanel. Application domain routes are written here by the node agent.\n' > "$apps_file"
    chmod 0644 "$apps_file"
  fi
  local site
  if [ -n "$DOMAIN" ] && [ "$HTTP_ONLY" != "1" ]; then site="$DOMAIN"; else site=":80"; fi
  {
    if [ -n "$ACME_EMAIL" ] && [ -n "$DOMAIN" ] && [ "$HTTP_ONLY" != "1" ]; then
      printf '{\n\temail %s\n}\n\n' "$ACME_EMAIL"
    fi
    cat <<EOF
${site} {
	encode zstd gzip

	handle /api/* {
		reverse_proxy 127.0.0.1:8080 {
			flush_interval -1
		}
	}
	handle /ws/* {
		reverse_proxy 127.0.0.1:8080 {
			flush_interval -1
		}
	}
	handle /node.sh {
		reverse_proxy 127.0.0.1:8080
	}
	handle /install.sh {
		reverse_proxy 127.0.0.1:8080
	}
	handle /install/* {
		reverse_proxy 127.0.0.1:8080
	}
	handle {
		reverse_proxy 127.0.0.1:3000
	}
}
EOF
  } > /etc/caddy/Caddyfile
  printf '\nimport %s\n' "$apps_file" >> /etc/caddy/Caddyfile
  caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1 || die "Generated Caddyfile failed validation (/etc/caddy/Caddyfile)."
  systemctl enable caddy >/dev/null 2>&1 || true
  ok "Caddyfile written for ${site} (/etc/caddy/Caddyfile)"
}

install_services() {
  step "Installing systemd services"
  if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
    useradd --system --home-dir "$INSTALL_DIR" --shell /usr/sbin/nologin "$SERVICE_USER"
  fi

  # The unit files below are identical to deploy/systemd/*.service. They are
  # rendered here so paths always match $INSTALL_DIR.
  cat > /etc/systemd/system/lowkey-api.service <<EOF
[Unit]
Description=L0wkey Cloudpanel Control Plane API
Documentation=https://github.com/lowkey-cloudpanel/lowkey
After=network-online.target postgresql.service redis-server.service
Wants=network-online.target
Requires=postgresql.service redis-server.service

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_USER}
EnvironmentFile=${ENV_FILE}
WorkingDirectory=${INSTALL_DIR}
ExecStartPre=${INSTALL_DIR}/current/bin/lowkey-api migrate
ExecStart=${INSTALL_DIR}/current/bin/lowkey-api serve
Restart=always
RestartSec=3
TimeoutStopSec=25
LimitNOFILE=65536
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
ProtectHome=true
ReadWritePaths=${INSTALL_DIR}
StandardOutput=journal
StandardError=journal
SyslogIdentifier=lowkey-api

[Install]
WantedBy=multi-user.target
EOF

  cat > /etc/systemd/system/lowkey-web.service <<EOF
[Unit]
Description=L0wkey Cloudpanel Dashboard (Next.js)
Documentation=https://github.com/lowkey-cloudpanel/lowkey
After=network-online.target lowkey-api.service
Wants=network-online.target lowkey-api.service

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_USER}
Environment=NODE_ENV=production
Environment=PORT=3000
Environment=HOSTNAME=127.0.0.1
Environment=LOWKEY_NO_REWRITES=1
Environment=NEXT_TELEMETRY_DISABLED=1
WorkingDirectory=${INSTALL_DIR}/current/web
ExecStart=/usr/bin/node ${INSTALL_DIR}/current/web/start.js
Restart=always
RestartSec=3
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
ProtectHome=true
StandardOutput=journal
StandardError=journal
SyslogIdentifier=lowkey-web

[Install]
WantedBy=multi-user.target
EOF

  systemctl daemon-reload
  systemctl enable lowkey-api lowkey-web >/dev/null 2>&1
  ok "systemd units installed: lowkey-api.service, lowkey-web.service"
}

migrate_and_start() {
  step "Running migrations and starting services"
  # Seed administrator (optional) — appended temporarily and stripped after first boot.
  local seeded=0
  if [ -n "$ADMIN_EMAIL" ] && [ -n "$ADMIN_PASSWORD" ]; then
    {
      printf 'LOWKEY_SEED_ADMIN_EMAIL=%s\n' "$ADMIN_EMAIL"
      printf 'LOWKEY_SEED_ADMIN_NAME=%s\n' "$ADMIN_NAME"
      printf 'LOWKEY_SEED_ADMIN_PASSWORD=%s\n' "$ADMIN_PASSWORD"
    } >> "$ENV_FILE"
    seeded=1
  fi

  set -a
  # shellcheck disable=SC1090
  . "$ENV_FILE"
  set +a
  "$INSTALL_DIR/current/bin/lowkey-api" migrate || die "Database migration failed."
  ok "Database schema up to date"

  systemctl restart lowkey-api
  local up=0
  for _ in $(seq 1 60); do
    if curl -fsS --max-time 2 http://127.0.0.1:8080/api/v1/healthz >/dev/null 2>&1; then up=1; break; fi
    sleep 1
  done
  if [ "$up" != "1" ]; then
    journalctl -u lowkey-api -n 40 --no-pager || true
    die "lowkey-api did not become healthy. See logs above (journalctl -u lowkey-api)."
  fi
  ok "lowkey-api healthy on 127.0.0.1:8080"

  if [ "$seeded" = "1" ]; then
    # Remove seed credentials from disk; the administrator now exists in PostgreSQL.
    sed -i '/^LOWKEY_SEED_ADMIN_/d' "$ENV_FILE"
    chmod 0600 "$ENV_FILE"
  fi

  systemctl restart lowkey-web
  local web_up=0
  for _ in $(seq 1 30); do
    if curl -fsS --max-time 2 -o /dev/null http://127.0.0.1:3000/ 2>/dev/null; then web_up=1; break; fi
    sleep 1
  done
  if [ "$web_up" != "1" ]; then
    journalctl -u lowkey-web -n 30 --no-pager || true
    die "lowkey-web did not start. See logs above (journalctl -u lowkey-web)."
  fi
  ok "lowkey-web healthy on 127.0.0.1:3000"

  systemctl restart caddy || die "Caddy failed to start. See: journalctl -u caddy"
  ok "Caddy running"
}

configure_firewall() {
  [ "$SKIP_FIREWALL" = "1" ] && { warn "Skipping firewall configuration (--skip-firewall)."; return 0; }
  step "Configuring firewall"
  command -v ufw >/dev/null 2>&1 || { warn "ufw not installed; skipping."; return 0; }
  local ssh_port="${SSH_CONNECTION:-}"
  ssh_port="${ssh_port##* }"
  case "$ssh_port" in ''|*[!0-9]*) ssh_port=22 ;; esac
  ufw allow "${ssh_port}/tcp" >/dev/null 2>&1 || true
  [ "$ssh_port" != "22" ] && { ufw allow 22/tcp >/dev/null 2>&1 || true; }
  ufw allow 80/tcp >/dev/null 2>&1 || true
  ufw allow 443/tcp >/dev/null 2>&1 || true
  ufw allow 443/udp >/dev/null 2>&1 || true
  ufw allow 8443/tcp comment 'lowkey-agent-gateway' >/dev/null 2>&1 || true
  ufw default deny incoming >/dev/null 2>&1 || true
  ufw default allow outgoing >/dev/null 2>&1 || true
  if ! ufw status 2>/dev/null | grep -q "Status: active"; then
    ufw --force enable >/dev/null 2>&1 || warn "Could not enable UFW automatically."
  fi
  ok "UFW active: SSH (${ssh_port}), 80, 443 and 8443/tcp allowed"
  log "Restrict 8443/tcp to your worker nodes' IP addresses: ufw allow from <node-ip> to any port 8443 proto tcp"
}

summary() {
  step "Installation complete"
  cat <<EOF
  Platform:      L0wkey Cloudpanel ${RELEASE_VERSION}
  Dashboard:     ${PUBLIC_URL}
  Install dir:   ${INSTALL_DIR}
  Environment:   ${ENV_FILE} (0600)
  CLI:           lowkey (also at ${INSTALL_DIR}/bin/lowkey)
  Services:      lowkey-api, lowkey-web, caddy, postgresql, redis-server
  Agent gateway: wss://<this-host>:8443/agent/v1/connect

Next steps:
EOF
  if [ -n "$ADMIN_EMAIL" ]; then
    printf '  - Sign in as %s\n' "$ADMIN_EMAIL"
    if [ -n "${GENERATED_ADMIN_PASSWORD:-}" ]; then
      printf '    Generated initial password (shown once — change it after signing in): %s\n' "$GENERATED_ADMIN_PASSWORD"
    fi
  else
    printf '  - Open %s and create the owner account on the first-run setup screen.\n' "$PUBLIC_URL"
  fi
  cat <<EOF
  - Open Infrastructure -> Servers / Nodes -> Add node, run the generated command on each worker VPS.
  - Enable two-factor authentication in System Settings -> Profile & security.
  - Useful commands: sudo lowkey status | backup | update --check | repair | logs api
EOF
  if [ "$HTTP_ONLY" = "1" ] || [ -z "$DOMAIN" ]; then
    warn "The panel is served over plain HTTP. Configure a domain with HTTPS (re-run with --domain) before exposing it to the internet."
  fi
}

main() {
  parse_args "$@"
  preflight
  install_dependencies
  obtain_release
  install_release
  if [ "$KEEP_ENV" = "1" ]; then
    log "Existing installation detected: keeping the environment file, master key, CA and database/Redis configuration."
  else
    configure_database
    configure_redis
  fi
  write_env
  configure_caddy
  install_services
  migrate_and_start
  configure_firewall
  summary
}

main "$@"
