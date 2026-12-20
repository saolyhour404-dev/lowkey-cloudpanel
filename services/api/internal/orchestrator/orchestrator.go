// Package orchestrator contains the control plane's business logic: scheduling,
// deployments, reverse proxy sync, databases, workers, cron, backups, alerts,
// GitHub integration and background jobs.
package orchestrator

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/config"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/gateway"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/queue"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/realtime"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// Orchestrator is the service layer used by HTTP handlers and background jobs.
type Orchestrator struct {
	cfg  *config.Config
	st   *store.Store
	box  *crypto.Box
	ca   *crypto.CA
	gw   *gateway.Gateway
	hub  *realtime.Hub
	q    *queue.Manager
	log  *slog.Logger
	http *http.Client

	artifactSecret []byte

	streamsMu sync.RWMutex
	streams   map[string]func(*protocol.Envelope)

	ghMu          sync.Mutex
	ghTokens      map[int64]cachedToken
	deployLocksMu sync.Mutex
	deployLocks   map[string]*sync.Mutex

	hookSem chan struct{}
}

type cachedToken struct {
	token  string
	expiry time.Time
}

// New constructs an Orchestrator.
func New(cfg *config.Config, st *store.Store, box *crypto.Box, ca *crypto.CA, gw *gateway.Gateway, hub *realtime.Hub, q *queue.Manager, log *slog.Logger) *Orchestrator {
	secret := sha256.Sum256(append([]byte("lowkey-artifact-token:"), cfg.MasterKey...))
	return &Orchestrator{
		cfg:            cfg,
		st:             st,
		box:            box,
		ca:             ca,
		gw:             gw,
		hub:            hub,
		q:              q,
		log:            log,
		http:           &http.Client{Timeout: 15 * time.Second},
		artifactSecret: secret[:],
		streams:        map[string]func(*protocol.Envelope){},
		ghTokens:       map[int64]cachedToken{},
		deployLocks:    map[string]*sync.Mutex{},
		hookSem:        make(chan struct{}, 8),
	}
}

// Store exposes the store to handlers that need direct queries.
func (o *Orchestrator) Store() *store.Store { return o.st }

// Hub exposes the realtime hub.
func (o *Orchestrator) Hub() *realtime.Hub { return o.hub }

// Queue exposes the background queue.
func (o *Orchestrator) Queue() *queue.Manager { return o.q }

// Config exposes the configuration.
func (o *Orchestrator) Config() *config.Config { return o.cfg }

// RegisterStream associates a stream ID (deployment, log or terminal) with an event handler.
// The returned function unregisters the stream.
func (o *Orchestrator) RegisterStream(id string, fn func(*protocol.Envelope)) func() {
	o.streamsMu.Lock()
	o.streams[id] = fn
	o.streamsMu.Unlock()
	return func() {
		o.streamsMu.Lock()
		delete(o.streams, id)
		o.streamsMu.Unlock()
	}
}

func (o *Orchestrator) streamFor(id string) func(*protocol.Envelope) {
	o.streamsMu.RLock()
	defer o.streamsMu.RUnlock()
	return o.streams[id]
}

// ---------------------------------------------------------------------------
// Agent event handling
// ---------------------------------------------------------------------------

// OnAgentEvent is invoked by the gateway for every event pushed by an agent.
func (o *Orchestrator) OnAgentEvent(nodeID string, env *protocol.Envelope) {
	switch env.Method {
	case protocol.EventMetrics:
		o.handleMetricsEvent(nodeID, env.Params)
	case protocol.EventDeployProgress:
		o.handleDeployProgressEvent(nodeID, env.Params)
	case protocol.EventStreamData, protocol.EventStreamEnd, protocol.EventTerminalInput:
		var ref struct {
			StreamID string `json:"stream_id"`
		}
		if json.Unmarshal(env.Params, &ref) == nil && ref.StreamID != "" {
			if fn := o.streamFor(ref.StreamID); fn != nil {
				fn(env)
			}
		}
	case protocol.EventNodeEvent:
		var evt struct {
			Level   string `json:"level"`
			Message string `json:"message"`
		}
		if json.Unmarshal(env.Params, &evt) == nil && evt.Message != "" {
			_ = o.st.InsertLog(context.Background(), "agent", evt.Level, &nodeID, nil, evt.Message, nil)
			o.hub.Publish(context.Background(), "logs:system", "log", map[string]any{"source": "agent", "level": evt.Level, "message": evt.Message, "node_id": nodeID})
		}
	default:
		o.log.Debug("unhandled agent event", "node_id", nodeID, "method", env.Method)
	}
}

