package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

type Node struct {
	ID              string          `db:"id" json:"id"`
	Name            string          `db:"name" json:"name"`
	PublicIP        string          `db:"public_ip" json:"public_ip"`
	PrivateIP       *string         `db:"private_ip" json:"private_ip"`
	SSHPort         int             `db:"ssh_port" json:"ssh_port"`
	AgentPort       int             `db:"agent_port" json:"agent_port"`
	Location        string          `db:"location" json:"location"`
	Description     string          `db:"description" json:"description"`
	Tags            []string        `db:"tags" json:"tags"`
	Labels          json.RawMessage `db:"labels" json:"labels"`
	Status          string          `db:"status" json:"status"`
	MaintenanceMode bool            `db:"maintenance_mode" json:"maintenance_mode"`
	Schedulable     bool            `db:"schedulable" json:"schedulable"`
	Drain           bool            `db:"drain" json:"drain"`
	AgentVersion    *string         `db:"agent_version" json:"agent_version"`
	OSInfo          *string         `db:"os_info" json:"os_info"`
	Arch            *string         `db:"arch" json:"arch"`
	Hostname        *string         `db:"hostname" json:"hostname"`
	DockerVersion   *string         `db:"docker_version" json:"docker_version"`
	CaddyVersion    *string         `db:"caddy_version" json:"caddy_version"`
	Capabilities    json.RawMessage `db:"capabilities" json:"capabilities"`
	CPUCores        *int            `db:"cpu_cores" json:"cpu_cores"`
	TotalMemoryMB   *int64          `db:"total_memory_mb" json:"total_memory_mb"`
	TotalDiskMB     *int64          `db:"total_disk_mb" json:"total_disk_mb"`
	CaddyStatus     *string         `db:"caddy_status" json:"caddy_status"`
	LastHeartbeatAt *time.Time      `db:"last_heartbeat_at" json:"last_heartbeat_at"`
	EnrolledAt      *time.Time      `db:"enrolled_at" json:"enrolled_at"`
	DisabledAt      *time.Time      `db:"disabled_at" json:"disabled_at"`
	CreatedAt       time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt       time.Time       `db:"updated_at" json:"updated_at"`
	DeletedAt       *time.Time      `db:"deleted_at" json:"deleted_at,omitempty"`
	Connected       bool            `db:"-" json:"connected"`
}

const nodeCols = `id, name, public_ip, private_ip, ssh_port, agent_port, location, description, tags, labels, status,
	maintenance_mode, schedulable, drain, agent_version, os_info, arch, hostname, docker_version, caddy_version,
	capabilities, cpu_cores, total_memory_mb, total_disk_mb, caddy_status, last_heartbeat_at, enrolled_at,
	disabled_at, created_at, updated_at, deleted_at`

func (s *Store) ListNodes(ctx context.Context) ([]Node, error) {
	return collectAll[Node](s.Pool.Query(ctx, `SELECT `+nodeCols+` FROM nodes WHERE deleted_at IS NULL ORDER BY created_at ASC`))
}

func (s *Store) NodeByID(ctx context.Context, id string) (*Node, error) {
	return collectOne[Node](s.Pool.Query(ctx, `SELECT `+nodeCols+` FROM nodes WHERE id = $1 AND deleted_at IS NULL`, id))
}

func (s *Store) NodeByName(ctx context.Context, name string) (*Node, error) {
	return collectOne[Node](s.Pool.Query(ctx, `SELECT `+nodeCols+` FROM nodes WHERE name = $1 AND deleted_at IS NULL`, name))
}

