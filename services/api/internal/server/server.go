// Package server implements the control plane's versioned REST API, WebSocket
// endpoints and HTTP middleware.
package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/config"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/gateway"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/orchestrator"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/realtime"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// Server bundles all HTTP dependencies.
type Server struct {
	cfg       *config.Config
	st        *store.Store
	o         *orchestrator.Orchestrator
	gw        *gateway.Gateway
	hub       *realtime.Hub
	rdb       *redis.Client
	box       *crypto.Box
	ca        *crypto.CA
	log       *slog.Logger
	wsUp      websocket.Upgrader
	startedAt time.Time
}

// New constructs the HTTP server.
func New(cfg *config.Config, st *store.Store, o *orchestrator.Orchestrator, gw *gateway.Gateway, hub *realtime.Hub, rdb *redis.Client, box *crypto.Box, ca *crypto.CA, log *slog.Logger) *Server {
	return &Server{
		cfg: cfg, st: st, o: o, gw: gw, hub: hub, rdb: rdb, box: box, ca: ca, log: log,
		wsUp:      websocket.Upgrader{ReadBufferSize: 8192, WriteBufferSize: 8192, CheckOrigin: func(r *http.Request) bool { return cfg.OriginAllowed(r.Header.Get("Origin")) }},
		startedAt: time.Now(),
	}
}

// Principal is the authenticated caller attached to a request context.
type Principal struct {
	Admin    *store.Administrator
	Session  *store.Session
	Token    *store.APIToken
	Method   string // "session" or "token"
	TokenRaw string
}

// Permissions returns the effective permission set for the principal.
func (p *Principal) Can(perm string) bool {
	if p == nil || p.Admin == nil || !p.Admin.IsActive {
		return false
	}
	if p.Method == "token" && p.Token != nil {
		return authz.ScopesCan(p.Token.Scopes, perm)
	}
	return authz.RoleCan(p.Admin.Role, perm)
}

const principalKey = "lowkey.principal"

func principal(c *gin.Context) *Principal {
	v, ok := c.Get(principalKey)
	if !ok {
		return nil
	}
	p, _ := v.(*Principal)
	return p
}

// can reports whether the caller holds a permission.
func (s *Server) can(c *gin.Context, perm string) bool {
	return principal(c).Can(perm)
}

// require checks a permission and aborts with 403 when missing.
func (s *Server) require(c *gin.Context, perm string) bool {
	if !s.can(c, perm) {
		s.forbidden(c)
		return false
	}
	return true
}

// audit records an action in the audit log. Failures are logged and never block the response.
func (s *Server) audit(c *gin.Context, action, resourceType, resourceID string, metadata map[string]any) {
	entry := &store.AuditLog{
		ActorType: "system", ActorLabel: "system", Action: action, ResourceType: resourceType, ResourceID: resourceID,
		IP: c.ClientIP(), UserAgent: truncateStr(c.Request.UserAgent(), 300),
	}
	if p := principal(c); p != nil && p.Admin != nil {
		entry.AdminID = &p.Admin.ID
		entry.ActorLabel = p.Admin.Email
		if p.Method == "token" && p.Token != nil {
			entry.ActorType = "api_token"
			entry.ActorLabel = "token:" + p.Token.Name
		} else {
			entry.ActorType = "admin"
		}
	}
	if metadata != nil {
		if raw, err := jsonMarshal(metadata); err == nil {
			entry.Metadata = raw
		}
	}
	if err := s.st.InsertAudit(context.WithoutCancel(c.Request.Context()), entry); err != nil {
		s.log.Warn("audit log insert failed", "action", action, "error", err)
	}
	if s.hub != nil {
		s.hub.Publish(context.WithoutCancel(c.Request.Context()), "activity", "activity.new", map[string]any{
			"action": action, "resource_type": resourceType, "resource_id": resourceID, "actor": entry.ActorLabel,
		})
	}
}

// publish emits a realtime event to subscribed dashboards. It never blocks the
// caller's request and is a no-op when the realtime hub is unavailable.
func (s *Server) publish(c *gin.Context, topic, event string, data any) {
	if s == nil || s.hub == nil {
		return
	}
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = context.WithoutCancel(c.Request.Context())
	}
	s.hub.Publish(ctx, topic, event, data)
}

// allow implements a Redis fixed-window rate limit. It returns (allowed, error).
func (s *Server) allow(c *gin.Context, bucket, key string, limit int, window time.Duration) (bool, error) {
	rk := "lk:rl:" + bucket + ":" + key
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	n, err := s.rdb.Incr(ctx, rk).Result()
	if err != nil {
		return false, err
	}
	if n == 1 {
		_ = s.rdb.Expire(ctx, rk, window).Err()
	}
	return n <= int64(limit), nil
}

// rateLimit enforces a limit and aborts with 429 when exceeded.
// failClosed controls behaviour when Redis is unavailable.
func (s *Server) rateLimit(c *gin.Context, bucket, key string, limit int, window time.Duration, failClosed bool) bool {
	ok, err := s.allow(c, bucket, key, limit, window)
	if err != nil {
		s.log.Warn("rate limiter unavailable", "bucket", bucket, "error", err)
		if failClosed {
			abortErr(c, http.StatusServiceUnavailable, "rate_limiter_unavailable", "Authentication is temporarily unavailable. Try again shortly.")
			return false
		}
		return true
	}
	if !ok {
		c.Header("Retry-After", "60")
		abortErr(c, http.StatusTooManyRequests, "rate_limited", "Too many requests. Please slow down and try again later.")
		return false
	}
	return true
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
