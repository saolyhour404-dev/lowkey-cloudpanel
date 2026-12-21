package orchestrator

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// CertificateVerification is the outcome of a live TLS handshake against a
// domain's HTTPS endpoint (port 443).
type CertificateVerification struct {
	Status        string     `json:"status"` // verified | error | skipped
	Verified      bool       `json:"verified"`
	Issuer        string     `json:"issuer,omitempty"`
	Subject       string     `json:"subject,omitempty"`
	NotBefore     *time.Time `json:"not_before,omitempty"`
	NotAfter      *time.Time `json:"not_after,omitempty"`
	DaysRemaining *int       `json:"days_remaining,omitempty"`
	Serial        string     `json:"serial,omitempty"`
	Fingerprint   string     `json:"fingerprint_sha256,omitempty"`
	Address       string     `json:"address,omitempty"`
	Message       string     `json:"message,omitempty"`
	CheckedAt     time.Time  `json:"checked_at"`
}

// VerifyAndApplyDomain runs both real verification checks for a domain and
// persists their results:
//   - DNS: resolves A/AAAA/CNAME/TXT records and compares them with the node IP.
//   - Certificate: performs a live TLS handshake to <domain>:443, validates the
//     chain and hostname against the system trust store, and (for imported
//     certificates) confirms the node is serving the imported certificate.
func (o *Orchestrator) VerifyAndApplyDomain(ctx context.Context, dom *store.Domain) (DNSVerification, CertificateVerification) {
	dnsRes := o.VerifyDomainDNS(ctx, dom)
	if err := o.ApplyDNSVerification(ctx, dom, dnsRes); err != nil && o.log != nil {
		o.log.Warn("persist dns verification", "domain", dom.Domain, "error", err)
	}
	certRes := o.VerifyDomainCertificate(ctx, dom)
	if err := o.ApplyCertificateVerification(ctx, dom, certRes); err != nil && o.log != nil {
		o.log.Warn("persist certificate verification", "domain", dom.Domain, "error", err)
	}
	return dnsRes, certRes
}

// VerifyDomainCertificate checks the certificate actually served for a domain.
func (o *Orchestrator) VerifyDomainCertificate(ctx context.Context, dom *store.Domain) CertificateVerification {
	res := CertificateVerification{Status: "skipped", CheckedAt: time.Now().UTC()}
	name := strings.ToLower(strings.TrimSpace(dom.Domain))
	if dom.SSLMode == "none" {
		res.Message = "HTTPS is disabled for this domain (SSL mode none)."
		return res
	}
	if strings.HasPrefix(name, "*.") || strings.Contains(name, "*") {
		res.Message = "Wildcard domains cannot be checked directly; open a concrete subdomain covered by the certificate to verify it."
		return res
	}
	if dom.NodeID == nil {
		res.Message = "Domain is not assigned to a node yet; assign an application deployed on a node or pick a node explicitly."
		return res
	}

	// Resolve the domain. Only connect to addresses that pass the SSRF guard,
	// plus the domain's own assigned node addresses (so private test setups with
	// DNS pointing at the node still verify).
	rctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(rctx, name)
	if err != nil || len(addrs) == 0 {
		res.Status = "error"
		res.Message = "Domain does not resolve in DNS yet."
		return res
	}
	var nodeIPs []string
	if dom.NodeID != nil {
		if n, nerr := o.st.NodeByID(ctx, *dom.NodeID); nerr == nil {
			if n.PublicIP != "" {
				nodeIPs = append(nodeIPs, n.PublicIP)
			}
			if n.PrivateIP != nil && *n.PrivateIP != "" {
				nodeIPs = append(nodeIPs, *n.PrivateIP)
			}
		}
	}
	var allowed []net.IP
	for _, a := range addrs {
		if !IsBlockedIP(a.IP) || ipInList(a.IP, nodeIPs) {
			allowed = append(allowed, a.IP)
		}
	}
	if len(allowed) == 0 {
		res.Message = "Domain resolves only to private, loopback or reserved addresses; live certificate verification is skipped for security."
		return res
	}

	// Custom mode: load the imported certificate so the served certificate can
	// be compared with it.
	var expectedLeaf *x509.Certificate
	if dom.SSLMode == "custom" && dom.CertificateID != nil {
		if cert, cerr := o.st.SSLCertificateByID(ctx, *dom.CertificateID); cerr == nil && cert.CertPEM != nil {
			if leaf, perr := crypto.ParseCertificate([]byte(*cert.CertPEM)); perr == nil {
				expectedLeaf = leaf
			}
		}
	}
	return verifyTLSAt(ctx, name, allowed, "443", expectedLeaf, nil)
}