func (s *Store) CreateNode(ctx context.Context, name, publicIP string, privateIP *string, sshPort, agentPort int, location, description string, tags []string, labels json.RawMessage) (*Node, error) {
	if tags == nil {
		tags = []string{}
	}
	if len(labels) == 0 {
		labels = json.RawMessage(`{}`)
	}
	return collectOne[Node](s.Pool.Query(ctx,
		`INSERT INTO nodes (name, public_ip, private_ip, ssh_port, agent_port, location, description, tags, labels)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+nodeCols,
		name, publicIP, privateIP, sshPort, agentPort, location, description, tags, labels))
}

func (s *Store) UpdateNode(ctx context.Context, id, name, publicIP string, privateIP *string, sshPort, agentPort int, location, description string, tags []string, labels json.RawMessage) (*Node, error) {
	if tags == nil {
		tags = []string{}
	}
	if len(labels) == 0 {
		labels = json.RawMessage(`{}`)
	}
	return collectOne[Node](s.Pool.Query(ctx,
		`UPDATE nodes SET name=$2, public_ip=$3, private_ip=$4, ssh_port=$5, agent_port=$6, location=$7, description=$8, tags=$9, labels=$10, updated_at=now()
		 WHERE id=$1 AND deleted_at IS NULL RETURNING `+nodeCols,
		id, name, publicIP, privateIP, sshPort, agentPort, location, description, tags, labels))
}

// UpdateNodeEnrollmentInfo stores details reported by the agent at enrollment.
func (s *Store) UpdateNodeEnrollmentInfo(ctx context.Context, id, hostname, osInfo, arch, agentVersion string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE nodes SET hostname=$2, os_info=$3, arch=$4, agent_version=$5, enrolled_at=now(), updated_at=now() WHERE id=$1`,
		id, hostname, osInfo, arch, agentVersion)
	return err
}

// NodeRuntimeInfo is the runtime information reported by the agent.
type NodeRuntimeInfo struct {
	AgentVersion  string
	OSInfo        string
	Arch          string
	Hostname      string
	DockerVersion string
	CaddyVersion  string
	CaddyStatus   string
	CPUCores      int
	TotalMemoryMB int64
	TotalDiskMB   int64
	Capabilities  json.RawMessage
}

func (s *Store) UpdateNodeRuntimeInfo(ctx context.Context, id string, info NodeRuntimeInfo) error {
	if len(info.Capabilities) == 0 {
		info.Capabilities = json.RawMessage(`{}`)
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE nodes SET agent_version = COALESCE(NULLIF($2,''), agent_version), os_info = COALESCE(NULLIF($3,''), os_info),
		       arch = COALESCE(NULLIF($4,''), arch), hostname = COALESCE(NULLIF($5,''), hostname),
		       docker_version = COALESCE(NULLIF($6,''), docker_version), caddy_version = COALESCE(NULLIF($7,''), caddy_version),
		       caddy_status = COALESCE(NULLIF($8,''), caddy_status), cpu_cores = COALESCE(NULLIF($9,0), cpu_cores),
		       total_memory_mb = COALESCE(NULLIF($10,0), total_memory_mb), total_disk_mb = COALESCE(NULLIF($11,0), total_disk_mb),
		       capabilities = CASE WHEN $12::jsonb = '{}'::jsonb THEN capabilities ELSE $12::jsonb END,
		       updated_at = now()
		WHERE id = $1`,
		id, info.AgentVersion, info.OSInfo, info.Arch, info.Hostname, info.DockerVersion, info.CaddyVersion, info.CaddyStatus,
		info.CPUCores, info.TotalMemoryMB, info.TotalDiskMB, string(info.Capabilities))
	return err
}

func (s *Store) SetNodeStatus(ctx context.Context, id, status string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE nodes SET status = $2, updated_at = now() WHERE id = $1 AND deleted_at IS NULL`, id, status)
	return err
}

// SetNodePresence updates status when the agent connects/disconnects, leaving
// disabled and pending nodes untouched.
func (s *Store) SetNodePresence(ctx context.Context, id string, online bool) error {
	if online {
		_, err := s.Pool.Exec(ctx, `
			UPDATE nodes SET status = CASE WHEN maintenance_mode THEN 'maintenance' ELSE 'online' END,
			       last_heartbeat_at = now(), updated_at = now()
			WHERE id = $1 AND deleted_at IS NULL AND status IN ('pending','offline','online','maintenance')`, id)
		return err
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE nodes SET status = 'offline', updated_at = now()
		WHERE id = $1 AND deleted_at IS NULL AND status IN ('online','offline')`, id)
	return err
}

func (s *Store) TouchNodeHeartbeat(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE nodes SET last_heartbeat_at = now() WHERE id = $1`, id)
	return err
}

// UpdateNodeFlags updates operational flags and recomputes the status field.
func (s *Store) UpdateNodeFlags(ctx context.Context, id string, maintenance, schedulable, drain bool) (*Node, error) {
	return collectOne[Node](s.Pool.Query(ctx, `
		UPDATE nodes SET maintenance_mode = $2, schedulable = $3, drain = $4,
		       status = CASE
		           WHEN status IN ('disabled','pending') THEN status
		           WHEN $2 THEN 'maintenance'
		           WHEN last_heartbeat_at IS NOT NULL AND last_heartbeat_at > now() - interval '90 seconds' THEN 'online'
		           ELSE 'offline' END,
		       updated_at = now()
		WHERE id = $1 AND deleted_at IS NULL RETURNING `+nodeCols, id, maintenance, schedulable, drain))
}

func (s *Store) SetNodeDisabled(ctx context.Context, id string, disabled bool, connected bool) error {
	if disabled {
		_, err := s.Pool.Exec(ctx, `UPDATE nodes SET status = 'disabled', disabled_at = now(), updated_at = now() WHERE id = $1 AND deleted_at IS NULL`, id)
		return err
	}
	status := "offline"
	if connected {
		status = "online"
	}
	_, err := s.Pool.Exec(ctx, `UPDATE nodes SET status = $2, disabled_at = NULL, updated_at = now() WHERE id = $1 AND deleted_at IS NULL`, id, status)
	return err
}

// SoftDeleteNode removes a node from the platform without touching any workloads.
func (s *Store) SoftDeleteNode(ctx context.Context, id string) error {
	return s.WithTx(ctx, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `SELECT name FROM nodes WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&name); err != nil {
			if err == pgx.ErrNoRows {
				return ErrNotFound
			}
			return err
		}
		newName := name + " (removed " + time.Now().UTC().Format("20060102-150405") + ")"
		_, err := tx.Exec(ctx, `UPDATE nodes SET deleted_at = now(), status = 'disabled', name = $2, updated_at = now() WHERE id = $1`, id, newName)
		return err
	})
}

// MarkStaleNodesOffline marks online nodes with stale heartbeats as offline and returns them.
func (s *Store) MarkStaleNodesOffline(ctx context.Context, staleAfter time.Duration) ([]Node, error) {
	return collectAll[Node](s.Pool.Query(ctx, `
		UPDATE nodes SET status = 'offline', updated_at = now()
		WHERE deleted_at IS NULL AND status IN ('online')
		  AND (last_heartbeat_at IS NULL OR last_heartbeat_at < now() - ($1 * interval '1 second'))
		RETURNING `+nodeCols, int(staleAfter.Seconds())))
}

// ---------------------------------------------------------------------------
// Enrollment tokens & credentials
// ---------------------------------------------------------------------------

type EnrollmentToken struct {
	ID          string     `db:"id" json:"id"`
	NodeID      string     `db:"node_id" json:"node_id"`
	TokenHash   string     `db:"token_hash" json:"-"`
	TokenPrefix string     `db:"token_prefix" json:"token_prefix"`
	ExpiresAt   time.Time  `db:"expires_at" json:"expires_at"`
	UsedAt      *time.Time `db:"used_at" json:"used_at"`
	CreatedBy   *string    `db:"created_by" json:"created_by"`
	CreatedAt   time.Time  `db:"created_at" json:"created_at"`
}

const enrollmentCols = `id, node_id, token_hash, token_prefix, expires_at, used_at, created_by, created_at`

// CreateEnrollmentToken invalidates any previous unused tokens for the node and creates a new one.
func (s *Store) CreateEnrollmentToken(ctx context.Context, nodeID, prefix, hash string, expiresAt time.Time, createdBy string) (*EnrollmentToken, error) {
	var tok *EnrollmentToken
	err := s.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM node_enrollment_tokens WHERE node_id = $1 AND used_at IS NULL`, nodeID); err != nil {
			return err
		}
		t, err := collectOne[EnrollmentToken](tx.Query(ctx,
			`INSERT INTO node_enrollment_tokens (node_id, token_hash, token_prefix, expires_at, created_by) VALUES ($1,$2,$3,$4,$5) RETURNING `+enrollmentCols,
			nodeID, hash, prefix, expiresAt, createdBy))
		if err != nil {
			return err
		}
		tok = t
		return nil
	})
	return tok, err
}

