package agent

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
)

// ---------------------------------------------------------------------------
// Firewall (ufw, direct exec with validated arguments only)
// ---------------------------------------------------------------------------

func findUFW() string {
	for _, p := range []string{"ufw", "/usr/sbin/ufw", "/sbin/ufw"} {
		if path, err := exec.LookPath(p); err == nil {
			return path
		}
	}
	return ""
}

func (a *Agent) ufw(args ...string) (string, error) {
	bin := findUFW()
	if bin == "" {
		return "", errors.New("ufw is not installed on this node")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("ufw %s failed: %s", args[0], strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// allowInboundPortBestEffort opens a single TCP port in UFW when UFW is
// installed and active. Used for the random public port of the first replica so
// the default direct app URL works out of the box on hosts whose firewall was
// enabled by the node installer. Failures are logged and never abort a deploy.
func (a *Agent) allowInboundPortBestEffort(port int) {
	if port < 1 || port > 65535 {
		return
	}
	bin := findUFW()
	if bin == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	statusCmd := exec.CommandContext(ctx, bin, "status")
	statusCmd.Env = append(os.Environ(), "LC_ALL=C")
	statusOut, err := statusCmd.Output()
	if err != nil || !strings.Contains(string(statusOut), "Status: active") {
		return
	}
	if out, uerr := a.ufw("allow", fmt.Sprintf("%d/tcp", port), "comment", "lowkey-app"); uerr != nil {
		if a.log != nil {
			a.log.Warn("could not open application port in ufw", "port", port, "error", uerr, "output", strings.TrimSpace(out))
		}
	}
}

func (a *Agent) rpcFirewallStatus(ctx context.Context) (any, error) {
	_ = ctx
	if findUFW() == "" {
		return protocol.FirewallStatusResult{UFWInstalled: false}, nil
	}
	out, err := a.ufw("status", "verbose")
	res := protocol.FirewallStatusResult{UFWInstalled: true}
	if err != nil {
		res.Raw = err.Error()
		return res, nil
	}
	res.Active = strings.Contains(out, "Status: active")
	res.Raw = out
	return res, nil
}

func validPortRange(start, end int) bool {
	return start >= 1 && start <= 65535 && end >= 1 && end <= 65535 && start <= end
}

func validFirewallSource(src string) bool {
	if src == "any" {
		return true
	}
	if ip := net.ParseIP(src); ip != nil {
		return true
	}
	_, _, err := net.ParseCIDR(src)
	return err == nil
}

// rpcFirewallApply resets UFW and installs the platform-managed rule set.
func (a *Agent) rpcFirewallApply(ctx context.Context, raw json.RawMessage) (any, error) {
	_ = ctx
	var req protocol.FirewallApplyRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid firewall.apply request")
	}
	sshPort := req.SSHPort
	if sshPort == 0 {
		sshPort = 22
	}
	if sshPort < 1 || sshPort > 65535 {
		return nil, errors.New("invalid SSH port")
	}
	if len(req.Rules) > 500 {
		return nil, errors.New("too many firewall rules (max 500)")
	}
	type rule struct {
		action, protocol, source string
		start, end               int
	}
	var rules []rule
	for _, r := range req.Rules {
		if !r.Enabled {
			continue
		}
		if r.Action != "allow" && r.Action != "deny" && r.Action != "limit" {
			return nil, fmt.Errorf("invalid firewall action %q", r.Action)
		}
		if r.Protocol != "tcp" && r.Protocol != "udp" {
			return nil, fmt.Errorf("invalid firewall protocol %q", r.Protocol)
		}
		if !validPortRange(r.PortStart, r.PortEnd) {
			return nil, errors.New("invalid firewall port range")
		}
		if r.Source == "" {
			r.Source = "any"
		}
		if !validFirewallSource(r.Source) {
			return nil, fmt.Errorf("invalid firewall source %q", r.Source)
		}
		// Never allow a rule that would block SSH access.
		if r.Action != "allow" && ((r.PortStart <= sshPort && r.PortEnd >= sshPort) || (r.PortStart <= 22 && r.PortEnd >= 22)) {
			return nil, errors.New("rules that block SSH are not allowed")
		}
		rules = append(rules, rule{action: r.Action, protocol: r.Protocol, source: r.Source, start: r.PortStart, end: r.PortEnd})
	}
	if findUFW() == "" {
		return nil, errors.New("ufw is not installed on this node")
	}
	// Validate everything before touching the firewall.
	steps := [][]string{
		{"--force", "reset"},
		{"default", "deny", "incoming"},
		{"default", "allow", "outgoing"},
		{"allow", fmt.Sprintf("%d/tcp", sshPort), "comment", "lowkey-ssh"},
	}
	if sshPort != 22 {
		steps = append(steps, []string{"allow", "22/tcp", "comment", "lowkey-ssh-default"})
	}
	steps = append(steps,
		[]string{"allow", "80/tcp", "comment", "lowkey-http"},
		[]string{"allow", "443/tcp", "comment", "lowkey-https"},
	)
	seenExtra := map[int]bool{80: true, 443: true, sshPort: true, 22: true}
	for _, p := range req.ExtraAllowPorts {
		if p >= 1 && p <= 65535 && !seenExtra[p] {
			seenExtra[p] = true
			steps = append(steps, []string{"allow", fmt.Sprintf("%d/tcp", p), "comment", "lowkey-extra"})
		}
	}
	for _, r := range rules {
		portSpec := strconv.Itoa(r.start)
		if r.end != r.start {
			portSpec = fmt.Sprintf("%d:%d", r.start, r.end)
		}
		var args []string
		if r.action == "limit" {
			args = []string{"limit", portSpec + "/" + r.protocol}
		} else if r.source == "any" {
			args = []string{r.action, portSpec + "/" + r.protocol}
		} else {
			args = []string{r.action, "from", r.source, "to", "any", "port", portSpec, "proto", r.protocol}
		}
		args = append(args, "comment", "lowkey")
		steps = append(steps, args)
	}
	steps = append(steps, []string{"--force", "enable"})
	for _, args := range steps {
		if _, err := a.ufw(args...); err != nil {
			return nil, err
		}
	}
	return map[string]any{"ok": true, "rules_applied": len(rules) + 3}, nil
}

// ---------------------------------------------------------------------------
// SSH keys for the managed "lowkey" deploy user
// ---------------------------------------------------------------------------

func (a *Agent) rpcSSHKeysSync(raw json.RawMessage) (any, error) {
	var req protocol.SSHKeysSyncRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid sshkeys.sync request")
	}
	username := a.cfg.DeployScriptUser
	if username == "" {
		username = "lowkey"
	}
	u, err := user.Lookup(username)
	if err != nil {
		return nil, fmt.Errorf("managed user %q does not exist on this node", username)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	home := u.HomeDir
	if home == "" {
		home = filepath.Join("/home", username)
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chown(sshDir, uid, gid)
	_ = os.Chmod(sshDir, 0o700)

	var lines []string
	for _, key := range req.Keys {
		pub, _, _, _, perr := ssh.ParseAuthorizedKey([]byte(key))
		if perr != nil {
			return nil, errors.New("one of the stored SSH keys is invalid and was rejected")
		}
		// Re-marshal to strip any authorized_keys options or comments.
		lines = append(lines, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))))
	}
	content := ""
	if len(lines) > 0 {
		content = strings.Join(lines, "\n") + "\n"
	}
	target := filepath.Join(sshDir, "authorized_keys")
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return nil, err
	}
	_ = os.Chown(tmp, uid, gid)
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	return map[string]any{"ok": true, "count": len(lines), "user": username}, nil
}

