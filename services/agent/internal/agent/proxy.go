package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/dockerapi"
)

// caddyAdminAddr is deliberately not Caddy's default 127.0.0.1:2019: a host
// may already run a system Caddy (for example the control plane's own reverse
// proxy on a single-host install). The worker's lowkey-caddy container must
// never talk to - or overwrite the configuration of - that unrelated instance.
const (
	caddyAdminAddr = "127.0.0.1:20219"
	caddyAdmin     = "http://" + caddyAdminAddr
)

func (a *Agent) caddyDir(parts ...string) string {
	p := append([]string{a.cfg.DataDir, "caddy"}, parts...)
	return filepath.Join(p...)
}

func (a *Agent) caddyHTTP() *http.Client {
	return &http.Client{Timeout: 25 * time.Second}
}

// ensureCaddyContainer creates or starts the lowkey-caddy container (host network).
// A mutex serialises concurrent callers (initial sync, proxy.apply, metrics loop).
func (a *Agent) ensureCaddyContainer(ctx context.Context) error {
	if _, _, ok := a.hostCaddyPaths(); ok {
		return a.ensureHostCaddyReady(ctx)
	}
	a.caddyMu.Lock()
	defer a.caddyMu.Unlock()
	for _, d := range []string{a.caddyDir("data"), a.caddyDir("config"), a.caddyDir("certs")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	caddyfile := "{\n\tadmin " + caddyAdminAddr + "\n\tpersist_config off\n}\n"
	if err := os.WriteFile(a.caddyDir("Caddyfile"), []byte(caddyfile), 0o644); err != nil {
		return err
	}
	if info, err := a.docker.InspectContainer(ctx, caddyContainerName); err == nil {
		if info.State.Running {
			if werr := a.waitCaddyAdmin(ctx, 15*time.Second); werr == nil {
				return nil
			}
		} else if info.State.Status == "exited" || info.State.Status == "created" {
			if port, free := caddyHostPortsAvailable(); !free {
				a.removeCaddyContainer()
				return caddyPortsBusyError(port)
			}
			if serr := a.docker.StartContainer(ctx, caddyContainerName); serr == nil {
				if werr := a.waitCaddyAdmin(ctx, 15*time.Second); werr == nil {
					return nil
				}
			}
		}
		// Stale, unhealthy or unable to bind its ports: remove it so it does not
		// restart-loop, then recreate below.
		a.removeCaddyContainer()
	}
	if port, free := caddyHostPortsAvailable(); !free {
		return caddyPortsBusyError(port)
	}
	if !a.docker.ImageExists(ctx, a.cfg.CaddyImage) {
		if err := a.pullImage(ctx, a.cfg.CaddyImage, nil, nil); err != nil {
			return fmt.Errorf("pull caddy image: %w", err)
		}
	}
	cfg := dockerapi.ContainerConfig{
		Image:  a.cfg.CaddyImage,
		Cmd:    []string{"caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"},
		Labels: map[string]string{"lowkey.managed": "true", "lowkey.kind": "proxy"},
		HostConfig: dockerapi.HostConfig{
			NetworkMode:   "host",
			Binds:         []string{a.caddyDir("data") + ":/data", a.caddyDir("config") + ":/config", a.caddyDir("Caddyfile") + ":/etc/caddy/Caddyfile:ro"},
			Memory:        256 * 1024 * 1024,
			RestartPolicy: dockerapi.RestartPolicy{Name: "unless-stopped"},
			SecurityOpt:   []string{"no-new-privileges:true"},
		},
	}
	if _, err := a.docker.CreateContainer(ctx, caddyContainerName, cfg); err != nil {
		return fmt.Errorf("create caddy container: %w", err)
	}
	if err := a.docker.StartContainer(ctx, caddyContainerName); err != nil {
		a.removeCaddyContainer()
		return fmt.Errorf("start caddy container: %w", err)
	}
	if err := a.waitCaddyAdmin(ctx, 25*time.Second); err != nil {
		// Typically the container exited because ports 80/443 are already bound
		// by another service on this host (for example the panel's own Caddy).
		a.removeCaddyContainer()
		return fmt.Errorf("caddy admin API did not become ready: %w", err)
	}
	return nil
}

// caddyHostPortsAvailable reports whether ports 80 and 443 can be bound on this
// host. Dedicated worker nodes have both free; on a single-host install the
// control plane's own reverse proxy already owns them, so the worker must not
// start a competing proxy (it would either fail to bind or, worse, race with
// the panel's proxy whenever that service restarts).
func caddyHostPortsAvailable() (int, bool) {
	var listeners []net.Listener
	defer func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}()
	for _, port := range []int{80, 443} {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err != nil {
			return port, false
		}
		listeners = append(listeners, ln)
	}
	return 0, true
}

