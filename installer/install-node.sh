#!/usr/bin/env bash
# L0wkey Cloudpanel — Worker Node installer (served as /node.sh)
#
# Usage (from the dashboard "Add node" dialog):
#   curl -fsSL https://panel.example.com/node.sh | sudo bash -s -- \
#       --control-plane https://panel.example.com --enroll <ONE_TIME_CODE>
#
# What it does:
#   1. Verifies Ubuntu 22.04/24.04, architecture, resources and network.
#   2. Installs Docker Engine (with Buildx + Compose plugin), UFW and base tools.
#   3. Installs the lowkey-agent binary into /opt/lowkey/bin and its systemd unit.
#   4. Exchanges the single-use enrollment code for a node certificate over HTTPS
#      (the private key is generated on this machine and never leaves it).
#   5. Configures UFW (SSH, 80, 443) and starts lowkey-agent, which dials the
#      control plane outbound over mTLS. No inbound agent port is required.
#
# The enrollment code is never written to logs or passed on a process command
# line: it is handed to the agent through a private temporary file (0600).

set -Eeuo pipefail

CONTROL_PLANE="${LOWKEY_CONTROL_PLANE:-}"
ENROLL_CODE="${LOWKEY_ENROLL_CODE:-}"
ENROLL_FILE=""
AGENT_BINARY="${LOWKEY_AGENT_BINARY:-}"
AGENT_URL="${LOWKEY_AGENT_URL:-}"
AGENT_SHA256="${LOWKEY_AGENT_SHA256:-}"
AGENT_PORT="${LOWKEY_AGENT_PORT:-9443}"
AGENT_PORT_EXPLICIT=0
if [ -n "${LOWKEY_AGENT_PORT:-}" ]; then AGENT_PORT_EXPLICIT=1; fi
CADDY_IMAGE="${LOWKEY_CADDY_IMAGE:-caddy:2.8-alpine}"
DATA_ROOT="${LOWKEY_NODE_DATA_ROOT:-/opt/lowkey}"
AGENT_DIR="/etc/lowkey/agent"
INSTALL_BIN="/opt/lowkey/bin"
SERVICE_USER="lowkey"
SKIP_FIREWALL=0
FORCE=0
NON_INTERACTIVE=0
SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd || true)"
TMP_DIR=""
ENROLL_TMP=""

log()  { printf '\033[1;35m[node]\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m  ok\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m  warning\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31m  error\033[0m %s\n' "$*" >&2; exit 1; }
step() { printf '\n\033[1m==> %s\033[0m\n' "$*"; }

cleanup() {
  [ -n "$ENROLL_TMP" ] && rm -f "$ENROLL_TMP" 2>/dev/null || true
  [ -n "$TMP_DIR" ] && rm -rf "$TMP_DIR" 2>/dev/null || true
}
trap cleanup EXIT

