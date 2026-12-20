package server

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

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

// GET /api/v1/openapi.yaml
func (s *Server) handleOpenAPI(c *gin.Context) {
	data, err := openapi.FS.ReadFile("openapi.yaml")
	if err != nil {
		s.internal(c, err)
		return
	}
	c.Data(http.StatusOK, "application/yaml; charset=utf-8", data)
}
