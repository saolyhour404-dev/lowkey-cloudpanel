package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

type apiError struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

func abortErr(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": apiError{Code: code, Message: message}})
}

func abortFieldErrors(c *gin.Context, fields map[string]string) {
	c.AbortWithStatusJSON(http.StatusUnprocessableEntity, gin.H{"error": apiError{Code: "validation_failed", Message: "Please check the highlighted fields.", Fields: fields}})
}

func (s *Server) badRequest(c *gin.Context, message string) {
	abortErr(c, http.StatusBadRequest, "bad_request", message)
}

func (s *Server) notFound(c *gin.Context, what string) {
	abortErr(c, http.StatusNotFound, "not_found", what+" not found")
}

func (s *Server) forbidden(c *gin.Context) {
	abortErr(c, http.StatusForbidden, "forbidden", "You do not have permission to perform this action.")
}

func (s *Server) conflict(c *gin.Context, message string) {
	abortErr(c, http.StatusConflict, "conflict", message)
}

func (s *Server) internal(c *gin.Context, err error) {
	s.log.Error("request failed", "method", c.Request.Method, "path", c.FullPath(), "error", err)
	abortErr(c, http.StatusInternalServerError, "internal_error", "An unexpected error occurred. Check the API logs for details.")
}

// storeErr maps common store errors to HTTP responses and reports whether it handled the error.
func (s *Server) storeErr(c *gin.Context, err error, what string) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(c, what)
	case errors.Is(err, store.ErrConflict):
		s.conflict(c, what+" already exists")
	default:
		s.internal(c, err)
	}
	return true
}

// bindJSON decodes a JSON body with a 2 MiB limit and validates bindings.
func bindJSON(c *gin.Context, dst any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		msg := "Request body is not valid JSON."
		if errors.Is(err, http.ErrBodyReadAfterClose) {
			msg = "Request body could not be read."
		}
		abortErr(c, http.StatusBadRequest, "invalid_json", msg)
		return false
	}
	return true
}

var errAgentOffline = errors.New("node agent is offline")

func queryInt(c *gin.Context, key string, def int) int {
	v := c.Query(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func queryBool(c *gin.Context, key string) bool {
	v := c.Query(key)
	return v == "1" || v == "true" || v == "yes"
}
