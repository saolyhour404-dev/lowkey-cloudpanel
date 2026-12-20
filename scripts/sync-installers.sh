#!/usr/bin/env bash
# Copies the canonical installer scripts from /installer into the Go embed
# directory used by the control plane API (/install.sh and /node.sh).
# Run this after editing installer/install.sh or installer/install-node.sh
# and before rebuilding services/api.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SRC="$ROOT/installer"
DEST="$ROOT/services/api/internal/installers/files"

mkdir -p "$DEST"
for name in install.sh install-node.sh; do
  if [ ! -s "$SRC/$name" ]; then
    echo "sync-installers: missing $SRC/$name" >&2
    exit 1
  fi
  # Fail fast on syntax errors before embedding.
  bash -n "$SRC/$name"
  cp "$SRC/$name" "$DEST/$name"
  chmod 0644 "$DEST/$name"
  echo "synced $name -> services/api/internal/installers/files/$name"
done
# Keep a note so the directory is self-describing.
cat > "$DEST/README.txt" <<'EOF'
Installer scripts embedded into the lowkey-api binary and served at
/install.sh and /node.sh. Canonical sources live in /installer; do not edit
these copies by hand. Regenerate with: scripts/sync-installers.sh
EOF
