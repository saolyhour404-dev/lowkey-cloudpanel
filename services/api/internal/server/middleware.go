package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

func (s *Server) securityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("Cache-Control", "no-store")
		if s.cfg.IsHTTPS() || c.GetHeader("X-Forwarded-Proto") == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		c.Next()
	}
}

func (s *Server) requestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		status := c.Writer.Status()
		// Skip noisy health probes.
		if c.Request.URL.Path == "/api/v1/healthz" {
			return
		}
		attrs := []any{
			"method", c.Request.Method, "path", c.Request.URL.Path, "status", status,
			"duration_ms", time.Since(start).Milliseconds(), "ip", c.ClientIP(),
		}
		if len(c.Errors) > 0 {
			attrs = append(attrs, "errors", c.Errors.String())
		}
		if status >= 500 {
			s.log.Error("http request", attrs...)
		} else {
			s.log.Info("http request", attrs...)
		}
	}
}

func (s *Server) recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic recovered", "panic", rec, "stack", string(debug.Stack()))
				if !c.Writer.Written() {
					abortErr(c, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
				}
				c.Abort()
			}
		}()
		c.Next()
	}
}

// apiRateLimit is a generous global per-IP limit for API calls.
func (s *Server) apiRateLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodOptions {
			c.Next()
			return
		}
		if !s.rateLimit(c, "api", c.ClientIP(), 2400, time.Minute, false) {
			return
		}
		c.Next()
	}
}

// authenticate resolves a session cookie or Bearer API token into a Principal.
// It does not reject anonymous requests; protected routes use requireAuth.
func (s *Server) authenticate() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()

		// 1. Bearer API token.
		authz := c.GetHeader("Authorization")
		if strings.HasPrefix(authz, "Bearer ") {
			raw := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
			if prefix, ok := crypto.ParseAPITokenPrefix(raw); ok {
				tok, err := s.st.APITokenByPrefix(ctx, prefix)
				if err == nil && tok.RevokedAt == nil && (tok.ExpiresAt == nil || tok.ExpiresAt.After(time.Now())) &&
					crypto.ConstantTimeEqual(tok.TokenHash, crypto.HashToken(raw)) {
					if admin, aerr := s.st.AdminByID(ctx, tok.AdminID); aerr == nil && admin.IsActive {
						_ = s.st.TouchAPIToken(ctx, tok.ID)
						c.Set(principalKey, &Principal{Admin: admin, Token: tok, Method: "token", TokenRaw: raw})
					}
				}
			}
			c.Next()
			return
		}

		// 2. Session cookie.
		if cookie, err := c.Cookie(sessionCookie); err == nil && cookie != "" {
			sess, serr := s.st.SessionByTokenHash(ctx, crypto.HashToken(cookie))
			if serr == nil && sess.RevokedAt == nil && sess.ExpiresAt.After(time.Now()) && sess.AbsoluteExpiresAt.After(time.Now()) {
				if admin, aerr := s.st.AdminByID(ctx, sess.AdminID); aerr == nil && admin.IsActive {
					// Sliding expiry, capped by the absolute lifetime.
					newExpiry := time.Now().Add(s.cfg.SessionTTL)
					if newExpiry.After(sess.AbsoluteExpiresAt) {
						newExpiry = sess.AbsoluteExpiresAt
					}
					if time.Since(sess.LastSeenAt) > time.Minute {
						_ = s.st.ExtendSession(ctx, sess.ID, newExpiry)
						sess.ExpiresAt = newExpiry
					}
					c.Set(principalKey, &Principal{Admin: admin, Session: sess, Method: "session"})
				}
			}
		}
		c.Next()
	}
}

// requireAuth rejects unauthenticated requests.
func (s *Server) requireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		p := principal(c)
		if p == nil || p.Admin == nil {
			abortErr(c, http.StatusUnauthorized, "unauthenticated", "Authentication is required.")
			return
		}
		c.Next()
	}
}

// csrfProtect enforces the double-submit CSRF token for cookie-authenticated
// state-changing requests. Bearer token requests are not ambient credentials.
func (s *Server) csrfProtect() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			c.Next()
			return
		}
		p := principal(c)
		if p == nil || p.Method != "session" || p.Session == nil {
			c.Next()
			return
		}
		header := c.GetHeader("X-CSRF-Token")
		if header == "" || !crypto.ConstantTimeEqual(p.Session.CSRFTokenHash, crypto.HashToken(header)) {
			abortErr(c, http.StatusForbidden, "csrf_failed", "CSRF validation failed. Refresh the page and try again.")
			return
		}
		c.Next()
	}
}

// requireSessionCaller blocks API-token access to sensitive account endpoints.
func (s *Server) requireSessionCaller(c *gin.Context) bool {
	p := principal(c)
	if p == nil || p.Method != "session" {
		abortErr(c, http.StatusForbidden, "session_required", "This action requires an interactive administrator session.")
		return false
	}
	return true
}

// mapAgentErr converts orchestrator/agent errors into an HTTP response.
func (s *Server) agentErr(c *gin.Context, err error) {
	if err == nil {
		return
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "offline"):
		abortErr(c, http.StatusConflict, "node_offline", msg)
	case strings.Contains(msg, "timed out"):
		abortErr(c, http.StatusGatewayTimeout, "agent_timeout", msg)
	case strings.Contains(msg, "not found"):
		abortErr(c, http.StatusNotFound, "not_found", msg)
	default:
		abortErr(c, http.StatusUnprocessableEntity, "agent_error", msg)
	}
}

var errStop = errors.New("stop")

// ensure imports used across middleware helpers
var _ = store.ErrNotFound