usage() {
  cat <<'EOF'
L0wkey Cloudpanel node installer

Options:
  --control-plane URL     Control plane URL (https://panel.example.com)
  --enroll CODE           Short-lived single-use enrollment code
  --enroll-file PATH      Read the enrollment code from a file instead of argv
  --agent-binary PATH|URL Optional local path or URL to the lowkey-agent binary
  --agent-url URL         Download URL for lowkey-agent (default: the agent
                          binary bundled in the control plane:
                          <control-plane>/api/v1/agent/download/<arch>)
  --agent-sha256 HEX      Expected SHA-256 of the agent binary
  --agent-port PORT       Loopback mTLS status listener port (default 9443)
  --caddy-image IMAGE     Reverse proxy image (default caddy:2.8-alpine)
  --data-root DIR         Persistent data root (default /opt/lowkey)
  --skip-firewall         Do not configure UFW
  --force                 Continue despite failed OS/resource checks
  --non-interactive       Never prompt; fail if values are missing
  -h, --help              Show this help
EOF
}

parse_args() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --control-plane) CONTROL_PLANE="${2:-}"; shift 2 ;;
      --control-plane=*) CONTROL_PLANE="${1#*=}"; shift ;;
      --enroll) ENROLL_CODE="${2:-}"; shift 2 ;;
      --enroll=*) ENROLL_CODE="${1#*=}"; shift ;;
      --enroll-file) ENROLL_FILE="${2:-}"; shift 2 ;;
      --enroll-file=*) ENROLL_FILE="${1#*=}"; shift ;;
      --agent-binary) AGENT_BINARY="${2:-}"; shift 2 ;;
      --agent-binary=*) AGENT_BINARY="${1#*=}"; shift ;;
      --agent-url) AGENT_URL="${2:-}"; shift 2 ;;
      --agent-url=*) AGENT_URL="${1#*=}"; shift ;;
      --agent-sha256) AGENT_SHA256="${2:-}"; shift 2 ;;
      --agent-sha256=*) AGENT_SHA256="${1#*=}"; shift ;;
      --agent-port) AGENT_PORT="${2:-}"; AGENT_PORT_EXPLICIT=1; shift 2 ;;
      --agent-port=*) AGENT_PORT="${1#*=}"; AGENT_PORT_EXPLICIT=1; shift ;;
      --caddy-image) CADDY_IMAGE="${2:-}"; shift 2 ;;
      --caddy-image=*) CADDY_IMAGE="${1#*=}"; shift ;;
      --data-root) DATA_ROOT="${2:-}"; shift 2 ;;
      --data-root=*) DATA_ROOT="${1#*=}"; shift ;;
      --skip-firewall) SKIP_FIREWALL=1; shift ;;
      --force) FORCE=1; shift ;;
      --non-interactive) NON_INTERACTIVE=1; shift ;;
      -h|--help) usage; exit 0 ;;
      *) die "Unknown option: $1 (use --help)" ;;
    esac
  done
}

prompt_missing() {
  [ -n "$CONTROL_PLANE" ] && [ -n "$ENROLL_CODE" ] && return 0
  [ -n "$ENROLL_FILE" ] && [ -n "$CONTROL_PLANE" ] && return 0
  if [ "$NON_INTERACTIVE" = "1" ] || [ ! -r /dev/tty ]; then
    die "--control-plane and --enroll (or --enroll-file) are required in non-interactive mode."
  fi
  if [ -z "$CONTROL_PLANE" ]; then
    printf 'Control plane URL (e.g. https://panel.example.com): ' > /dev/tty
    IFS= read -r CONTROL_PLANE < /dev/tty || true
  fi
  if [ -z "$ENROLL_CODE" ] && [ -z "$ENROLL_FILE" ]; then
    printf 'Enrollment code (single-use, expires in 15 minutes; input is hidden): ' > /dev/tty
    IFS= read -rs ENROLL_CODE < /dev/tty || true
    printf '\n' > /dev/tty
  fi
}

port_in_use() {
  ss -ltn 2>/dev/null | awk '{print $4}' | grep -qE "[:.]${1}\$"
}

port_held_by_agent() {
  ss -ltnp 2>/dev/null | awk -v p="$1" '$4 ~ ("[:.]" p "$")' | grep -q '"lowkey-agent"'
}

