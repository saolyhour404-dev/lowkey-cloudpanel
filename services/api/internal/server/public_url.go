package server

import (
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

// Host header validation for public URL auto-detection. Only plain DNS
// hostnames (with an optional port) and bracketed IPv6 literals are accepted so
// the derived URL can be embedded in shell commands and links safely.
var (
	publicHostRe     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?(:[0-9]{1,5})?$`)
	publicHostIPv6Re = regexp.MustCompile(`^\[[0-9A-Fa-f:.]+\](:[0-9]{1,5})?$`)
)

func firstForwardedValue(v string) string {
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// publicBaseURL returns the external base URL (scheme://host[:port]) for links
// derived from the current request: the node enrollment install command and the
// GitHub integration URLs. Behind Caddy the Host (or X-Forwarded-Host) and
// X-Forwarded-Proto headers describe the web domain the administrator is
// actually browsing, so generated links follow the current domain automatically
// even if LOWKEY_PUBLIC_URL in the environment is stale. Falls back to the
// configured LOWKEY_PUBLIC_URL when the headers are absent or invalid.
func (s *Server) publicBaseURL(c *gin.Context) string {
	fallback := strings.TrimRight(s.cfg.PublicURL, "/")
	if c == nil || c.Request == nil {
		return fallback
	}
	host := firstForwardedValue(c.GetHeader("X-Forwarded-Host"))
	if host == "" {
		host = strings.TrimSpace(c.Request.Host)
	}
	if host == "" || len(host) > 260 || (!publicHostRe.MatchString(host) && !publicHostIPv6Re.MatchString(host)) {
		return fallback
	}
	scheme := strings.ToLower(firstForwardedValue(c.GetHeader("X-Forwarded-Proto")))
	if scheme == "" {
		if c.Request.TLS != nil {
			scheme = "https"
		} else {
			scheme = "http"
		}
	}
	if scheme != "http" && scheme != "https" {
		return fallback
	}
	return scheme + "://" + host
}

// gatewayURLForHost builds the agent gateway URL for hostname, keeping the
// configured gateway scheme (wss/ws) and port.
func (s *Server) gatewayURLForHost(hostname string) string {
	scheme := "wss"
	port := ""
	if u, err := url.Parse(s.cfg.GatewayPublicURL); err == nil {
		if u.Scheme == "ws" || u.Scheme == "wss" {
			scheme = u.Scheme
		}
		port = u.Port()
	}
	if port == "" {
		if _, p, err := net.SplitHostPort(s.cfg.GatewayAddr); err == nil {
			port = p
		}
	}
	hostPort := hostname
	if port != "" {
		hostPort = net.JoinHostPort(hostname, port)
	}
	return scheme + "://" + hostPort + "/agent/v1/connect"
}

// agentGatewayURL returns the mTLS gateway URL handed to a node during
// enrollment. When the agent reached the panel through the current web domain
// (request Host / X-Forwarded-Host) and that differs from the configured
// gateway host, the request's domain is used and the gateway certificate is
// extended to cover it (see gateway.EnsureHost). This keeps node enrollment
// working after the panel's domain changes, even before LOWKEY_PUBLIC_URL or
// LOWKEY_AGENT_GATEWAY_HOST is updated. Falls back to GatewayPublicURL when the
// request host is the configured gateway host, is an internal address the
// gateway certificate cannot cover, or re-issuing fails.
func (s *Server) agentGatewayURL(c *gin.Context) string {
	fallback := s.cfg.GatewayPublicURL
	base := s.publicBaseURL(c)
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" {
		return fallback
	}
	hostname := strings.ToLower(u.Hostname())
	if hostname == "" || hostname == strings.ToLower(s.cfg.GatewayHost) {
		return fallback
	}
	// Localhost/loopback requests only occur in development; keep the configured URL.
	if hostname == "localhost" {
		return fallback
	}
	if ip := net.ParseIP(hostname); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return fallback
	}
	if s.gw == nil || !s.gw.EnsureHost(hostname) {
		return fallback
	}
	return s.gatewayURLForHost(hostname)
}
