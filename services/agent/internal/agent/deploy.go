package agent

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/buildpack"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/dockerapi"
)

type progressFn func(phase, message string, percent int)

var (
	slugSanitizeRe = regexp.MustCompile(`[^a-z0-9]+`)
	userSpecRe     = regexp.MustCompile(`^\d{1,7}(:\d{1,7})?$`)
)

func sanitizeName(s string) string {
	s = strings.ToLower(s)
	s = slugSanitizeRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 30 {
		s = strings.Trim(s[:30], "-")
	}
	if s == "" {
		s = "app"
	}
	return s
}

// rpcDeployRun is the entrypoint for control-plane deployments.
func (a *Agent) rpcDeployRun(ctx context.Context, raw json.RawMessage) (result any, err error) {
	var spec protocol.DeploySpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return nil, errors.New("invalid deploy spec")
	}
	if spec.DeploymentID == "" || spec.ApplicationID == "" {
		return nil, errors.New("deployment_id and application_id are required")
	}
	progress := func(phase, msg string, pct int) {
		msg = strings.TrimRight(msg, "\r\n")
		if len(msg) > 2000 {
			msg = msg[:2000]
		}
		_ = a.gw.SendEvent(protocol.EventDeployProgress, protocol.DeployProgress{StreamID: spec.DeploymentID, Phase: phase, Message: msg, Percent: pct})
	}
	defer func() {
		if r := recover(); r != nil {
			a.log.Error("deploy panic", "deployment_id", spec.DeploymentID, "panic", r)
			err = fmt.Errorf("internal deploy error: %v", r)
		}
	}()
	res, derr := a.runDeploy(ctx, &spec, progress)
	if derr != nil {
		progress("error", derr.Error(), 0)
		return nil, derr
	}
	return res, nil
}

