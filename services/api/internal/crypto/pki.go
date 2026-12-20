package crypto

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// CA is the internal certificate authority used to issue gateway and node certificates.
type CA struct {
	Cert    *x509.Certificate
	CertPEM []byte
	Key     crypto.Signer
}

// LoadOrCreateCA loads the internal CA from dir/ca, generating it on first use.
func LoadOrCreateCA(configDir string) (*CA, error) {
	dir := filepath.Join(configDir, "ca")
	keyPath := filepath.Join(dir, "ca.key")
	certPath := filepath.Join(dir, "ca.crt")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if keyPEM, err := os.ReadFile(keyPath); err == nil {
		if certPEM, err := os.ReadFile(certPath); err == nil {
			key, err := parseECPrivateKey(keyPEM)
			if err != nil {
				return nil, fmt.Errorf("parse CA key: %w", err)
			}
			block, _ := pem.Decode(certPEM)
			if block == nil {
				return nil, errors.New("invalid CA certificate PEM")
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("parse CA certificate: %w", err)
			}
			return &CA{Cert: cert, CertPEM: certPEM, Key: key}, nil
		}
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "L0wkey Cloudpanel Internal CA", Organization: []string{"L0wkey Cloudpanel"}},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := writeFileAtomic(keyPath, keyPEM, 0o600); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(certPath, certPEM, 0o644); err != nil {
		return nil, err
	}
	return &CA{Cert: cert, CertPEM: certPEM, Key: key}, nil
}

func parseECPrivateKey(keyPEM []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("invalid key PEM")
	}
	if k, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	anyKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	ec, ok := anyKey.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an EC private key")
	}
	return ec, nil
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	for {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return nil, err
		}
		if n.Sign() > 0 {
			return n, nil
		}
	}
}

// ParseCSR parses and verifies a PEM-encoded certificate request.
func ParseCSR(csrPEM []byte) (*x509.CertificateRequest, error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil {
		return nil, errors.New("invalid CSR PEM")
	}
	if block.Type != "CERTIFICATE REQUEST" && block.Type != "NEW CERTIFICATE REQUEST" {
		return nil, errors.New("unexpected PEM block type for CSR")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse CSR: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, errors.New("CSR signature is invalid")
	}
	return csr, nil
}

// SignNodeCSR signs a node's CSR with CN=nodeID and ClientAuth usage.
// Any subject/SANs requested by the CSR are ignored.
func (ca *CA) SignNodeCSR(csrPEM []byte, nodeID string, ttl time.Duration, now time.Time) (certPEM, serialHex string, notAfter time.Time, err error) {
	csr, err := ParseCSR(csrPEM)
	if err != nil {
		return "", "", time.Time{}, err
	}
	serial, err := randomSerial()
	if err != nil {
		return "", "", time.Time{}, err
	}
	notAfter = now.Add(ttl).UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: nodeID, Organization: []string{"L0wkey Worker Nodes"}},
		NotBefore:             now.Add(-2 * time.Minute).UTC(),
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, csr.PublicKey, ca.Key)
	if err != nil {
		return "", "", time.Time{}, err
	}
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	return certPEM, SerialHex(serial), notAfter, nil
}

// SerialHex formats a certificate serial deterministically as lowercase hex.
func SerialHex(serial *big.Int) string {
	return hex.EncodeToString(serial.Bytes())
}

// ParseCertificate parses a PEM certificate.
func ParseCertificate(certPEM []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, errors.New("invalid certificate PEM")
	}
	return x509.ParseCertificate(block.Bytes)
}

// EnsureGatewayCert loads or issues the gateway server certificate.
func (ca *CA) EnsureGatewayCert(configDir string, hosts []string, ips []string) (tls.Certificate, error) {
	dir := filepath.Join(configDir, "ca")
	keyPath := filepath.Join(dir, "gateway.key")
	certPath := filepath.Join(dir, "gateway.crt")

	if keyPEM, err := os.ReadFile(keyPath); err == nil {
		if certPEM, err := os.ReadFile(certPath); err == nil {
			if parsed, err := ParseCertificate(certPEM); err == nil && time.Until(parsed.NotAfter) > 30*24*time.Hour && coversHosts(parsed, hosts, ips) {
				return tls.X509KeyPair(certPEM, keyPEM)
			}
		}
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := randomSerial()
	if err != nil {
		return tls.Certificate{}, err
	}
	var ipAddrs []net.IP
	for _, s := range ips {
		if ip := net.ParseIP(s); ip != nil {
			ipAddrs = append(ipAddrs, ip)
		}
	}
	cn := "l0wkey-gateway"
	if len(hosts) > 0 {
		cn = hosts[0]
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"L0wkey Control Plane"}},
		DNSNames:              hosts,
		IPAddresses:           ipAddrs,
		NotBefore:             now.Add(-2 * time.Minute),
		NotAfter:              now.AddDate(1, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, &key.PublicKey, ca.Key)
	if err != nil {
		return tls.Certificate{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := writeFileAtomic(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, err
	}
	if err := writeFileAtomic(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}

func coversHosts(cert *x509.Certificate, hosts, ips []string) bool {
	dns := map[string]bool{}
	for _, d := range cert.DNSNames {
		dns[d] = true
	}
	for _, h := range hosts {
		if !dns[h] {
			return false
		}
	}
	have := map[string]bool{}
	for _, ip := range cert.IPAddresses {
		have[ip.String()] = true
	}
	for _, s := range ips {
		if ip := net.ParseIP(s); ip != nil && !have[ip.String()] {
			return false
		}
	}
	return true
}

// writeFileAtomic writes data to path via a temp file + rename with permissions.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// WriteFileAtomic is exported for other packages that need atomic secret writes.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return writeFileAtomic(path, data, perm)
}

// VerifyEd25519 verifies a base64 signature over message with a base64 public key.
func VerifyEd25519(pubB64 string, message []byte, sigB64 string) bool {
	pub, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(pub), message, sig)
}

// VerifyCertSerialUnique is unused placeholder to keep imports tidy if extended.
var _ = base64.StdEncoding