func (s *Store) LatestEnrollmentToken(ctx context.Context, nodeID string) (*EnrollmentToken, error) {
	return collectOne[EnrollmentToken](s.Pool.Query(ctx,
		`SELECT `+enrollmentCols+` FROM node_enrollment_tokens WHERE node_id = $1 ORDER BY created_at DESC LIMIT 1`, nodeID))
}

type NodeCredential struct {
	ID            string     `db:"id" json:"id"`
	NodeID        string     `db:"node_id" json:"node_id"`
	CertSerial    string     `db:"cert_serial" json:"cert_serial"`
	CertPEM       string     `db:"cert_pem" json:"-"`
	CertExpiresAt time.Time  `db:"cert_expires_at" json:"cert_expires_at"`
	RevokedAt     *time.Time `db:"revoked_at" json:"revoked_at"`
	RotatedAt     *time.Time `db:"rotated_at" json:"rotated_at"`
	CreatedAt     time.Time  `db:"created_at" json:"created_at"`
}

const credentialCols = `id, node_id, cert_serial, cert_pem, cert_expires_at, revoked_at, rotated_at, created_at`

func (s *Store) CreateNodeCredential(ctx context.Context, nodeID, serial, certPEM string, expiresAt time.Time) (*NodeCredential, error) {
	return collectOne[NodeCredential](s.Pool.Query(ctx,
		`INSERT INTO node_credentials (node_id, cert_serial, cert_pem, cert_expires_at) VALUES ($1,$2,$3,$4) RETURNING `+credentialCols,
		nodeID, serial, certPEM, expiresAt))
}

