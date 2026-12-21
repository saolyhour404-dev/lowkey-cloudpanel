package orchestrator

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

func TestDefaultAccessURL(t *testing.T) {
	cases := []struct {
		ip   string
		port int
		want string
	}{
		{"167.104.169.121", 32768, "http://167.104.169.121:32768"},
		{" 203.0.113.10 ", 49152, "http://203.0.113.10:49152"},
		{"2001:db8::1", 32123, "http://[2001:db8::1]:32123"},
		{"[2001:db8::1]", 32123, "http://[2001:db8::1]:32123"},
	}
	for _, tc := range cases {
		if got := DefaultAccessURL(tc.ip, tc.port); got != tc.want {
			t.Errorf("DefaultAccessURL(%q, %d) = %q, want %q", tc.ip, tc.port, got, tc.want)
		}
	}
}

func TestVerifyDomainCertificateSkippedCases(t *testing.T) {
	o := &Orchestrator{}
	cases := []struct {
		name     string
		dom      store.Domain
		contains string
	}{
		{"ssl none", store.Domain{Domain: "app.example.test", SSLMode: "none"}, "HTTPS is disabled"},
		{"wildcard", store.Domain{Domain: "*.example.test", SSLMode: "custom"}, "Wildcard domains"},
		{"no node", store.Domain{Domain: "app.example.test", SSLMode: "auto"}, "not assigned to a node"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := o.VerifyDomainCertificate(context.Background(), &tc.dom)
			if res.Status != "skipped" || res.Verified {
				t.Fatalf("expected skipped/unverified, got status=%q verified=%v", res.Status, res.Verified)
			}
			if !strings.Contains(res.Message, tc.contains) {
				t.Fatalf("message %q does not contain %q", res.Message, tc.contains)
			}
			if res.CheckedAt.IsZero() {
				t.Fatal("CheckedAt was not set")
			}
		})
	}
}

func TestVerifyDomainDNSWildcardPending(t *testing.T) {
	o := &Orchestrator{}
	dom := store.Domain{Domain: "*.example.test", SSLMode: "custom"}
	res := o.VerifyDomainDNS(context.Background(), &dom)
	if res.Status != "pending" {
		t.Fatalf("status = %q, want pending", res.Status)
	}
	if !strings.Contains(res.Message, "wildcard") {
		t.Fatalf("unexpected message %q", res.Message)
	}
}

// makeTestLeaf creates a CA and a leaf certificate for the given names, returning
// the TLS keypair, the parsed leaf and a root pool trusting the CA.
func makeTestLeaf(t *testing.T, leafCN string, dnsNames []string) (tls.Certificate, *x509.Certificate, *x509.CertPool) {
	t.Helper()
	now := time.Now()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Root CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: leafCN},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leafCert, err := x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKeyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafKeyDER})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(caCert)
	return pair, leafCert, roots
}

// startTLSServer runs a TLS listener on 127.0.0.1 presenting cert and returns
// the port to dial.
func startTLSServer(t *testing.T, cert tls.Certificate) string {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				if tc, ok := conn.(*tls.Conn); ok {
					_ = tc.Handshake()
				}
			}(c)
		}
	}()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

func TestVerifyTLSAtVerified(t *testing.T) {
	cert, leaf, roots := makeTestLeaf(t, "app.example.test", []string{"app.example.test"})
	port := startTLSServer(t, cert)
	res := verifyTLSAt(context.Background(), "app.example.test", []net.IP{net.ParseIP("127.0.0.1")}, port, nil, roots)
	if res.Status != "verified" || !res.Verified {
		t.Fatalf("expected verified, got status=%q verified=%v message=%q", res.Status, res.Verified, res.Message)
	}
	if res.Issuer != "Test Root CA" {
		t.Errorf("issuer = %q, want Test Root CA", res.Issuer)
	}
	if res.Subject != "app.example.test" {
		t.Errorf("subject = %q, want app.example.test", res.Subject)
	}
	if res.DaysRemaining == nil || *res.DaysRemaining < 1 {
		t.Errorf("days_remaining = %v, want >= 1", res.DaysRemaining)
	}
	sum := sha256.Sum256(leaf.Raw)
	if res.Fingerprint != hex.EncodeToString(sum[:]) {
		t.Errorf("fingerprint = %q, want %q", res.Fingerprint, hex.EncodeToString(sum[:]))
	}
	if !res.NotAfter.Equal(leaf.NotAfter.UTC()) {
		t.Errorf("not_after = %v, want %v", res.NotAfter, leaf.NotAfter.UTC())
	}
	if res.Address != "127.0.0.1:"+port {
		t.Errorf("address = %q", res.Address)
	}
	if !strings.Contains(res.Message, "valid for app.example.test") {
		t.Errorf("unexpected message %q", res.Message)
	}
}

func TestVerifyTLSAtHostnameMismatch(t *testing.T) {
	cert, _, roots := makeTestLeaf(t, "other.example.test", []string{"other.example.test"})
	port := startTLSServer(t, cert)
	res := verifyTLSAt(context.Background(), "app.example.test", []net.IP{net.ParseIP("127.0.0.1")}, port, nil, roots)
	if res.Verified || res.Status != "error" {
		t.Fatalf("expected error, got status=%q verified=%v", res.Status, res.Verified)
	}
	if !strings.Contains(res.Message, "does not cover this hostname") {
		t.Errorf("unexpected message %q", res.Message)
	}
}

func TestVerifyTLSAtImportedCertMismatch(t *testing.T) {
	served, _, roots := makeTestLeaf(t, "app.example.test", []string{"app.example.test"})
	// A different (but valid for the same hostname) certificate than the one served.
	_, importedLeaf, _ := makeTestLeaf(t, "app.example.test", []string{"app.example.test"})
	port := startTLSServer(t, served)
	res := verifyTLSAt(context.Background(), "app.example.test", []net.IP{net.ParseIP("127.0.0.1")}, port, importedLeaf, roots)
	if res.Verified || res.Status != "error" {
		t.Fatalf("expected mismatch error, got status=%q verified=%v", res.Status, res.Verified)
	}
	if !strings.Contains(res.Message, "different certificate than the imported one") {
		t.Errorf("unexpected message %q", res.Message)
	}
}

func TestVerifyTLSAtImportedCertMatch(t *testing.T) {
	served, leaf, roots := makeTestLeaf(t, "app.example.test", []string{"app.example.test"})
	port := startTLSServer(t, served)
	res := verifyTLSAt(context.Background(), "app.example.test", []net.IP{net.ParseIP("127.0.0.1")}, port, leaf, roots)
	if !res.Verified || res.Status != "verified" {
		t.Fatalf("expected verified, got status=%q verified=%v message=%q", res.Status, res.Verified, res.Message)
	}
	if !strings.Contains(res.Message, "Imported certificate is valid") {
		t.Errorf("unexpected message %q", res.Message)
	}
}

func TestVerifyTLSAtConnectionFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res := verifyTLSAt(ctx, "app.example.test", []net.IP{net.ParseIP("127.0.0.1")}, port, nil, nil)
	if res.Verified || res.Status != "error" {
		t.Fatalf("expected error, got status=%q verified=%v", res.Status, res.Verified)
	}
	if !strings.Contains(res.Message, "app.example.test") {
		t.Errorf("error message should mention the host: %q", res.Message)
	}
}