func (a *Agent) runDeploy(ctx context.Context, spec *protocol.DeploySpec, progress progressFn) (*protocol.DeployResult, error) {
	// ----- validation -------------------------------------------------------
	if spec.Replicas < 1 || spec.Replicas > 20 {
		return nil, errors.New("replicas must be between 1 and 20")
	}
	if spec.Port < 1 || spec.Port > 65535 {
		return nil, errors.New("invalid application port")
	}
	if spec.Limits.CPUs < 0.05 || spec.Limits.CPUs > 128 || spec.Limits.MemoryMB < 16 {
		return nil, errors.New("invalid resource limits")
	}
	// Empty RunAsUser keeps the image's default user (used for prebuilt images);
	// built applications always send the non-root default (1000:1000).
	if spec.RunAsUser != "" && !userSpecRe.MatchString(spec.RunAsUser) {
		return nil, errors.New("run_as_user must be numeric (uid or uid:gid)")
	}
	switch spec.RestartPolicy {
	case "", "unless-stopped", "always", "on-failure", "no":
	default:
		return nil, errors.New("invalid restart policy")
	}
	if spec.HealthCheckPath == "" {
		spec.HealthCheckPath = "/"
	}

	progress("prepare", "Preparing deployment workspace", 2)
	if err := a.docker.EnsureNetwork(ctx, networkName); err != nil {
		return nil, fmt.Errorf("docker networking unavailable: %w", err)
	}
	// Ensure persistent volume host directories exist.
	for _, v := range spec.Volumes {
		if !strings.HasPrefix(v.HostPath, "volumes/") || strings.Contains(v.HostPath, "..") {
			return nil, errors.New("invalid volume host path")
		}
		if !strings.HasPrefix(v.MountPath, "/") || len(v.MountPath) < 2 {
			return nil, errors.New("volume mount path must be absolute")
		}
		hostDir, err := a.safeDataPath(v.HostPath)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(hostDir, 0o755); err != nil {
			return nil, fmt.Errorf("create volume directory: %w", err)
		}
	}

	ws := filepath.Join(a.cfg.BuildsDir, spec.DeploymentID)
	_ = os.RemoveAll(ws)
	if err := os.MkdirAll(ws, 0o700); err != nil {
		return nil, fmt.Errorf("create build workspace: %w", err)
	}
	defer func() { _ = os.RemoveAll(ws) }()

	result := &protocol.DeployResult{Status: "running"}

	// ----- rollback: reuse a previous image --------------------------------
	if spec.PreviousImage != "" {
		progress("source", "Rollback: reusing image "+spec.PreviousImage, 10)
		if !isSafeLocalImage(spec.PreviousImage) {
			return nil, errors.New("invalid rollback image reference")
		}
		if !a.docker.ImageExists(ctx, spec.PreviousImage) {
			progress("build", "Image not present locally; pulling "+spec.PreviousImage, 15)
			if err := a.docker.PullImage(ctx, spec.PreviousImage, registryAuth(spec.Registry), nil); err != nil {
				return nil, err
			}
		}
		result.ImageRef = spec.PreviousImage
		result.BuildMethodUsed = "rollback"
		return a.launchReplicas(ctx, spec, result, progress)
	}

	// ----- prebuilt image ---------------------------------------------------
	if spec.SourceType == "image" {
		image := strings.TrimSpace(spec.DockerImage)
		if image == "" {
			return nil, errors.New("docker image is not configured")
		}
		if spec.DockerTag != "" && !strings.Contains(image, "@") && !strings.HasSuffix(image, ":"+spec.DockerTag) {
			image = image + ":" + spec.DockerTag
		}
		progress("source", "Using prebuilt image "+image, 5)
		_, tag := dockerapi.SplitImageRef(image)
		if a.docker.ImageExists(ctx, image) {
			if tag == "latest" {
				// Moving tags are refreshed when possible; fall back to the cached copy.
				progress("build", "Refreshing moving tag "+image, 10)
				if err := a.pullImage(ctx, image, registryAuth(spec.Registry), func(line string) { progress("build", line, 20) }); err != nil {
					progress("build", "Registry refresh failed ("+err.Error()+"); using the locally cached image", 18)
				}
			} else {
				progress("build", "Using locally cached image "+image, 15)
			}
		} else {
			progress("build", "Pulling image "+image, 10)
			if err := a.pullImage(ctx, image, registryAuth(spec.Registry), func(line string) { progress("build", line, 20) }); err != nil {
				return nil, err
			}
		}
		result.ImageRef = image
		result.BuildMethodUsed = "image"
		result.RuntimeDetected = "image"
		return a.launchReplicas(ctx, spec, result, progress)
	}

	// ----- obtain source ----------------------------------------------------
	srcDir := filepath.Join(ws, "src")
	var commitSHA, commitMsg string
	progress("source", "Fetching source code", 5)
	switch spec.SourceType {
	case "git", "compose":
		sha, msg, err := a.fetchGitSource(ctx, spec, srcDir, progress)
		if err != nil {
			return nil, err
		}
		commitSHA, commitMsg = sha, msg
	case "upload", "cli", "template":
		if err := a.fetchArtifact(ctx, spec, ws, srcDir, progress); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported source type %q", spec.SourceType)
	}
	result.CommitSHA = commitSHA
	result.CommitMessage = commitMsg

	// Base directory inside the source tree.
	contextDir := srcDir
	if bd := strings.Trim(strings.TrimSpace(spec.BaseDirectory), "/"); bd != "" {
		if strings.Contains(bd, "..") {
			return nil, errors.New("invalid base directory")
		}
		contextDir = filepath.Join(srcDir, filepath.FromSlash(bd))
	} else if spec.SourceType == "upload" || spec.SourceType == "cli" || spec.SourceType == "template" {
		// Archives created from a project folder usually contain a single
		// top-level directory (e.g. "my-app/package.json"). Descend into it so
		// runtime detection and builds work without manually setting a base dir.
		if inner := singleTopLevelDir(srcDir); inner != "" {
			contextDir = inner
		}
	}
	if st, err := os.Stat(contextDir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("base directory %q does not exist in the source", spec.BaseDirectory)
	}

	imageRef := "lowkey/" + sanitizeName(spec.Slug) + ":" + shortID(spec.DeploymentID)

	// ----- compose path -----------------------------------------------------
	method := spec.BuildMethod
	if method == "" {
		method = "auto"
	}
	if spec.SourceType == "compose" {
		method = "compose"
	}
	if method == "auto" {
		bc := a.buildpackContext(spec, contextDir)
		det := buildpack.Detect(bc)
		switch det.BuildMethod {
		case "dockerfile":
			method = "dockerfile"
			if spec.DockerfilePath == "" || spec.DockerfilePath == "Dockerfile" {
				spec.DockerfilePath = det.Dockerfile
			}
		case "compose":
			method = "compose"
			if spec.ComposeFile == "" || spec.ComposeFile == "docker-compose.yml" {
				spec.ComposeFile = det.ComposeFile
			}
		default:
			method = "buildpack"
		}
		progress("detect", fmt.Sprintf("Detected build method: %s (runtime: %s%s)", method, det.Runtime, frameworkSuffix(det.Framework)), 12)
	}
	result.BuildMethodUsed = method

	if method == "compose" {
		if err := a.deployCompose(ctx, spec, ws, srcDir, contextDir, progress); err != nil {
			return nil, err
		}
		result.RuntimeDetected = "compose"
		return result, nil
	}

	// ----- build image ------------------------------------------------------
	switch method {
	case "dockerfile":
		df := strings.TrimSpace(spec.DockerfilePath)
		if df == "" {
			df = "Dockerfile"
		}
		dfPath, err := resolveInside(contextDir, df)
		if err != nil {
			return nil, errors.New("invalid Dockerfile path")
		}
		if _, err := os.Stat(dfPath); err != nil {
			return nil, fmt.Errorf("Dockerfile not found at %q", df)
		}
		progress("build", "Building image with BuildKit using "+df, 20)
		if err := a.buildImage(ctx, contextDir, dfPath, imageRef, spec.BuildArgs, progress); err != nil {
			return nil, err
		}
		result.RuntimeDetected = "dockerfile"
	case "buildpack":
		bc := a.buildpackContext(spec, contextDir)
		if spec.Runtime != "" {
			bc.RuntimeHint = spec.Runtime
		}
		det := buildpack.Detect(bc)
		if det.Runtime == "dockerfile" || det.Runtime == "compose" {
			return nil, errors.New("the repository contains a Dockerfile or Compose file; choose the dockerfile/compose build method or set a runtime explicitly")
		}
		if det.Runtime == "unknown" {
			return nil, errors.New("could not detect a runtime for " + spec.Name + "; choose a runtime or add a Dockerfile")
		}
		generated, err := buildpack.GenerateDockerfile(bc)
		if err != nil {
			return nil, err
		}
		genPath := filepath.Join(ws, "Dockerfile.lowkey")
		if err := os.WriteFile(genPath, []byte(generated), 0o600); err != nil {
			return nil, err
		}
		// Avoid the generated Dockerfile becoming part of the build context.
		result.RuntimeDetected = det.Runtime
		if det.Framework != "" {
			result.RuntimeDetected = det.Runtime + " (" + det.Framework + ")"
		}
		progress("detect", fmt.Sprintf("Runtime: %s%s, version %s", det.Runtime, frameworkSuffix(det.Framework), firstNonEmpty(spec.RuntimeVersion, "default")), 15)
		progress("build", "Building image with the L0wkey buildpack", 20)
		if err := a.buildImage(ctx, contextDir, genPath, imageRef, spec.BuildArgs, progress); err != nil {
			return nil, err
		}
	case "railpack", "nixpacks":
		if !a.hasCapability(method) {
			return nil, fmt.Errorf("build method %q requires the %s CLI on the node, which is not installed", method, method)
		}
		progress("build", "Building image with "+method, 20)
		cmd := exec.CommandContext(ctx, method, "build", contextDir, "--name", imageRef)
		cmd.Env = append(os.Environ(), "DOCKER_BUILDKIT=1")
		for k, v := range spec.BuildArgs {
			cmd.Args = append(cmd.Args, "--env", k+"="+v)
		}
		if err := a.runStreaming(ctx, cmd, ws, nil, func(line string) { progress("build", line, 0) }); err != nil {
			return nil, fmt.Errorf("%s build failed: %w", method, err)
		}
	default:
		return nil, fmt.Errorf("unsupported build method %q", method)
	}
	progress("build", "Image built: "+imageRef, 70)
	result.ImageRef = imageRef
	return a.launchReplicas(ctx, spec, result, progress)
}

