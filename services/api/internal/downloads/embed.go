// Package downloads embeds the worker agent binaries served by the control
// plane at /api/v1/agent/download/{arch}. The files in files/ named
// lowkey-agent-linux-<arch> are copied there by scripts/build-release.sh
// (and the Makefile build-linux target) before lowkey-api is compiled; only the
// placeholder README.txt is tracked in git. Without a bundled binary the
// endpoint returns 404 and the node installer asks for --agent-binary.
package downloads

import "embed"

//go:embed files/*
var FS embed.FS