preflight() {
  step "Preflight checks"
  [ "$(id -u)" = "0" ] || die "This installer must run as root. Pipe to: curl -fsSL ... | sudo bash -s -- ..."
  prompt_missing
  [ -n "$CONTROL_PLANE" ] || die "--control-plane is required."
  [ -n "$ENROLL_CODE" ] || [ -n "$ENROLL_FILE" ] || die "An enrollment code is required."
  CONTROL_PLANE="${CONTROL_PLANE%/}"
  case "$CONTROL_PLANE" in
    https://*|http://*) ;;
    *) die "--control-plane must start with https:// (or http:// for local testing)." ;;
  esac
  if [ "$CONTROL_PLANE" = "http://localhost" ] || [ "$CONTROL_PLANE" = "http://127.0.0.1" ]; then
    warn "Using a plain-HTTP control plane URL is only appropriate for local testing."
  fi
  case "$CONTROL_PLANE" in
    http://*) export LOWKEY_ENROLL_INSECURE="${LOWKEY_ENROLL_INSECURE:-0}" ;;
  esac

  # OS
  if [ -r /etc/os-release ]; then
    # shellcheck disable=SC1091
    . /etc/os-release
    OS_ID="${ID:-unknown}"; OS_VER="${VERSION_ID:-unknown}"; OS_PRETTY="${PRETTY_NAME:-$OS_ID $OS_VER}"
  else
    die "Cannot read /etc/os-release; unsupported operating system."
  fi
  log "Operating system: $OS_PRETTY"
  if [ "$OS_ID" != "ubuntu" ] || { [ "$OS_VER" != "22.04" ] && [ "$OS_VER" != "24.04" ]; }; then
    if [ "$FORCE" = "1" ]; then warn "Unsupported OS ($OS_PRETTY); continuing because --force was given."
    else die "Unsupported OS: $OS_PRETTY. Supported: Ubuntu 22.04 / 24.04 LTS (use --force to override)."; fi
  fi

  # Architecture
  local raw_arch agent_arch
  raw_arch="$(uname -m)"
  case "$raw_arch" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) die "Unsupported CPU architecture: $raw_arch" ;;
  esac
  ok "Architecture: $raw_arch ($ARCH)"

  command -v systemctl >/dev/null 2>&1 || die "systemd is required."
  [ -d /run/systemd/system ] || { [ "$FORCE" = "1" ] || die "systemd is not running as PID 1 (containers are not supported as worker nodes)."; }

  # Resources
  local cpus mem_mb disk_gb
  cpus="$(nproc 2>/dev/null || echo 1)"
  mem_mb="$(awk '/MemTotal/ {printf "%d", $2/1024}' /proc/meminfo 2>/dev/null || echo 0)"
  disk_gb="$(df -Pk / | awk 'NR==2 {printf "%d", $4/1024/1024}' 2>/dev/null || echo 0)"
  log "Resources: ${cpus} vCPU, ${mem_mb} MB RAM, ${disk_gb} GB free on /"
  if [ "$cpus" -lt 1 ] || [ "$mem_mb" -lt 900 ] || [ "$disk_gb" -lt 8 ]; then
    if [ "$FORCE" = "1" ]; then warn "Low resources for a worker node (recommended: 2 vCPU, 2 GB RAM, 20 GB disk)."
    else die "Insufficient resources: need at least 1 vCPU, 1 GB RAM and 8 GB free disk (recommended 2 vCPU / 2 GB / 20 GB). Use --force to override."; fi
  fi

  # Network reachability of the control plane
  log "Checking connectivity to $CONTROL_PLANE ..."
  local tries=0
  until curl -fsS --max-time 8 "$CONTROL_PLANE/api/v1/healthz" >/dev/null 2>&1; do
    tries=$((tries + 1))
    if [ "$tries" -ge 5 ]; then
      die "Cannot reach $CONTROL_PLANE/api/v1/healthz. Check DNS, firewall and that the control plane is running (HTTPS required)."
    fi
    sleep 2
  done
  ok "Control plane reachable"

  # Validate agent port
  case "$AGENT_PORT" in ''|*[!0-9]*) die "--agent-port must be a number." ;; esac
  [ "$AGENT_PORT" -ge 1024 ] && [ "$AGENT_PORT" -le 65535 ] || die "--agent-port must be between 1024 and 65535."
  if port_in_use "$AGENT_PORT"; then
    if port_held_by_agent "$AGENT_PORT"; then
      ok "Port ${AGENT_PORT} is held by the existing lowkey-agent; the service will be restarted with this port"
    elif [ "$AGENT_PORT_EXPLICIT" = "1" ]; then
      die "Port ${AGENT_PORT} is already in use on this host (choose a free loopback port with --agent-port)."
    else
      local picked="" candidate="$AGENT_PORT" limit=$((AGENT_PORT + 100))
      [ "$limit" -le 65535 ] || limit=65535
      while [ "$candidate" -le "$limit" ]; do
        if ! port_in_use "$candidate" || port_held_by_agent "$candidate"; then
          picked="$candidate"
          break
        fi
        candidate=$((candidate + 1))
      done
      [ -n "$picked" ] || die "Port ${AGENT_PORT} is already in use and no free loopback port was found in ${AGENT_PORT}-${limit} (use --agent-port to choose one)."
      warn "Port ${AGENT_PORT} is already in use on this host; using free loopback port ${picked} instead (override with --agent-port)."
      AGENT_PORT="$picked"
    fi
  fi

  # Ports 80/443: warn if held by something other than docker-proxy
  local port holder
  for port in 80 443; do
    if ss -ltnp 2>/dev/null | grep -E "[:.]${port}[[:space:]]" | grep -vq 'docker-proxy'; then
      holder="$(ss -ltnp 2>/dev/null | grep -E "[:.]${port}[[:space:]]" | head -n1 || true)"
      warn "Port ${port} is currently in use: ${holder}. Caddy will fail to bind it until the conflicting service is stopped."
    fi
  done
}

