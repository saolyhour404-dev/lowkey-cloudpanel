// Package protocol defines the message envelope and payloads exchanged between
// the L0wkey Control Plane and the Worker Agent over the mTLS WebSocket gateway.
package protocol

import (
	"encoding/json"
	"time"
)

// Envelope is the JSON frame carried over the agent gateway WebSocket.
type Envelope struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Error is a structured protocol error.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Envelope types.
const (
	TypeRequest  = "request"
	TypeResponse = "response"
	TypeEvent    = "event"
)

// Event names.
const (
	EventMetrics        = "metrics.snapshot"
	EventDeployProgress = "deploy.progress"
	EventStreamData     = "stream.data"
	EventStreamEnd      = "stream.end"
	EventNodeEvent      = "node.event"
	EventTerminalInput  = "terminal.input"
	EventStreamClose    = "stream.close"
)

// StreamData is emitted for log/terminal/deploy streams.
type StreamData struct {
	StreamID string `json:"stream_id"`
	Data     string `json:"data"`           // base64 unless Text is true
	Text     bool   `json:"text,omitempty"` // data is UTF-8 text
}

// StreamEnd terminates a stream.
type StreamEnd struct {
	StreamID string `json:"stream_id"`
	Error    string `json:"error,omitempty"`
}

// DeployProgress reports deployment progress.
type DeployProgress struct {
	StreamID string `json:"stream_id"`
	Phase    string `json:"phase"` // prepare, source, detect, build, deploy, health, cleanup, done, error
	Message  string `json:"message"`
	Percent  int    `json:"percent,omitempty"`
}

// Agent gateway RPC methods (control plane → agent, unless noted).
const (
	MPing             = "ping"
	MNodeInfo         = "node.info"
	MContainerList    = "container.list"
	MContainerInspect = "container.inspect"
	MContainerAction  = "container.action"
	MContainerStats   = "container.stats"
	MContainerLogs    = "container.logs"
	MTerminalOpen     = "terminal.open"
	MLogsSubscribe    = "logs.subscribe"
	MImagePull        = "image.pull"
	MDeployRun        = "deploy.run"
	MAppAction        = "app.action"
	MWorkerDeploy     = "worker.deploy"
	MWorkerAction     = "worker.action"
	MCronRun          = "cron.run"
	MDatabaseCreate   = "database.create"
	MDatabaseAction   = "database.action"
	MDatabaseBackup   = "database.backup"
	MDatabaseRestore  = "database.restore"
	MBackupDelete     = "backup.delete"
	MBackupVerify     = "backup.verify"
	MVolumeBackup     = "volume.backup"
	MVolumeRestore    = "volume.restore"
	MProxyApply       = "proxy.apply"
	MProxyStatus      = "proxy.status"
	MFilesList        = "files.list"
	MFilesRead        = "files.read"
	MFilesWrite       = "files.write"
	MFilesMkdir       = "files.mkdir"
	MFilesRename      = "files.rename"
	MFilesDelete      = "files.delete"
	MFilesChmod       = "files.chmod"
	MFilesUsage       = "files.usage"

	// Application container files (project file editor).
	MAppFilesList      = "appfiles.list"
	MAppFilesRead      = "appfiles.read"
	MAppFilesWrite     = "appfiles.write"
	MAppFilesMkdir     = "appfiles.mkdir"
	MAppFilesRename    = "appfiles.rename"
	MAppFilesDelete    = "appfiles.delete"
	MFirewallStatus    = "firewall.status"
	MFirewallApply     = "firewall.apply"
	MSSHKeysSync       = "sshkeys.sync"
	MExtensionsStatus  = "extensions.status"
	MExtensionInstall  = "extensions.install"
	MAgentRestart      = "agent.restart"
	MAgentUpdate       = "agent.update"
	MCertRotate        = "cert.rotate"     // initiated by the agent
	MEnrollValidate    = "enroll.validate" // reserved
	MHeartbeatInterval = 10                // seconds
)

// NodeInfo describes the worker node.
type NodeInfo struct {
	Hostname      string          `json:"hostname"`
	OSInfo        string          `json:"os_info"`
	Arch          string          `json:"arch"`
	KernelVersion string          `json:"kernel_version,omitempty"`
	AgentVersion  string          `json:"agent_version"`
	DockerVersion string          `json:"docker_version,omitempty"`
	CaddyVersion  string          `json:"caddy_version,omitempty"`
	CPUCores      int             `json:"cpu_cores"`
	TotalMemoryMB int64           `json:"total_memory_mb"`
	TotalDiskMB   int64           `json:"total_disk_mb"`
	Capabilities  map[string]bool `json:"capabilities,omitempty"`
}

