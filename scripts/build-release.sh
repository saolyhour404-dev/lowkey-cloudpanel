#!/usr/bin/env bash
# Builds a self-contained L0wkey Cloudpanel release bundle for Linux.
#
#   scripts/build-release.sh [--version 0.1.0] [--channel stable] [--arch amd64|arm64]
#                            [--skip-web] [--signing-key /path/to/ed25519.pem]
#
# Output (dist/):
#   release/                     directory bundle (lowkey-api, lowkey-agent, lowkey,
#                                web/, web.tar.gz, manifest.json, manifest.json.sig?, installer/)
#   lowkey-<version>-linux-<arch>.tar.gz       release tarball
#   manifest.json                signed release manifest (also inside the tarball)
#   manifest.json.sig            base64 Ed25519 signature (when a signing key is used)
#
# The manifest lists SHA-256 checksums for the binaries and the web bundle and
# the tarball itself. `install.sh --release-url` and `update.sh` verify the
# manifest signature (openssl Ed25519, raw) before trusting any checksum.
#
# Generate a signing key once:
#   openssl genpkey -algorithm ED25519 -out release-signing.pem
#   openssl pkey -in release-signing.pem -pubout -out release.pub
# and pass --signing-key release-signing.pem (or LOWKEY_RELEASE_SIGNING_KEY).

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

VERSION=""
CHANNEL="${LOWKEY_UPDATE_CHANNEL:-stable}"
ARCH=""
SKIP_WEB=0
SIGNING_KEY="${LOWKEY_RELEASE_SIGNING_KEY:-}"

while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION="${2:-}"; shift 2 ;;
    --version=*) VERSION="${1#*=}"; shift ;;
    --channel) CHANNEL="${2:-}"; shift 2 ;;
    --channel=*) CHANNEL="${1#*=}"; shift ;;
    --arch) ARCH="${2:-}"; shift 2 ;;
    --arch=*) ARCH="${1#*=}"; shift ;;
    --signing-key) SIGNING_KEY="${2:-}"; shift 2 ;;
    --signing-key=*) SIGNING_KEY="${1#*=}"; shift ;;
    --skip-web) SKIP_WEB=1; shift ;;
    -h|--help) sed -n '2,26p' "$0"; exit 0 ;;
    *) echo "Unknown option: $1" >&2; exit 1 ;;
  esac
done

if [ -z "$VERSION" ]; then
  VERSION="$(node -p "require('./apps/web/package.json').version" 2>/dev/null || echo 0.1.0)"
fi
case "$VERSION" in
  v*) VERSION="${VERSION#v}" ;;
esac
if [ -z "$ARCH" ]; then
  case "$(uname -m)" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) echo "Unsupported host architecture $(uname -m); pass --arch amd64|arm64." >&2; exit 1 ;;
  esac
fi
case "$ARCH" in amd64|arm64) ;; *) echo "--arch must be amd64 or arm64" >&2; exit 1 ;; esac
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo dev)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
RELEASED_AT="$BUILD_DATE"
RELEASE_DIR="dist/release"
TARBALL="lowkey-${VERSION}-linux-${ARCH}.tar.gz"

echo "==> Building L0wkey Cloudpanel ${VERSION} (${CHANNEL}, linux/${ARCH}, commit ${COMMIT})"
rm -rf "$RELEASE_DIR"
mkdir -p "$RELEASE_DIR/installer"

# 1. Go binaries
echo "==> Building Go binaries (lowkey-agent, lowkey-api, lowkey)"
API_LDFLAGS="-s -w -X github.com/lowkey-cloudpanel/lowkey/services/api/internal/version.Version=${VERSION} -X github.com/lowkey-cloudpanel/lowkey/services/api/internal/version.Commit=${COMMIT} -X github.com/lowkey-cloudpanel/lowkey/services/api/internal/version.BuildDate=${BUILD_DATE} -X github.com/lowkey-cloudpanel/lowkey/services/api/internal/version.Channel=${CHANNEL}"
APP_LDFLAGS="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildDate=${BUILD_DATE}"
export CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH"
# The agent is built first: its binary is embedded into lowkey-api so worker
# nodes can download it from /api/v1/agent/download/{arch} (the /node.sh command).
( cd services/agent && go build -trimpath -ldflags "$APP_LDFLAGS" -o "../../$RELEASE_DIR/lowkey-agent" ./cmd/lowkey-agent )
mkdir -p services/api/internal/downloads/files
rm -f services/api/internal/downloads/files/lowkey-agent-linux-*
cp "$RELEASE_DIR/lowkey-agent" "services/api/internal/downloads/files/lowkey-agent-linux-${ARCH}"
( cd services/api && go build -trimpath -ldflags "$API_LDFLAGS" -o "../../$RELEASE_DIR/lowkey-api" ./cmd/lowkey-api )
( cd cli/lowkey && go build -trimpath -ldflags "$APP_LDFLAGS" -o "../../$RELEASE_DIR/lowkey" . )
chmod 0755 "$RELEASE_DIR/lowkey-api" "$RELEASE_DIR/lowkey-agent" "$RELEASE_DIR/lowkey"