// ---------------------------------------------------------------------------
// Runtime extensions installed on the node (allow-list of apt packages)
// ---------------------------------------------------------------------------

type nodeExtensionDef struct {
	packages []string
	tools    []string
}

var nodeExtensions = map[string]nodeExtensionDef{
	"ffmpeg":         {packages: []string{"ffmpeg"}, tools: []string{"ffmpeg", "ffprobe"}},
	"imagemagick":    {packages: []string{"imagemagick"}, tools: []string{"magick", "convert"}},
	"graphicsmagick": {packages: []string{"graphicsmagick"}, tools: []string{"gm"}},
	"webp":           {packages: []string{"webp"}, tools: []string{"cwebp"}},
	"avif":           {packages: []string{"libavif-bin"}, tools: []string{"avifenc"}},
	"git":            {packages: []string{"git"}, tools: []string{"git"}},
	"openssh-client": {packages: []string{"openssh-client"}, tools: []string{"ssh"}},
	"composer":       {packages: []string{"composer"}, tools: []string{"composer"}},
	"pip":            {packages: []string{"python3-pip"}, tools: []string{"pip3", "pip"}},
	"archives":       {packages: []string{"zip", "unzip", "tar"}, tools: []string{"unzip", "zip"}},
}

func anyToolPresent(tools []string) bool {
	for _, t := range tools {
		if _, err := exec.LookPath(t); err == nil {
			return true
		}
	}
	return false
}