func frameworkSuffix(fw string) string {
	if fw == "" {
		return ""
	}
	return ", framework: " + fw
}

func (a *Agent) hasCapability(key string) bool {
	a.capMu.RLock()
	defer a.capMu.RUnlock()
	return a.capabilities[key]
}

func registryAuth(r *protocol.RegistryAuth) *dockerapi.RegistryAuth {
	if r == nil {
		return nil
	}
	return &dockerapi.RegistryAuth{Username: r.Username, Password: r.Password, ServerAddress: r.Server}
}

func isSafeLocalImage(ref string) bool {
	return strings.HasPrefix(ref, "lowkey/") && !strings.ContainsAny(ref, " \t\r\n;|&$`\\'\"<>()")
}

// singleTopLevelDir returns the only non-hidden directory inside root, or ""
// when root already contains files or multiple entries.
func singleTopLevelDir(root string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	var only os.DirEntry
	count := 0
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == "__MACOSX" {
			continue
		}
		count++
		only = e
	}
	if count == 1 && only != nil && only.IsDir() {
		return filepath.Join(root, only.Name())
	}
	return ""
}

// buildpackContext gathers build context files for runtime detection.
func (a *Agent) buildpackContext(spec *protocol.DeploySpec, contextDir string) *buildpack.Context {
	bc := &buildpack.Context{
		Dir: contextDir, DockerfilePath: spec.DockerfilePath, ComposeFile: spec.ComposeFile,
		RuntimeHint: spec.Runtime, Version: spec.RuntimeVersion, InstallCommand: spec.InstallCommand,
		BuildCommand: spec.BuildCommand, StartCommand: spec.StartCommand, Port: spec.Port,
		PublishDirectory: spec.PublishDirectory, ExtensionKeys: spec.Extensions, ExtensionDefs: spec.ExtensionDefs,
	}
	bc.Files = listContextFiles(contextDir, 20000)
	return bc
}