install_packages() {
  step "Installing base packages"
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -qq
  apt-get install -y -qq --no-install-recommends \
    ca-certificates curl gnupg jq openssl git ufw tar gzip iproute2 lsb-release apt-transport-https >/dev/null
  ok "Base packages present"

  step "Installing Docker Engine"
  if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
    ok "Docker is already installed ($(docker --version))"
  else
    install -m 0755 -d /etc/apt/keyrings
    local docker_ok=0
    if curl -fsSL --max-time 30 https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc; then
      chmod a+r /etc/apt/keyrings/docker.asc
      # shellcheck disable=SC1091
      . /etc/os-release
      echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu ${VERSION_CODENAME} stable" \
        > /etc/apt/sources.list.d/docker.list
      if apt-get update -qq && apt-get install -y -qq docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin >/dev/null; then
        docker_ok=1
      fi
    fi
    if [ "$docker_ok" != "1" ]; then
      warn "Docker's official repository was unreachable; falling back to Ubuntu's docker.io packages."
      rm -f /etc/apt/sources.list.d/docker.list
      apt-get update -qq
      apt-get install -y -qq docker.io docker-buildx docker-compose-v2 >/dev/null || apt-get install -y -qq docker.io >/dev/null
    fi
    systemctl enable --now docker >/dev/null 2>&1 || true
  fi
  systemctl is-active --quiet docker || { systemctl start docker; sleep 1; }
  systemctl is-active --quiet docker || die "Docker daemon failed to start."
  docker network inspect lowkey-net >/dev/null 2>&1 || docker network create --driver bridge --label lowkey.managed=true lowkey-net >/dev/null
  if docker buildx version >/dev/null 2>&1; then ok "Buildx available ($(docker buildx version | head -n1))"; else warn "docker buildx is not available; Dockerfile builds that need BuildKit may fail. Install docker-buildx-plugin."; fi
  ok "Docker $(docker --version | awk '{print $3}' | tr -d ,) running"
}

create_user_and_dirs() {
  step "Preparing directories and managed user"
  if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
    useradd --create-home --home-dir "/home/$SERVICE_USER" --shell /bin/bash "$SERVICE_USER"
  fi
  if getent group docker >/dev/null 2>&1; then
    usermod -aG docker "$SERVICE_USER" || true
  fi
  install -d -m 0755 "$INSTALL_BIN"
  # Never tighten the mode of an existing data root: on a single-host install
  # (worker agent on the control-plane VPS) $DATA_ROOT defaults to the panel's
  # own /opt/lowkey directory, which the unprivileged lowkey services must
  # still be able to traverse. Create it only when missing, then prepare the
  # node-specific subdirectories.
  if [ ! -d "$DATA_ROOT" ]; then
    install -d -m 0700 "$DATA_ROOT"
  fi
  for _node_dir in data data/volumes data/databases data/caddy backups builds; do
    install -d -m 0700 "$DATA_ROOT/$_node_dir"
  done
  install -d -m 0700 "$AGENT_DIR"
  # The agent runs as root (it owns the Docker socket and managed host paths);
  # the deploy user's home is where synced SSH keys are written.
  ok "Data root: $DATA_ROOT"
}