// OnAgentConnect runs when an agent establishes an mTLS session.
func (o *Orchestrator) OnAgentConnect(nodeID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	o.log.Info("agent connected, syncing", "node_id", nodeID)

	// Fetch fresh node info (also fills capabilities that the scheduler uses).
	if raw, err := o.callAgent(ctx, nodeID, protocol.MNodeInfo, nil, 15*time.Second); err == nil {
		var info protocol.NodeInfo
		if json.Unmarshal(raw, &info) == nil {
			o.applyNodeInfo(ctx, nodeID, &info)
		}
	} else {
		o.log.Warn("node.info failed", "node_id", nodeID, "error", err)
	}

	// Push desired reverse-proxy configuration, then scan certificates.
	if err := o.SyncNodeProxy(ctx, nodeID, nil); err != nil {
		o.log.Warn("initial proxy sync failed", "node_id", nodeID, "error", err)
	}
	if raw, err := o.callAgent(ctx, nodeID, protocol.MProxyStatus, nil, 20*time.Second); err == nil {
		var res protocol.ProxyStatusResult
		if json.Unmarshal(raw, &res) == nil {
			o.RecordScannedCertificates(nodeID, res.Certificates)
		}
	}
	o.hub.Publish(ctx, "nodes", "node.updated", map[string]any{"node_id": nodeID})
}

// OnAgentDisconnect runs when an agent session closes.
func (o *Orchestrator) OnAgentDisconnect(nodeID string) {
	o.log.Warn("agent disconnected", "node_id", nodeID)
}

func (o *Orchestrator) applyNodeInfo(ctx context.Context, nodeID string, info *protocol.NodeInfo) {
	caps, _ := json.Marshal(info.Capabilities)
	_ = o.st.UpdateNodeRuntimeInfo(ctx, nodeID, store.NodeRuntimeInfo{
		AgentVersion:  info.AgentVersion,
		OSInfo:        info.OSInfo,
		Arch:          info.Arch,
		Hostname:      info.Hostname,
		DockerVersion: info.DockerVersion,
		CaddyVersion:  info.CaddyVersion,
		CPUCores:      info.CPUCores,
		TotalMemoryMB: info.TotalMemoryMB,
		TotalDiskMB:   info.TotalDiskMB,
		Capabilities:  caps,
	})
}

func (o *Orchestrator) handleMetricsEvent(nodeID string, params json.RawMessage) {
	var m protocol.MetricsSnapshot
	if err := json.Unmarshal(params, &m); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ts := m.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	_ = o.st.InsertNodeMetric(ctx, nodeID, store.NodeMetric{
		TS: ts, CPUPercent: m.CPUPercent, MemUsedMB: m.MemUsedMB, MemTotalMB: m.MemTotalMB,
		DiskUsedMB: m.DiskUsedMB, DiskTotalMB: m.DiskTotalMB, NetRxBytes: m.NetRxBytes, NetTxBytes: m.NetTxBytes,
		Load1: float32(m.Load1), Load5: float32(m.Load5), Load15: float32(m.Load15), UptimeSeconds: m.UptimeSeconds,
		ContainerCount: m.ContainerCount, RunningContainers: m.RunningContainers, DockerOK: m.DockerOK,
	})
	_ = o.st.TouchNodeHeartbeat(ctx, nodeID)
	if m.Info != nil {
		o.applyNodeInfo(ctx, nodeID, m.Info)
	}
	if m.Capabilities != nil {
		caps, _ := json.Marshal(m.Capabilities)
		_ = o.st.UpdateNodeRuntimeInfo(ctx, nodeID, store.NodeRuntimeInfo{
			AgentVersion: m.AgentVersion, CaddyStatus: m.CaddyStatus, Capabilities: caps,
		})
	}
	o.hub.Publish(ctx, "nodes", "node.metrics", map[string]any{
		"node_id": nodeID, "cpu_percent": m.CPUPercent, "mem_used_mb": m.MemUsedMB, "mem_total_mb": m.MemTotalMB,
		"disk_used_mb": m.DiskUsedMB, "disk_total_mb": m.DiskTotalMB, "ts": ts, "docker_ok": m.DockerOK,
		"container_count": m.ContainerCount, "running_containers": m.RunningContainers,
	})
}

// ---------------------------------------------------------------------------
// Agent RPC helper with command auditing
// ---------------------------------------------------------------------------

// callAgent performs an RPC and records it in node_commands. It is used for
// operations initiated by user requests (audited as one unit by the handler).
func (o *Orchestrator) callAgent(ctx context.Context, nodeID, method string, params any, timeout time.Duration, requestedBy ...*string) (json.RawMessage, error) {
	var actor *string
	if len(requestedBy) > 0 {
		actor = requestedBy[0]
	}
	rawParams, _ := json.Marshal(params)
	if params == nil {
		rawParams = []byte(`{}`)
	}
	cmd, err := o.st.CreateNodeCommand(ctx, nodeID, method, rawParams, actor)
	if err == nil {
		_, _ = o.st.Pool.Exec(ctx, `UPDATE node_commands SET status='sent' WHERE id=$1`, cmd.ID)
	}
	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, callErr := o.gw.Call(cctx, nodeID, method, params)
	if cmd != nil {
		status := "succeeded"
		var errMsg *string
		if callErr != nil {
			status = "failed"
			msg := callErr.Error()
			if errors.Is(callErr, gateway.ErrNodeOffline) {
				status = "failed"
			}
			errMsg = &msg
		}
		_ = o.st.FinishNodeCommand(ctx, cmd.ID, status, result, errMsg, int(time.Since(start).Milliseconds()))
	}
	return result, callErr
}