func caddyPortsBusyError(port int) error {
	return fmt.Errorf("cannot start the reverse proxy: TCP port %d is already in use by another service on this node (for example the control plane's own Caddy); domain proxy features are unavailable on this host", port)
}

func (a *Agent) removeCaddyContainer() {
	cctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = a.docker.RemoveContainer(cctx, caddyContainerName, true, false)
}

func (a *Agent) ensureCaddyRunningSafe(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return a.ensureCaddyContainer(cctx)
}

func (a *Agent) waitCaddyAdmin(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, caddyAdmin+"/config/", nil)
		resp, err := a.caddyHTTP().Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		// Detect a container that exited (for example because ports 80/443 are
		// already bound by another service) instead of waiting the full timeout.
		if info, ierr := a.docker.InspectContainer(ctx, caddyContainerName); ierr == nil {
			if info.RestartCount > 0 {
				return fmt.Errorf("lowkey-caddy exited and restarted %d time(s); ports 80/443 may already be in use on this host", info.RestartCount)
			}
			if !info.State.Running && info.State.Status != "created" {
				return fmt.Errorf("lowkey-caddy is not running (status %s, exit code %d); ports 80/443 may already be in use on this host", info.State.Status, info.State.ExitCode)
			}
		}
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for the Caddy admin API on " + caddyAdminAddr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
}

// caddyStatus reports the proxy container state and scanned certificates.
func (a *Agent) caddyStatus(ctx context.Context) (*protocol.ProxyStatusResult, error) {
	res := &protocol.ProxyStatusResult{}
	if _, _, ok := a.hostCaddyPaths(); ok {
		res.CaddyRunning = a.hostCaddyRunning(ctx)
		if res.CaddyRunning {
			res.CaddyVersion = a.hostCaddyVersion(ctx)
			if res.CaddyVersion == "" {
				res.CaddyVersion = "host"
			}
		}
		res.Certificates = a.scanCaddyCertificates()
		return res, nil
	}
	info, err := a.docker.InspectContainer(ctx, caddyContainerName)
	if err == nil {
		res.CaddyRunning = info.State.Running
		res.CaddyVersion = strings.TrimPrefix(info.Config.Image, "docker.io/library/")
	}
	res.Certificates = a.scanCaddyCertificates()
	return res, nil
}

// rpcProxyStatus returns the proxy status for the control plane.
func (a *Agent) rpcProxyStatus(ctx context.Context) (any, error) {
	res, err := a.caddyStatus(ctx)
	if err != nil {
		return nil, err
	}
	if _, _, ok := a.hostCaddyPaths(); ok {
		version := res.CaddyVersion
		if res.CaddyRunning && version == "" {
			version = "caddy"
		}
		if !res.CaddyRunning {
			version = ""
		}
		return map[string]any{"caddy_running": res.CaddyRunning, "caddy_version": version, "certificates": res.Certificates}, nil
	}
	version := ""
	if res.CaddyRunning {
		if req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, caddyAdmin+"/config/", nil); rerr == nil {
			if resp, herr := a.caddyHTTP().Do(req); herr == nil {
				_ = resp.Body.Close()
				version = "caddy"
			}
		}
	}
	return map[string]any{"caddy_running": res.CaddyRunning, "caddy_version": version, "certificates": res.Certificates}, nil
}

// scanCaddyCertificates reads certificate files stored by Caddy under the data directory.
func (a *Agent) scanCaddyCertificates() []protocol.ScannedCert {
	roots := []string{a.caddyDir("data", "certificates")}
	if u, err := user.Lookup("caddy"); err == nil && u.HomeDir != "" {
		roots = append(roots, filepath.Join(u.HomeDir, ".local", "share", "caddy", "certificates"))
	}
	roots = append(roots, "/var/lib/caddy/.local/share/caddy/certificates")
	var out []protocol.ScannedCert
	seen := map[string]bool{}
	scannedRoot := map[string]bool{}
	scan := func(root string) error {
		if scannedRoot[root] {
			return nil
		}
		scannedRoot[root] = true
		return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d == nil || d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".crt") || strings.HasSuffix(d.Name(), ".key") {
				return nil
			}
			b, rerr := os.ReadFile(path)
			if rerr != nil || len(b) > 1<<20 {
				return nil
			}
			block, _ := pem.Decode(b)
			if block == nil {
				return nil
			}
			cert, perr := x509.ParseCertificate(block.Bytes)
			if perr != nil || cert.NotAfter.Before(time.Now().AddDate(-1, 0, 0)) {
				return nil
			}
			names := append([]string{}, cert.DNSNames...)
			if len(names) == 0 && cert.Subject.CommonName != "" {
				names = append(names, cert.Subject.CommonName)
			}
			for _, name := range names {
				name = strings.ToLower(strings.TrimPrefix(name, "*."))
				key := name + "|" + cert.NotAfter.String()
				if seen[key] || name == "" {
					continue
				}
				seen[key] = true
				out = append(out, protocol.ScannedCert{Domain: strings.ToLower(strings.TrimPrefix(firstDNSName(cert), "*.")), Issuer: cert.Issuer.CommonName, NotBefore: cert.NotBefore, NotAfter: cert.NotAfter})
				break
			}
			return nil
		})
	}
	for _, root := range roots {
		_ = scan(root)
	}
	return out
}

