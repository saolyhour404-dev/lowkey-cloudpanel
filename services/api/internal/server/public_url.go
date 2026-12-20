package server

import (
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
