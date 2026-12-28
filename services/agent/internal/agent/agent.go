package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/config"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/dockerapi"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/enroll"
)

const networkName = "lowkey-net"
const caddyContainerName = "lowkey-caddy"

// Agent is the worker node runtime.
type Agent struct {
	cfg     *config.Config
	version string
	log     *slog.Logger
	docker  *dockerapi.Client
	gw      *Gateway
	metrics *MetricsCollector

	startedAt time.Time

	capMu        sync.RWMutex
	capabilities map[string]bool
	dockerVer    string
	caddyVer     string

	streamsMu      sync.Mutex
	streams        map[string]context.CancelFunc
	terminalExecID map[string]string

	termMu    sync.Mutex
	terminals map[string]*terminalHandle

	caddyMu sync.Mutex
}

// New creates an Agent.
func New(cfg *config.Config, version string, log *slog.Logger) *Agent {
	return &Agent{
		cfg: cfg, version: version, log: log, docker: dockerapi.New(cfg.DockerSocket), metrics: NewMetricsCollector(cfg.DataDir),
		startedAt: time.Now(), streams: map[string]context.CancelFunc{}, terminalExecID: map[string]string{},
	}
}

// Run starts the local status API, metrics loop and gateway connection.
func (a *Agent) Run(ctx context.Context) error {
	for _, dir := range []string{a.cfg.DataDir, a.cfg.BackupDir, a.cfg.BuildsDir,
		filepath.Join(a.cfg.DataDir, "volumes"), filepath.Join(a.cfg.DataDir, "databases"), filepath.Join(a.cfg.DataDir, "caddy")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			a.log.Warn("could not create directory", "dir", dir, "error", err)
		}
	}
	a.detectCapabilities(ctx)

	a.gw = NewGateway(a.cfg, a.log, a.handleRPC, a.handleEvent, a.onReady)

	// Local mTLS status listener (loopback only by default).
	statusSrv, err := a.startStatusServer()
	if err != nil {
		a.log.Warn("local status listener not started", "error", err)
	}

	go a.metricsLoop(ctx)
	go a.certWatcher(ctx)

	a.log.Info("lowkey-agent started", "version", a.version, "node_id", a.cfg.NodeID, "data_dir", a.cfg.DataDir)
	a.gw.Run(ctx)

	if statusSrv != nil {
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = statusSrv.Shutdown(sctx)
		cancel()
	}
	return nil
}

// detectCapabilities checks which optional tools exist on the node.
func (a *Agent) detectCapabilities(ctx context.Context) {
	caps := map[string]bool{}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := a.docker.Ping(cctx); err == nil {
		caps["docker"] = true
		if v, err := a.docker.Version(cctx); err == nil {
			a.dockerVer = v
		}
	}
	if _, err := exec.LookPath("docker"); err == nil {
		if out, err := exec.CommandContext(cctx, "docker", "buildx", "version").Output(); err == nil && len(out) > 0 {
			caps["buildx"] = true
		}
		if err := exec.CommandContext(cctx, "docker", "compose", "version").Run(); err == nil {
			caps["compose"] = true
		}
	}
	if _, err := exec.LookPath("git"); err == nil {
		caps["git"] = true
	}
	for _, tool := range []string{"ufw", "/usr/sbin/ufw"} {
		if _, err := exec.LookPath(tool); err == nil {
			caps["ufw"] = true
		}
	}
	if _, err := exec.LookPath("railpack"); err == nil {
		caps["railpack"] = true
	}
	if _, err := exec.LookPath("nixpacks"); err == nil {
		caps["nixpacks"] = true
	}
	a.capMu.Lock()
	a.capabilities = caps
	a.capMu.Unlock()
}

func (a *Agent) capabilitiesCopy() map[string]bool {
	a.capMu.RLock()
	defer a.capMu.RUnlock()
	out := make(map[string]bool, len(a.capabilities))
	for k, v := range a.capabilities {
		out[k] = v
	}
	return out
}