func (s *Store) NodeCredentialBySerial(ctx context.Context, serial string) (*NodeCredential, error) {
	return collectOne[NodeCredential](s.Pool.Query(ctx, `SELECT `+credentialCols+` FROM node_credentials WHERE cert_serial = $1`, serial))
}

func (s *Store) ListNodeCredentials(ctx context.Context, nodeID string) ([]NodeCredential, error) {
	return collectAll[NodeCredential](s.Pool.Query(ctx, `SELECT `+credentialCols+` FROM node_credentials WHERE node_id = $1 ORDER BY created_at DESC`, nodeID))
}

func (s *Store) RevokeNodeCredentials(ctx context.Context, nodeID string) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE node_credentials SET revoked_at = now() WHERE node_id = $1 AND revoked_at IS NULL`, nodeID)
	return tag.RowsAffected(), err
}

func (s *Store) RevokeNodeCredential(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE node_credentials SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, id)
	return err
}

// ConsumeEnrollmentToken atomically validates and marks a token as used, returning
// the token row. It returns ErrNotFound when the token is unknown, expired or used.
func (s *Store) ConsumeEnrollmentToken(ctx context.Context, hash string) (*EnrollmentToken, error) {
	return collectOne[EnrollmentToken](s.Pool.Query(ctx, `
		UPDATE node_enrollment_tokens SET used_at = now()
		WHERE token_hash = $1 AND used_at IS NULL AND expires_at > now()
		RETURNING `+enrollmentCols, hash))
}

// ---------------------------------------------------------------------------
// Metrics
// ---------------------------------------------------------------------------

type NodeMetric struct {
	ID                int64     `db:"id" json:"id"`
	NodeID            string    `db:"node_id" json:"node_id"`
	TS                time.Time `db:"ts" json:"ts"`
	CPUPercent        float64   `db:"cpu_percent" json:"cpu_percent"`
	MemUsedMB         int64     `db:"mem_used_mb" json:"mem_used_mb"`
	MemTotalMB        int64     `db:"mem_total_mb" json:"mem_total_mb"`
	DiskUsedMB        int64     `db:"disk_used_mb" json:"disk_used_mb"`
	DiskTotalMB       int64     `db:"disk_total_mb" json:"disk_total_mb"`
	NetRxBytes        int64     `db:"net_rx_bytes" json:"net_rx_bytes"`
	NetTxBytes        int64     `db:"net_tx_bytes" json:"net_tx_bytes"`
	Load1             float32   `db:"load1" json:"load1"`
	Load5             float32   `db:"load5" json:"load5"`
	Load15            float32   `db:"load15" json:"load15"`
	UptimeSeconds     int64     `db:"uptime_seconds" json:"uptime_seconds"`
	ContainerCount    int       `db:"container_count" json:"container_count"`
	RunningContainers int       `db:"running_containers" json:"running_containers"`
	DockerOK          bool      `db:"docker_ok" json:"docker_ok"`
}

const nodeMetricCols = `id, node_id, ts, cpu_percent, mem_used_mb, mem_total_mb, disk_used_mb, disk_total_mb,
	net_rx_bytes, net_tx_bytes, load1, load5, load15, uptime_seconds, container_count, running_containers, docker_ok`

func (s *Store) InsertNodeMetric(ctx context.Context, nodeID string, m NodeMetric) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO node_metrics (node_id, ts, cpu_percent, mem_used_mb, mem_total_mb, disk_used_mb, disk_total_mb,
		       net_rx_bytes, net_tx_bytes, load1, load5, load15, uptime_seconds, container_count, running_containers, docker_ok)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		nodeID, m.TS, m.CPUPercent, m.MemUsedMB, m.MemTotalMB, m.DiskUsedMB, m.DiskTotalMB, m.NetRxBytes, m.NetTxBytes,
		m.Load1, m.Load5, m.Load15, m.UptimeSeconds, m.ContainerCount, m.RunningContainers, m.DockerOK)
	return err
}

func (s *Store) LatestNodeMetric(ctx context.Context, nodeID string) (*NodeMetric, error) {
	return collectOne[NodeMetric](s.Pool.Query(ctx,
		`SELECT `+nodeMetricCols+` FROM node_metrics WHERE node_id = $1 ORDER BY ts DESC LIMIT 1`, nodeID))
}

// NodeMetricsSince returns raw points, downsampled by bucketSeconds to bound row counts.
func (s *Store) NodeMetricsSince(ctx context.Context, nodeID string, since time.Time, bucketSeconds int) ([]NodeMetric, error) {
	if bucketSeconds <= 0 {
		bucketSeconds = 1
	}
	return collectAll[NodeMetric](s.Pool.Query(ctx, `
		SELECT min(id) AS id, node_id, to_timestamp(floor(extract(epoch FROM ts) / $3) * $3) AS ts,
		       avg(cpu_percent)::real AS cpu_percent, avg(mem_used_mb)::bigint AS mem_used_mb, max(mem_total_mb) AS mem_total_mb,
		       avg(disk_used_mb)::bigint AS disk_used_mb, max(disk_total_mb) AS disk_total_mb,
		       max(net_rx_bytes) AS net_rx_bytes, max(net_tx_bytes) AS net_tx_bytes,
		       avg(load1)::real AS load1, avg(load5)::real AS load5, avg(load15)::real AS load15,
		       max(uptime_seconds) AS uptime_seconds, max(container_count) AS container_count, max(running_containers) AS running_containers,
		       bool_and(docker_ok) AS docker_ok
		FROM node_metrics WHERE node_id = $1 AND ts >= $2
		GROUP BY node_id, floor(extract(epoch FROM ts) / $3)
		ORDER BY ts ASC`, nodeID, since, bucketSeconds))
}

func (s *Store) PruneNodeMetrics(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM node_metrics WHERE ts < $1`, before)
	return tag.RowsAffected(), err
}

