Worker agent binaries are copied into this directory as
lowkey-agent-linux-amd64 / lowkey-agent-linux-arm64 by scripts/build-release.sh
before lowkey-api is compiled. They are embedded into the API binary and served
unauthenticated at GET /api/v1/agent/download/{arch} for the node installer.

Do not commit the binaries here (see .gitignore).