func ipInList(ip net.IP, list []string) bool {
	for _, raw := range list {
		if other := net.ParseIP(strings.TrimSpace(raw)); other != nil && other.Equal(ip) {
			return true
		}
	}
	return false
}

func issuerName(leaf *x509.Certificate) string {
	if cn := strings.TrimSpace(leaf.Issuer.CommonName); cn != "" {
		return cn
	}
	if len(leaf.Issuer.Organization) > 0 {
		return leaf.Issuer.Organization[0]
	}
	return "unknown"
}

// verifyTLSAt performs a verified TLS handshake with each candidate IP in turn
// (SNI = host, certificate chain + hostname verified against roots or the system
// trust store). expectedLeaf, when non-nil, requires the server to present that
// exact certificate (used for imported custom certificates).
func verifyTLSAt(ctx context.Context, host string, ips []net.IP, port string, expectedLeaf *x509.Certificate, roots *x509.CertPool) CertificateVerification {
	res := CertificateVerification{Status: "error", CheckedAt: time.Now().UTC()}
	var lastErr error
	for _, ip := range ips {
		addr := net.JoinHostPort(ip.String(), port)
		dctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		dialer := &tls.Dialer{
			NetDialer: &net.Dialer{Timeout: 6 * time.Second},
			Config: &tls.Config{
				ServerName: host,
				MinVersion: tls.VersionTLS12,
				RootCAs:    roots,
			},
		}
		conn, err := dialer.DialContext(dctx, "tcp", addr)
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		tlsConn, ok := conn.(*tls.Conn)
		if !ok {
			_ = conn.Close()
			lastErr = errors.New("connection is not TLS")
			continue
		}
		state := tlsConn.ConnectionState()
		_ = conn.Close()
		if len(state.PeerCertificates) == 0 {
			lastErr = errors.New("server presented no certificate")
			continue
		}
		leaf := state.PeerCertificates[0]
		res.Address = addr
		res.Issuer = issuerName(leaf)
		res.Subject = leaf.Subject.CommonName
		nb, na := leaf.NotBefore.UTC(), leaf.NotAfter.UTC()
		res.NotBefore, res.NotAfter = &nb, &na
		days := int(time.Until(leaf.NotAfter).Hours() / 24)
		res.DaysRemaining = &days
		res.Serial = leaf.SerialNumber.Text(16)
		sum := sha256.Sum256(leaf.Raw)
		res.Fingerprint = hex.EncodeToString(sum[:])
		if expectedLeaf != nil && !bytes.Equal(leaf.Raw, expectedLeaf.Raw) {
			res.Status = "error"
			res.Verified = false
			res.Message = "The node is serving a different certificate than the imported one for this domain."
			return res
		}
		res.Status = "verified"
		res.Verified = true
		kind := "Certificate"
		if expectedLeaf != nil {
			kind = "Imported certificate"
		}
		if days < 0 {
			res.Message = fmt.Sprintf("%s is valid for %s (%s) but has expired.", kind, host, res.Issuer)
		} else {
			res.Message = fmt.Sprintf("%s is valid for %s, issued by %s, expires in %d day(s).", kind, host, res.Issuer, days)
		}
		return res
	}
	res.Status = "error"
	res.Verified = false
	res.Message = describeTLSError(host, port, lastErr)
	return res
}