func (a *Agent) startStatusServer() (*http.Server, error) {
	cert, err := tls.LoadX509KeyPair(a.cfg.CertPath("agent.crt"), a.cfg.CertPath("agent.key"))
	if err != nil {
		return nil, err
	}
	caPEM, err := os.ReadFile(a.cfg.CertPath("ca.crt"))
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("invalid CA PEM")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"status": "ok", "node_id": a.cfg.NodeID, "version": a.version, "gateway_connected": a.gw != nil && a.gw.Connected()})
	})
	mux.HandleFunc("/v1/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"node_id": a.cfg.NodeID, "version": a.version, "hostname": hostname(), "os": osReleasePrettyName(), "arch": runtime.GOARCH,
			"kernel": kernelVersion(), "docker_version": a.dockerVer, "capabilities": a.capabilitiesCopy(), "data_dir": a.cfg.DataDir,
			"gateway_url": a.cfg.GatewayURL, "started_at": a.startedAt.UTC(),
		})
	})
	addr := net.JoinHostPort(a.cfg.ListenAddr, strconv.Itoa(a.cfg.AgentPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{cert},
			ClientAuth:   tls.RequireAndVerifyClientCert,
			ClientCAs:    pool,
		},
	}
	go func() {
		if err := srv.ServeTLS(ln, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.log.Warn("status listener stopped", "error", err)
		}
	}()
	return srv, nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}

func (a *Agent) onReady(ctx context.Context) {
	// Report immediately after (re)connecting.
	a.sendMetrics(ctx)
	if err := a.ensureCaddyRunningSafe(ctx); err != nil {
		a.log.Warn("caddy container check failed", "error", err)
	}
}

func (a *Agent) metricsLoop(ctx context.Context) {
	t := time.NewTicker(a.cfg.MetricsIntervalDuration())
	defer t.Stop()
	// First snapshot shortly after start.
	first := time.NewTimer(500 * time.Millisecond)
	defer first.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
			a.sendMetrics(ctx)
		case <-t.C:
			a.sendMetrics(ctx)
		}
	}
}

func (a *Agent) sendMetrics(ctx context.Context) {
	if a.gw == nil || !a.gw.Connected() {
		return
	}
	m := a.metrics.Collect()
	snap := protocol.MetricsSnapshot{
		Timestamp: time.Now().UTC(), CPUPercent: m.CPUPercent, MemUsedMB: m.MemUsedMB, MemTotalMB: m.MemTotalMB,
		DiskUsedMB: m.DiskUsedMB, DiskTotalMB: m.DiskTotalMB, NetRxBytes: m.NetRxBytes, NetTxBytes: m.NetTxBytes,
		Load1: m.Load1, Load5: m.Load5, Load15: m.Load15, UptimeSeconds: m.UptimeSeconds,
		AgentVersion: a.version, Capabilities: a.capabilitiesCopy(),
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := a.docker.Ping(cctx); err != nil {
		snap.DockerOK = false
	} else {
		snap.DockerOK = true
		if list, err := a.docker.ListContainers(cctx); err == nil {
			snap.ContainerCount = len(list)
			for _, c := range list {
				if c.State == "running" {
					snap.RunningContainers++
				}
			}
		}
		if st, err := a.caddyStatus(cctx); err == nil {
			if st.CaddyRunning {
				snap.CaddyStatus = "running"
			} else {
				snap.CaddyStatus = "stopped"
			}
			if st.CaddyVersion != "" {
				a.capMu.Lock()
				a.caddyVer = st.CaddyVersion
				a.capMu.Unlock()
			}
		}
	}
	info := a.nodeInfo()
	snap.Info = &info
	_ = a.gw.SendEvent(protocol.EventMetrics, snap)
}

func (a *Agent) nodeInfo() protocol.NodeInfo {
	m := a.metrics.Collect()
	a.capMu.RLock()
	caps := make(map[string]bool, len(a.capabilities))
	for k, v := range a.capabilities {
		caps[k] = v
	}
	dv, cv := a.dockerVer, a.caddyVer
	a.capMu.RUnlock()
	return protocol.NodeInfo{
		Hostname: hostname(), OSInfo: osReleasePrettyName(), Arch: runtime.GOARCH, KernelVersion: kernelVersion(),
		AgentVersion: a.version, DockerVersion: dv, CaddyVersion: cv, CPUCores: runtime.NumCPU(),
		TotalMemoryMB: m.MemTotalMB, TotalDiskMB: m.DiskTotalMB, Capabilities: caps,
	}
}

// certWatcher rotates the node certificate when it is close to expiry.
func (a *Agent) certWatcher(ctx context.Context) {
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	check := func() {
		if a.gw == nil || !a.gw.Connected() {
			return
		}
		exp := a.gw.CertExpiry()
		if exp.IsZero() || time.Until(exp) > 14*24*time.Hour {
			return
		}
		a.log.Info("node certificate expires soon; rotating", "expires_at", exp)
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if _, err := a.rotateCertificate(rctx); err != nil {
			a.log.Warn("automatic certificate rotation failed", "error", err)
		}
	}
	// Initial check 1 minute after start.
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Minute):
		check()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check()
		}
	}
}

