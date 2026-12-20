package version

// Version is the platform release version. Overridden at build time with
// -ldflags "-X .../internal/version.Version=x.y.z".
var (
	Version   = "0.1.0-dev"
	Commit    = "dev"
	BuildDate = "unknown"
	Channel   = "stable"
)
