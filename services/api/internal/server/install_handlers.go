package server

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/downloads"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/installers"
	"github.com/lowkey-cloudpanel/lowkey/services/api/openapi"
)

// serveInstallerScript serves an embedded shell script as text/plain.
func (s *Server) serveInstallerScript(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		data, err := fs.ReadFile(installers.FS, "files/"+name)
		if err != nil || len(strings.TrimSpace(string(data))) == 0 || strings.HasPrefix(string(data), "placeholder") {
			abortErr(c, http.StatusNotFound, "not_found", "Installer script is not bundled in this build. Run scripts/sync-installers.sh and rebuild.")
			return
		}
		c.Header("Content-Type", "text/x-shellscript; charset=utf-8")
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, "text/x-shellscript; charset=utf-8", data)
	}
}

// GET /api/v1/agent/download/:arch — serves the worker agent binary bundled
// into this API build (public; the binary is not secret). The node installer
// (%s/node.sh ...) downloads it from here by default.
func (s *Server) handleAgentDownload(c *gin.Context) {
	arch := c.Param("arch")
	if arch != "amd64" && arch != "arm64" {
		abortErr(c, http.StatusNotFound, "not_found", "No agent binary is available for this architecture.")
		return
	}
	name := "lowkey-agent-linux-" + arch
	data, err := fs.ReadFile(downloads.FS, "files/"+name)
	if err != nil || len(data) == 0 || strings.HasPrefix(string(data), "placeholder") {
		abortErr(c, http.StatusNotFound, "not_found", "The agent binary is not bundled in this API build. Build the release with scripts/build-release.sh or pass --agent-binary to the node installer.")
		return
	}
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "application/octet-stream", data)
}

// GET /api/v1/openapi.yaml
func (s *Server) handleOpenAPI(c *gin.Context) {
	data, err := openapi.FS.ReadFile("openapi.yaml")
	if err != nil {
		s.internal(c, err)
		return
	}
	c.Data(http.StatusOK, "application/yaml; charset=utf-8", data)
}