// ClusterMetricPoint is an aggregated point across all nodes for the dashboard.
type ClusterMetricPoint struct {
	TS          time.Time `db:"ts" json:"ts"`
	CPUPercent  float64   `db:"cpu_percent" json:"cpu_percent"`
	MemUsedMB   int64     `db:"mem_used_mb" json:"mem_used_mb"`
	MemTotalMB  int64     `db:"mem_total_mb" json:"mem_total_mb"`
	DiskUsedMB  int64     `db:"disk_used_mb" json:"disk_used_mb"`
	DiskTotalMB int64     `db:"disk_total_mb" json:"disk_total_mb"`
}

// ClusterMetricsSince returns bucketed cluster-wide averages.
func (s *Store) ClusterMetricsSince(ctx context.Context, since time.Time, bucketSeconds int) ([]ClusterMetricPoint, error) {
	if bucketSeconds <= 0 {
		bucketSeconds = 60
	}
	return collectAll[ClusterMetricPoint](s.Pool.Query(ctx, `
		SELECT to_timestamp(floor(extract(epoch FROM m.ts) / $2) * $2) AS ts,
		       avg(m.cpu_percent)::float8 AS cpu_percent,
		       avg(m.mem_used_mb)::bigint AS mem_used_mb, sum(m.mem_total_mb)::bigint AS mem_total_mb,
		       avg(m.disk_used_mb)::bigint AS disk_used_mb, sum(m.disk_total_mb)::bigint AS disk_total_mb
		FROM node_metrics m JOIN nodes n ON n.id = m.node_id AND n.deleted_at IS NULL
		WHERE m.ts >= $1
		GROUP BY 1 ORDER BY 1 ASC`, since, bucketSeconds))
}