// rotateCertificate generates a new key + CSR and asks the control plane to sign it.
func (a *Agent) rotateCertificate(ctx context.Context) (any, error) {
	keyPEM, csrPEM, err := enroll.GenerateKeyAndCSR()
	if err != nil {
		return nil, err
	}
	raw, err := a.gw.Call(ctx, protocol.MCertRotate, protocol.CertRotateRequest{CSRPEM: string(csrPEM)})
	if err != nil {
		return nil, fmt.Errorf("control plane rejected rotation: %w", err)
	}
	var res protocol.CertRotateResponse
	if err := json.Unmarshal(raw, &res); err != nil || res.CertificatePEM == "" {
		return nil, errors.New("invalid certificate rotation response")
	}
	if _, err := tls.X509KeyPair([]byte(res.CertificatePEM), keyPEM); err != nil {
		return nil, errors.New("issued certificate does not match the new key")
	}
	if err := atomicWrite(a.cfg.CertPath("agent.key"), keyPEM, 0o600); err != nil {
		return nil, err
	}
	if err := atomicWrite(a.cfg.CertPath("agent.crt"), []byte(res.CertificatePEM), 0o644); err != nil {
		return nil, err
	}
	// Rotate keys from now on the old cert is revoked; the gateway reconnects.
	return map[string]any{"ok": true, "cert_expires_at": res.CertExpiresAt}, nil
}

func atomicWrite(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	_ = os.Chmod(tmp, perm)
	return os.Rename(tmp, path)
}

// ---------------------------------------------------------------------------
// Streams
// ---------------------------------------------------------------------------

func (a *Agent) registerStream(id string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	a.streamsMu.Lock()
	a.streams[id] = cancel
	a.streamsMu.Unlock()
	return ctx, func() {
		a.streamsMu.Lock()
		delete(a.streams, id)
		delete(a.terminalExecID, id)
		a.streamsMu.Unlock()
		cancel()
	}
}