func (a *Agent) rpcExtensionsStatus() (any, error) {
	out := make([]protocol.ExtensionStatus, 0, len(nodeExtensions))
	for key, def := range nodeExtensions {
		out = append(out, protocol.ExtensionStatus{Key: key, Installed: anyToolPresent(def.tools)})
	}
	return out, nil
}

func (a *Agent) rpcExtensionInstall(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.ExtensionInstallRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid extension.install request")
	}
	def, ok := nodeExtensions[req.Key]
	if !ok {
		return nil, fmt.Errorf("extension %q is not installable on worker nodes; select it on an application to inject it into the runtime image", req.Key)
	}
	if _, err := exec.LookPath("apt-get"); err != nil {
		return nil, errors.New("apt-get is not available on this node")
	}
	run := func(args ...string) error {
		cctx, cancel := context.WithTimeout(ctx, 14*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(cctx, "apt-get", args...)
		cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C")
		out, err := cmd.CombinedOutput()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if len(msg) > 500 {
				msg = msg[len(msg)-500:]
			}
			return fmt.Errorf("apt-get %s failed: %s", strings.Join(args, " "), msg)
		}
		return nil
	}
	if err := run("-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", "update"); err != nil {
		return nil, err
	}
	installArgs := append([]string{"install", "-y", "--no-install-recommends"}, def.packages...)
	if err := run(installArgs...); err != nil {
		return nil, err
	}
	installed := anyToolPresent(def.tools)
	version := ""
	if installed {
		version = "apt"
	}
	return protocol.ExtensionStatus{Key: req.Key, Installed: installed, Version: version, Error: ""}, nil
}

// ---------------------------------------------------------------------------
// Agent self-update (checksum + optional Ed25519 signature)
// ---------------------------------------------------------------------------

func (a *Agent) rpcAgentUpdate(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.AgentUpdateRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid agent.update request")
	}
	if !strings.HasPrefix(req.URL, "https://") {
		return nil, errors.New("update artifact URL must use HTTPS")
	}
	if len(req.SHA256) != 64 {
		return nil, errors.New("a SHA-256 checksum is required for agent updates")
	}
	expected := strings.ToLower(strings.TrimSpace(req.SHA256))
	if _, err := hex.DecodeString(expected); err != nil {
		return nil, errors.New("invalid SHA-256 checksum")
	}
	// Signature policy: if an update public key is installed on the node, a valid signature is mandatory.
	updatePubPath := a.cfg.CertPath("update.pub")
	pubB64, pubErr := os.ReadFile(updatePubPath)
	if req.Signature == "" && pubErr == nil {
		return nil, errors.New("this node requires a signed agent update")
	}
	dctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(dctx, http.MethodGet, req.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 0}).Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("download update: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download update: HTTP %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp(filepath.Dir(a.cfg.BuildsDir), "lowkey-agent-update-*")
	if err != nil {
		tmp, err = os.CreateTemp("", "lowkey-agent-update-*")
		if err != nil {
			return nil, err
		}
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, 300<<20)); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	_ = tmp.Close()
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expected {
		return nil, errors.New("update checksum mismatch; update rejected")
	}
	if req.Signature != "" {
		if pubErr != nil {
			return nil, errors.New("update signature provided but no update public key is installed on this node")
		}
		pub, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(pubB64)))
		if derr != nil || len(pub) != ed25519.PublicKeySize {
			return nil, errors.New("invalid update public key on node")
		}
		sig, serr := base64.StdEncoding.DecodeString(req.Signature)
		if serr != nil {
			return nil, errors.New("invalid update signature encoding")
		}
		artifact, rerr := os.ReadFile(tmpPath)
		if rerr != nil {
			return nil, rerr
		}
		if !ed25519.Verify(ed25519.PublicKey(pub), artifact, sig) {
			return nil, errors.New("update signature verification failed; update rejected")
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	if !strings.Contains(filepath.Base(exe), "lowkey-agent") {
		return nil, errors.New("refusing to self-update: running binary is not lowkey-agent")
	}
	if err := copyFile(tmpPath, exe+".new"); err != nil {
		return nil, fmt.Errorf("stage update: %w", err)
	}
	_ = os.Chmod(exe+".new", 0o755)
	if err := os.Rename(exe+".new", exe); err != nil {
		_ = os.Remove(exe + ".new")
		return nil, fmt.Errorf("swap binary: %w", err)
	}
	a.log.Info("agent binary updated; restarting", "version", req.Version)
	go func() {
		time.Sleep(600 * time.Millisecond)
		os.Exit(0)
	}()
	return map[string]any{"ok": true, "version": req.Version, "sha256": actual}, nil
}