func listContextFiles(root string, limit int) []string {
	var files []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if len(files) >= limit {
			return filepath.SkipAll
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil || rel == "." {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			switch name {
			case ".git", "node_modules", ".next", "vendor", "target", ".venv", "venv", "__pycache__", ".turbo", ".cache":
				return filepath.SkipDir
			}
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(files)
	return files
}

// resolveInside resolves rel under base and verifies it does not escape base.
func resolveInside(base, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	rel = strings.ReplaceAll(rel, "\\", "/")
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") || strings.Contains(rel, "\x00") {
		return "", errors.New("path must be relative and stay inside the source directory")
	}
	full := filepath.Join(base, filepath.FromSlash(rel))
	absBase, _ := filepath.Abs(base)
	absFull, _ := filepath.Abs(full)
	if absFull != absBase && !strings.HasPrefix(absFull, absBase+string(os.PathSeparator)) {
		return "", errors.New("path escapes the source directory")
	}
	return absFull, nil
}

// fetchGitSource clones a Git repository over HTTPS with hardened git options.
func (a *Agent) fetchGitSource(ctx context.Context, spec *protocol.DeploySpec, dest string, progress progressFn) (string, string, error) {
	repoURL := strings.TrimSpace(spec.RepoURL)
	if !strings.HasPrefix(repoURL, "https://") || len(repoURL) > 500 || strings.ContainsAny(repoURL, "\r\n\t ") {
		return "", "", errors.New("repository URL must be a valid HTTPS URL")
	}
	branch := strings.TrimSpace(spec.RepoBranch)
	if branch == "" {
		branch = "main"
	}
	if strings.HasPrefix(branch, "-") || strings.Contains(branch, "..") || strings.ContainsAny(branch, " ~^:?*[\\") {
		return "", "", errors.New("invalid branch name")
	}
	cloneURL := repoURL
	redact := repoURL
	if tok := strings.TrimSpace(spec.GitHubToken); tok != "" && strings.HasPrefix(repoURL, "https://github.com/") {
		u, err := url.Parse(repoURL)
		if err == nil {
			cloneURL = "https://x-access-token:" + url.QueryEscape(tok) + "@github.com" + u.Path
		}
	}
	progress("source", "Cloning "+redact+" (branch "+branch+")", 6)
	home := filepath.Join(filepath.Dir(dest), ".githome")
	_ = os.MkdirAll(home, 0o700)
	env := []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home,
		"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/true", "GIT_CONFIG_NOSYSTEM=1", "GIT_LFS_SKIP_SMUDGE=1",
	}
	cloneCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	args := []string{
		"-c", "protocol.ext.allow=never", "-c", "protocol.file.allow=never", "-c", "core.symlinks=false", "-c", "advice.detachedHead=false",
		"clone", "--depth", "1", "--single-branch", "--branch", branch, "--", cloneURL, dest,
	}
	cmd := exec.CommandContext(cloneCtx, "git", args...)
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", "", fmt.Errorf("git clone failed: %s", redactOutput(out.String(), tok(spec)))
	}
	git := func(args ...string) (string, error) {
		c := exec.CommandContext(cloneCtx, "git", append([]string{"-C", dest}, args...)...)
		c.Env = env
		b, err := c.CombinedOutput()
		return strings.TrimSpace(string(b)), err
	}
	if sha := strings.TrimSpace(spec.CommitSHA); sha != "" && regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`).MatchString(sha) {
		progress("source", "Checking out commit "+sha[:7], 8)
		if _, err := git("fetch", "--depth", "1", "origin", sha); err != nil {
			progress("source", "Commit "+sha[:7]+" could not be fetched; deploying the branch head instead", 8)
		} else if _, err := git("checkout", "--detach", "FETCH_HEAD"); err != nil {
			progress("source", "Checkout of "+sha[:7]+" failed; deploying the branch head instead", 8)
		}
	}
	head, _ := git("rev-parse", "HEAD")
	msg, _ := git("log", "-1", "--pretty=%s")
	_ = os.RemoveAll(home)
	_ = os.RemoveAll(filepath.Join(dest, ".git"))
	return head, msg, nil
}

func tok(spec *protocol.DeploySpec) string { return spec.GitHubToken }

func redactOutput(out, secret string) string {
	if secret != "" {
		out = strings.ReplaceAll(out, secret, "***")
		out = strings.ReplaceAll(out, url.QueryEscape(secret), "***")
	}
	if len(out) > 600 {
		out = out[len(out)-600:]
	}
	return strings.TrimSpace(out)
}

// fetchArtifact downloads and extracts an uploaded ZIP archive into dest.
func (a *Agent) fetchArtifact(ctx context.Context, spec *protocol.DeploySpec, ws, dest string, progress progressFn) error {
	if spec.ArtifactURL == "" {
		return errors.New("uploaded source artifact URL is missing")
	}
	if !strings.HasPrefix(spec.ArtifactURL, "https://") && !strings.HasPrefix(spec.ArtifactURL, "http://") {
		return errors.New("invalid artifact URL")
	}
	progress("source", "Downloading uploaded source archive", 6)
	dctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(dctx, http.MethodGet, spec.ArtifactURL, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 0}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download artifact: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download artifact: HTTP %d", resp.StatusCode)
	}
	zipPath := filepath.Join(ws, "source.zip")
	f, err := os.OpenFile(zipPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 512<<20+1))
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("download artifact: %w", err)
	}
	if n > 512<<20 {
		return errors.New("source archive exceeds 512 MB")
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if spec.ArtifactSHA256 != "" && !strings.EqualFold(sum, spec.ArtifactSHA256) {
		return errors.New("source archive checksum mismatch")
	}
	progress("source", "Extracting source archive", 9)
	if err := extractZip(zipPath, dest); err != nil {
		return err
	}
	_ = os.Remove(zipPath)
	return nil
}

// cleanZipEntry validates an archive entry name and returns its cleaned,
// slash-separated path relative to the extraction destination ("" for the
// archive root itself). It works on slash paths so the checks behave the same
// on every platform.
func cleanZipEntry(raw string) (string, error) {
	name := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(name, "/") || strings.Contains(name, ":") {
		return "", fmt.Errorf("archive entry %q has an unsafe path", raw)
	}
	clean := path.Clean(name)
	if clean == "." {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("archive entry %q has an unsafe path", raw)
	}
	return clean, nil
}

// extractZip extracts an uploaded source archive into dest. Entries are
// inspected first: every directory (explicit or implied as the parent of
// another entry) is created before any file is written. Some zip writers - and
// static exports such as Next.js `out/` folders in particular - store folder
// markers as plain zero-byte entries without a trailing slash (for example
// "_next/data" followed by "_next/data/<build-id>/index.json"). Those markers
// are treated as directories instead of files, which previously failed with
// "mkdir .../_next/data: not a directory". A non-empty file colliding with a
// directory is rejected with a clear error.
func extractZip(zipPath, dest string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return errors.New("uploaded source is not a valid ZIP archive")
	}
	defer func() { _ = zr.Close() }()
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	absDest, _ := filepath.Abs(dest)
	const maxTotal = 3 << 30

	type zipEntry struct {
		f     *zip.File
		rel   string
		isDir bool
	}
	entries := make([]zipEntry, 0, len(zr.File))
	dirs := map[string]bool{}
	var total uint64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("archive entry %q is a symbolic link, which is not allowed", f.Name)
		}
		rel, cerr := cleanZipEntry(f.Name)
		if cerr != nil {
			return cerr
		}
		if rel == "" {
			continue
		}
		target := filepath.Join(absDest, filepath.FromSlash(rel))
		if !strings.HasPrefix(target, absDest+string(os.PathSeparator)) {
			return fmt.Errorf("archive entry %q escapes the destination", f.Name)
		}
		total += f.UncompressedSize64
		if total > maxTotal {
			return errors.New("archive expands beyond the allowed size")
		}
		isDir := f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") || strings.HasSuffix(f.Name, "\\")
		if isDir {
			dirs[rel] = true
		}
		// Every ancestor of an entry has to be a directory.
		for parent := path.Dir(rel); parent != "." && parent != "/"; parent = path.Dir(parent) {
			dirs[parent] = true
		}
		entries = append(entries, zipEntry{f: f, rel: rel, isDir: isDir})
	}

	// Resolve folder markers written as plain entries and reject real conflicts.
	for i := range entries {
		e := &entries[i]
		if e.isDir || !dirs[e.rel] {
			continue
		}
		if e.f.UncompressedSize64 > 0 {
			return fmt.Errorf("archive entry %q is both a file and a directory", e.f.Name)
		}
		e.isDir = true
	}

	// Create every directory first so archive entry order never matters.
	dirList := make([]string, 0, len(dirs))
	for d := range dirs {
		dirList = append(dirList, d)
	}
	sort.Strings(dirList)
	for _, d := range dirList {
		if err := os.MkdirAll(filepath.Join(absDest, filepath.FromSlash(d)), 0o755); err != nil {
			return err
		}
	}

	for i := range entries {
		e := &entries[i]
		if e.isDir {
			continue
		}
		target := filepath.Join(absDest, filepath.FromSlash(e.rel))
		mode := e.f.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		rc, err := e.f.Open()
		if err != nil {
			_ = out.Close()
			return err
		}
		_, cerr := io.Copy(out, io.LimitReader(rc, 1<<30))
		_ = rc.Close()
		_ = out.Close()
		if cerr != nil {
			return cerr
		}
	}
	return nil
}

// buildImage runs BuildKit via the docker CLI and streams build output.
func (a *Agent) buildImage(ctx context.Context, contextDir, dockerfile, imageRef string, buildArgs map[string]string, progress progressFn) error {
	args := []string{"buildx", "build", "--load", "--progress=plain", "-t", imageRef, "-f", dockerfile}
	if !a.hasCapability("buildx") {
		// Fall back to `docker build` (old Docker without the buildx plugin).
		args = []string{"build", "--progress=plain", "-t", imageRef, "-f", dockerfile}
	}
	keys := make([]string, 0, len(buildArgs))
	for k := range buildArgs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--build-arg", k+"="+buildArgs[k])
	}
	args = append(args, contextDir)
	bctx, cancel := context.WithTimeout(ctx, 40*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(bctx, "docker", args...)
	cmd.Env = append(os.Environ(), "DOCKER_BUILDKIT=1")
	if err := a.runStreaming(ctx, cmd, filepath.Dir(dockerfile), nil, func(line string) { progress("build", line, 0) }); err != nil {
		return fmt.Errorf("image build failed: %w", err)
	}
	return nil
}

// runStreaming executes a command and forwards its combined output line by line.
func (a *Agent) runStreaming(ctx context.Context, cmd *exec.Cmd, dir string, extraEnv []string, onLine func(string)) error {
	if dir != "" {
		cmd.Dir = dir
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(cmd.Env, extraEnv...)
	}
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		count := 0
		for sc.Scan() {
			line := sc.Text()
			count++
			if count <= 4000 {
				onLine(line)
			}
		}
	}()
	waitErr := cmd.Wait()
	_ = pw.Close()
	<-done
	return waitErr
}

// launchReplicas creates, starts and health-checks the new containers, then removes old ones.
func (a *Agent) launchReplicas(ctx context.Context, spec *protocol.DeploySpec, result *protocol.DeployResult, progress progressFn) (*protocol.DeployResult, error) {
	progress("deploy", fmt.Sprintf("Starting %d replica(s) of %s", spec.Replicas, spec.Name), 75)
	baseName := "lk-" + sanitizeName(spec.Slug) + "-" + shortID(spec.DeploymentID)
	memBytes := spec.Limits.MemoryMB * 1024 * 1024
	var created []string
	// Previous containers that were stopped to free the stable public port for
	// the new first replica. They are started again if the rollout fails, so a
	// failed deployment never leaves the previous version offline.
	var stoppedOld []string
	restartStoppedOld := func() {
		for _, name := range stoppedOld {
			cctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			_ = a.docker.StartContainer(cctx, name)
			cancel()
		}
		stoppedOld = nil
	}
	cleanup := func() {
		for _, name := range created {
			cctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			_ = a.docker.RemoveContainer(cctx, name, true, false)
			cancel()
		}
		restartStoppedOld()
	}

	env := envSlice(spec.Env)
	// The container port mapping always targets spec.Port. A PORT variable
	// supplied by the application (for example copied from the public URL) must
	// never make the process listen on another port inside the container, which
	// would leave the published default URL refusing connections.
	env = setEnvValue(env, "PORT", strconv.Itoa(spec.Port))
	// Stable env ordering helps Docker layer reuse.
	sort.Strings(env)
	volumes := make([]string, 0, len(spec.Volumes))
	for _, v := range spec.Volumes {
		hostDir, err := a.safeDataPath(v.HostPath)
		if err != nil {
			return nil, err
		}
		volumes = append(volumes, hostDir+":"+v.MountPath)
	}
	restart := spec.RestartPolicy
	if restart == "" {
		restart = "unless-stopped"
	}
	// Reserve the public host port explicitly for the first replica. Giving
	// Docker two automatic HostPort "0" bindings for the same container port makes
	// it use the same random port for both bindings, which fails to bind.
	// The previously assigned port (spec.PublicPort) is kept whenever it can
	// still be bound so the default access URL does not change on restart,
	// redeploy, rollback or scale; the old first replica still holding it is
	// stopped first (and restarted by cleanup if the rollout fails).
	publicPort := 0
	if spec.PublicAccess {
		var perr error
		if want := spec.PublicPort; want > 0 && want <= 65535 {
			stoppedOld = append(stoppedOld, a.stopContainersHoldingPublicPort(ctx, want, spec.ExistingContainers)...)
			// Docker releases the port shortly after the old container stops.
			ready := func(p int) bool { return waitPublicPortBindable(p, 2*time.Second) }
			publicPort, perr = choosePublicPort(want, ready, allocatePublicPort)
		} else {
			publicPort, perr = allocatePublicPort()
		}
		if perr != nil {
			cleanup()
			return nil, fmt.Errorf("allocate public port for default access: %w", perr)
		}
	}

	for i := 0; i < spec.Replicas; i++ {
		name := fmt.Sprintf("%s-r%d", baseName, i)
		portKey := fmt.Sprintf("%d/tcp", spec.Port)
		// Every replica is reachable by Caddy on an explicitly reserved
		// loopback-only port. When the control plane requests public access,
		// the first replica additionally publishes the same container port on
		// 0.0.0.0 with a random host port so the application has a default
		// direct URL (http://<node-ip>:<port>). Reserving both ports explicitly
		// avoids Docker picking the same ephemeral port twice.
		loopPort := 0
		for attempt := 0; attempt < 8; attempt++ {
			p, perr := allocateLoopbackPort()
			if perr != nil {
				cleanup()
				return nil, fmt.Errorf("allocate loopback port: %w", perr)
			}
			if p != publicPort {
				loopPort = p
				break
			}
		}
		if loopPort == 0 {
			cleanup()
			return nil, errors.New("could not allocate a unique loopback port")
		}
		portBindings := []dockerapi.PortBinding{{HostIP: "127.0.0.1", HostPort: strconv.Itoa(loopPort)}}
		wantsPublic := spec.PublicAccess && i == 0
		if wantsPublic {
			portBindings = append(portBindings, dockerapi.PortBinding{HostIP: "0.0.0.0", HostPort: strconv.Itoa(publicPort)})
		}
		cfg := dockerapi.ContainerConfig{
			Image:        result.ImageRef,
			Env:          env,
			User:         spec.RunAsUser,
			ExposedPorts: map[string]struct{}{portKey: {}},
			Labels: map[string]string{
				"lowkey.managed": "true", "lowkey.kind": "app", "lowkey.application_id": spec.ApplicationID,
				"lowkey.deployment_id": spec.DeploymentID, "lowkey.replica": strconv.Itoa(i),
			},
			HostConfig: dockerapi.HostConfig{
				Binds:         volumes,
				PortBindings:  map[string][]dockerapi.PortBinding{portKey: portBindings},
				Memory:        memBytes,
				MemorySwap:    memBytes,
				NanoCpus:      int64(spec.Limits.CPUs * 1e9),
				PidsLimit:     spec.Limits.PidsLimit,
				RestartPolicy: dockerapi.RestartPolicy{Name: restart},
				SecurityOpt:   []string{"no-new-privileges:true"},
				CapDrop:       []string{"ALL"},
			},
			Networking: &dockerapi.NetworkingConfig{EndpointsConfig: map[string]*dockerapi.EndpointSettings{
				networkName: {Aliases: []string{name}},
			}},
		}
		id, err := a.docker.CreateContainer(ctx, name, cfg)
		if err != nil {
			cleanup()
			return nil, fmt.Errorf("create container %s: %w", name, err)
		}
		created = append(created, name)
		if err := a.docker.StartContainer(ctx, id); err != nil {
			cleanup()
			return nil, fmt.Errorf("start container %s: %w", name, err)
		}
		info, err := a.docker.InspectContainer(ctx, id)
		if err != nil {
			cleanup()
			return nil, fmt.Errorf("inspect container %s: %w", name, err)
		}
		hostPort := info.HostPort(spec.Port)
		if hostPort == 0 {
			cleanup()
			if !info.State.Running {
				tail, _ := a.docker.ContainerLogs(context.Background(), name, 25, false)
				if strings.TrimSpace(tail) != "" {
					return nil, fmt.Errorf("container %s exited during startup with code %d:\n%s", name, info.State.ExitCode, strings.TrimSpace(tail))
				}
				return nil, fmt.Errorf("container %s exited during startup with code %d", name, info.State.ExitCode)
			}
			return nil, fmt.Errorf("container %s did not receive a loopback port mapping", name)
		}
		publicHostPort := 0
		if wantsPublic {
			publicHostPort = info.PublicHostPort(spec.Port)
			if publicHostPort == 0 {
				cleanup()
				return nil, fmt.Errorf("container %s did not receive a public port mapping", name)
			}
			// Keep the default direct URL reachable: open the random high port
			// in UFW when the host firewall is active (best effort; the control
			// plane also includes app ports when the firewall is re-applied).
			a.allowInboundPortBestEffort(publicHostPort)
		}
		progress("health", fmt.Sprintf("Waiting for replica %d/%d to become healthy", i+1, spec.Replicas), 78+int(float64(i)/float64(spec.Replicas)*15))
		if err := a.waitHealthy(ctx, name, id, hostPort, spec.HealthCheckPath, 150*time.Second); err != nil {
			tail, _ := a.docker.ContainerLogs(context.Background(), name, 25, false)
			cleanup()
			if tail != "" {
				return nil, fmt.Errorf("replica %s failed health checks: %v\n--- container logs ---\n%s", name, err, strings.TrimSpace(tail))
			}
			return nil, fmt.Errorf("replica %s failed health checks: %w", name, err)
		}
		result.Replicas = append(result.Replicas, protocol.ReplicaInfo{
			Index: i, ContainerName: name, ContainerID: id, HostPort: hostPort, PublicHostPort: publicHostPort, Status: "running",
		})
	}

	progress("cleanup", "Removing previous containers", 95)
	for _, old := range spec.ExistingContainers {
		if old == "" || strings.HasPrefix(old, baseName) {
			continue
		}
		cctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		_ = a.docker.RemoveContainer(cctx, old, true, false)
		cancel()
	}
	return result, nil
}

// publicPortBindable reports whether hostPort can currently be bound on the
// public interface (0.0.0.0).
func publicPortBindable(port int) bool {
	if port <= 0 || port > 65535 {
		return false
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// waitPublicPortBindable polls until the port can be bound or timeout elapses.
func waitPublicPortBindable(port int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if publicPortBindable(port) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// choosePublicPort keeps want when it is still bindable, otherwise it calls
// allocate to pick a fresh random port.
func choosePublicPort(want int, bindable func(int) bool, allocate func() (int, error)) (int, error) {
	if want > 0 && want <= 65535 && bindable(want) {
		return want, nil
	}
	return allocate()
}

// stopContainersHoldingPublicPort stops running containers of this application
// that publish hostPort on the public interface, so the replacement container
// can bind the same port. It returns the names of the containers it stopped.
func (a *Agent) stopContainersHoldingPublicPort(ctx context.Context, port int, existing []string) []string {
	want := strconv.Itoa(port)
	var stopped []string
	for _, name := range existing {
		if name == "" {
			continue
		}
		info, err := a.docker.InspectContainer(ctx, name)
		if err != nil || !info.State.Running {
			continue
		}
		holds := false
		for _, bindings := range info.NetworkSettings.Ports {
			for _, b := range bindings {
				if b.HostPort == want && (b.HostIP == "0.0.0.0" || b.HostIP == "::" || b.HostIP == "") {
					holds = true
				}
			}
		}
		if !holds {
			continue
		}
		if err := a.docker.StopContainer(ctx, name, 10); err != nil {
			continue
		}
		stopped = append(stopped, name)
	}
	return stopped
}

// allocatePublicPort finds a free TCP port on 0.0.0.0 by briefly binding an
// ephemeral port and closing it. The port is then passed explicitly to Docker
// for the public binding of the first replica.
func allocatePublicPort() (int, error) {
	return allocatePortOn("0.0.0.0:0")
}

// allocateLoopbackPort reserves a free TCP port on 127.0.0.1 for the
// loopback-only upstream used by the reverse proxy.
func allocateLoopbackPort() (int, error) {
	return allocatePortOn("127.0.0.1:0")
}

func allocatePortOn(addr string) (int, error) {
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		return 0, err
	}
	if port < 1 || port > 65535 {
		return 0, errors.New("allocated port out of range")
	}
	return port, nil
}

// waitHealthy polls the container and its HTTP health endpoint.
func (a *Agent) waitHealthy(ctx context.Context, name, id string, hostPort int, healthPath string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if healthPath == "" {
		healthPath = "/"
	}
	urlStr := fmt.Sprintf("http://127.0.0.1:%d%s", hostPort, healthPath)
	runningSince := time.Time{}
	lastErr := "not checked yet"
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		info, err := a.docker.InspectContainer(ctx, id)
		if err != nil {
			lastErr = err.Error()
			runningSince = time.Time{}
		} else if info.RestartCount > 0 {
			// A fresh container that already restarted is crash-looping. Never
			// report it healthy, even if it happens to be running right now.
			return fmt.Errorf("container restarted %d time(s) before becoming healthy (last exit code %d): %s", info.RestartCount, info.State.ExitCode, lastErr)
		} else if info.State.Restarting {
			return fmt.Errorf("container is restarting (crash loop): %s", lastErr)
		} else if !info.State.Running {
			return fmt.Errorf("container exited with code %d", info.State.ExitCode)
		} else {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
			resp, herr := client.Do(req)
			if herr == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if resp.StatusCode < 500 {
					return nil
				}
				lastErr = fmt.Sprintf("health endpoint returned HTTP %d", resp.StatusCode)
				// The app is listening but unhealthy: never fall back to accepting
				// it as a non-HTTP service.
				runningSince = time.Time{}
			} else {
				lastErr = herr.Error()
				if runningSince.IsZero() {
					runningSince = time.Now()
				}
			}
			// For non-HTTP services without a health endpoint, accept a stable,
			// never-restarted container after 20 continuous seconds in which the
			// root path refuses connections (no HTTP response at all).
			if healthPath == "/" && !runningSince.IsZero() && time.Since(runningSince) > 20*time.Second {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("health check timed out after %s (%s)", timeout, lastErr)
}

// rpcAppAction starts/stops/restarts/removes application containers.
func (a *Agent) rpcAppAction(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.AppActionRequest
	if err := json.Unmarshal(raw, &req); err != nil || len(req.Containers) == 0 {
		return nil, errors.New("containers are required")
	}
	for _, name := range req.Containers {
		var err error
		switch req.Action {
		case "start":
			err = a.docker.StartContainer(ctx, name)
		case "stop":
			err = a.docker.StopContainer(ctx, name, 10)
		case "restart":
			err = a.docker.RestartContainer(ctx, name, 3)
		case "remove":
			err = a.docker.RemoveContainer(ctx, name, true, req.RemoveVolumes)
		default:
			return nil, fmt.Errorf("unsupported action %q", req.Action)
		}
		if err != nil && !strings.Contains(strings.ToLower(err.Error()), "no such container") && req.Action != "remove" {
			return nil, fmt.Errorf("%s %s: %w", req.Action, name, err)
		}
	}
	return map[string]any{"ok": true}, nil
}

// ---------------------------------------------------------------------------
// Docker Compose deployments
// ---------------------------------------------------------------------------

// inspectComposeSecurity rejects dangerous Compose features unless explicitly allowed.
func inspectComposeSecurity(content []byte, allowPrivileged bool) error {
	var doc struct {
		Services map[string]struct {
			Privileged  bool     `yaml:"privileged"`
			NetworkMode string   `yaml:"network_mode"`
			PID         string   `yaml:"pid"`
			IPC         string   `yaml:"ipc"`
			CapAdd      []string `yaml:"cap_add"`
			Volumes     []any    `yaml:"volumes"`
			Devices     []any    `yaml:"devices"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return errors.New("compose file is not valid YAML")
	}
	if len(doc.Services) == 0 {
		return errors.New("compose file defines no services")
	}
	for name, svc := range doc.Services {
		var problems []string
		if svc.Privileged {
			problems = append(problems, "privileged mode")
		}
		if svc.NetworkMode == "host" {
			problems = append(problems, "host network mode")
		}
		if svc.PID == "host" || svc.IPC == "host" {
			problems = append(problems, "host PID/IPC namespace")
		}
		for _, c := range svc.CapAdd {
			if strings.EqualFold(c, "SYS_ADMIN") || strings.EqualFold(c, "ALL") || strings.EqualFold(c, "NET_ADMIN") || strings.EqualFold(c, "SYS_PTRACE") {
				problems = append(problems, "capability "+c)
			}
		}
		if len(svc.Devices) > 0 {
			problems = append(problems, "host device passthrough")
		}
		for _, v := range svc.Volumes {
			s := fmt.Sprint(v)
			if m, ok := v.(map[string]any); ok {
				s = fmt.Sprint(m["source"])
			}
			if strings.Contains(s, "docker.sock") || strings.Contains(s, "/var/run") {
				problems = append(problems, "Docker socket / runtime mount")
			} else if strings.HasPrefix(s, "/") {
				problems = append(problems, "absolute host path mount "+s)
			}
		}
		if len(problems) > 0 && !allowPrivileged {
			return fmt.Errorf("compose service %q uses restricted features (%s); remove them or explicitly override if this repository is trusted", name, strings.Join(problems, ", "))
		}
	}
	return nil
}