func (a *Agent) cancelStream(id string) {
	a.streamsMu.Lock()
	cancel := a.streams[id]
	a.streamsMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// handleEvent processes events sent by the control plane (terminal input, stream close).
func (a *Agent) handleEvent(evt *protocol.Envelope) {
	switch evt.Method {
	case protocol.EventStreamClose:
		var p struct {
			StreamID string `json:"stream_id"`
		}
		if json.Unmarshal(evt.Params, &p) == nil && p.StreamID != "" {
			a.cancelStream(p.StreamID)
		}
	case protocol.EventTerminalInput:
		var in protocol.TerminalInput
		if json.Unmarshal(evt.Params, &in) != nil {
			return
		}
		a.handleTerminalInput(&in)
	}
}

// ---------------------------------------------------------------------------
// RPC dispatch
// ---------------------------------------------------------------------------

func (a *Agent) handleRPC(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case protocol.MPing:
		return map[string]any{"ok": true, "version": a.version, "node_id": a.cfg.NodeID, "ts": time.Now().UTC()}, nil
	case protocol.MNodeInfo:
		return a.nodeInfo(), nil
	case protocol.MContainerList:
		return a.rpcContainerList(ctx)
	case protocol.MContainerInspect:
		return a.rpcContainerInspect(ctx, params)
	case protocol.MContainerAction:
		return a.rpcContainerAction(ctx, params)
	case protocol.MContainerStats:
		return a.rpcContainerStats(ctx, params)
	case protocol.MContainerLogs:
		return a.rpcContainerLogs(ctx, params)
	case protocol.MLogsSubscribe:
		return a.rpcLogsSubscribe(params)
	case protocol.MTerminalOpen:
		return a.rpcTerminalOpen(params)
	case protocol.MImagePull:
		return a.rpcImagePull(ctx, params)
	case protocol.MDeployRun:
		return a.rpcDeployRun(ctx, params)
	case protocol.MAppAction:
		return a.rpcAppAction(ctx, params)
	case protocol.MWorkerDeploy:
		return a.rpcWorkerDeploy(ctx, params)
	case protocol.MWorkerAction:
		return a.rpcWorkerAction(ctx, params)
	case protocol.MCronRun:
		return a.rpcCronRun(ctx, params)
	case protocol.MDatabaseCreate:
		return a.rpcDatabaseCreate(ctx, params)
	case protocol.MDatabaseAction:
		return a.rpcDatabaseAction(ctx, params)
	case protocol.MDatabaseBackup:
		return a.rpcDatabaseBackup(ctx, params)
	case protocol.MDatabaseRestore:
		return a.rpcDatabaseRestore(ctx, params)
	case protocol.MVolumeBackup:
		return a.rpcVolumeBackup(ctx, params)
	case protocol.MVolumeRestore:
		return a.rpcVolumeRestore(ctx, params)
	case protocol.MBackupDelete:
		return a.rpcBackupDelete(ctx, params)
	case protocol.MBackupVerify:
		return a.rpcBackupVerify(ctx, params)
	case protocol.MProxyApply:
		return a.rpcProxyApply(ctx, params)
	case protocol.MProxyStatus:
		return a.caddyStatus(ctx)
	case protocol.MFilesList, protocol.MFilesRead, protocol.MFilesWrite, protocol.MFilesMkdir, protocol.MFilesRename,
		protocol.MFilesDelete, protocol.MFilesChmod, protocol.MFilesUsage:
		return a.rpcFiles(ctx, method, params)
	case protocol.MAppFilesList, protocol.MAppFilesRead, protocol.MAppFilesWrite, protocol.MAppFilesMkdir,
		protocol.MAppFilesRename, protocol.MAppFilesDelete:
		return a.rpcAppFiles(ctx, method, params)
	case protocol.MFirewallStatus:
		return a.rpcFirewallStatus(ctx)
	case protocol.MFirewallApply:
		return a.rpcFirewallApply(ctx, params)
	case protocol.MSSHKeysSync:
		return a.rpcSSHKeysSync(params)
	case protocol.MExtensionsStatus:
		return a.rpcExtensionsStatus()
	case protocol.MExtensionInstall:
		return a.rpcExtensionInstall(ctx, params)
	case protocol.MAgentRestart:
		go func() {
			time.Sleep(500 * time.Millisecond)
			a.log.Info("restarting agent process on control-plane request")
			os.Exit(0) // systemd Restart=always brings it back
		}()
		return map[string]any{"ok": true}, nil
	case protocol.MAgentUpdate:
		return a.rpcAgentUpdate(ctx, params)
	case protocol.MCertRotate:
		return a.rotateCertificate(ctx)
	default:
		return nil, fmt.Errorf("unsupported method %q", method)
	}
}

// ---------------------------------------------------------------------------
// Small shared helpers
// ---------------------------------------------------------------------------

// pullImage pulls an image with retries to tolerate transient registry errors.
func (a *Agent) pullImage(ctx context.Context, ref string, auth *dockerapi.RegistryAuth, progress func(string)) error {
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		pctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		lastErr = a.docker.PullImage(pctx, ref, auth, progress)
		cancel()
		if lastErr == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if progress != nil {
			progress(fmt.Sprintf("pull attempt %d failed (%v); retrying", attempt, lastErr))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt) * 2 * time.Second):
		}
	}
	return lastErr
}

func envSlice(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

// setEnvValue returns env with KEY=value set, replacing any existing entries
// for the same key.
func setEnvValue(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, prefix+value)
}

func (a *Agent) safeDataPath(parts ...string) (string, error) {
	base := a.cfg.DataDir
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		if strings.Contains(p, "..") || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
			return "", errors.New("invalid internal path")
		}
		base = filepath.Join(base, filepath.FromSlash(p))
	}
	absBase, _ := filepath.Abs(a.cfg.DataDir)
	absTarget, _ := filepath.Abs(base)
	if absTarget != absBase && !strings.HasPrefix(absTarget, absBase+string(os.PathSeparator)) {
		return "", errors.New("path escapes the data directory")
	}
	return absTarget, nil
}

func shortID(s string) string {
	s = strings.ReplaceAll(s, "-", "")
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
