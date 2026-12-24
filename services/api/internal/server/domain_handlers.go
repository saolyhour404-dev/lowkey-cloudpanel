package server

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/orchestrator"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

var domainLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var headerNameRe = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// normalizeDomain validates and canonicalizes a DNS hostname (optionally wildcard).
func normalizeDomain(raw string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimSuffix(d, ".")
	if len(d) < 4 || len(d) > 253 {
		return "", errors.New("domain must be between 4 and 253 characters")
	}
	wildcard := strings.HasPrefix(d, "*.")
	if wildcard {
		d = d[2:]
	}
	if strings.Contains(d, "*") || strings.ContainsAny(d, " /:\\@?#") {
		return "", errors.New("domain contains invalid characters")
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return "", errors.New("domain must include a top-level domain (e.g. example.com)")
	}
	for _, l := range labels {
		if !domainLabelRe.MatchString(l) {
			return "", errors.New("domain contains an invalid label: " + l)
		}
	}
	if tld := labels[len(labels)-1]; len(tld) < 2 || (tld[0] >= '0' && tld[0] <= '9') {
		return "", errors.New("top-level domain is invalid")
	}
	if d == "localhost" || strings.HasSuffix(d, ".localhost") || strings.HasSuffix(d, ".local") {
		return "", errors.New("local-only hostnames cannot be used as public domains")
	}
	if wildcard {
		return "*." + d, nil
	}
	return d, nil
}

type basicAuthRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type proxyConfigRequest struct {
	Headers      map[string]string `json:"headers"`
	BodyLimitMB  int               `json:"body_limit_mb"`
	TimeoutSec   int               `json:"timeout_sec"`
	RateLimitRPS int               `json:"rate_limit_rps"`
	BasicAuth    *basicAuthRequest `json:"basic_auth"`
}

// buildProxyOptions validates proxy configuration and merges it with existing values.
func buildProxyOptions(req *proxyConfigRequest, existing json.RawMessage) (json.RawMessage, map[string]string) {
	f := map[string]string{}
	out := orchestrator.DomainProxyOptions{}
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &out)
	}
	if req == nil {
		b, _ := json.Marshal(out)
		return b, f
	}
	if len(req.Headers) > 20 {
		f["headers"] = "Too many custom headers (max 20)."
	}
	headers := map[string]string{}
	for k, v := range req.Headers {
		if !headerNameRe.MatchString(k) {
			f["headers"] = "Invalid header name: " + k
			break
		}
		if len(v) > 1024 || strings.ContainsAny(v, "\r\n") {
			f["headers"] = "Header values must be single-line and at most 1024 characters."
			break
		}
		headers[k] = v
	}
	if len(headers) > 0 {
		out.Headers = headers
	} else {
		out.Headers = nil
	}
	if req.BodyLimitMB < 0 || req.BodyLimitMB > 1024 {
		f["body_limit_mb"] = "Request body limit must be between 0 and 1024 MB."
	} else {
		out.BodyLimitMB = req.BodyLimitMB
	}
	if req.TimeoutSec < 0 || req.TimeoutSec > 600 {
		f["timeout_sec"] = "Proxy timeout must be between 0 and 600 seconds."
	} else {
		out.TimeoutSec = req.TimeoutSec
	}
	if req.RateLimitRPS != 0 {
		f["rate_limit_rps"] = "Rate limiting is not supported by the bundled Caddy build; leave it at 0 or use a custom Caddy image with a rate-limit module."
	}
	out.RateLimitRPS = 0
	if req.BasicAuth == nil {
		out.BasicAuth = nil
	} else {
		ba := req.BasicAuth
		if ba.Username == "" && ba.Password == "" {
			out.BasicAuth = nil
		} else {
			if len(ba.Username) < 1 || len(ba.Username) > 64 || strings.ContainsAny(ba.Username, ": \r\n") {
				f["basic_auth"] = "Basic auth username must be 1-64 characters without spaces or colons."
			}
			if ba.Password != "" {
				if len(ba.Password) < 8 || len(ba.Password) > 128 {
					f["basic_auth"] = "Basic auth password must be 8-128 characters."
				} else if len(f) == 0 {
					hash, err := bcrypt.GenerateFromPassword([]byte(ba.Password), bcrypt.DefaultCost)
					if err != nil {
						f["basic_auth"] = "Failed to hash the basic auth password."
					} else {
						out.BasicAuth = &orchestrator.BasicAuthConfig{Username: ba.Username, Hash: string(hash)}
					}
				}
			} else if out.BasicAuth != nil && out.BasicAuth.Username == ba.Username {
				// keep existing hash
			} else {
				f["basic_auth"] = "A password is required to enable basic authentication."
			}
		}
	}
	b, _ := json.Marshal(out)
	return b, f
}

