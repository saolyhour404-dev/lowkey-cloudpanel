package gateway

import (
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/config"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
)

func newCertTestGateway(t *testing.T) *Gateway {
	t.Helper()
	dir := t.TempDir()
	ca, err := crypto.LoadOrCreateCA(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateCA: %v", err)
	}
	cfg := &config.Config{
		ConfigDir:        dir,
		GatewayHost:      "old.example.com",
		GatewayIPs:       []string{"127.0.0.1"},
		GatewayAddr:      ":8443",
		GatewayPublicURL: "wss://old.example.com:8443/agent/v1/connect",
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	g := New(cfg, nil, ca, nil, log)
	// Issue the initial certificate the same way Start does.
	cert, err := ca.EnsureGatewayCert(dir, []string{"old.example.com", "localhost"}, cfg.GatewayIPs)
	if err != nil {
		t.Fatalf("initial EnsureGatewayCert: %v", err)
	}
	if cert.Leaf == nil {
		cert.Leaf, _ = x509.ParseCertificate(cert.Certificate[0])
	}
	g.tlsCert = cert
	return g
}

func TestEnsureHostDNS(t *testing.T) {
	g := newCertTestGateway(t)
	firstSerial := g.tlsCert.Leaf.SerialNumber

	// A new web domain extends the certificate and keeps the old names.
	if !g.EnsureHost("panel.newdomain.dev") {
		t.Fatal("EnsureHost(panel.newdomain.dev) = false")
	}
	leaf := g.tlsCert.Leaf
	if leaf == nil {
		t.Fatal("certificate leaf was not updated")
	}
	for _, want := range []string{"panel.newdomain.dev", "old.example.com", "localhost"} {
		if !slices.Contains(leaf.DNSNames, want) {
			t.Errorf("re-issued certificate SANs %v missing %q", leaf.DNSNames, want)
		}
	}
	if !slices.ContainsFunc(leaf.IPAddresses, func(ip net.IP) bool { return ip.String() == "127.0.0.1" }) {
		t.Errorf("re-issued certificate lost the 127.0.0.1 IP SAN: %v", leaf.IPAddresses)
	}
	// The certificate must be usable for TLS (private key matches cert).
	gwTLS, err := g.currentCertificate(nil)
	if err != nil || gwTLS == nil || len(gwTLS.Certificate) == 0 {
		t.Fatalf("currentCertificate failed: %v", err)
	}
	if err := leaf.CheckSignatureFrom(g.ca.Cert); err != nil {
		t.Fatalf("re-issued gateway certificate is not signed by the CA: %v", err)
	}

	// Asking again for a covered host must not re-issue (serial unchanged).
	serialAfterFirst := leaf.SerialNumber
	if !g.EnsureHost("PANEL.NEWDOMAIN.DEV.") {
		t.Fatal("EnsureHost on an already-covered host returned false")
	}
	if g.tlsCert.Leaf.SerialNumber.Cmp(serialAfterFirst) != 0 {
		t.Error("certificate was re-issued even though the host was already covered")
	}

	// A second new domain accumulates instead of replacing the previous one.
	if !g.EnsureHost("second.example.net") {
		t.Fatal("EnsureHost(second.example.net) = false")
	}
	for _, want := range []string{"panel.newdomain.dev", "second.example.net", "old.example.com"} {
		if !slices.Contains(g.tlsCert.Leaf.DNSNames, want) {
			t.Errorf("certificate SANs %v missing %q after second re-issue", g.tlsCert.Leaf.DNSNames, want)
		}
	}
	if g.tlsCert.Leaf.SerialNumber.Cmp(firstSerial) == 0 {
		t.Error("expected a new certificate serial after re-issuance")
	}

	// localhost is always covered by the initial certificate.
	if !g.EnsureHost("localhost") {
		t.Error("EnsureHost(localhost) = false")
	}
}

func TestEnsureHostIP(t *testing.T) {
	g := newCertTestGateway(t)
	// 127.0.0.1 is part of GatewayIPs and already covered.
	if !g.EnsureHost("127.0.0.1") {
		t.Fatal("EnsureHost(127.0.0.1) = false")
	}
	serialBefore := g.tlsCert.Leaf.SerialNumber
	if g.tlsCert.Leaf.SerialNumber.Cmp(serialBefore) != 0 {
		t.Fatal("unexpected serial change")
	}
	if !g.EnsureHost("203.0.113.9") {
		t.Fatal("EnsureHost(203.0.113.9) = false")
	}
	foundNew, foundOld := false, false
	for _, ip := range g.tlsCert.Leaf.IPAddresses {
		if ip.String() == "203.0.113.9" {
			foundNew = true
		}
		if ip.String() == "127.0.0.1" {
			foundOld = true
		}
	}
	if !foundNew {
		t.Errorf("IP SAN 203.0.113.9 missing from %v", g.tlsCert.Leaf.IPAddresses)
	}
	if !foundOld {
		t.Errorf("previous IP SAN 127.0.0.1 was lost from %v", g.tlsCert.Leaf.IPAddresses)
	}
}

func TestEnsureHostRejectsInvalid(t *testing.T) {
	g := newCertTestGateway(t)
	before := g.tlsCert.Leaf.SerialNumber
	for _, bad := range []string{"", "  ", "bad host", "exa_mple.com", "host/path", "host;rm -rf /", "*.example.com", "-bad.example.com", "a..b", strings.Repeat("a", 260)} {
		if g.EnsureHost(bad) {
			t.Errorf("EnsureHost(%q) = true, want false", bad)
		}
	}
	if g.tlsCert.Leaf.SerialNumber.Cmp(before) != 0 {
		t.Error("invalid host changed the gateway certificate")
	}
	// A gateway without CA/config must fail gracefully.
	empty := New(&config.Config{}, nil, nil, nil, nil)
	if empty.EnsureHost("panel.example.com") {
		t.Error("EnsureHost succeeded without a CA")
	}
}