// CallAgentDirect performs a gateway RPC with a timeout and returns user-facing errors.
func (o *Orchestrator) CallAgentDirect(ctx context.Context, nodeID, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := o.gw.Call(cctx, nodeID, method, params)
	if err != nil {
		return nil, AgentError(err)
	}
	return raw, nil
}

// AgentError converts gateway errors into user-facing errors.
func AgentError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, gateway.ErrNodeOffline) {
		return errors.New("node agent is offline")
	}
	var pe *protocol.Error
	if errors.As(err, &pe) {
		return fmt.Errorf("agent: %s", pe.Message)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("agent operation timed out")
	}
	return err
}

// ---------------------------------------------------------------------------
// Platform settings
// ---------------------------------------------------------------------------

type AlertThresholds struct {
	CPUPercent        float64 `json:"cpu_percent"`
	MemoryPercent     float64 `json:"memory_percent"`
	DiskPercent       float64 `json:"disk_percent"`
	SSLExpiryDays     int     `json:"ssl_expiry_days"`
	OfflineAfterSec   int     `json:"offline_after_seconds"`
	DeploymentMinutes int     `json:"deployment_timeout_minutes"`
}

type PlatformSettings struct {
	PlatformName         string          `json:"platform_name"`
	WorkspaceName        string          `json:"workspace_name"`
	AlertThresholds      AlertThresholds `json:"alert_thresholds"`
	MetricsRetentionDays int             `json:"metrics_retention_days"`
	LogRetentionDays     int             `json:"log_retention_days"`
	AuditRetentionDays   int             `json:"audit_retention_days"`
	BackupRetentionDays  int             `json:"backup_retention_days"`
	AllowPrivateWebhooks bool            `json:"allow_private_webhooks"`
	ACMEEmail            string          `json:"acme_email"`
	UpdateChannel        string          `json:"update_channel"`
	InstallerDomain      string          `json:"installer_domain"`
}

const settingsKey = "platform"

// DefaultSettings returns the platform defaults.
func DefaultSettings() PlatformSettings {
	return PlatformSettings{
		PlatformName:  "L0wkey Cloudpanel",
		WorkspaceName: "L0wkey Workspace",
		AlertThresholds: AlertThresholds{
			CPUPercent: 90, MemoryPercent: 90, DiskPercent: 85, SSLExpiryDays: 14, OfflineAfterSec: 90, DeploymentMinutes: 45,
		},
		MetricsRetentionDays: 7,
		LogRetentionDays:     14,
		AuditRetentionDays:   180,
		BackupRetentionDays:  14,
		AllowPrivateWebhooks: false,
		ACMEEmail:            "",
		UpdateChannel:        "stable",
		InstallerDomain:      "",
	}
}

// GetSettings returns the merged platform settings.
func (o *Orchestrator) GetSettings(ctx context.Context) PlatformSettings {
	s := DefaultSettings()
	raw, err := o.st.GetSetting(ctx, settingsKey)
	if err != nil || len(raw) == 0 {
		return s
	}
	_ = json.Unmarshal(raw, &s)
	return s
}

// SaveSettings persists platform settings.
func (o *Orchestrator) SaveSettings(ctx context.Context, s PlatformSettings, adminID *string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return o.st.SetSetting(ctx, settingsKey, b, adminID)
}

// ---------------------------------------------------------------------------
// Misc helpers
// ---------------------------------------------------------------------------

// Secret returns the artifact signing secret.
func (o *Orchestrator) hmacHex(parts ...string) string {
	mac := hmac.New(sha256.New, o.artifactSecret)
	for _, p := range parts {
		mac.Write([]byte(p))
		mac.Write([]byte{0})
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func shortID(s string) string {
	s = strings.ReplaceAll(s, "-", "")
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// PingDatabase checks PostgreSQL connectivity.
func (o *Orchestrator) PingDatabase(ctx context.Context) error { return o.st.Ping(ctx) }

// Pool exposes the raw connection pool for rare queries in handlers.
func (o *Orchestrator) Pool() *pgxpool.Pool { return o.st.Pool }

// Enqueue is a small wrapper around the queue manager.
func (o *Orchestrator) Enqueue(ctx context.Context, taskType string, payload any, opts ...asynq.Option) error {
	if o.q == nil {
		return errors.New("background queue is not configured")
	}
	return o.q.Enqueue(ctx, taskType, payload, opts...)
}