type domainRequest struct {
	Domain        string              `json:"domain"`
	ApplicationID string              `json:"application_id"`
	NodeID        string              `json:"node_id"`
	UpstreamURL   string              `json:"upstream_url"`
	UpstreamPort  int                 `json:"upstream_port"`
	SSLMode       string              `json:"ssl_mode"`
	CertificateID string              `json:"certificate_id"`
	RedirectTo    string              `json:"redirect_to"`
	RedirectCode  int                 `json:"redirect_code"`
	ProxyConfig   *proxyConfigRequest `json:"proxy_config"`
}

func validUpstreamURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return false
	}
	// Only allow loopback or in-network hostnames to avoid turning the proxy into an SSRF pivot.
	host := u.Hostname()
	return host == "127.0.0.1" || host == "localhost" || host == "::1" || !strings.Contains(host, ".")
}

func validRedirectTarget(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		return u.Host != ""
	}
	// Allow a bare domain/path (Caddy resolves relative redirects against the site address).
	return strings.HasPrefix(raw, "/") || (u.Host != "" && validUpstreamURL("http://"+u.Host+u.Path))
}

// validateDomainRequest normalizes and validates a create/update request.
func (s *Server) validateDomainRequest(c *gin.Context, req *domainRequest, existing *store.Domain) (map[string]string, *store.Domain) {
	ctx := c.Request.Context()
	f := map[string]string{}
	dom, derr := normalizeDomain(req.Domain)
	if derr != nil {
		f["domain"] = derr.Error()
	}
	out := &store.Domain{Domain: dom, SSLMode: req.SSLMode, RedirectCode: req.RedirectCode}
	if existing != nil {
		*out = *existing
	}
	out.Domain = dom
	if out.RedirectCode == 0 {
		out.RedirectCode = 308
	}
	if req.RedirectCode != 0 {
		if req.RedirectCode != 301 && req.RedirectCode != 302 && req.RedirectCode != 307 && req.RedirectCode != 308 {
			f["redirect_code"] = "Redirect code must be 301, 302, 307 or 308."
		}
		out.RedirectCode = req.RedirectCode
	}
	out.ApplicationID = nil
	out.NodeID = nil
	out.UpstreamURL = nil
	out.UpstreamPort = nil
	if req.ApplicationID != "" {
		app, err := s.st.ApplicationByID(ctx, req.ApplicationID)
		if err != nil {
			f["application_id"] = "Application not found."
		} else {
			id := app.ID
			out.ApplicationID = &id
			out.NodeID = app.NodeID
		}
	}
	if req.NodeID != "" {
		if _, err := s.st.NodeByID(ctx, req.NodeID); err != nil {
			f["node_id"] = "Node not found."
		} else {
			id := req.NodeID
			out.NodeID = &id
		}
	}
	if req.UpstreamURL != "" {
		if !validUpstreamURL(req.UpstreamURL) {
			f["upstream_url"] = "Upstream URL must point to a loopback address or an internal service name (e.g. http://127.0.0.1:8080 or http://service:3000)."
		} else {
			u := req.UpstreamURL
			out.UpstreamURL = &u
		}
	}
	if req.UpstreamPort != 0 {
		if req.UpstreamPort < 1 || req.UpstreamPort > 65535 {
			f["upstream_port"] = "Upstream port must be between 1 and 65535."
		} else {
			p := req.UpstreamPort
			out.UpstreamPort = &p
		}
	}
	out.RedirectTo = nil
	if req.RedirectTo != "" {
		if len(req.RedirectTo) > 500 || !validRedirectTarget(req.RedirectTo) {
			f["redirect_to"] = "Enter a valid redirect target (https://… or /path)."
		} else {
			r := req.RedirectTo
			out.RedirectTo = &r
		}
	}
	if out.RedirectTo == nil && out.ApplicationID == nil && out.UpstreamURL == nil && out.UpstreamPort == nil {
		f["upstream"] = "Assign an application, an upstream URL/port, or a redirect target."
	}

	mode := req.SSLMode
	if mode == "" {
		mode = out.SSLMode
	}
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "letsencrypt" && mode != "custom" && mode != "none" {
		f["ssl_mode"] = "SSL mode must be auto, letsencrypt, custom or none."
	}
	out.SSLMode = mode
	out.CertificateID = nil
	proxyCfg, proxyFields := buildProxyOptions(req.ProxyConfig, out.ProxyConfig)
	out.ProxyConfig = proxyCfg
	for k, v := range proxyFields {
		f[k] = v
	}

	if derr == nil {
		wildcard := strings.HasPrefix(dom, "*.")
		if wildcard && mode != "custom" {
			f["ssl_mode"] = "Wildcard domains require a custom (imported) certificate."
		}
		switch mode {
		case "auto", "letsencrypt":
			if cert, err := s.st.EnsureManagedCertificate(ctx, dom); err == nil {
				out.CertificateID = &cert.ID
			}
		case "custom":
			if req.CertificateID == "" {
				f["certificate_id"] = "Choose an imported certificate for custom SSL mode."
			} else if cert, err := s.st.SSLCertificateByID(ctx, req.CertificateID); err != nil || cert.Provider != "custom" {
				f["certificate_id"] = "Imported certificate not found."
			} else if cert.CertPEM == nil {
				f["certificate_id"] = "Certificate data is missing."
			} else if leaf, perr := crypto.ParseCertificate([]byte(*cert.CertPEM)); perr != nil || leaf.VerifyHostname(dom) != nil {
				f["certificate_id"] = "The selected certificate does not cover " + dom + "."
			} else {
				id := cert.ID
				out.CertificateID = &id
			}
		}
	}
	return f, out
}

