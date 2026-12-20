// Package installers embeds the installer shell scripts served by the control plane
// (/install.sh and /node.sh). The files in files/ are synchronized from /installer
// by scripts/sync-installers.sh during builds.
package installers

import "embed"

//go:embed files/*
var FS embed.FS