resolve_agent_binary() {
  step "Installing lowkey-agent"
  TMP_DIR="$(mktemp -d /tmp/lowkey-node-install.XXXXXX)"
  chmod 0700 "$TMP_DIR"
  local dest="$INSTALL_BIN/lowkey-agent" src="" candidate
  local default_url="${CONTROL_PLANE}/api/v1/agent/download/${ARCH}"
  local url="${AGENT_URL:-$default_url}"

  if [ -n "$AGENT_BINARY" ]; then
    case "$AGENT_BINARY" in
      http://*|https://*) url="$AGENT_BINARY" ;;
      *) [ -f "$AGENT_BINARY" ] || die "Agent binary not found: $AGENT_BINARY"; src="$AGENT_BINARY" ;;
    esac
  fi

  if [ -z "$src" ]; then
    for candidate in \
      "${SCRIPT_DIR:-/nonexistent}/lowkey-agent-linux-${ARCH}" \
      "${SCRIPT_DIR:-/nonexistent}/bin/lowkey-agent-linux-${ARCH}" \
      "${SCRIPT_DIR:-/nonexistent}/lowkey-agent" \
      "$(pwd)/lowkey-agent-linux-${ARCH}" \
      "$(pwd)/lowkey-agent"; do
      if [ -f "$candidate" ]; then src="$candidate"; break; fi
    done
  fi

  if [ -z "$src" ]; then
    log "Downloading agent binary from $url"
    if ! curl -fsSL --retry 3 --max-time 120 "$url" -o "$TMP_DIR/lowkey-agent"; then
      die "Could not download the agent binary from $url.
         The control plane serves its bundled agent at /api/v1/agent/download/${ARCH}
         (available in L0wkey Cloudpanel 0.1.1 and newer). For older control planes,
         download lowkey-agent-linux-${ARCH} from the release bundle and pass
         --agent-binary /path/to/lowkey-agent-linux-${ARCH} (or --agent-url https://...)."
    fi
    src="$TMP_DIR/lowkey-agent"
  fi

  if [ -n "$AGENT_SHA256" ]; then
    local actual
    actual="$(sha256sum "$src" | awk '{print $1}')"
    [ "$actual" = "$(printf '%s' "$AGENT_SHA256" | tr 'A-F' 'a-f')" ] || die "Agent binary checksum mismatch (expected $AGENT_SHA256, got $actual)."
    ok "Agent binary checksum verified"
  fi

  if ! file "$src" 2>/dev/null | grep -q 'ELF' && ! head -c 4 "$src" 2>/dev/null | grep -q $'\x7fELF'; then
    die "The agent binary is not a Linux ELF executable. Build it with: GOOS=linux GOARCH=${ARCH} go build -o lowkey-agent-linux-${ARCH} ./cmd/lowkey-agent"
  fi
  install -m 0755 "$src" "$dest"
  ok "Installed $dest ($("$dest" version 2>/dev/null || echo 'lowkey-agent'))"
}

enroll_node() {
  step "Enrolling node with the control plane"
  ENROLL_TMP="$(mktemp /tmp/lowkey-enroll.XXXXXX)"
  chmod 0600 "$ENROLL_TMP"
  if [ -n "$ENROLL_FILE" ]; then
    [ -r "$ENROLL_FILE" ] || die "Enrollment code file is not readable: $ENROLL_FILE"
    tr -d '[:space:]' < "$ENROLL_FILE" > "$ENROLL_TMP"
  else
    printf '%s' "$ENROLL_CODE" > "$ENROLL_TMP"
  fi
  [ -s "$ENROLL_TMP" ] || die "The enrollment code is empty."

  if ! "$INSTALL_BIN/lowkey-agent" enroll \
      --control-plane "$CONTROL_PLANE" \
      --enroll-file "$ENROLL_TMP" \
      --config-dir "$AGENT_DIR" \
      --data-dir "$DATA_ROOT/data" \
      --backup-dir "$DATA_ROOT/backups" \
      --builds-dir "$DATA_ROOT/builds" \
      --agent-port "$AGENT_PORT" \
      --listen-addr 127.0.0.1 \
      --caddy-image "$CADDY_IMAGE" \
      --timeout 60s; then
    die "Enrollment failed. The code may have expired or already been used — generate a new enrollment command in the dashboard and run it again."
  fi
  rm -f "$ENROLL_TMP"; ENROLL_TMP=""
  chmod 0600 "$AGENT_DIR/agent.key" "$AGENT_DIR/config.json"
  ok "Node enrolled; credentials stored in $AGENT_DIR (mode 0600)"
}