func (s *Server) syncDomainProxy(c *gin.Context, dom *store.Domain, p *Principal) *string {
	if dom.NodeID == nil {
		return nil
	}
	var actor *string
	if p != nil {
		actor = &p.Admin.ID
	}
	if err := s.o.SyncNodeProxy(c.Request.Context(), *dom.NodeID, actor); err != nil {
		msg := err.Error()
		return &msg
	}
	return nil
}

// GET /api/v1/domains
func (s *Server) handleListDomains(c *gin.Context) {
	items, err := s.st.ListDomains(c.Request.Context(), c.Query("application_id"), c.Query("node_id"), c.Query("q"))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"domains": items})
}

// POST /api/v1/domains
func (s *Server) handleCreateDomain(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	var req domainRequest
	if !bindJSON(c, &req) {
		return
	}
	fields, dom := s.validateDomainRequest(c, &req, nil)
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	ctx := c.Request.Context()
	if _, err := s.st.DomainByName(ctx, dom.Domain); err == nil {
		s.conflict(c, "This domain is already configured.")
		return
	}
	created, err := s.st.CreateDomain(ctx, dom)
	if err != nil {
		if store.IsUniqueViolation(err) {
			s.conflict(c, "This domain is already configured.")
			return
		}
		s.internal(c, err)
		return
	}
	s.audit(c, "domain.created", "domain", created.ID, map[string]any{"domain": created.Domain, "application_id": created.ApplicationID, "ssl_mode": created.SSLMode})
	s.publish(c, "domains", "domain.created", map[string]any{"domain_id": created.ID, "domain": created.Domain, "application_id": derefStr(created.ApplicationID)})
	var proxyWarning *string
	if warn := s.syncDomainProxy(c, created, principal(c)); warn != nil {
		proxyWarning = warn
	}
	// Run a real DNS check against the assigned node right away. Live TLS
	// certificate verification runs on the verify endpoint, when the domain is
	// applied and from the periodic verifier (ACME issuance is asynchronous).
	dnsRes := s.o.VerifyDomainDNS(ctx, created)
	if err := s.o.ApplyDNSVerification(ctx, created, dnsRes); err != nil {
		s.internal(c, err)
		return
	}
	if fresh, ferr := s.st.DomainByID(ctx, created.ID); ferr == nil {
		created = fresh
	}
	resp := gin.H{"domain": created, "dns_verification": dnsRes}
	if proxyWarning != nil {
		resp["proxy_warning"] = *proxyWarning
	}
	c.JSON(http.StatusCreated, resp)
}

