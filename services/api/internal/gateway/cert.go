package gateway

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"regexp"
	"sort"
	"strings"
	"time"
)

var gatewayDNSLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// validGatewayHostname accepts plain DNS names (letters, digits, hyphens and
// dots; no wildcards, ports, paths or underscores).
func validGatewayHostname(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !gatewayDNSLabelRe.MatchString(label) {
			return false
		}
	}
	return true
}

// currentCertificate returns the gateway's active server certificate. It is
// wired as tls.Config.GetCertificate so a certificate re-issued by EnsureHost
// is used by subsequent TLS handshakes immediately.
func (g *Gateway) currentCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	g.gwMu.Lock()
	defer g.gwMu.Unlock()
	cert := g.tlsCert
	return &cert, nil
}

// gatewayCertNames computes the DNS names and IP addresses the gateway's TLS
// certificate must cover. GatewayHost may itself be an IP literal (IP-only
// installs without a domain such as http://203.0.113.10), in which case it
// belongs in the IP SANs - a certificate that only carries DNS:localhost can
// never be verified by agents dialling wss://<ip>:8443.
func gatewayCertNames(host string, configuredIPs []string) (dnsNames []string, ips []string) {
	dnsSet := map[string]bool{"localhost": true}
	ipSet := map[string]bool{}
	for _, raw := range configuredIPs {
		if ip := net.ParseIP(strings.TrimSpace(raw)); ip != nil {
			ipSet[ip.String()] = true
		}
	}
	host = strings.ToLower(strings.TrimSpace(host))
	if host != "" {
		if ip := net.ParseIP(host); ip != nil {
			ipSet[ip.String()] = true
		} else if validGatewayHostname(host) {
			dnsSet[host] = true
		}
	}
	for name := range dnsSet {
		dnsNames = append(dnsNames, name)
	}
	for addr := range ipSet {
		ips = append(ips, addr)
	}
	sort.Strings(dnsNames)
	sort.Strings(ips)
	return dnsNames, ips
}

// EnsureHost makes sure the gateway's TLS certificate covers host (a DNS name
// or IP literal), re-issuing it when necessary while preserving every name and
// address that was already covered. It lets agents be pointed at the current
// panel web domain (the host the enrollment request arrived on) even if
// LOWKEY_PUBLIC_URL / LOWKEY_AGENT_GATEWAY_HOST still carry an older domain.
// Returns false for an invalid host or when the certificate cannot be issued.
func (g *Gateway) EnsureHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = strings.Trim(host, "[]")
	}
	if host == "" {
		return false
	}
	ip := net.ParseIP(host)
	isIP := ip != nil
	if !isIP && !validGatewayHostname(host) {
		return false
	}

	g.gwMu.Lock()
	defer g.gwMu.Unlock()
	if g.ca == nil || g.cfg == nil {
		return false
	}
	if g.tlsCert.Leaf == nil && len(g.tlsCert.Certificate) > 0 {
		if leaf, err := x509.ParseCertificate(g.tlsCert.Certificate[0]); err == nil {
			g.tlsCert.Leaf = leaf
		}
	}
	leaf := g.tlsCert.Leaf
	if leaf != nil && time.Until(leaf.NotAfter) > 30*24*time.Hour {
		if isIP {
			for _, addr := range leaf.IPAddresses {
				if addr.String() == ip.String() {
					return true
				}
			}
		} else {
			for _, name := range leaf.DNSNames {
				if strings.EqualFold(name, host) {
					return true
				}
			}
		}
	}

	// Re-issue with every previously covered name/IP plus the new host.
	dnsSet := map[string]bool{"localhost": true}
	if g.cfg.GatewayHost != "" && net.ParseIP(g.cfg.GatewayHost) == nil {
		dnsSet[strings.ToLower(g.cfg.GatewayHost)] = true
	}
	ipSet := map[string]bool{}
	for _, raw := range g.cfg.GatewayIPs {
		if parsed := net.ParseIP(strings.TrimSpace(raw)); parsed != nil {
			ipSet[parsed.String()] = true
		}
	}
	if leaf != nil {
		for _, name := range leaf.DNSNames {
			if name != "" {
				dnsSet[strings.ToLower(name)] = true
			}
		}
		for _, addr := range leaf.IPAddresses {
			ipSet[addr.String()] = true
		}
	}
	if isIP {
		ipSet[ip.String()] = true
	} else {
		dnsSet[host] = true
	}

	dnsNames := make([]string, 0, len(dnsSet))
	for name := range dnsSet {
		dnsNames = append(dnsNames, name)
	}
	sort.Strings(dnsNames)
	ips := make([]string, 0, len(ipSet))
	for addr := range ipSet {
		ips = append(ips, addr)
	}
	sort.Strings(ips)

	cert, err := g.ca.EnsureGatewayCert(g.cfg.ConfigDir, dnsNames, ips)
	if err != nil {
		if g.log != nil {
			g.log.Warn("gateway certificate re-issue failed", "host", host, "error", err)
		}
		return false
	}
	if cert.Leaf == nil && len(cert.Certificate) > 0 {
		if parsed, perr := x509.ParseCertificate(cert.Certificate[0]); perr == nil {
			cert.Leaf = parsed
		}
	}
	g.tlsCert = cert
	if g.log != nil {
		g.log.Info("gateway certificate updated to cover host", "host", host, "dns_names", dnsNames, "ips", ips)
	}
	return true
}
