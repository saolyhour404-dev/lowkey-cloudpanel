// Package enroll performs the one-time node enrollment: it generates the node's
// private key and CSR locally and exchanges the short-lived enrollment code for a
// certificate signed by the platform CA. The private key never leaves the node.
package enroll

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/config"
)

// Options configures enrollment.
type Options struct {
	ControlPlaneURL string
	EnrollCode      string
	ConfigPath      string
	ConfigDir       string
	DataDir         string
	BackupDir       string
	BuildsDir       string
	AgentPort       int
	ListenAddr      string
	CaddyImage      string
	AgentVersion    string
	InsecureTLS     bool // only for local testing against self-signed endpoints
}

// NormalizeURL validates and normalizes the control plane URL.
func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if !strings.HasPrefix(raw, "https://") && !strings.HasPrefix(raw, "http://") {
		return "", errors.New("control plane URL must start with https:// (or http:// for local testing)")
	}
	if len(raw) > 300 {
		return "", errors.New("control plane URL is too long")
	}
	return raw, nil
}

func osInfo() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
		}
	}
	return runtime.GOOS
}

// Run executes enrollment and writes the agent credentials + config.
func Run(ctx context.Context, opts Options) (nodeID string, err error) {
	base, err := NormalizeURL(opts.ControlPlaneURL)
	if err != nil {
		return "", err
	}
	code := strings.TrimSpace(opts.EnrollCode)
	if code == "" {
		return "", errors.New("enrollment code is required")
	}
	hostname, _ := os.Hostname()

	// Generate node key + CSR locally.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: hostname, Organization: []string{"L0wkey Worker Node"}},
	}, key)
	if err != nil {
		return "", err
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	reqBody := protocol.EnrollRequest{
		Token: code, CSRPEM: string(csrPEM), Hostname: hostname, OSInfo: osInfo(), Arch: runtime.GOARCH, AgentVersion: opts.AgentVersion,
	}
	payload, _ := json.Marshal(reqBody)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/agent/enroll", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "lowkey-agent/"+opts.AgentVersion)

	transport := http.DefaultTransport.(*http.Transport).Clone()
	if opts.InsecureTLS {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit dev/test flag
	}
	client := &http.Client{Timeout: 30 * time.Second, Transport: transport}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("contact control plane: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("enrollment rejected (HTTP %d): %s", resp.StatusCode, extractError(body))
	}
	var out protocol.EnrollResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return "", errors.New("invalid enrollment response from control plane")
	}
	if out.NodeID == "" || out.CertificatePEM == "" || out.CAPEM == "" || out.GatewayURL == "" {
		return "", errors.New("incomplete enrollment response from control plane")
	}
	if _, err := tls.X509KeyPair([]byte(out.CertificatePEM), keyPEM); err != nil {
		return "", errors.New("control plane returned a certificate that does not match the generated key")
	}

	// Persist credentials with strict permissions.
	certDir := opts.ConfigDir
	if err := os.MkdirAll(certDir, 0o700); err != nil {
		return "", err
	}
	files := map[string]struct {
		data []byte
		mode os.FileMode
	}{
		"agent.key": {keyPEM, 0o600},
		"agent.crt": {[]byte(out.CertificatePEM), 0o644},
		"ca.crt":    {[]byte(out.CAPEM), 0o644},
	}
	for name, f := range files {
		if err := writeAtomic(certDir+"/"+name, f.data, f.mode); err != nil {
			return "", err
		}
	}

	cfgPath := opts.ConfigPath
	if cfgPath == "" {
		cfgPath = certDir + "/config.json"
	}
	cfg := &config.Config{
		NodeID: out.NodeID, GatewayURL: out.GatewayURL, ControlPlaneURL: base, AgentPort: opts.AgentPort,
		ListenAddr: opts.ListenAddr, DataDir: opts.DataDir, BackupDir: opts.BackupDir, BuildsDir: opts.BuildsDir,
		CertDir: certDir, CaddyImage: opts.CaddyImage,
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		return "", err
	}
	for _, dir := range []string{cfg.DataDir, cfg.BackupDir, cfg.BuildsDir} {
		if dir != "" {
			_ = os.MkdirAll(dir, 0o700)
		}
	}
	return out.NodeID, nil
}

// GenerateKeyAndCSR creates a fresh node key and CSR (used for certificate rotation).
func GenerateKeyAndCSR() (keyPEM, csrPEM []byte, err error) {
	hostname, _ := os.Hostname()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: hostname, Organization: []string{"L0wkey Worker Node"}},
	}, key)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	csrPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	return keyPEM, csrPEM, nil
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	_ = os.Chmod(tmp, perm)
	return os.Rename(tmp, path)
}

func extractError(body []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		return e.Error.Message
	}
	s := strings.TrimSpace(string(body))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