// MetricsSnapshot is pushed by the agent every heartbeat interval.
type MetricsSnapshot struct {
	Timestamp         time.Time       `json:"timestamp"`
	CPUPercent        float64         `json:"cpu_percent"`
	MemUsedMB         int64           `json:"mem_used_mb"`
	MemTotalMB        int64           `json:"mem_total_mb"`
	DiskUsedMB        int64           `json:"disk_used_mb"`
	DiskTotalMB       int64           `json:"disk_total_mb"`
	NetRxBytes        int64           `json:"net_rx_bytes"`
	NetTxBytes        int64           `json:"net_tx_bytes"`
	Load1             float64         `json:"load1"`
	Load5             float64         `json:"load5"`
	Load15            float64         `json:"load15"`
	UptimeSeconds     int64           `json:"uptime_seconds"`
	ContainerCount    int             `json:"container_count"`
	RunningContainers int             `json:"running_containers"`
	DockerOK          bool            `json:"docker_ok"`
	AgentVersion      string          `json:"agent_version,omitempty"`
	CaddyStatus       string          `json:"caddy_status,omitempty"`
	Capabilities      map[string]bool `json:"capabilities,omitempty"`
	Info              *NodeInfo       `json:"info,omitempty"`
}

// ---------------------------------------------------------------------------
// Enrollment
// ---------------------------------------------------------------------------

type EnrollRequest struct {
	Token        string `json:"token"`
	CSRPEM       string `json:"csr_pem"`
	Hostname     string `json:"hostname"`
	OSInfo       string `json:"os_info"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agent_version"`
}

type EnrollResponse struct {
	NodeID         string    `json:"node_id"`
	CertificatePEM string    `json:"certificate_pem"`
	CAPEM          string    `json:"ca_pem"`
	GatewayURL     string    `json:"gateway_url"`
	CertExpiresAt  time.Time `json:"cert_expires_at"`
}

// CertRotate is sent as a request from the agent to the control plane.
type CertRotateRequest struct {
	CSRPEM string `json:"csr_pem"`
}

type CertRotateResponse struct {
	CertificatePEM string    `json:"certificate_pem"`
	CertExpiresAt  time.Time `json:"cert_expires_at"`
}

// ---------------------------------------------------------------------------
// Containers
// ---------------------------------------------------------------------------

type ContainerInfo struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Image   string            `json:"image"`
	State   string            `json:"state"`
	Status  string            `json:"status"`
	Created int64             `json:"created"`
	Labels  map[string]string `json:"labels"`
	Ports   []PortBinding     `json:"ports"`
	Kind    string            `json:"kind,omitempty"`
}

type PortBinding struct {
	HostIP        string `json:"host_ip,omitempty"`
	HostPort      int    `json:"host_port,omitempty"`
	ContainerPort int    `json:"container_port"`
	Protocol      string `json:"protocol"`
}

type ContainerActionRequest struct {
	Container string `json:"container"` // name or id
	Action    string `json:"action"`    // start, stop, restart, remove, kill
	Force     bool   `json:"force,omitempty"`
}

type ContainerStatsRequest struct {
	Containers []string `json:"containers"`
}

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

type ContainerLogsRequest struct {
	Container  string `json:"container"`
	Tail       int    `json:"tail"`
	Timestamps bool   `json:"timestamps,omitempty"`
}

type ContainerLogsResponse struct {
	Container string `json:"container"`
	Lines     string `json:"lines"`
}

// ---------------------------------------------------------------------------
// Deployment
// ---------------------------------------------------------------------------

// ExtensionDef carries runtime extension installation instructions rendered by
// the control plane into generated buildpack images.
type ExtensionDef struct {
	Install string            `json:"install"` // one or more Dockerfile instructions (newline separated)
	Env     map[string]string `json:"env,omitempty"`
}

type ResourceLimits struct {
	CPUs      float64 `json:"cpus"`
	MemoryMB  int64   `json:"memory_mb"`
	PidsLimit int64   `json:"pids_limit,omitempty"`
}

type VolumeMount struct {
	VolumeID  string `json:"volume_id,omitempty"`
	HostPath  string `json:"host_path"` // relative to the agent data dir, e.g. "volumes/<id>"
	MountPath string `json:"mount_path"`
	ReadOnly  bool   `json:"read_only,omitempty"`
}