func firstDNSName(cert *x509.Certificate) string {
	if len(cert.DNSNames) > 0 {
		return cert.DNSNames[0]
	}
	return cert.Subject.CommonName
}

func certFileBase(domain string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(domain)))
	return "cert-" + hex.EncodeToString(sum[:8])
}

// caddyHandler is a tiny helper for building Caddy JSON handler objects.
type caddyHandler map[string]any

// renderCaddyConfig converts the semantic proxy routes into a full Caddy JSON config.
func renderCaddyConfig(req *protocol.ProxyApplyRequest, certFiles map[string]string) (map[string]any, error) {
	var httpsRoutes, httpRoutes []any
	var policies []any
	var loadFiles []any
	autoDomains := []string{}

	for _, r := range req.Routes {
		domain := strings.ToLower(strings.TrimSpace(r.Domain))
		if domain == "" || strings.ContainsAny(domain, " /\\\r\n") {
			return nil, fmt.Errorf("invalid domain in proxy route: %q", r.Domain)
		}
		hosts := []any{domain}
		var handlers []any
		if r.RedirectTo != "" {
			target := r.RedirectTo
			if u, err := url.Parse(target); err == nil && (u.Scheme == "http" || u.Scheme == "https") && (u.Path == "" || u.Path == "/") && !strings.Contains(target, "{uri}") {
				target = strings.TrimRight(target, "/") + "{uri}"
			}
			code := r.RedirectCode
			if code == 0 {
				code = 308
			}
			handlers = append(handlers, caddyHandler{
				"handler": "static_response", "status_code": code,
				"headers": map[string][]string{"Location": {target}},
			})
		} else {
			if len(r.Upstreams) == 0 {
				return nil, fmt.Errorf("route %s has no upstreams", domain)
			}
			// Request body limit first.
			if r.BodyLimitMB > 0 {
				handlers = append(handlers, caddyHandler{"handler": "request_body", "max_size": int64(r.BodyLimitMB) << 20})
			}
			// Basic auth.
			if r.BasicAuth != nil && r.BasicAuth.Username != "" && r.BasicAuth.Hash != "" {
				handlers = append(handlers, caddyHandler{
					"handler": "authentication",
					"providers": map[string]any{
						"http_basic": map[string]any{
							"hash_cache": map[string]any{},
							"accounts":   []any{map[string]any{"username": r.BasicAuth.Username, "password": r.BasicAuth.Hash}},
						},
					},
				})
			}
			// Response headers.
			if len(r.Headers) > 0 {
				set := map[string][]string{}
				for k, v := range r.Headers {
					set[k] = []string{v}
				}
				handlers = append(handlers, caddyHandler{"handler": "headers", "response": map[string]any{"set": set}})
			}
			// Reverse proxy.
			upstreams := make([]any, 0, len(r.Upstreams))
			useHTTPS := false
			for _, up := range r.Upstreams {
				u, err := url.Parse(up)
				if err != nil || u.Host == "" {
					return nil, fmt.Errorf("invalid upstream %q", up)
				}
				if u.Scheme == "https" {
					useHTTPS = true
				}
				upstreams = append(upstreams, map[string]any{"dial": u.Host})
			}
			proxy := map[string]any{"handler": "reverse_proxy", "upstreams": upstreams}
			if useHTTPS || r.TimeoutSec > 0 {
				tr := map[string]any{"protocol": "http"}
				if useHTTPS {
					tr["protocol"] = "https"
				}
				if r.TimeoutSec > 0 {
					ns := int64(r.TimeoutSec) * int64(time.Second)
					tr["dial_timeout"] = ns
					tr["response_header_timeout"] = ns
				}
				proxy["transport"] = tr
			}
			handlers = append(handlers, caddyHandler(proxy))
			if r.SSLMode == "auto" || r.SSLMode == "letsencrypt" {
				autoDomains = append(autoDomains, domain)
			}
		}
		route := caddyHandler{"match": []any{map[string]any{"host": hosts}}, "handle": handlers, "terminal": true}

		switch r.SSLMode {
		case "none":
			httpRoutes = append(httpRoutes, route)
		case "custom":
			base, ok := certFiles[domain]
			if !ok {
				return nil, fmt.Errorf("custom certificate for %s was not provided", domain)
			}
			tag := base
			loadFiles = append(loadFiles, map[string]any{
				"certificate": "/etc/caddy/certs/" + base + ".crt",
				"key":         "/etc/caddy/certs/" + base + ".key",
				"tags":        []string{tag},
			})
			policies = append(policies, map[string]any{
				"match":                 map[string]any{"sni": []string{domain}},
				"certificate_selection": map[string]any{"any_tag": []string{tag}},
			})
			httpsRoutes = append(httpsRoutes, route)
		default: // auto, letsencrypt, ""
			httpsRoutes = append(httpsRoutes, route)
		}
	}

	httpApp := map[string]any{"servers": map[string]any{}}
	servers := httpApp["servers"].(map[string]any)
	if len(httpsRoutes) > 0 {
		srv := map[string]any{"listen": []string{":443"}, "routes": httpsRoutes}
		if len(policies) > 0 {
			// Custom certificates get explicit policies; a trailing catch-all keeps automatic HTTPS working.
			srv["tls_connection_policies"] = append(policies, map[string]any{})
		}
		servers["srv_https"] = srv
	}
	if len(httpRoutes) > 0 {
		servers["srv_http"] = map[string]any{"listen": []string{":80"}, "routes": httpRoutes, "automatic_https": map[string]any{"disable": true}}
	}
	if len(servers) == 0 {
		httpApp = map[string]any{}
	}

	apps := map[string]any{}
	if len(httpApp) > 0 {
		apps["http"] = httpApp
	}
	tlsApp := map[string]any{}
	if len(loadFiles) > 0 {
		tlsApp["certificates"] = map[string]any{"load_files": loadFiles}
	}
	if req.AdminEmail != "" && len(autoDomains) > 0 {
		tlsApp["automation"] = map[string]any{
			"policies": []any{map[string]any{
				"subjects": autoDomains,
				"issuers":  []any{map[string]any{"module": "acme", "email": req.AdminEmail}},
			}},
		}
	}
	if len(tlsApp) > 0 {
		apps["tls"] = tlsApp
	}

	cfg := map[string]any{"admin": map[string]any{"listen": caddyAdminAddr}}
	if len(apps) > 0 {
		cfg["apps"] = apps
	}
	return cfg, nil
}