func describeTLSError(host, port string, err error) string {
	if err == nil {
		return fmt.Sprintf("Could not connect to %s:%s.", host, port)
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "connection refused"):
		return fmt.Sprintf("Connection refused on %s:%s — is the reverse proxy running on the node and port %s open in its firewall?", host, port, port)
	case strings.Contains(lower, "i/o timeout"), strings.Contains(lower, "deadline exceeded"), strings.Contains(lower, "timeout"):
		return fmt.Sprintf("Connection to %s:%s timed out — check DNS, firewall rules and that the node is online.", host, port)
	case strings.Contains(lower, "no such host"):
		return fmt.Sprintf("Domain %s does not resolve in DNS.", host)
	case strings.Contains(lower, "certificate signed by unknown authority"):
		return fmt.Sprintf("TLS handshake failed for %s: the certificate is not trusted by a public CA yet (Caddy may still be obtaining it): %s", host, msg)
	case strings.Contains(lower, "certificate is valid for"), strings.Contains(lower, "certificate is not valid for"), strings.Contains(lower, "not valid for any names"):
		return fmt.Sprintf("TLS handshake failed for %s: the served certificate does not cover this hostname: %s", host, msg)
	case strings.Contains(lower, "certificate has expired"), strings.Contains(lower, "expired"):
		return fmt.Sprintf("TLS handshake failed for %s: the served certificate is expired: %s", host, msg)
	default:
		return fmt.Sprintf("TLS handshake failed for %s:%s: %s", host, port, msg)
	}
}

// ApplyCertificateVerification persists a certificate verification result on the
// domain and its linked certificate record.
func (o *Orchestrator) ApplyCertificateVerification(ctx context.Context, dom *store.Domain, res CertificateVerification) error {
	checked := res.CheckedAt
	if checked.IsZero() {
		checked = time.Now().UTC()
	}
	dom.CertVerified = res.Verified
	dom.CertCheckedAt = &checked
	if res.Issuer != "" {
		issuer := res.Issuer
		dom.CertIssuer = &issuer
	} else {
		dom.CertIssuer = nil
	}
	if err := o.st.SetDomainCertCheck(ctx, dom.ID, res.Verified, res.Issuer); err != nil {
		return err
	}
	if dom.CertificateID != nil && res.Status != "skipped" {
		msg := ""
		if !res.Verified {
			msg = res.Message
		}
		var nb, na *time.Time
		if res.Verified {
			nb, na = res.NotBefore, res.NotAfter
		}
		if err := o.st.RecordCertificateLiveCheck(ctx, *dom.CertificateID, res.Verified, res.Issuer, nb, na, msg); err != nil {
			return err
		}
	}
	if res.Verified {
		_ = o.st.SetDomainStatus(ctx, dom.ID, "active", nil)
	}
	return nil
}

// VerifyDomainsScheduled refreshes DNS and live certificate status for all
// configured domains. DNS is re-checked when not yet verified or older than five
// minutes; certificates are checked live over TLS on every run. Domains are
// verified concurrently (bounded) so a single slow/unreachable domain does not
// delay the rest.
func (o *Orchestrator) VerifyDomainsScheduled(ctx context.Context) {
	domains, err := o.st.ListDomains(ctx, "", "", "")
	if err != nil {
		if o.log != nil {
			o.log.Warn("list domains for scheduled verification", "error", err)
		}
		return
	}
	const workers = 4
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i := range domains {
		d := domains[i]
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(d store.DomainWithMeta) {
			defer wg.Done()
			defer func() { <-sem }()
			dctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			if d.DNSStatus != "verified" || d.DNSCheckedAt == nil || time.Since(*d.DNSCheckedAt) > 5*time.Minute {
				dnsRes := o.VerifyDomainDNS(dctx, &d.Domain)
				if err := o.ApplyDNSVerification(dctx, &d.Domain, dnsRes); err != nil && o.log != nil {
					o.log.Warn("scheduled dns verification failed", "domain", d.Domain.Domain, "error", err)
				}
			}
			if d.SSLMode != "none" && !strings.HasPrefix(d.Domain.Domain, "*.") {
				certRes := o.VerifyDomainCertificate(dctx, &d.Domain)
				if err := o.ApplyCertificateVerification(dctx, &d.Domain, certRes); err != nil && o.log != nil {
					o.log.Warn("scheduled certificate verification failed", "domain", d.Domain.Domain, "error", err)
				}
			}
		}(d)
	}
	wg.Wait()
}

// DefaultAccessURL builds the direct access URL for an application's first
// replica published on the node's public IP with a random host port.
func DefaultAccessURL(publicIP string, port int) string {
	host := strings.TrimSpace(publicIP)
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	return "http://" + net.JoinHostPort(host, fmt.Sprintf("%d", port))
}