install_service() {
  step "Installing systemd service"
  cat > /etc/systemd/system/lowkey-agent.service <<EOF
[Unit]
Description=L0wkey Cloudpanel Worker Agent
Documentation=https://github.com/lowkey-cloudpanel/lowkey
After=network-online.target docker.service
Wants=network-online.target docker.service

[Service]
Type=simple
ExecStart=${INSTALL_BIN}/lowkey-agent run --config ${AGENT_DIR}/config.json
Restart=always
RestartSec=3
TimeoutStopSec=20
LimitNOFILE=1048576
# The agent needs the Docker socket and managed host directories under ${DATA_ROOT}.
# It drops nothing else; the binary is the only component with Docker access.
NoNewPrivileges=false
ProtectHome=false
ProtectSystem=false

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable lowkey-agent >/dev/null 2>&1
  systemctl restart lowkey-agent
  sleep 2
  if systemctl is-active --quiet lowkey-agent; then
    ok "lowkey-agent.service is running"
  else
    journalctl -u lowkey-agent -n 30 --no-pager || true
    die "lowkey-agent.service failed to start (see logs above)."
  fi
}

configure_firewall() {
  [ "$SKIP_FIREWALL" = "1" ] && { warn "Skipping firewall configuration (--skip-firewall)."; return 0; }
  step "Configuring firewall"
  if ! command -v ufw >/dev/null 2>&1; then
    warn "ufw is not installed; skipping firewall configuration."
    return 0
  fi
  local ssh_port="${SSH_CONNECTION:-}"
  ssh_port="${ssh_port##* }"
  case "$ssh_port" in ''|*[!0-9]*) ssh_port=22 ;; esac
  ufw allow "${ssh_port}/tcp" >/dev/null 2>&1 || true
  [ "$ssh_port" != "22" ] && { ufw allow 22/tcp >/dev/null 2>&1 || true; }
  ufw allow 80/tcp >/dev/null 2>&1 || true
  ufw allow 443/tcp >/dev/null 2>&1 || true
  ufw allow 443/udp >/dev/null 2>&1 || true
  ufw default deny incoming >/dev/null 2>&1 || true
  ufw default allow outgoing >/dev/null 2>&1 || true
  if ufw status 2>/dev/null | grep -q "Status: active"; then
    ok "UFW active; SSH (${ssh_port}), 80 and 443 allowed"
  else
    ufw --force enable >/dev/null 2>&1 || warn "Could not enable UFW automatically."
    ok "UFW enabled; SSH (${ssh_port}), 80 and 443 allowed"
  fi
  log "The agent needs no inbound port: it dials the control plane gateway outbound (wss://...:8443)."
  log "You can manage these rules from the panel's Firewall page."
}

summary() {
  local hostname node_id gw
  hostname="$(hostname)"
  node_id="$(jq -r '.node_id // "unknown"' "$AGENT_DIR/config.json" 2>/dev/null || echo unknown)"
  gw="$(jq -r '.gateway_url // "unknown"' "$AGENT_DIR/config.json" 2>/dev/null || echo unknown)"
  step "Node installation complete"
  cat <<EOF
  Node:            ${hostname} ($(uname -m))
  Node ID:         ${node_id}
  Agent gateway:   ${gw}
  Agent status:    https://127.0.0.1:${AGENT_PORT} (mTLS, loopback only)
  Data root:       ${DATA_ROOT}
  Config:          ${AGENT_DIR}/config.json
  Service:         systemctl status lowkey-agent

The node should now appear as Online under Infrastructure -> Servers / Nodes
in the dashboard, where you can deploy applications, databases and workers to it.
EOF
}

main() {
  parse_args "$@"
  preflight
  install_packages
  create_user_and_dirs
  resolve_agent_binary
  enroll_node
  install_service
  configure_firewall
  summary
}

main "$@"