// GET /api/v1/domains/:id
func (s *Server) handleGetDomain(c *gin.Context) {
	ctx := c.Request.Context()
	dom, err := s.st.DomainByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "domain")
		return
	}
	resp := gin.H{"domain": dom}
	expected := []map[string]string{}
	var node *store.Node
	if dom.NodeID != nil {
		if n, err := s.st.NodeByID(ctx, *dom.NodeID); err == nil {
			node = n
			n.Connected = s.gw.IsConnected(n.ID)
			resp["node"] = n
			expected = orchestrator.ExpectedDNSInstructions(n.PublicIP, *dom)
		}
	}
	resp["dns_instructions"] = expected
	if dom.ApplicationID != nil {
		if app, err := s.st.ApplicationByID(ctx, *dom.ApplicationID); err == nil {
			resp["application"] = app
		}
	}
	if dom.CertificateID != nil {
		if cert, err := s.st.SSLCertificateByID(ctx, *dom.CertificateID); err == nil {
			resp["certificate"] = certPublicJSON(cert)
		}
	}
	_ = node
	c.JSON(http.StatusOK, resp)
}

// PATCH /api/v1/domains/:id
func (s *Server) handleUpdateDomain(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	existing, err := s.st.DomainByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "domain")
		return
	}
	var req domainRequest
	if !bindJSON(c, &req) {
		return
	}
	oldNode := existing.NodeID
	fields, dom := s.validateDomainRequest(c, &req, existing)
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	updated, err := s.st.UpdateDomain(ctx, dom)
	if err != nil {
		if store.IsUniqueViolation(err) {
			s.conflict(c, "Another domain with this name already exists.")
			return
		}
		s.storeErr(c, err, "domain")
		return
	}
	s.audit(c, "domain.updated", "domain", updated.ID, map[string]any{"domain": updated.Domain, "ssl_mode": updated.SSLMode})
	s.publish(c, "domains", "domain.updated", map[string]any{"domain_id": updated.ID, "domain": updated.Domain, "application_id": derefStr(updated.ApplicationID)})
	resp := gin.H{"domain": updated}
	msgs := []string{}
	if oldNode != nil && (updated.NodeID == nil || *oldNode != *updated.NodeID) {
		if err := s.o.SyncNodeProxy(ctx, *oldNode, &principal(c).Admin.ID); err != nil {
			msgs = append(msgs, err.Error())
		}
	}
	if warn := s.syncDomainProxy(c, updated, principal(c)); warn != nil {
		msgs = append(msgs, *warn)
	}
	// Re-check DNS for the updated domain/node. UpdateDomain cleared the previous
	// certificate verification so the next check reflects the new configuration.
	dnsRes := s.o.VerifyDomainDNS(ctx, updated)
	if err := s.o.ApplyDNSVerification(ctx, updated, dnsRes); err != nil {
		s.internal(c, err)
		return
	}
	if fresh, ferr := s.st.DomainByID(ctx, updated.ID); ferr == nil {
		updated = fresh
	}
	resp["domain"] = updated
	resp["dns_verification"] = dnsRes
	if len(msgs) > 0 {
		resp["proxy_warning"] = strings.Join(msgs, "; ")
	}
	c.JSON(http.StatusOK, resp)
}