type RegistryAuth struct {
	Server   string `json:"server"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type DeploySpec struct {
	DeploymentID       string                  `json:"deployment_id"`
	ApplicationID      string                  `json:"application_id"`
	Slug               string                  `json:"slug"`
	Name               string                  `json:"name"`
	BuildMethod        string                  `json:"build_method"`
	SourceType         string                  `json:"source_type"`
	RepoURL            string                  `json:"repo_url,omitempty"`
	RepoBranch         string                  `json:"repo_branch,omitempty"`
	CommitSHA          string                  `json:"commit_sha,omitempty"`
	GitHubToken        string                  `json:"github_token,omitempty"`
	ArtifactURL        string                  `json:"artifact_url,omitempty"`
	ArtifactSHA256     string                  `json:"artifact_sha256,omitempty"`
	DockerImage        string                  `json:"docker_image,omitempty"`
	DockerTag          string                  `json:"docker_tag,omitempty"`
	DockerfilePath     string                  `json:"dockerfile_path,omitempty"`
	BaseDirectory      string                  `json:"base_directory,omitempty"`
	BuildCommand       string                  `json:"build_command,omitempty"`
	StartCommand       string                  `json:"start_command,omitempty"`
	InstallCommand     string                  `json:"install_command,omitempty"`
	PublishDirectory   string                  `json:"publish_directory,omitempty"`
	Runtime            string                  `json:"runtime,omitempty"`
	RuntimeVersion     string                  `json:"runtime_version,omitempty"`
	Port               int                     `json:"port"`
	HealthCheckPath    string                  `json:"health_check_path,omitempty"`
	Replicas           int                     `json:"replicas"`
	Limits             ResourceLimits          `json:"limits"`
	RunAsUser          string                  `json:"run_as_user,omitempty"`
	RestartPolicy      string                  `json:"restart_policy,omitempty"`
	Env                map[string]string       `json:"env,omitempty"`
	BuildArgs          map[string]string       `json:"build_args,omitempty"`
	BuildEnv           map[string]string       `json:"build_env,omitempty"`
	Extensions         []string                `json:"extensions,omitempty"`
	ExtensionDefs      map[string]ExtensionDef `json:"extension_defs,omitempty"`
	ComposeFile        string                  `json:"compose_file,omitempty"`
	ComposeContent     string                  `json:"compose_content,omitempty"`
	Volumes            []VolumeMount           `json:"volumes,omitempty"`
	Registry           *RegistryAuth           `json:"registry,omitempty"`
	PreviousImage      string                  `json:"previous_image,omitempty"`
	ExistingContainers []string                `json:"existing_containers,omitempty"`
	AllowPrivileged    bool                    `json:"allow_privileged,omitempty"`
	// PublicAccess publishes the first replica on 0.0.0.0 with a host port
	// (returned as ReplicaInfo.PublicHostPort) for default IP:port access.
	PublicAccess bool `json:"public_access,omitempty"`
	// PublicPort asks the agent to keep using this public host port for the
	// first replica so the default access URL survives restarts, redeploys,
	// rollbacks and scaling. The agent falls back to a fresh port when it can
	// no longer be bound.
	PublicPort int `json:"public_port,omitempty"`
}

type ReplicaInfo struct {
	Index          int    `json:"index"`
	ContainerName  string `json:"container_name"`
	ContainerID    string `json:"container_id"`
	HostPort       int    `json:"host_port"`
	PublicHostPort int    `json:"public_host_port,omitempty"`
	Status         string `json:"status"`
}

type DeployResult struct {
	Status          string        `json:"status"` // running | failed
	ImageRef        string        `json:"image_ref,omitempty"`
	CommitSHA       string        `json:"commit_sha,omitempty"`
	CommitMessage   string        `json:"commit_message,omitempty"`
	RuntimeDetected string        `json:"runtime_detected,omitempty"`
	BuildMethodUsed string        `json:"build_method_used,omitempty"`
	Replicas        []ReplicaInfo `json:"replicas,omitempty"`
	Logs            string        `json:"logs,omitempty"`
}

type AppActionRequest struct {
	ApplicationID string   `json:"application_id"`
	Containers    []string `json:"containers"`
	Action        string   `json:"action"` // start, stop, restart, remove
	RemoveVolumes bool     `json:"remove_volumes,omitempty"`
}

// ---------------------------------------------------------------------------
// Workers
// ---------------------------------------------------------------------------

type WorkerDeploySpec struct {
	WorkerID      string            `json:"worker_id"`
	ApplicationID string            `json:"application_id"`
	Name          string            `json:"name"`
	Slug          string            `json:"slug"`
	Image         string            `json:"image"`
	Command       string            `json:"command"`
	Replicas      int               `json:"replicas"`
	Concurrency   int               `json:"concurrency"`
	Limits        ResourceLimits    `json:"limits"`
	RestartPolicy string            `json:"restart_policy"`
	Env           map[string]string `json:"env,omitempty"`
	RunAsUser     string            `json:"run_as_user,omitempty"`
	Existing      []string          `json:"existing,omitempty"`
}

type WorkerDeployResult struct {
	Containers []string `json:"containers"`
}

type WorkerActionRequest struct {
	WorkerID   string   `json:"worker_id"`
	Containers []string `json:"containers"`
	Action     string   `json:"action"` // start, stop, restart, remove
}

// ---------------------------------------------------------------------------
// Cron
// ---------------------------------------------------------------------------

type CronRunRequest struct {
	RunID      string            `json:"run_id"`
	Image      string            `json:"image"`
	Command    string            `json:"command"`
	Env        map[string]string `json:"env,omitempty"`
	Limits     ResourceLimits    `json:"limits"`
	RunAsUser  string            `json:"run_as_user,omitempty"`
	TimeoutSec int               `json:"timeout_sec"`
}

type CronRunResult struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
}

// ---------------------------------------------------------------------------
// Databases
// ---------------------------------------------------------------------------

type DatabaseCreateRequest struct {
	DatabaseID     string         `json:"database_id"`
	Type           string         `json:"type"` // postgres, mysql, mariadb, mongo, redis
	Version        string         `json:"version"`
	ContainerName  string         `json:"container_name"`
	DataSubdir     string         `json:"data_subdir"` // relative to databases dir
	DBName         string         `json:"db_name"`
	Username       string         `json:"username"`
	Password       string         `json:"password"`
	Limits         ResourceLimits `json:"limits"`
	ExternalAccess bool           `json:"external_access"`
	ExternalPort   int            `json:"external_port,omitempty"`
	Network        string         `json:"network,omitempty"`
}

type DatabaseCreateResult struct {
	ContainerID   string `json:"container_id"`
	ContainerName string `json:"container_name"`
	InternalPort  int    `json:"internal_port"`
	ExternalPort  int    `json:"external_port,omitempty"`
}

type DatabaseActionRequest struct {
	DatabaseID    string `json:"database_id"`
	ContainerName string `json:"container_name"`
	Type          string `json:"type"`
	Action        string `json:"action"` // start, stop, restart, remove
	DeleteData    bool   `json:"delete_data,omitempty"`
	DataSubdir    string `json:"data_subdir,omitempty"`
}

// BackupDestination describes where a backup archive is written.
type BackupDestination struct {
	Storage  string    `json:"storage"` // local | s3
	LocalDir string    `json:"local_dir,omitempty"`
	S3       *S3Config `json:"s3,omitempty"`
	Key      string    `json:"key"` // object key / file name
}

type S3Config struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
	UseSSL    bool   `json:"use_ssl"`
	Prefix    string `json:"prefix,omitempty"`
}

type DatabaseBackupRequest struct {
	BackupID      string            `json:"backup_id"`
	DatabaseID    string            `json:"database_id"`
	Type          string            `json:"type"`
	ContainerName string            `json:"container_name"`
	DBName        string            `json:"db_name"`
	Username      string            `json:"username"`
	Password      string            `json:"password"`
	DataSubdir    string            `json:"data_subdir,omitempty"` // redis only
	Destination   BackupDestination `json:"destination"`
}

type VolumeBackupRequest struct {
	BackupID    string            `json:"backup_id"`
	VolumeID    string            `json:"volume_id"`
	Subdir      string            `json:"subdir"` // volumes | databases
	Destination BackupDestination `json:"destination"`
}

type RestoreRequest struct {
	BackupID      string            `json:"backup_id"`
	Type          string            `json:"type"` // database | volume
	DatabaseID    string            `json:"database_id,omitempty"`
	DatabaseType  string            `json:"database_type,omitempty"`
	ContainerName string            `json:"container_name,omitempty"`
	DBName        string            `json:"db_name,omitempty"`
	Username      string            `json:"username,omitempty"`
	Password      string            `json:"password,omitempty"`
	Subdir        string            `json:"subdir,omitempty"` // volumes | databases
	TargetSubdir  string            `json:"target_subdir,omitempty"`
	Source        BackupDestination `json:"source"`
}

type BackupResult struct {
	FileName   string `json:"file_name"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256"`
	StorageRef string `json:"storage_ref"`
	Verified   bool   `json:"verified"`
}