// ---------------------------------------------------------------------------
// Node commands (audit of gateway operations)
// ---------------------------------------------------------------------------

type NodeCommand struct {
	ID          string          `db:"id" json:"id"`
	NodeID      string          `db:"node_id" json:"node_id"`
	Kind        string          `db:"kind" json:"kind"`
	Params      json.RawMessage `db:"params" json:"params"`
	Status      string          `db:"status" json:"status"`
	Result      json.RawMessage `db:"result" json:"result"`
	Error       *string         `db:"error" json:"error"`
	RequestedBy *string         `db:"requested_by" json:"requested_by"`
	DurationMs  *int            `db:"duration_ms" json:"duration_ms"`
	CreatedAt   time.Time       `db:"created_at" json:"created_at"`
	FinishedAt  *time.Time      `db:"finished_at" json:"finished_at"`
}

const nodeCommandCols = `id, node_id, kind, params, status, result, error, requested_by, duration_ms, created_at, finished_at`

func (s *Store) CreateNodeCommand(ctx context.Context, nodeID, kind string, params json.RawMessage, requestedBy *string) (*NodeCommand, error) {
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}
	return collectOne[NodeCommand](s.Pool.Query(ctx,
		`INSERT INTO node_commands (node_id, kind, params, status, requested_by) VALUES ($1,$2,$3,'pending',$4) RETURNING `+nodeCommandCols,
		nodeID, kind, params, requestedBy))
}

