// Package dockerapi is a small, dependency-free Docker Engine API client that
// talks to the local Docker socket. It exposes only the operations the agent needs.
package dockerapi

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to the Docker Engine API over a unix socket.
type Client struct {
	socket string
	http   *http.Client
}

// New creates a Docker API client for the given socket path.
func New(socketPath string) *Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 0,
	}
	return &Client{socket: socketPath, http: &http.Client{Transport: transport}}
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	u := "http://docker" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.http.Do(req)
}

func readError(resp *http.Response) error {
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &e) == nil && e.Message != "" {
		return fmt.Errorf("docker: %s", e.Message)
	}
	return fmt.Errorf("docker: HTTP %d", resp.StatusCode)
}

func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, body, out any) error {
	resp, err := c.do(ctx, method, path, query, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &e) == nil && e.Message != "" {
			return fmt.Errorf("docker: %s", e.Message)
		}
		return fmt.Errorf("docker: HTTP %d", resp.StatusCode)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Ping checks Docker daemon availability.
func (c *Client) Ping(ctx context.Context) error {
	resp, err := c.do(ctx, http.MethodGet, "/_ping", nil, nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("docker ping: HTTP %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// Version returns the Docker Engine server version.
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"Version"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/version", nil, nil, &v); err != nil {
		return "", err
	}
	return v.Version, nil
}

// Info holds the subset of Docker info the agent reports.
type Info struct {
	ServerVersion string `json:"ServerVersion"`
	OSType        string `json:"OSType"`
	Architecture  string `json:"Architecture"`
	NCPU          int    `json:"NCPU"`
	MemTotal      int64  `json:"MemTotal"`
	Driver        string `json:"Driver"`
}

func (c *Client) Info(ctx context.Context) (*Info, error) {
	var info Info
	if err := c.doJSON(ctx, http.MethodGet, "/info", nil, nil, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// PortBinding mirrors Docker's port binding JSON.
type PortBinding struct {
	HostIP   string `json:"HostIp,omitempty"`
	HostPort string `json:"HostPort,omitempty"`
}

// ContainerSummary is returned by GET /containers/json.
type ContainerSummary struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Created int64             `json:"Created"`
	Labels  map[string]string `json:"Labels"`
	Ports   []struct {
		IP          string `json:"IP,omitempty"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort,omitempty"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

// Name returns the primary container name without the leading slash.
func (s ContainerSummary) Name() string {
	if len(s.Names) > 0 {
		return strings.TrimPrefix(s.Names[0], "/")
	}
	return s.ID
}

// ListContainers returns all containers (running and stopped).
func (c *Client) ListContainers(ctx context.Context) ([]ContainerSummary, error) {
	var out []ContainerSummary
	err := c.doJSON(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}}, nil, &out)
	return out, err
}

// HealthState is the container health sub-state.
type ContainerJSON struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	Image string `json:"Image"`
	State struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		StartedAt  string `json:"StartedAt"`
		ExitCode   int    `json:"ExitCode"`
		Restarting bool   `json:"Restarting"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health,omitempty"`
	} `json:"State"`
	RestartCount int `json:"RestartCount"`
	Config       struct {
		Image      string            `json:"Image"`
		Env        []string          `json:"Env"`
		Cmd        []string          `json:"Cmd"`
		Labels     map[string]string `json:"Labels"`
		User       string            `json:"User"`
		WorkingDir string            `json:"WorkingDir"`
	} `json:"Config"`
	HostConfig struct {
		Memory      int64  `json:"Memory"`
		NanoCpus    int64  `json:"NanoCpus"`
		NetworkMode string `json:"NetworkMode"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Ports map[string][]PortBinding `json:"Ports"`
	} `json:"NetworkSettings"`
}

// HostPort returns the host port bound to a container port for 127.0.0.1.
func (j *ContainerJSON) HostPort(containerPort int) int {
	bindings := j.NetworkSettings.Ports[fmt.Sprintf("%d/tcp", containerPort)]
	for _, b := range bindings {
		if p, err := strconv.Atoi(b.HostPort); err == nil && p > 0 && (b.HostIP == "127.0.0.1" || b.HostIP == "" || b.HostIP == "::1") {
			return p
		}
	}
	return 0
}

// PublicHostPort returns the host port bound to a container port on a public
// interface (0.0.0.0 or ::), used for the default IP:port access URL.
func (j *ContainerJSON) PublicHostPort(containerPort int) int {
	bindings := j.NetworkSettings.Ports[fmt.Sprintf("%d/tcp", containerPort)]
	for _, b := range bindings {
		if p, err := strconv.Atoi(b.HostPort); err == nil && p > 0 && (b.HostIP == "0.0.0.0" || b.HostIP == "::" || b.HostIP == "") {
			return p
		}
	}
	return 0
}

func (c *Client) InspectContainer(ctx context.Context, ref string) (*ContainerJSON, error) {
	var out ContainerJSON
	if err := c.doJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/json", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RestartPolicy mirrors Docker's restart policy.
type RestartPolicy struct {
	Name              string `json:"Name"`
	MaximumRetryCount int    `json:"MaximumRetryCount,omitempty"`
}

// Mount is a bind mount.
type Mount struct {
	Type     string `json:"Type"`
	Source   string `json:"Source"`
	Target   string `json:"Target"`
	ReadOnly bool   `json:"ReadOnly,omitempty"`
}

// ContainerConfig is the create request body.
type ContainerConfig struct {
	Image        string              `json:"Image"`
	Env          []string            `json:"Env,omitempty"`
	Cmd          []string            `json:"Cmd,omitempty"`
	Entrypoint   []string            `json:"Entrypoint,omitempty"`
	WorkingDir   string              `json:"WorkingDir,omitempty"`
	User         string              `json:"User,omitempty"`
	Labels       map[string]string   `json:"Labels,omitempty"`
	ExposedPorts map[string]struct{} `json:"ExposedPorts,omitempty"`
	HostConfig   HostConfig          `json:"HostConfig"`
	Networking   *NetworkingConfig   `json:"NetworkingConfig,omitempty"`
}

type HostConfig struct {
	Binds         []string                 `json:"Binds,omitempty"`
	Mounts        []Mount                  `json:"Mounts,omitempty"`
	PortBindings  map[string][]PortBinding `json:"PortBindings,omitempty"`
	Memory        int64                    `json:"Memory,omitempty"`
	MemorySwap    int64                    `json:"MemorySwap,omitempty"`
	NanoCpus      int64                    `json:"NanoCpus,omitempty"`
	PidsLimit     int64                    `json:"PidsLimit,omitempty"`
	RestartPolicy RestartPolicy            `json:"RestartPolicy"`
	SecurityOpt   []string                 `json:"SecurityOpt,omitempty"`
	CapDrop       []string                 `json:"CapDrop,omitempty"`
	CapAdd        []string                 `json:"CapAdd,omitempty"`
	NetworkMode   string                   `json:"NetworkMode,omitempty"`
	Tmpfs         map[string]string        `json:"Tmpfs,omitempty"`
	ShmSize       int64                    `json:"ShmSize,omitempty"`
}

type NetworkingConfig struct {
	EndpointsConfig map[string]*EndpointSettings `json:"EndpointsConfig,omitempty"`
}

type EndpointSettings struct {
	Aliases []string `json:"Aliases,omitempty"`
}

// CreateContainer creates a container and returns its ID.
func (c *Client) CreateContainer(ctx context.Context, name string, cfg ContainerConfig) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	q := url.Values{}
	if name != "" {
		q.Set("name", name)
	}
	if err := c.doJSON(ctx, http.MethodPost, "/containers/create", q, cfg, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

func (c *Client) StartContainer(ctx context.Context, ref string) error {
	return c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/start", nil, nil, nil)
}

func (c *Client) StopContainer(ctx context.Context, ref string, timeoutSec int) error {
	return c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/stop", url.Values{"t": {strconv.Itoa(timeoutSec)}}, nil, nil)
}

func (c *Client) RestartContainer(ctx context.Context, ref string, timeoutSec int) error {
	return c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/restart", url.Values{"t": {strconv.Itoa(timeoutSec)}}, nil, nil)
}

func (c *Client) KillContainer(ctx context.Context, ref string) error {
	return c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/kill", nil, nil, nil)
}

func (c *Client) RemoveContainer(ctx context.Context, ref string, force, removeVolumes bool) error {
	q := url.Values{}
	if force {
		q.Set("force", "1")
	}
	if removeVolumes {
		q.Set("v", "1")
	}
	return c.doJSON(ctx, http.MethodDelete, "/containers/"+url.PathEscape(ref), q, nil, nil)
}

// WaitContainer blocks until the container stops and returns its exit code.
func (c *Client) WaitContainer(ctx context.Context, ref string) (int, error) {
	var out struct {
		StatusCode int `json:"StatusCode"`
	}
	q := url.Values{"condition": {"not-running"}}
	if err := c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/wait", q, nil, &out); err != nil {
		return -1, err
	}
	return out.StatusCode, nil
}

// ContainerLogs fetches logs (non-follow snapshot) as plain text.
func (c *Client) ContainerLogs(ctx context.Context, ref string, tail int, timestamps bool) (string, error) {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "tail": {strconv.Itoa(tail)}}
	if timestamps {
		q.Set("timestamps", "1")
	}
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/logs", q, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", readError(resp)
	}
	var sb strings.Builder
	if err := Demux(strings.NewReader(""), resp.Body, nil, func(data []byte) { sb.Write(data) }); err != nil {
		// Non-multiplexed (TTY) stream: read raw.
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		return sb.String() + string(raw), nil
	}
	out := sb.String()
	if len(out) > 1<<20 {
		out = out[len(out)-(1<<20):]
	}
	return out, nil
}

// LogStreamFollow opens a follow-mode log stream (multiplexed). The caller reads
// frames with Demux. Cancel the context to stop streaming.
func (c *Client) LogStreamFollow(ctx context.Context, ref string, tail int, timestamps bool) (io.ReadCloser, error) {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "follow": {"1"}, "tail": {strconv.Itoa(tail)}}
	if timestamps {
		q.Set("timestamps", "1")
	}
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/logs", q, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, readError(resp)
	}
	return resp.Body, nil
}

// ContainerStat is a one-shot resource sample for a container.
type ContainerStat struct {
	Container     string  `json:"container"`
	CPUPercent    float64 `json:"cpu_percent"`
	MemUsedMB     float64 `json:"mem_used_mb"`
	MemLimitMB    float64 `json:"mem_limit_mb"`
	MemPercent    float64 `json:"mem_percent"`
	NetRxBytes    int64   `json:"net_rx_bytes"`
	NetTxBytes    int64   `json:"net_tx_bytes"`
	Restarts      int     `json:"restarts"`
	State         string  `json:"state"`
	Health        string  `json:"health,omitempty"`
	UptimeSeconds int64   `json:"uptime_seconds,omitempty"`
}

// StatsOnce samples a container's CPU, memory and network usage once.
func (c *Client) StatsOnce(ctx context.Context, ref string) (*ContainerStat, error) {
	inspect, err := c.InspectContainer(ctx, ref)
	if err != nil {
		return nil, err
	}
	var raw struct {
		CPUStats struct {
			CPUUsage struct {
				TotalUsage  uint64   `json:"total_usage"`
				PercpuUsage []uint64 `json:"percpu_usage"`
			} `json:"cpu_usage"`
			SystemCPUUsage uint64 `json:"system_cpu_usage"`
			OnlineCPUs     uint32 `json:"online_cpus"`
		} `json:"cpu_stats"`
		PreCPUStats struct {
			CPUUsage struct {
				TotalUsage uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
			SystemCPUUsage uint64 `json:"system_cpu_usage"`
		} `json:"precpu_stats"`
		MemoryStats struct {
			Usage uint64            `json:"usage"`
			Limit uint64            `json:"limit"`
			Stats map[string]uint64 `json:"stats"`
		} `json:"memory_stats"`
		Networks map[string]struct {
			RxBytes uint64 `json:"rx_bytes"`
			TxBytes uint64 `json:"tx_bytes"`
		} `json:"networks"`
	}
	q := url.Values{"stream": {"0"}}
	if err := c.doJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/stats", q, nil, &raw); err != nil {
		return nil, err
	}
	stat := &ContainerStat{Container: strings.TrimPrefix(inspect.Name, "/"), State: inspect.State.Status, Restarts: inspect.RestartCount}
	if inspect.State.Health != nil {
		stat.Health = inspect.State.Health.Status
	}
	cpuDelta := float64(raw.CPUStats.CPUUsage.TotalUsage) - float64(raw.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(raw.CPUStats.SystemCPUUsage) - float64(raw.PreCPUStats.SystemCPUUsage)
	cpus := float64(raw.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(raw.CPUStats.CPUUsage.PercpuUsage))
	}
	if cpus == 0 {
		cpus = 1
	}
	if cpuDelta > 0 && sysDelta > 0 {
		stat.CPUPercent = cpuDelta / sysDelta * cpus * 100
	}
	usage := raw.MemoryStats.Usage
	if cache := raw.MemoryStats.Stats["inactive_file"]; cache > 0 && cache < usage {
		usage -= cache
	} else if cache := raw.MemoryStats.Stats["cache"]; cache > 0 && cache < usage {
		usage -= cache
	}
	stat.MemUsedMB = float64(usage) / (1024 * 1024)
	stat.MemLimitMB = float64(raw.MemoryStats.Limit) / (1024 * 1024)
	if raw.MemoryStats.Limit > 0 {
		stat.MemPercent = float64(usage) / float64(raw.MemoryStats.Limit) * 100
	}
	for _, n := range raw.Networks {
		stat.NetRxBytes += int64(n.RxBytes)
		stat.NetTxBytes += int64(n.TxBytes)
	}
	if t, err := time.Parse(time.RFC3339Nano, inspect.State.StartedAt); err == nil && inspect.State.Running {
		stat.UptimeSeconds = int64(time.Since(t).Seconds())
	}
	return stat, nil
}

// UpdateResources updates CPU/memory limits of a running container.
func (c *Client) UpdateResources(ctx context.Context, ref string, nanoCPUs, memoryBytes int64) error {
	body := map[string]any{}
	if nanoCPUs > 0 {
		body["NanoCpus"] = nanoCPUs
	}
	if memoryBytes > 0 {
		body["Memory"] = memoryBytes
		body["MemorySwap"] = memoryBytes
	}
	return c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/update", nil, body, nil)
}

// PutArchive streams a tar archive into a container directory (PUT /containers/{id}/archive).
// build is called in a goroutine with a tar.Writer writing to the request body.
func (c *Client) PutArchive(ctx context.Context, ref, destDir string, build func(tw *tar.Writer) error) error {
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		err := build(tw)
		if cerr := tw.Close(); err == nil {
			err = cerr
		}
		_ = pw.CloseWithError(err)
	}()
	q := url.Values{"path": {destDir}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, "http://docker/containers/"+url.PathEscape(ref)+"/archive?"+q.Encode(), pr)
	if err != nil {
		_ = pr.Close()
		return err
	}
	req.Header.Set("Content-Type", "application/x-tar")
	resp, err := c.http.Do(req)
	if err != nil {
		_ = pr.Close()
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("docker copy archive: HTTP %d", resp.StatusCode)
	}
	return nil
}

// ErrNotFound is returned (wrapped) when a container path does not exist.
var ErrNotFound = errors.New("docker: not found")

// GetArchive streams a tar archive of a file or directory inside a container
// (GET /containers/{id}/archive). The caller must close the returned reader.
func (c *Client) GetArchive(ctx context.Context, ref, path string) (io.ReadCloser, error) {
	q := url.Values{"path": {path}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/"+url.PathEscape(ref)+"/archive?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, ErrNotFound
		}
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &e) == nil && e.Message != "" {
			return nil, fmt.Errorf("docker archive: %s", e.Message)
		}
		return nil, fmt.Errorf("docker archive: HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// ---------------------------------------------------------------------------
// Images
// ---------------------------------------------------------------------------

// ImageExists reports whether an image reference exists locally.
func (c *Client) ImageExists(ctx context.Context, ref string) bool {
	resp, err := c.do(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/json", nil, nil)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK
}

// RegistryAuth holds registry credentials for pulls.
type RegistryAuth struct {
	Username      string `json:"username"`
	Password      string `json:"password"`
	ServerAddress string `json:"serveraddress,omitempty"`
}

// SplitImageRef splits "repo/name:tag" into (repo, tag).
func SplitImageRef(ref string) (repo, tag string) {
	if i := strings.Index(ref, "@"); i >= 0 {
		return ref[:i], ref[i+1:]
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon > lastSlash {
		return ref[:lastColon], ref[lastColon+1:]
	}
	return ref, "latest"
}

// PullImage pulls an image and reports progress lines.
func (c *Client) PullImage(ctx context.Context, ref string, auth *RegistryAuth, progress func(string)) error {
	repo, tag := SplitImageRef(ref)
	q := url.Values{}
	if strings.HasPrefix(tag, "sha256:") {
		q.Set("fromImage", repo)
		q.Set("tag", "")
	} else {
		q.Set("fromImage", repo)
		q.Set("tag", tag)
	}
	var body io.Reader
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/images/create?"+q.Encode(), body)
	if err != nil {
		return err
	}
	if auth != nil && (auth.Username != "" || auth.Password != "") {
		payload, _ := json.Marshal(auth)
		req.Header.Set("X-Registry-Auth", base64.URLEncoding.EncodeToString(payload))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &e) == nil && e.Message != "" {
			return fmt.Errorf("docker pull: %s", e.Message)
		}
		return fmt.Errorf("docker pull: HTTP %d", resp.StatusCode)
	}
	dec := json.NewDecoder(resp.Body)
	for {
		var msg struct {
			Status   string `json:"status"`
			Progress string `json:"progress"`
			Error    string `json:"error"`
			ID       string `json:"id"`
		}
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if msg.Error != "" {
			return errors.New("docker pull: " + msg.Error)
		}
		if progress != nil && msg.Status != "" {
			line := msg.Status
			if msg.ID != "" {
				line = msg.ID + ": " + line
			}
			if msg.Progress != "" {
				line += " " + msg.Progress
			}
			progress(line)
		}
	}
}

// ---------------------------------------------------------------------------
// Networks
// ---------------------------------------------------------------------------

// EnsureNetwork creates a bridge network if it does not exist.
func (c *Client) EnsureNetwork(ctx context.Context, name string) error {
	var nets []struct {
		Name string `json:"Name"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/networks", url.Values{"filters": {fmt.Sprintf(`{"name":[%q]}`, name)}}, nil, &nets); err != nil {
		return err
	}
	for _, n := range nets {
		if n.Name == name {
			return nil
		}
	}
	err := c.doJSON(ctx, http.MethodPost, "/networks/create", nil, map[string]any{"Name": name, "Driver": "bridge", "CheckDuplicate": true}, nil)
	if err != nil && strings.Contains(err.Error(), "already exists") {
		return nil
	}
	return err
}

// ---------------------------------------------------------------------------
// Demultiplexing Docker attach/log streams
// ---------------------------------------------------------------------------

// Demux reads Docker's multiplexed stream format (8-byte header per frame) and
// dispatches stdout (type 1) and stderr (type 2) data.
func Demux(prefix io.Reader, r io.Reader, onStderr func([]byte), onStdout func([]byte)) error {
	var src io.Reader = r
	if prefix != nil {
		src = io.MultiReader(prefix, r)
	}
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(src, header); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		streamType := header[0]
		size := binary.BigEndian.Uint32(header[4:8])
		if size > 16<<20 {
			return errors.New("docker stream frame too large")
		}
		buf := make([]byte, size)
		if _, err := io.ReadFull(src, buf); err != nil {
			return err
		}
		if streamType == 2 {
			if onStderr != nil {
				onStderr(buf)
			}
		} else if onStdout != nil {
			onStdout(buf)
		}
	}
}

// ---------------------------------------------------------------------------
// Exec
// ---------------------------------------------------------------------------

// ExecSession is a hijacked exec stream.
type ExecSession struct {
	Conn net.Conn
	R    *bufio.Reader
	ID   string
}

func (e *ExecSession) Read(p []byte) (int, error) { return e.R.Read(p) }

func (e *ExecSession) Write(p []byte) (int, error) { return e.Conn.Write(p) }

func (e *ExecSession) Close() error { return e.Conn.Close() }

// ExecCreate creates an exec instance in a container.
func (c *Client) ExecCreate(ctx context.Context, container string, cmd, env []string, user string, tty, attachStdin bool, workingDir string) (string, error) {
	body := map[string]any{
		"AttachStdin": attachStdin, "AttachStdout": true, "AttachStderr": true, "Tty": tty, "Cmd": cmd, "Env": env, "User": user,
	}
	if workingDir != "" {
		body["WorkingDir"] = workingDir
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(container)+"/exec", nil, body, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// ExecStartHijack starts an exec instance and returns the raw hijacked stream.
func (c *Client) ExecStartHijack(ctx context.Context, execID string, tty bool) (*ExecSession, error) {
	body, _ := json.Marshal(map[string]any{"Detach": false, "Tty": tty})
	session, err := c.hijack(ctx, http.MethodPost, "/exec/"+url.PathEscape(execID)+"/start", body)
	if err != nil {
		return nil, err
	}
	session.ID = execID
	return session, nil
}

// ExecInspect returns the exit code of an exec instance and whether it is still running.
func (c *Client) ExecInspect(ctx context.Context, execID string) (running bool, exitCode int, err error) {
	var out struct {
		Running  bool `json:"Running"`
		ExitCode int  `json:"ExitCode"`
	}
	err = c.doJSON(ctx, http.MethodGet, "/exec/"+url.PathEscape(execID)+"/json", nil, nil, &out)
	return out.Running, out.ExitCode, err
}

// ExecResize resizes a TTY exec session.
func (c *Client) ExecResize(ctx context.Context, execID string, cols, rows int) error {
	return c.doJSON(ctx, http.MethodPost, "/exec/"+url.PathEscape(execID)+"/resize", url.Values{"h": {strconv.Itoa(rows)}, "w": {strconv.Itoa(cols)}}, nil, nil)
}

// hijack opens a raw HTTP connection to the Docker socket with an upgrade request.
func (c *Client) hijack(ctx context.Context, method, path string, body []byte) (*ExecSession, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.socket)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	req := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: docker\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", method, path, len(body))
	if _, err := conn.Write([]byte(req)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if len(body) > 0 {
		if _, err := conn.Write(body); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: method})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols && resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
		_ = conn.Close()
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &e) == nil && e.Message != "" {
			return nil, fmt.Errorf("docker exec: %s", e.Message)
		}
		return nil, fmt.Errorf("docker exec: HTTP %d", resp.StatusCode)
	}
	return &ExecSession{Conn: conn, R: br}, nil
}