// BackupDestinationRequest addresses an existing backup artifact on a node or in S3.
type BackupDestinationRequest struct {
	BackupID    string            `json:"backup_id"`
	Destination BackupDestination `json:"destination"`
}

type BackupVerifyResult struct {
	Verified  bool   `json:"verified"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	Error     string `json:"error,omitempty"`
}

// ---------------------------------------------------------------------------
// Reverse proxy
// ---------------------------------------------------------------------------

type ProxyCertificate struct {
	Domain  string `json:"domain"`
	CertPEM string `json:"cert_pem"`
	KeyPEM  string `json:"key_pem"`
}

type ProxyApplyRequest struct {
	Routes       []ProxyRoute       `json:"routes"`
	Certificates []ProxyCertificate `json:"certificates,omitempty"`
	AdminEmail   string             `json:"admin_email,omitempty"`
}

type ProxyRoute struct {
	Domain         string              `json:"domain"`
	Upstreams      []string            `json:"upstreams"` // http://127.0.0.1:20001
	SSLMode        string              `json:"ssl_mode"`  // auto, letsencrypt, custom, none
	RedirectTo     string              `json:"redirect_to,omitempty"`
	RedirectCode   int                 `json:"redirect_code,omitempty"`
	Headers        map[string]string   `json:"headers,omitempty"`
	RequestHeaders map[string][]string `json:"request_headers,omitempty"`
	BodyLimitMB    int                 `json:"body_limit_mb,omitempty"`
	TimeoutSec     int                 `json:"timeout_sec,omitempty"`
	WebSocket      bool                `json:"websocket,omitempty"`
	RateLimitRPS   int                 `json:"rate_limit_rps,omitempty"`
	BasicAuth      *ProxyBasicAuth     `json:"basic_auth,omitempty"`
}

type ProxyBasicAuth struct {
	Username string `json:"username"`
	Hash     string `json:"hash"` // bcrypt hash
}

type ProxyApplyResult struct {
	Applied      bool          `json:"applied"`
	Checksum     string        `json:"checksum"`
	CaddyRunning bool          `json:"caddy_running"`
	Skipped      bool          `json:"skipped,omitempty"`
	Certificates []ScannedCert `json:"certificates,omitempty"`
}

type ProxyStatusResult struct {
	CaddyRunning bool          `json:"caddy_running"`
	CaddyVersion string        `json:"caddy_version,omitempty"`
	Certificates []ScannedCert `json:"certificates,omitempty"`
}

type ScannedCert struct {
	Domain    string    `json:"domain"`
	Issuer    string    `json:"issuer,omitempty"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
}