func (s *Store) FinishNodeCommand(ctx context.Context, id, status string, result json.RawMessage, errMsg *string, durationMs int) error {
	if len(result) == 0 {
		result = json.RawMessage(`{}`)
	}
	_, err := s.Pool.Exec(ctx,
		`UPDATE node_commands SET status=$2, result=$3, error=$4, duration_ms=$5, finished_at=now() WHERE id=$1`,
		id, status, result, errMsg, durationMs)
	return err
}

func (s *Store) ListNodeCommands(ctx context.Context, nodeID string, limit int) ([]NodeCommand, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return collectAll[NodeCommand](s.Pool.Query(ctx,
		`SELECT `+nodeCommandCols+` FROM node_commands WHERE node_id = $1 ORDER BY created_at DESC LIMIT $2`, nodeID, limit))
}

// ---------------------------------------------------------------------------
// Containers snapshot
// ---------------------------------------------------------------------------

type Container struct {
	ID            string          `db:"id" json:"id"`
	NodeID        string          `db:"node_id" json:"node_id,omitempty"`
	DockerID      string          `db:"docker_id" json:"docker_id"`
	ContainerName string          `db:"container_name" json:"container_name"`
	Image         string          `db:"image" json:"image"`
	State         string          `db:"state" json:"state"`
	Status        string          `db:"status" json:"status"`
	Kind          string          `db:"kind" json:"kind"`
	ApplicationID *string         `db:"application_id" json:"application_id"`
	DatabaseID    *string         `db:"database_id" json:"database_id"`
	WorkerID      *string         `db:"worker_id" json:"worker_id"`
	Labels        json.RawMessage `db:"labels" json:"labels"`
	Ports         json.RawMessage `db:"ports" json:"ports"`
	CreatedAt     time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt     time.Time       `db:"updated_at" json:"updated_at"`
	// Joined fields
	NodeName string `db:"node_name" json:"node_name,omitempty"`
}

const containerCols = `id, node_id, docker_id, container_name, image, state, status, kind, application_id, database_id, worker_id, labels, ports, created_at, updated_at`

// ReplaceNodeContainers replaces the container snapshot for a node.
func (s *Store) ReplaceNodeContainers(ctx context.Context, nodeID string, list []Container) error {
	return s.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM containers WHERE node_id = $1`, nodeID); err != nil {
			return err
		}
		for _, c := range list {
			labels := c.Labels
			if len(labels) == 0 {
				labels = json.RawMessage(`{}`)
			}
			ports := c.Ports
			if len(ports) == 0 {
				ports = json.RawMessage(`[]`)
			}
			_, err := tx.Exec(ctx, `
				INSERT INTO containers (node_id, docker_id, container_name, image, state, status, kind, application_id, database_id, worker_id, labels, ports)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
				nodeID, c.DockerID, c.ContainerName, c.Image, c.State, c.Status, c.Kind, c.ApplicationID, c.DatabaseID, c.WorkerID, labels, ports)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) ListContainers(ctx context.Context, nodeID string) ([]Container, error) {
	if nodeID != "" {
		return collectAll[Container](s.Pool.Query(ctx,
			`SELECT c.id, c.node_id, c.docker_id, c.container_name, c.image, c.state, c.status, c.kind, c.application_id, c.database_id, c.worker_id,
			        c.labels, c.ports, c.created_at, c.updated_at, n.name AS node_name
			 FROM containers c JOIN nodes n ON n.id = c.node_id WHERE c.node_id = $1 ORDER BY c.container_name`, nodeID))
	}
	return collectAll[Container](s.Pool.Query(ctx,
		`SELECT c.id, c.node_id, c.docker_id, c.container_name, c.image, c.state, c.status, c.kind, c.application_id, c.database_id, c.worker_id,
		        c.labels, c.ports, c.created_at, c.updated_at, n.name AS node_name
		 FROM containers c JOIN nodes n ON n.id = c.node_id WHERE n.deleted_at IS NULL ORDER BY n.name, c.container_name`))
}