func (a *Agent) deployCompose(ctx context.Context, spec *protocol.DeploySpec, ws, srcDir, contextDir string, progress progressFn) error {
	composePath := strings.TrimSpace(spec.ComposeFile)
	if composePath == "" {
		composePath = "docker-compose.yml"
	}
	// Allow the control plane to provide the compose file inline (uploads).
	if strings.TrimSpace(spec.ComposeContent) != "" {
		composePath = "docker-compose.lowkey.yml"
		if err := os.WriteFile(filepath.Join(contextDir, composePath), []byte(spec.ComposeContent), 0o600); err != nil {
			return err
		}
	}
	fullCompose, err := resolveInside(contextDir, composePath)
	if err != nil {
		return errors.New("invalid compose file path")
	}
	content, err := os.ReadFile(fullCompose)
	if err != nil {
		return fmt.Errorf("compose file %q not found in the source", composePath)
	}
	if err := inspectComposeSecurity(content, spec.AllowPrivileged); err != nil {
		return err
	}
	if !a.hasCapability("compose") {
		return errors.New("docker compose plugin is not installed on this node")
	}
	project := "lk-" + sanitizeName(spec.Slug)
	progress("build", "Running docker compose up (project "+project+")", 25)
	cmd := exec.CommandContext(ctx, "docker", "compose", "-p", project, "-f", fullCompose, "up", "-d", "--build", "--remove-orphans")
	cmd.Dir = contextDir
	env := append([]string{}, os.Environ()...)
	for k, v := range spec.Env {
		env = append(env, k+"="+v)
	}
	for k, v := range spec.BuildEnv {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	if err := a.runStreaming(ctx, cmd, contextDir, nil, func(line string) { progress("build", line, 0) }); err != nil {
		return fmt.Errorf("docker compose failed: %w", err)
	}
	progress("deploy", "Compose stack started", 95)
	return nil
}