// DELETE /api/v1/domains/:id
func (s *Server) handleDeleteDomain(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	dom, err := s.st.DomainByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "domain")
		return
	}
	if err := s.st.DeleteDomain(ctx, dom.ID); err != nil {
		s.storeErr(c, err, "domain")
		return
	}
	// Remove the managed certificate record if it is no longer referenced.
	if dom.CertificateID != nil {
		if cert, cerr := s.st.SSLCertificateByID(ctx, *dom.CertificateID); cerr == nil && cert.Provider == "letsencrypt" {
			var used int
			_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM domains WHERE certificate_id = $1`, cert.ID).Scan(&used)
			if used == 0 {
				_ = s.st.DeleteSSLCertificate(ctx, cert.ID)
			}
		}
	}
	s.audit(c, "domain.deleted", "domain", dom.ID, map[string]any{"domain": dom.Domain})
	s.publish(c, "domains", "domain.deleted", map[string]any{"domain_id": dom.ID, "domain": dom.Domain, "application_id": derefStr(dom.ApplicationID)})
	if dom.NodeID != nil && s.gw.IsConnected(*dom.NodeID) {
		_ = s.o.SyncNodeProxy(ctx, *dom.NodeID, &principal(c).Admin.ID)
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/domains/:id/verify-dns — real DNS check plus live TLS certificate
// verification against the domain's HTTPS endpoint.
func (s *Server) handleVerifyDomainDNS(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	dom, err := s.st.DomainByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "domain")
		return
	}
	dnsRes, certRes := s.o.VerifyAndApplyDomain(ctx, dom)
	s.publish(c, "domains", "domain.updated", map[string]any{"domain_id": dom.ID, "domain": dom.Domain, "application_id": derefStr(dom.ApplicationID)})
	c.JSON(http.StatusOK, gin.H{"verification": dnsRes, "certificate_verification": certRes})
}

// POST /api/v1/domains/:id/verify-certificate — performs a live verified TLS
// handshake to <domain>:443 (SNI, chain, hostname, expiry) and compares the
// served certificate with the imported certificate when SSL mode is custom.
func (s *Server) handleVerifyDomainCertificate(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	dom, err := s.st.DomainByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "domain")
		return
	}
	res := s.o.VerifyDomainCertificate(ctx, dom)
	if err := s.o.ApplyCertificateVerification(ctx, dom, res); err != nil {
		s.internal(c, err)
		return
	}
	s.publish(c, "ssl", "ssl.updated", map[string]any{"domain_id": dom.ID, "domain": dom.Domain})
	c.JSON(http.StatusOK, gin.H{"certificate_verification": res})
}

// POST /api/v1/domains/:id/apply
func (s *Server) handleApplyDomain(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	dom, err := s.st.DomainByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "domain")
		return
	}
	if dom.NodeID == nil {
		s.badRequest(c, "This domain is not assigned to a node yet. Assign an application deployed on a node or pick a node explicitly.")
		return
	}
	p := principal(c)
	if err := s.o.SyncNodeProxy(ctx, *dom.NodeID, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "domain.proxy_applied", "domain", dom.ID, map[string]any{"domain": dom.Domain, "node_id": *dom.NodeID})
	dnsRes, certRes := s.o.VerifyAndApplyDomain(ctx, dom)
	s.publish(c, "domains", "domain.updated", map[string]any{"domain_id": dom.ID, "domain": dom.Domain, "application_id": derefStr(dom.ApplicationID)})
	c.JSON(http.StatusOK, gin.H{"ok": true, "verification": dnsRes, "certificate_verification": certRes})
}

// ---------------------------------------------------------------------------
// SSL certificates
// ---------------------------------------------------------------------------

func certPublicJSON(cert *store.SSLCertificate) gin.H {
	status := cert.Status
	if cert.NotAfter != nil {
		now := time.Now()
		if cert.NotAfter.Before(now) {
			status = "expired"
		} else if cert.NotAfter.Before(now.Add(14*24*time.Hour)) && status != "pending" {
			status = "expiring"
		}
	}
	return gin.H{
		"id": cert.ID, "domain": cert.Domain, "provider": cert.Provider, "challenge": cert.Challenge, "auto_renew": cert.AutoRenew,
		"status": status, "not_before": cert.NotBefore, "not_after": cert.NotAfter, "issued_at": cert.IssuedAt, "last_error": cert.LastError,
		"verified": cert.Verified, "checked_at": cert.CheckedAt, "issuer": cert.Issuer,
		"has_private_key": cert.KeyEncrypted != nil && *cert.KeyEncrypted != "", "created_at": cert.CreatedAt, "updated_at": cert.UpdatedAt,
	}
}

// GET /api/v1/ssl/certificates
func (s *Server) handleListSSLCertificates(c *gin.Context) {
	certs, err := s.st.ListSSLCertificates(c.Request.Context(), c.Query("q"))
	if err != nil {
		s.internal(c, err)
		return
	}
	usage := map[string]int{}
	if rows, err := s.st.Pool.Query(c.Request.Context(), `SELECT certificate_id::text, count(*)::int FROM domains WHERE certificate_id IS NOT NULL GROUP BY certificate_id`); err == nil {
		for rows.Next() {
			var id string
			var n int
			if rows.Scan(&id, &n) == nil {
				usage[id] = n
			}
		}
		rows.Close()
	}
	out := make([]gin.H, 0, len(certs))
	for i := range certs {
		v := certPublicJSON(&certs[i])
		v["domain_count"] = usage[certs[i].ID]
		out = append(out, v)
	}
	c.JSON(http.StatusOK, gin.H{"certificates": out})
}

// POST /api/v1/ssl/certificates
func (s *Server) handleImportCertificate(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	var req struct {
		Domain         string `json:"domain"`
		CertificatePEM string `json:"certificate_pem"`
		PrivateKeyPEM  string `json:"private_key_pem"`
		ChainPEM       string `json:"chain_pem"`
	}
	if !bindJSON(c, &req) {
		return
	}
	dom, derr := normalizeDomain(req.Domain)
	fields := map[string]string{}
	if derr != nil || strings.HasPrefix(dom, "*.") && strings.Count(dom, "*") != 1 {
		fields["domain"] = "Enter a valid domain or wildcard domain (e.g. *.example.com)."
	}
	if len(req.CertificatePEM) == 0 || len(req.CertificatePEM) > 65536 {
		fields["certificate_pem"] = "Paste the PEM encoded certificate."
	}
	if len(req.PrivateKeyPEM) == 0 || len(req.PrivateKeyPEM) > 65536 {
		fields["private_key_pem"] = "Paste the PEM encoded private key."
	}
	if len(req.ChainPEM) > 65536 {
		fields["chain_pem"] = "Chain is too large."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	leaf, err := crypto.ParseCertificate([]byte(req.CertificatePEM))
	if err != nil {
		abortFieldErrors(c, map[string]string{"certificate_pem": "Certificate is not valid PEM X.509 data."})
		return
	}
	if _, err := tls.X509KeyPair([]byte(req.CertificatePEM), []byte(req.PrivateKeyPEM)); err != nil {
		abortFieldErrors(c, map[string]string{"private_key_pem": "Private key does not match the certificate or is not a supported PEM key."})
		return
	}
	if leaf.VerifyHostname(dom) != nil {
		abortFieldErrors(c, map[string]string{"domain": "The certificate does not cover " + dom + "."})
		return
	}
	if time.Now().After(leaf.NotAfter) {
		abortFieldErrors(c, map[string]string{"certificate_pem": "The certificate has already expired."})
		return
	}
	keyEnc, err := s.box.EncryptString(req.PrivateKeyPEM)
	if err != nil {
		s.internal(c, err)
		return
	}
	cert, err := s.st.CreateCustomCertificate(c.Request.Context(), dom, req.CertificatePEM, keyEnc, strings.TrimSpace(req.ChainPEM), leaf.NotBefore, leaf.NotAfter)
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "ssl.certificate_imported", "ssl_certificate", cert.ID, map[string]any{"domain": dom, "not_after": leaf.NotAfter})
	s.publish(c, "ssl", "ssl.updated", map[string]any{"certificate_id": cert.ID, "domain": dom})
	c.JSON(http.StatusCreated, gin.H{"certificate": certPublicJSON(cert)})
}

// GET /api/v1/ssl/certificates/:id
func (s *Server) handleGetCertificate(c *gin.Context) {
	cert, err := s.st.SSLCertificateByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "certificate")
		return
	}
	domains, _ := s.st.Pool.Query(c.Request.Context(), `SELECT id, domain, status FROM domains WHERE certificate_id = $1`, cert.ID)
	used := []gin.H{}
	if domains != nil {
		for domains.Next() {
			var id, dom, status string
			if domains.Scan(&id, &dom, &status) == nil {
				used = append(used, gin.H{"id": id, "domain": dom, "status": status})
			}
		}
		domains.Close()
	}
	resp := certPublicJSON(cert)
	c.JSON(http.StatusOK, gin.H{"certificate": resp, "domains": used})
}

// DELETE /api/v1/ssl/certificates/:id
func (s *Server) handleDeleteCertificate(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	cert, err := s.st.SSLCertificateByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "certificate")
		return
	}
	if cert.Provider == "letsencrypt" {
		s.badRequest(c, "Automatic certificates are managed through their domains. Delete the domain or switch its SSL mode instead.")
		return
	}
	var used int
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM domains WHERE certificate_id = $1`, cert.ID).Scan(&used)
	if used > 0 {
		s.conflict(c, "This certificate is still used by a domain. Detach it first.")
		return
	}
	if err := s.st.DeleteSSLCertificate(ctx, cert.ID); err != nil {
		s.storeErr(c, err, "certificate")
		return
	}
	s.audit(c, "ssl.certificate_deleted", "ssl_certificate", cert.ID, map[string]any{"domain": cert.Domain})
	s.publish(c, "ssl", "ssl.updated", map[string]any{"certificate_id": cert.ID})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/ssl/certificates/:id/renew — re-apply configuration so Caddy (re)issues/renews.
func (s *Server) handleRenewCertificate(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	cert, err := s.st.SSLCertificateByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "certificate")
		return
	}
	if cert.Provider == "custom" {
		s.badRequest(c, "Imported certificates cannot be renewed automatically. Import a renewed certificate and update the domain.")
		return
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT DISTINCT node_id::text FROM domains WHERE certificate_id = $1 AND node_id IS NOT NULL`, cert.ID)
	if err != nil {
		s.internal(c, err)
		return
	}
	var nodeIDs []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			nodeIDs = append(nodeIDs, id)
		}
	}
	rows.Close()
	if len(nodeIDs) == 0 {
		s.badRequest(c, "No node is serving this certificate yet. Deploy the application and apply the domain first.")
		return
	}
	p := principal(c)
	var errs []string
	for _, nodeID := range nodeIDs {
		if err := s.o.SyncNodeProxy(ctx, nodeID, &p.Admin.ID); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		if raw, err := s.o.CallAgentDirect(ctx, nodeID, protocol.MProxyStatus, nil, 15*time.Second); err == nil {
			var st protocol.ProxyStatusResult
			if json.Unmarshal(raw, &st) == nil {
				s.o.RecordScannedCertificates(nodeID, st.Certificates)
			}
		}
	}
	// Live-verify every domain that uses this certificate so the response and the
	// SSL page reflect the certificate actually served on port 443.
	var liveVerified int
	var liveErrs []string
	if drows, derr := s.st.Pool.Query(ctx, `SELECT id FROM domains WHERE certificate_id = $1`, cert.ID); derr == nil {
		var domainIDs []string
		for drows.Next() {
			var id string
			if drows.Scan(&id) == nil {
				domainIDs = append(domainIDs, id)
			}
		}
		drows.Close()
		for _, id := range domainIDs {
			dom, derr := s.st.DomainByID(ctx, id)
			if derr != nil {
				continue
			}
			res := s.o.VerifyDomainCertificate(ctx, dom)
			if err := s.o.ApplyCertificateVerification(ctx, dom, res); err != nil {
				continue
			}
			if res.Verified {
				liveVerified++
			} else if res.Message != "" {
				liveErrs = append(liveErrs, dom.Domain+": "+res.Message)
			}
		}
	}
	s.audit(c, "ssl.certificate_reapplied", "ssl_certificate", cert.ID, map[string]any{"domain": cert.Domain})
	s.publish(c, "ssl", "ssl.updated", map[string]any{"certificate_id": cert.ID, "domain": cert.Domain})
	if len(errs) > 0 {
		s.agentErr(c, errors.New(strings.Join(errs, "; ")))
		return
	}
	verified := liveVerified > 0 && len(liveErrs) == 0
	note := "Configuration pushed. Caddy requests or renews automatic certificates on demand; certificate status is refreshed from the node."
	if verified {
		note = "Configuration pushed and the served certificate was verified live for the domain."
	} else if len(liveErrs) > 0 {
		note = "Configuration pushed. Live check: " + strings.Join(liveErrs, "; ")
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "note": note, "verified": verified})
}

// ---------------------------------------------------------------------------
// Per-node proxy configs & networking overview
// ---------------------------------------------------------------------------

// POST /api/v1/ssl/certificates/:id/verify — performs a live verified TLS
// handshake against every domain that uses this certificate and persists the
// outcome on both the domain and the certificate record.
func (s *Server) handleVerifyCertificate(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	cert, err := s.st.SSLCertificateByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "certificate")
		return
	}
	all, err := s.st.ListDomains(ctx, "", "", "")
	if err != nil {
		s.internal(c, err)
		return
	}
	results := []gin.H{}
	var failures []string
	attached := 0
	for i := range all {
		d := all[i]
		if d.CertificateID == nil || *d.CertificateID != cert.ID {
			continue
		}
		attached++
		res := s.o.VerifyDomainCertificate(ctx, &d.Domain)
		if err := s.o.ApplyCertificateVerification(ctx, &d.Domain, res); err != nil {
			s.internal(c, err)
			return
		}
		if !res.Verified && res.Message != "" {
			failures = append(failures, d.Domain.Domain+": "+res.Message)
		}
		results = append(results, gin.H{"domain_id": d.ID, "domain": d.Domain.Domain, "certificate_verification": res})
	}
	if attached == 0 {
		s.badRequest(c, "This certificate is not attached to any domain yet. Assign it to a domain first.")
		return
	}
	verified := len(failures) == 0
	msg := "Served certificate verified live on port 443."
	if !verified {
		msg = strings.Join(failures, " | ")
	}
	s.audit(c, "ssl.certificate_verified", "ssl_certificate", cert.ID, map[string]any{"domain": cert.Domain, "verified": verified})
	s.publish(c, "ssl", "ssl.updated", map[string]any{"certificate_id": cert.ID})
	c.JSON(http.StatusOK, gin.H{"ok": true, "verified": verified, "message": msg, "results": results})
}

// GET /api/v1/proxy/configs
func (s *Server) handleListProxyConfigs(c *gin.Context) {
	rows, err := s.st.Pool.Query(c.Request.Context(), `
		SELECT p.node_id, p.checksum, p.status, p.last_error, p.applied_at, p.updated_at, n.name
		FROM proxy_configs p JOIN nodes n ON n.id = p.node_id WHERE n.deleted_at IS NULL ORDER BY n.name`)
	if err != nil {
		s.internal(c, err)
		return
	}
	defer rows.Close()
	out := []gin.H{}
	for rows.Next() {
		var nodeID, checksum, status, nodeName string
		var lastError *string
		var appliedAt, updatedAt *time.Time
		if rows.Scan(&nodeID, &checksum, &status, &lastError, &appliedAt, &updatedAt, &nodeName) == nil {
			out = append(out, gin.H{"node_id": nodeID, "node_name": nodeName, "checksum": checksum, "status": status, "last_error": lastError, "applied_at": appliedAt, "updated_at": updatedAt})
		}
	}
	c.JSON(http.StatusOK, gin.H{"configs": out})
}

// GET /api/v1/proxy/nodes/:nodeId/config
func (s *Server) handleGetProxyConfig(c *gin.Context) {
	ctx := c.Request.Context()
	node, err := s.st.NodeByID(ctx, c.Param("nodeId"))
	if err != nil {
		s.storeErr(c, err, "node")
		return
	}
	cfg, _ := s.st.ProxyConfigByNode(ctx, node.ID)
	resp := gin.H{"node_id": node.ID, "node_name": node.Name, "connected": s.gw.IsConnected(node.ID)}
	if cfg != nil {
		resp["config"] = json.RawMessage(cfg.Config)
		resp["checksum"] = cfg.Checksum
		resp["status"] = cfg.Status
		resp["last_error"] = cfg.LastError
		resp["applied_at"] = cfg.AppliedAt
		resp["updated_at"] = cfg.UpdatedAt
	} else {
		resp["config"] = json.RawMessage(`{}`)
		resp["status"] = "pending"
	}
	if s.gw.IsConnected(node.ID) {
		if raw, perr := s.o.CallAgentDirect(ctx, node.ID, protocol.MProxyStatus, nil, 15*time.Second); perr == nil {
			resp["live"] = json.RawMessage(raw)
		}
	}
	c.JSON(http.StatusOK, resp)
}

// POST /api/v1/proxy/nodes/:nodeId/apply
func (s *Server) handleApplyProxyConfig(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	node, err := s.st.NodeByID(ctx, c.Param("nodeId"))
	if err != nil {
		s.storeErr(c, err, "node")
		return
	}
	p := principal(c)
	if err := s.o.SyncNodeProxy(ctx, node.ID, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "proxy.applied", "node", node.ID, nil)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GET /api/v1/networking — networking overview across nodes.
func (s *Server) handleNetworkingOverview(c *gin.Context) {
	ctx := c.Request.Context()
	nodes, err := s.st.ListNodes(ctx)
	if err != nil {
		s.internal(c, err)
		return
	}
	out := make([]gin.H, 0, len(nodes))
	for _, n := range nodes {
		var domains, dbsInternal, dbsExternal, containers int
		_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM domains WHERE node_id = $1`, n.ID).Scan(&domains)
		_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE NOT external_access), count(*) FILTER (WHERE external_access) FROM databases WHERE node_id = $1 AND deleted_at IS NULL`, n.ID).Scan(&dbsInternal, &dbsExternal)
		_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM containers WHERE node_id = $1`, n.ID).Scan(&containers)
		proxyCfg, _ := s.st.ProxyConfigByNode(ctx, n.ID)
		proxyStatus := "none"
		if proxyCfg != nil {
			proxyStatus = proxyCfg.Status
		}
		caddy := "unknown"
		if n.CaddyStatus != nil {
			caddy = *n.CaddyStatus
		}
		out = append(out, gin.H{
			"id": n.ID, "name": n.Name, "public_ip": n.PublicIP, "private_ip": n.PrivateIP, "location": n.Location,
			"status": n.Status, "connected": s.gw.IsConnected(n.ID), "networks": []string{"lowkey-net (bridge)", "loopback upstream publishing"},
			"domain_count": domains, "databases_internal": dbsInternal, "databases_external": dbsExternal, "container_count": containers,
			"proxy_status": proxyStatus, "caddy_status": caddy,
		})
	}
	c.JSON(http.StatusOK, gin.H{"nodes": out})
}
