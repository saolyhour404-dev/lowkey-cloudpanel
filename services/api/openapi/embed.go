// Package openapi embeds the versioned OpenAPI description of the control plane API.
package openapi

import "embed"

//go:embed openapi.yaml
var FS embed.FS