// ---------------------------------------------------------------------------
// Files
// ---------------------------------------------------------------------------

type FileEntry struct {
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	IsDir     bool      `json:"is_dir"`
	Size      int64     `json:"size"`
	Mode      string    `json:"mode"`
	ModTime   time.Time `json:"mod_time"`
	IsSymlink bool      `json:"is_symlink,omitempty"`
}

type FileListRequest struct {
	Subdir string `json:"subdir"` // volumes | databases
	Volume string `json:"volume"` // volume id / subfolder
	Path   string `json:"path"`
}

type FileListResponse struct {
	Entries []FileEntry `json:"entries"`
	Usage   *DirUsage   `json:"usage,omitempty"`
}

type DirUsage struct {
	TotalBytes int64 `json:"total_bytes"`
	FileCount  int64 `json:"file_count"`
}

type FileReadRequest struct {
	Subdir   string `json:"subdir"`
	Volume   string `json:"volume"`
	Path     string `json:"path"`
	MaxBytes int64  `json:"max_bytes,omitempty"`
}

type FileReadResponse struct {
	Path      string `json:"path"`
	Content   string `json:"content"` // base64 for binary
	IsBinary  bool   `json:"is_binary"`
	Size      int64  `json:"size"`
	Mode      string `json:"mode"`
	Truncated bool   `json:"truncated,omitempty"`
}