# 2. Dashboard (Next.js standalone output)
if [ "$SKIP_WEB" != "1" ]; then
  echo "==> Building dashboard (Next.js standalone)"
  LOWKEY_NO_REWRITES=1 pnpm --filter @lowkey/web build
  # Next.js standalone output mirrors the monorepo: the whole standalone root
  # (with its hoisted node_modules/.pnpm tree) is the bundle, and the server
  # entry is server.js (flat) or apps/web/server.js (workspace).
  WEB_STANDALONE="apps/web/.next/standalone"
  WEB_ENTRY="server.js"
  if [ ! -f "$WEB_STANDALONE/server.js" ] && [ -f "$WEB_STANDALONE/apps/web/server.js" ]; then
    WEB_ENTRY="apps/web/server.js"
  fi
  [ -f "$WEB_STANDALONE/$WEB_ENTRY" ] || { echo "Next standalone output not found (expected $WEB_ENTRY inside $WEB_STANDALONE)." >&2; exit 1; }
  rm -rf "$RELEASE_DIR/web"
  mkdir -p "$RELEASE_DIR/web"
  # Preserve pnpm's symlinked node_modules layout: Next's traced dependency
  # graph relies on relative symlinks inside node_modules/.pnpm (dereferencing
  # them naively breaks sibling dependency resolution such as next -> @swc/helpers).
  if ! cp -a "$WEB_STANDALONE/." "$RELEASE_DIR/web/" 2>/dev/null; then
    echo "    symlinks are not supported on this filesystem; materialising a hoisted bundle instead"
    rm -rf "$RELEASE_DIR/web"; mkdir -p "$RELEASE_DIR/web"
    cp -RL "$WEB_STANDALONE/." "$RELEASE_DIR/web/"
    # pnpm's virtual store keeps a hoisted view of every traced package in
    # node_modules/.pnpm/node_modules; mirror it into the top-level node_modules
    # so dereferenced packages resolve their siblings by walking up the tree.
    if [ -d "$WEB_STANDALONE/node_modules/.pnpm/node_modules" ]; then
      mkdir -p "$RELEASE_DIR/web/node_modules"
      cp -RL "$WEB_STANDALONE/node_modules/.pnpm/node_modules/." "$RELEASE_DIR/web/node_modules/" 2>/dev/null || true
    fi
  fi
  ENTRY_DIR="$(dirname "$WEB_ENTRY")"
  mkdir -p "$RELEASE_DIR/web/$ENTRY_DIR/.next"
  cp -a apps/web/.next/static "$RELEASE_DIR/web/$ENTRY_DIR/.next/static" 2>/dev/null || cp -RL apps/web/.next/static "$RELEASE_DIR/web/$ENTRY_DIR/.next/static"
  if [ -d "apps/web/public" ]; then cp -a apps/web/public "$RELEASE_DIR/web/$ENTRY_DIR/public" 2>/dev/null || cp -RL apps/web/public "$RELEASE_DIR/web/$ENTRY_DIR/public"; fi
  # Stable entry point so the systemd unit does not depend on the workspace layout.
  cat > "$RELEASE_DIR/web/start.js" <<EOF
// L0wkey Cloudpanel dashboard launcher (generated by scripts/build-release.sh).
// Loads the Next.js standalone server from its traced location so that
// __dirname-relative assets (.next, public) and node_modules resolve correctly.
const path = require("path");
const fs = require("fs");
const candidates = ["./apps/web/server.js", "./server.js"];
for (const rel of candidates) {
  const entry = path.join(__dirname, rel);
  if (fs.existsSync(entry)) {
    require(entry);
    return;
  }
}
console.error("L0wkey dashboard entry point not found; the release bundle is incomplete.");
process.exit(1);
EOF
  [ -d "$RELEASE_DIR/web/$ENTRY_DIR/.next/static" ] || { echo "Static assets missing from web bundle." >&2; exit 1; }
  ( cd "$RELEASE_DIR" && tar -czf web.tar.gz web )
elif [ -d "$RELEASE_DIR/web" ]; then
  ( cd "$RELEASE_DIR" && tar -czf web.tar.gz web )
else
  echo "==> Skipping dashboard build (--skip-web) and no existing web/ found."
fi

# 3. Installer scripts + maintenance scripts
cp installer/install.sh installer/install-node.sh installer/update.sh installer/repair.sh \
   installer/backup.sh installer/restore.sh installer/uninstall.sh "$RELEASE_DIR/installer/"