// rpcProxyApply applies the desired proxy configuration via the Caddy admin API.
func (a *Agent) rpcProxyApply(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.ProxyApplyRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid proxy configuration")
	}
	if len(req.Routes) > 2000 || len(req.Certificates) > 500 {
		return nil, errors.New("proxy configuration is too large")
	}
	if _, _, ok := a.hostCaddyPaths(); ok {
		return a.applyHostCaddy(ctx, &req)
	}
	if err := a.ensureCaddyContainer(ctx); err != nil {
		return nil, err
	}
	// Write custom certificates.
	certFiles := map[string]string{}
	for _, cert := range req.Certificates {
		domain := strings.ToLower(strings.TrimSpace(cert.Domain))
		if domain == "" {
			continue
		}
		base := certFileBase(domain)
		if err := atomicWrite(filepath.Join(a.caddyDir("certs"), base+".crt"), []byte(cert.CertPEM), 0o644); err != nil {
			return nil, fmt.Errorf("write certificate: %w", err)
		}
		if err := atomicWrite(filepath.Join(a.caddyDir("certs"), base+".key"), []byte(cert.KeyPEM), 0o600); err != nil {
			return nil, fmt.Errorf("write certificate key: %w", err)
		}
		certFiles[domain] = base
	}
	cfg, err := renderCaddyConfig(&req, certFiles)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, caddyAdmin+"/load", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("caddy admin API request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("caddy rejected the configuration: %s", strings.TrimSpace(string(respBody)))
	}
	sum := sha256.Sum256(body)
	return protocol.ProxyApplyResult{
		Applied: true, Checksum: hex.EncodeToString(sum[:]), CaddyRunning: true, Certificates: a.scanCaddyCertificates(),
	}, nil
}