type FileWriteRequest struct {
	Subdir  string `json:"subdir"`
	Volume  string `json:"volume"`
	Path    string `json:"path"`
	Content string `json:"content"` // base64
	Append  bool   `json:"append,omitempty"`
}

type FileMkdirRequest struct {
	Subdir string `json:"subdir"`
	Volume string `json:"volume"`
	Path   string `json:"path"`
}

type FileRenameRequest struct {
	Subdir string `json:"subdir"`
	Volume string `json:"volume"`
	From   string `json:"from"`
	To     string `json:"to"`
}

type FileDeleteRequest struct {
	Subdir    string `json:"subdir"`
	Volume    string `json:"volume"`
	Path      string `json:"path"`
	Recursive bool   `json:"recursive,omitempty"`
}

type FileChmodRequest struct {
	Subdir string `json:"subdir"`
	Volume string `json:"volume"`
	Path   string `json:"path"`
	Mode   string `json:"mode"` // octal e.g. "0644"
}

// Application container files: paths are relative to the container's working
// directory (normally /app, the project root). An empty path is the root.
type AppFileListRequest struct {
	Container string `json:"container"`
	Path      string `json:"path"`
}

type AppFileListResponse struct {
	Root    string      `json:"root"`
	Entries []FileEntry `json:"entries"`
}

type AppFileReadRequest struct {
	Container string `json:"container"`
	Path      string `json:"path"`
	MaxBytes  int64  `json:"max_bytes,omitempty"`
}

type AppFileWriteRequest struct {
	Container string `json:"container"`
	Path      string `json:"path"`
	Content   string `json:"content"` // base64
}

type AppFileMkdirRequest struct {
	Container string `json:"container"`
	Path      string `json:"path"`
}

type AppFileRenameRequest struct {
	Container string `json:"container"`
	From      string `json:"from"`
	To        string `json:"to"`
}

type AppFileDeleteRequest struct {
	Container string `json:"container"`
	Path      string `json:"path"`
	Recursive bool   `json:"recursive,omitempty"`
}

// ---------------------------------------------------------------------------
// Firewall, SSH keys, extensions, self-management
// ---------------------------------------------------------------------------

type FirewallRule struct {
	Action    string `json:"action"` // allow, deny, limit
	Protocol  string `json:"protocol"`
	PortStart int    `json:"port_start"`
	PortEnd   int    `json:"port_end"`
	Source    string `json:"source"`
	Enabled   bool   `json:"enabled"`
}

type FirewallApplyRequest struct {
	Rules           []FirewallRule `json:"rules"`
	SSHPort         int            `json:"ssh_port"`
	ExtraAllowPorts []int          `json:"extra_allow_ports,omitempty"`
}

type FirewallStatusResult struct {
	UFWInstalled bool   `json:"ufw_installed"`
	Active       bool   `json:"active"`
	Raw          string `json:"raw"`
}

type SSHKeysSyncRequest struct {
	Keys []string `json:"keys"`
}

type ExtensionInstallRequest struct {
	Key string `json:"key"`
}

type ExtensionStatus struct {
	Key       string `json:"key"`
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
	Error     string `json:"error,omitempty"`
}

type AgentUpdateRequest struct {
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature,omitempty"` // base64 Ed25519 signature over the raw artifact
	Version   string `json:"version,omitempty"`
}

type ImagePullRequest struct {
	Image    string        `json:"image"`
	Registry *RegistryAuth `json:"registry,omitempty"`
}

// LogsSubscribeRequest starts a container log stream (stream_id passed as "_stream_id" in params by the gateway layer).
type LogsSubscribeRequest struct {
	Containers []string `json:"containers"`
	Tail       int      `json:"tail"`
	Timestamps bool     `json:"timestamps,omitempty"`
}

// TerminalOpenRequest opens an interactive exec session (stream_id in "_stream_id").
type TerminalOpenRequest struct {
	Container string   `json:"container"`
	Cmd       []string `json:"cmd,omitempty"`
	Cols      int      `json:"cols"`
	Rows      int      `json:"rows"`
	User      string   `json:"user,omitempty"`
}

// TerminalInput is sent from the control plane to the agent for an open terminal.
type TerminalInput struct {
	StreamID string `json:"stream_id"`
	Type     string `json:"type"`           // input | resize | close
	Data     string `json:"data,omitempty"` // base64
	Cols     int    `json:"cols,omitempty"`
	Rows     int    `json:"rows,omitempty"`
}