chmod 0755 "$RELEASE_DIR"/installer/*.sh
if [ -d deploy/systemd ]; then cp -a deploy/systemd "$RELEASE_DIR/installer/systemd"; fi

# 4. Manifest (file checksums). The tarball cannot contain its own final
#    checksum, so the tarball is built with a staged manifest and the final
#    manifest.json (with artifact sha256/size) is written to dist/ afterwards,
#    signed, and also placed in dist/release/ for directory bundles.
echo "==> Writing manifest.json"
sha() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | awk '{print $1}'
  else node -e "const c=require('crypto'),f=require('fs');process.stdout.write(c.createHash('sha256').update(f.readFileSync(process.argv[1])).digest('hex'))" "$1"; fi
}
file_size() { stat -c %s "$1" 2>/dev/null || wc -c < "$1" | tr -d ' '; }
# Manifest generation uses Node so the script runs on Linux, macOS and Git Bash alike.
write_manifest() { # $1 = artifact sha256 (may be empty), $2 = artifact size
  M_VERSION="$VERSION" M_CHANNEL="$CHANNEL" M_RELEASED_AT="$RELEASED_AT" M_COMMIT="$COMMIT" M_ARCH="$ARCH" \
  M_API="$(sha "$RELEASE_DIR/lowkey-api")" M_AGENT="$(sha "$RELEASE_DIR/lowkey-agent")" M_CLI="$(sha "$RELEASE_DIR/lowkey")" \
  M_WEB="$( [ -f "$RELEASE_DIR/web.tar.gz" ] && sha "$RELEASE_DIR/web.tar.gz" || echo "" )" \
  M_ARTIFACT="lowkey-${VERSION}-linux-${ARCH}.tar.gz" M_ART_SHA="${1:-}" M_ART_SIZE="${2:-0}" \
  node -e '
    const e = process.env;
    const files = { "lowkey-api": e.M_API, "lowkey-agent": e.M_AGENT, "lowkey": e.M_CLI };
    if (e.M_WEB) files["web.tar.gz"] = e.M_WEB;
    const manifest = {
      version: e.M_VERSION, channel: e.M_CHANNEL, released_at: e.M_RELEASED_AT, commit: e.M_COMMIT,
      files,
      artifacts: { ["linux-" + e.M_ARCH]: { file: e.M_ARTIFACT, sha256: e.M_ART_SHA, size: Number(e.M_ART_SIZE) } },
      notes: "",
    };
    process.stdout.write(JSON.stringify(manifest, null, 2) + "\n");
  '
}
write_manifest "" 0 > "$RELEASE_DIR/manifest.json"

# 5. Tarball (contains the staged manifest; local-bundle installs verify file checksums from it)
echo "==> Packaging $TARBALL"
tar -czf "dist/$TARBALL" -C "$RELEASE_DIR" .
TAR_SHA="$(sha "dist/$TARBALL")"
TAR_SIZE="$(file_size "dist/$TARBALL")"
write_manifest "$TAR_SHA" "$TAR_SIZE" > "dist/manifest.json"
# Directory bundle gets the final manifest (with the artifact checksum).
write_manifest "$TAR_SHA" "$TAR_SIZE" > "$RELEASE_DIR/manifest.json"

# 6. Optional Ed25519 signature of dist/manifest.json (base64-encoded raw Ed25519 signature)
rm -f dist/manifest.json.sig "$RELEASE_DIR/manifest.json.sig"
if [ -n "$SIGNING_KEY" ]; then
  [ -r "$SIGNING_KEY" ] || { echo "Signing key not readable: $SIGNING_KEY" >&2; exit 1; }
  echo "==> Signing manifest.json (Ed25519)"
  openssl pkeyutl -sign -inkey "$SIGNING_KEY" -rawin -in dist/manifest.json -out dist/manifest.json.sig.bin
  if command -v base64 >/dev/null 2>&1; then base64 < dist/manifest.json.sig.bin | tr -d '\r\n' > dist/manifest.json.sig
  else node -e "const f=require('fs');process.stdout.write(f.readFileSync('dist/manifest.json.sig.bin').toString('base64'))" > dist/manifest.json.sig; fi
  rm -f dist/manifest.json.sig.bin
  cp dist/manifest.json.sig "$RELEASE_DIR/manifest.json.sig"
  echo "    signature: dist/manifest.json.sig"
else
  echo "==> No signing key supplied (--signing-key); manifest is unsigned. Install/update requires --allow-unsigned for remote releases."
fi

echo
echo "Release built:"
echo "  directory: dist/release/"
echo "  tarball:   dist/$TARBALL ($TAR_SIZE bytes, sha256 $TAR_SHA)"
echo "  manifest:  dist/manifest.json"
echo
echo "Install locally:  sudo bash installer/install.sh --bundle dist/$TARBALL --domain panel.example.com"
echo "Publish:          copy dist/$TARBALL, dist/manifest.json and dist/manifest.json.sig to your release URL."
