package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
)

// Project files (inside the running application container).

const appFileWriteBodyLimit = 48 << 20 // base64 of a 32 MB file plus JSON envelope

func bindJSONLimit(c *gin.Context, dst any, limit int64) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			abortErr(c, http.StatusRequestEntityTooLarge, "payload_too_large", "The request is too large; files saved through the editor are limited to 32 MB.")
			return false
		}
		abortErr(c, http.StatusBadRequest, "bad_request", "Invalid request body: "+err.Error())
		return false
	}
	return true
}

// GET /api/v1/applications/:id/files?path=
func (s *Server) handleAppFileList(c *gin.Context) {
	res, err := s.o.AppFileList(c.Request.Context(), c.Param("id"), c.Query("path"), nil)
	if err != nil {
		s.agentErr(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GET /api/v1/applications/:id/files/read?path=
func (s *Server) handleAppFileRead(c *gin.Context) {
	res, err := s.o.AppFileRead(c.Request.Context(), c.Param("id"), c.Query("path"), nil)
	if err != nil {
		s.agentErr(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// PUT /api/v1/applications/:id/files/write
func (s *Server) handleAppFileWrite(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if !bindJSONLimit(c, &req, appFileWriteBodyLimit) {
		return
	}
	p := principal(c)
	if err := s.o.AppFileWrite(c.Request.Context(), c.Param("id"), req.Path, req.Content, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "application.file_written", "application", c.Param("id"), map[string]any{"path": req.Path})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/applications/:id/files/mkdir
func (s *Server) handleAppFileMkdir(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if !bindJSON(c, &req) {
		return
	}
	p := principal(c)
	if err := s.o.AppFileMkdir(c.Request.Context(), c.Param("id"), req.Path, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "application.file_directory_created", "application", c.Param("id"), map[string]any{"path": req.Path})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/applications/:id/files/rename
func (s *Server) handleAppFileRename(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if !bindJSON(c, &req) {
		return
	}
	p := principal(c)
	if err := s.o.AppFileRename(c.Request.Context(), c.Param("id"), req.From, req.To, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "application.file_renamed", "application", c.Param("id"), map[string]any{"from": req.From, "to": req.To})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// DELETE /api/v1/applications/:id/files?path=&recursive=
func (s *Server) handleAppFileDelete(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	p := principal(c)
	target := c.Query("path")
	if err := s.o.AppFileDelete(c.Request.Context(), c.Param("id"), target, queryBool(c, "recursive"), &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "application.file_deleted", "application", c.Param("id"), map[string]any{"path": target})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
