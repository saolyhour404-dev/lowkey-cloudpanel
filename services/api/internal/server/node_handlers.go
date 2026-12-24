package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

var nodeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,62}$`)
var containerRefRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

type nodeWithUsage struct {
	store.Node
	Usage         *nodeOverview `json:"usage"`
	AppCount      int           `json:"app_count"`
	DatabaseCount int           `json:"database_count"`
}

func (s *Server) auditSystem(ctx context.Context, action, resourceType, resourceID, actorType, actorLabel string, metadata map[string]any) {
	entry := &store.AuditLog{ActorType: actorType, ActorLabel: actorLabel, Action: action, ResourceType: resourceType, ResourceID: resourceID}
	if metadata != nil {
		if raw, err := json.Marshal(metadata); err == nil {
			entry.Metadata = raw
		}
	}
	_ = s.st.InsertAudit(ctx, entry)
}

// GET /api/v1/nodes
func (s *Server) handleListNodes(c *gin.Context) {
	ctx := c.Request.Context()
	nodes, err := s.st.ListNodes(ctx)
	if err != nil {
		s.internal(c, err)
		return
	}
	overviews, _ := s.loadNodeOverviews(ctx)
	byID := map[string]*nodeOverview{}
	for i := range overviews {
		byID[overviews[i].ID] = &overviews[i]
	}
	out := make([]nodeWithUsage, 0, len(nodes))
	for _, n := range nodes {
		n.Connected = s.gw.IsConnected(n.ID)
		u := nodeWithUsage{Node: n, Usage: byID[n.ID]}
		_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM applications WHERE node_id = $1 AND deleted_at IS NULL`, n.ID).Scan(&u.AppCount)
		_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM databases WHERE node_id = $1 AND deleted_at IS NULL`, n.ID).Scan(&u.DatabaseCount)
		out = append(out, u)
	}
	c.JSON(http.StatusOK, gin.H{"nodes": out})
}

type nodeRequest struct {
	Name        string            `json:"name"`
	PublicIP    string            `json:"public_ip"`
	PrivateIP   string            `json:"private_ip"`
	SSHPort     int               `json:"ssh_port"`
	AgentPort   int               `json:"agent_port"`
	Location    string            `json:"location"`
	Description string            `json:"description"`
	Tags        []string          `json:"tags"`
	Labels      map[string]string `json:"labels"`
}

func validateNodeRequest(req *nodeRequest) (map[string]string, json.RawMessage) {
	f := map[string]string{}
	req.Name = strings.TrimSpace(req.Name)
	req.PublicIP = strings.TrimSpace(req.PublicIP)
	req.PrivateIP = strings.TrimSpace(req.PrivateIP)
	if !nodeNameRe.MatchString(req.Name) {
		f["name"] = "Name must be 2-63 characters: letters, digits, dots, dashes or underscores."
	}
	if net.ParseIP(req.PublicIP) == nil || strings.Contains(req.PublicIP, ":") {
		f["public_ip"] = "Enter a valid public IPv4 address."
	}
	if req.PrivateIP != "" && net.ParseIP(req.PrivateIP) == nil {
		f["private_ip"] = "Enter a valid private IP address."
	}
	if req.SSHPort == 0 {
		req.SSHPort = 22
	}
	if req.SSHPort < 1 || req.SSHPort > 65535 {
		f["ssh_port"] = "SSH port must be between 1 and 65535."
	}
	if req.AgentPort == 0 {
		req.AgentPort = 9443
	}
	if req.AgentPort < 1 || req.AgentPort > 65535 {
		f["agent_port"] = "Agent port must be between 1 and 65535."
	}
	if len(req.Location) > 100 {
		f["location"] = "Location is too long (max 100 characters)."
	}
	if len(req.Description) > 500 {
		f["description"] = "Description is too long (max 500 characters)."
	}
	if len(req.Tags) > 20 {
		f["tags"] = "Too many tags (max 20)."
	}
	tags := []string{}
	for _, t := range req.Tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if len(t) > 32 {
			f["tags"] = "Tags must be 32 characters or fewer."
			break
		}
		tags = append(tags, t)
	}
	req.Tags = tags
	labels := map[string]string{}
	for k, v := range req.Labels {
		if !labelKeyRe.MatchString(k) || !labelValueRe.MatchString(v) {
			f["labels"] = "Labels contain invalid keys or values."
			break
		}
		labels[k] = v
	}
	raw, _ := json.Marshal(labels)
	return f, raw
}

// POST /api/v1/nodes
func (s *Server) handleCreateNode(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	var req nodeRequest
	if !bindJSON(c, &req) {
		return
	}
	fields, labelsRaw := validateNodeRequest(&req)
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	ctx := c.Request.Context()
	if _, err := s.st.NodeByName(ctx, req.Name); err == nil {
		s.conflict(c, "A node with this name already exists.")
		return
	}
	var privateIP *string
	if req.PrivateIP != "" {
		privateIP = &req.PrivateIP
	}
	node, err := s.st.CreateNode(ctx, req.Name, req.PublicIP, privateIP, req.SSHPort, req.AgentPort, strings.TrimSpace(req.Location), strings.TrimSpace(req.Description), req.Tags, labelsRaw)
	if err != nil {
		if store.IsUniqueViolation(err) {
			s.conflict(c, "A node with this name already exists.")
			return
		}
		s.internal(c, err)
		return
	}
	s.audit(c, "node.created", "node", node.ID, map[string]any{"name": node.Name, "public_ip": node.PublicIP})
	s.publish(c, "nodes", "node.created", map[string]any{"node_id": node.ID})
	c.JSON(http.StatusCreated, gin.H{"node": node})
}

// GET /api/v1/nodes/:id
func (s *Server) handleGetNode(c *gin.Context) {
	ctx := c.Request.Context()
	node, err := s.st.NodeByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "node")
		return
	}
	node.Connected = s.gw.IsConnected(node.ID)
	creds, _ := s.o.NodeCredentialSummary(ctx, node.ID)
	enrollment, _ := s.st.LatestEnrollmentToken(ctx, node.ID)
	var enrollmentInfo *gin.H
	if enrollment != nil {
		enrollmentInfo = &gin.H{"expires_at": enrollment.ExpiresAt, "used_at": enrollment.UsedAt, "created_at": enrollment.CreatedAt,
			"active": enrollment.UsedAt == nil && enrollment.ExpiresAt.After(time.Now())}
	}
	overviews, _ := s.loadNodeOverviews(ctx)
	var usage *nodeOverview
	for i := range overviews {
		if overviews[i].ID == node.ID {
			usage = &overviews[i]
		}
	}
	commands, _ := s.st.ListNodeCommands(ctx, node.ID, 20)
	apps, _ := s.st.ListApplications(ctx, store.AppFilter{NodeID: node.ID})
	dbs, _ := s.st.ListDatabases(ctx, "", node.ID)
	vols, _ := s.st.ListVolumes(ctx, node.ID, "")
	proxyCfg, _ := s.st.ProxyConfigByNode(ctx, node.ID)
	var proxyInfo *gin.H
	if proxyCfg != nil {
		proxyInfo = &gin.H{"status": proxyCfg.Status, "checksum": proxyCfg.Checksum, "applied_at": proxyCfg.AppliedAt, "last_error": proxyCfg.LastError, "updated_at": proxyCfg.UpdatedAt}
	}
	c.JSON(http.StatusOK, gin.H{
		"node": node, "usage": usage, "credentials": creds, "enrollment": enrollmentInfo, "commands": commands,
		"applications": apps, "databases": dbs, "volumes": vols, "proxy": proxyInfo,
	})
}

// PATCH /api/v1/nodes/:id
func (s *Server) handleUpdateNode(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	var req nodeRequest
	if !bindJSON(c, &req) {
		return
	}
	fields, labelsRaw := validateNodeRequest(&req)
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	var privateIP *string
	if req.PrivateIP != "" {
		privateIP = &req.PrivateIP
	}
	node, err := s.st.UpdateNode(c.Request.Context(), c.Param("id"), req.Name, req.PublicIP, privateIP, req.SSHPort, req.AgentPort, strings.TrimSpace(req.Location), strings.TrimSpace(req.Description), req.Tags, labelsRaw)
	if err != nil {
		if store.IsUniqueViolation(err) {
			s.conflict(c, "A node with this name already exists.")
			return
		}
		s.storeErr(c, err, "node")
		return
	}
	s.audit(c, "node.updated", "node", node.ID, map[string]any{"name": node.Name})
	s.publish(c, "nodes", "node.updated", map[string]any{"node_id": node.ID})
	c.JSON(http.StatusOK, gin.H{"node": node})
}

// DELETE /api/v1/nodes/:id?confirm=<name>
func (s *Server) handleDeleteNode(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	node, err := s.st.NodeByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "node")
		return
	}
	if c.Query("confirm") != node.Name {
		s.badRequest(c, "Removing a node requires confirmation: pass confirm=<node name>. Workloads and data on the node are never deleted automatically.")
		return
	}
	var apps, dbs int
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM applications WHERE node_id = $1 AND deleted_at IS NULL`, node.ID).Scan(&apps)
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM databases WHERE node_id = $1 AND deleted_at IS NULL`, node.ID).Scan(&dbs)
	if apps > 0 || dbs > 0 {
		s.conflict(c, fmt.Sprintf("This node still hosts %d application(s) and %d database(s). Move or delete them first; removing a node never destroys workloads automatically.", apps, dbs))
		return
	}
	_, _ = s.st.RevokeNodeCredentials(ctx, node.ID)
	s.gw.Disconnect(node.ID)
	if err := s.st.SoftDeleteNode(ctx, node.ID); err != nil {
		s.storeErr(c, err, "node")
		return
	}
	s.audit(c, "node.removed", "node", node.ID, map[string]any{"name": node.Name, "workloads_destroyed": false})
	s.publish(c, "nodes", "node.deleted", map[string]any{"node_id": node.ID})
	c.JSON(http.StatusOK, gin.H{"ok": true, "note": "Containers and data on the host were left untouched."})
}

// POST /api/v1/nodes/:id/enrollment-token
func (s *Server) handleCreateEnrollmentToken(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	node, err := s.st.NodeByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "node")
		return
	}
	if node.Status == "disabled" {
		s.conflict(c, "Enable the node before generating an enrollment token.")
		return
	}
	full, prefix, hash, err := crypto.NewEnrollmentToken()
	if err != nil {
		s.internal(c, err)
		return
	}
	p := principal(c)
	expires := time.Now().Add(s.cfg.EnrollmentTTL)
	tok, err := s.st.CreateEnrollmentToken(ctx, node.ID, prefix, hash, expires, p.Admin.ID)
	if err != nil {
		s.internal(c, err)
		return
	}
	settings := s.o.GetSettings(ctx)
	// Auto-detect the panel URL from the web domain the administrator is using
	// (request Host / X-Forwarded-* headers) so node commands always point at the
	// current domain, even if LOWKEY_PUBLIC_URL was not updated.
	controlPlane := s.publicBaseURL(c)
	scriptBase := controlPlane
	if settings.InstallerDomain != "" {
		scriptBase = "https://" + strings.TrimPrefix(strings.TrimPrefix(settings.InstallerDomain, "https://"), "http://")
	}
	cmd := fmt.Sprintf("curl -fsSL %s/node.sh | sudo bash -s -- --control-plane %s --enroll %s", scriptBase, controlPlane, full)
	s.audit(c, "node.enrollment_token_created", "node", node.ID, map[string]any{"expires_at": tok.ExpiresAt, "control_plane_url": controlPlane})
	c.JSON(http.StatusCreated, gin.H{
		"token": full, "token_prefix": prefix, "expires_at": tok.ExpiresAt, "ttl_seconds": int(s.cfg.EnrollmentTTL.Seconds()),
		"install_command": cmd, "control_plane_url": controlPlane,
		"note": "This single-use code is shown only once and expires automatically. It is exchanged for a node certificate during installation.",
	})
}

// POST /api/v1/nodes/:id/actions/:action
func (s *Server) handleNodeAction(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	node, err := s.st.NodeByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "node")
		return
	}
	action := c.Param("action")
	p := principal(c)
	connected := s.gw.IsConnected(node.ID)

	switch action {
	case "enable":
		if !s.require(c, authz.PermManage) {
			return
		}
		if err := s.st.SetNodeDisabled(ctx, node.ID, false, connected); err != nil {
			s.internal(c, err)
			return
		}
	case "disable":
		if !s.require(c, authz.PermManage) {
			return
		}
		if err := s.st.SetNodeDisabled(ctx, node.ID, true, connected); err != nil {
			s.internal(c, err)
			return
		}
		s.gw.Disconnect(node.ID)
	case "maintenance-on", "maintenance-off":
		on := action == "maintenance-on"
		if _, err := s.st.UpdateNodeFlags(ctx, node.ID, on, node.Schedulable, node.Drain); err != nil {
			s.internal(c, err)
			return
		}
	case "drain", "undrain":
		drain := action == "drain"
		if _, err := s.st.UpdateNodeFlags(ctx, node.ID, node.MaintenanceMode, node.Schedulable, drain); err != nil {
			s.internal(c, err)
			return
		}
	case "schedulable-on", "schedulable-off":
		val := action == "schedulable-on"
		if _, err := s.st.UpdateNodeFlags(ctx, node.ID, node.MaintenanceMode, val, node.Drain); err != nil {
			s.internal(c, err)
			return
		}
	case "restart-agent":
		if _, err := s.o.CallAgentDirect(ctx, node.ID, protocol.MAgentRestart, nil, 20*time.Second); err != nil {
			s.agentErr(c, err)
			return
		}
	case "ping":
		raw, err := s.o.CallAgentDirect(ctx, node.ID, protocol.MPing, nil, 15*time.Second)
		if err != nil {
			s.agentErr(c, err)
			return
		}
		var res map[string]any
		_ = json.Unmarshal(raw, &res)
		c.JSON(http.StatusOK, gin.H{"ok": true, "result": res})
		return
	case "rotate-certificate":
		if _, err := s.o.CallAgentDirect(ctx, node.ID, protocol.MCertRotate, nil, 30*time.Second); err != nil {
			s.agentErr(c, err)
			return
		}
	case "revoke-credentials":
		if !s.require(c, authz.PermManage) {
			return
		}
		n, err := s.o.RevokeNodeCredentials(ctx, node.ID)
		if err != nil {
			s.internal(c, err)
			return
		}
		s.audit(c, "node.credentials_revoked", "node", node.ID, map[string]any{"revoked": n})
		c.JSON(http.StatusOK, gin.H{"ok": true, "revoked": n})
		return
	case "inspect":
		info, ierr := s.o.CallAgentDirect(ctx, node.ID, protocol.MNodeInfo, nil, 15*time.Second)
		if ierr != nil {
			s.agentErr(c, ierr)
			return
		}
		status, _ := s.o.CallAgentDirect(ctx, node.ID, protocol.MProxyStatus, nil, 15*time.Second)
		containers, cerr := s.o.CallAgentDirect(ctx, node.ID, protocol.MContainerList, nil, 15*time.Second)
		resp := gin.H{"node_info": json.RawMessage(info)}
		if status != nil {
			resp["proxy_status"] = json.RawMessage(status)
		}
		if cerr == nil {
			var list []protocol.ContainerInfo
			_ = json.Unmarshal(containers, &list)
			resp["containers"] = list
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "inspection": resp})
		return
	case "update-agent":
		var req protocol.AgentUpdateRequest
		if !bindJSON(c, &req) {
			return
		}
		if req.URL == "" || req.SHA256 == "" {
			abortFieldErrors(c, map[string]string{"url": "Artifact URL and SHA-256 checksum are required."})
			return
		}
		if !validRepoURL(req.URL) {
			abortFieldErrors(c, map[string]string{"url": "Artifact URL must be HTTPS."})
			return
		}
		if _, err := s.o.CallAgentDirect(ctx, node.ID, protocol.MAgentUpdate, req, 3*time.Minute); err != nil {
			s.agentErr(c, err)
			return
		}
	case "sync-proxy":
		if err := s.o.SyncNodeProxy(ctx, node.ID, &p.Admin.ID); err != nil {
			s.agentErr(c, err)
			return
		}
	default:
		s.badRequest(c, "Unknown node action.")
		return
	}
	s.audit(c, "node."+strings.ReplaceAll(action, "-", "_"), "node", node.ID, map[string]any{"name": node.Name})
	s.publish(c, "nodes", "node.updated", map[string]any{"node_id": node.ID, "action": action})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GET /api/v1/nodes/:id/metrics?range=24h
func (s *Server) handleNodeMetrics(c *gin.Context) {
	ctx := c.Request.Context()
	if _, err := s.st.NodeByID(ctx, c.Param("id")); err != nil {
		s.storeErr(c, err, "node")
		return
	}
	rng := c.Query("range")
	dur, bucket := parseRange(rng)
	metrics, err := s.st.NodeMetricsSince(ctx, c.Param("id"), time.Now().Add(-dur), bucket)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"range": rng, "metrics": metrics})
}

func (s *Server) refreshNodeContainers(ctx context.Context, nodeID string) ([]store.Container, error) {
	raw, err := s.o.CallAgentDirect(ctx, nodeID, protocol.MContainerList, nil, 20*time.Second)
	if err != nil {
		return nil, err
	}
	var list []protocol.ContainerInfo
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, errors.New("invalid container.list result from agent")
	}
	rows := make([]store.Container, 0, len(list))
	for _, ci := range list {
		labelsJSON, _ := json.Marshal(ci.Labels)
		portsJSON, _ := json.Marshal(ci.Ports)
		row := store.Container{
			DockerID: ci.ID, ContainerName: ci.Name, Image: ci.Image, State: ci.State, Status: ci.Status,
			Kind: firstNonEmptyStr(ci.Labels["lowkey.kind"], "other"), Labels: labelsJSON, Ports: portsJSON,
		}
		if v := ci.Labels["lowkey.application_id"]; v != "" {
			row.ApplicationID = &v
		}
		if v := ci.Labels["lowkey.database_id"]; v != "" {
			row.DatabaseID = &v
		}
		if v := ci.Labels["lowkey.worker_id"]; v != "" {
			row.WorkerID = &v
		}
		rows = append(rows, row)
	}
	if err := s.st.ReplaceNodeContainers(ctx, nodeID, rows); err != nil {
		return nil, err
	}
	return s.st.ListContainers(ctx, nodeID)
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// GET /api/v1/nodes/:id/containers
func (s *Server) handleNodeContainers(c *gin.Context) {
	ctx := c.Request.Context()
	nodeID := c.Param("id")
	if _, err := s.st.NodeByID(ctx, nodeID); err != nil {
		s.storeErr(c, err, "node")
		return
	}
	if s.gw.IsConnected(nodeID) {
		if list, err := s.refreshNodeContainers(ctx, nodeID); err == nil {
			c.JSON(http.StatusOK, gin.H{"containers": list, "offline": false})
			return
		}
	}
	list, err := s.st.ListContainers(ctx, nodeID)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"containers": list, "offline": !s.gw.IsConnected(nodeID)})
}

// GET /api/v1/nodes/:id/commands
func (s *Server) handleNodeCommands(c *gin.Context) {
	list, err := s.st.ListNodeCommands(c.Request.Context(), c.Param("id"), queryInt(c, "limit", 50))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"commands": list})
}

// GET /api/v1/nodes/:id/logs
func (s *Server) handleNodeLogs(c *gin.Context) {
	nodeID := c.Param("id")
	limit := queryInt(c, "lines", 200)
	if limit < 1 || limit > 1000 {
		limit = 200
	}
	items, total, err := s.st.ListLogs(c.Request.Context(), store.LogFilter{NodeID: nodeID, Limit: limit})
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total})
}

// ---------------------------------------------------------------------------
// Containers
// ---------------------------------------------------------------------------

// GET /api/v1/containers
func (s *Server) handleListContainers(c *gin.Context) {
	ctx := c.Request.Context()
	nodeID := c.Query("node_id")
	if nodeID != "" && s.gw.IsConnected(nodeID) {
		if list, err := s.refreshNodeContainers(ctx, nodeID); err == nil {
			c.JSON(http.StatusOK, gin.H{"containers": list, "offline": false})
			return
		}
	}
	list, err := s.st.ListContainers(ctx, nodeID)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"containers": list, "offline": nodeID != "" && !s.gw.IsConnected(nodeID)})
}

// POST /api/v1/containers/:nodeId/:container/actions/:action
func (s *Server) handleContainerAction(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	nodeID := c.Param("nodeId")
	container := c.Param("container")
	action := c.Param("action")
	if !containerRefRe.MatchString(container) {
		s.badRequest(c, "Invalid container reference.")
		return
	}
	switch action {
	case "start", "stop", "restart", "remove", "kill":
	default:
		s.badRequest(c, "Unsupported container action.")
		return
	}
	if _, err := s.st.NodeByID(c.Request.Context(), nodeID); err != nil {
		s.storeErr(c, err, "node")
		return
	}
	req := protocol.ContainerActionRequest{Container: container, Action: action, Force: queryBool(c, "force")}
	if _, err := s.o.CallAgentDirect(c.Request.Context(), nodeID, protocol.MContainerAction, req, 60*time.Second); err != nil {
		s.agentErr(c, err)
		return
	}
	_, _ = s.refreshNodeContainers(c.Request.Context(), nodeID)
	s.audit(c, "container."+action, "container", container, map[string]any{"node_id": nodeID})
	s.publish(c, "containers", "container.updated", map[string]any{"node_id": nodeID, "container": container, "action": action})
	s.publish(c, "nodes", "node.updated", map[string]any{"node_id": nodeID})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/containers/stats
func (s *Server) handleContainerStats(c *gin.Context) {
	var req struct {
		NodeID     string   `json:"node_id"`
		Containers []string `json:"containers"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if len(req.Containers) == 0 || len(req.Containers) > 100 {
		s.badRequest(c, "Provide between 1 and 100 containers.")
		return
	}
	for _, ctr := range req.Containers {
		if !containerRefRe.MatchString(ctr) {
			s.badRequest(c, "Invalid container reference.")
			return
		}
	}
	raw, err := s.o.CallAgentDirect(c.Request.Context(), req.NodeID, protocol.MContainerStats, protocol.ContainerStatsRequest{Containers: req.Containers}, 30*time.Second)
	if err != nil {
		s.agentErr(c, err)
		return
	}
	c.Data(http.StatusOK, "application/json", raw)
}

// ---------------------------------------------------------------------------
// Agent enrollment & artifact download (public, authenticated by token/signature)
// ---------------------------------------------------------------------------

// POST /api/v1/agent/enroll
func (s *Server) handleAgentEnroll(c *gin.Context) {
	ctx := c.Request.Context()
	if !s.rateLimit(c, "enroll", c.ClientIP(), 10, 5*time.Minute, true) {
		return
	}
	var req protocol.EnrollRequest
	if !bindJSON(c, &req) {
		return
	}
	if len(req.Token) > 300 || len(req.CSRPEM) > 16384 || req.CSRPEM == "" {
		s.badRequest(c, "Enrollment token and certificate signing request are required.")
		return
	}
	if len(req.Hostname) > 253 || len(req.OSInfo) > 200 || len(req.Arch) > 32 || len(req.AgentVersion) > 64 {
		s.badRequest(c, "Enrollment metadata is too long.")
		return
	}
	if _, err := crypto.ParseCSR([]byte(req.CSRPEM)); err != nil {
		s.badRequest(c, "Invalid certificate signing request: "+err.Error())
		return
	}
	tok, err := s.st.ConsumeEnrollmentToken(ctx, crypto.HashToken(req.Token))
	if err != nil {
		s.auditSystem(ctx, "agent.enroll_failed", "node", "", "agent", "unknown", map[string]any{"ip": c.ClientIP()})
		abortErr(c, http.StatusUnauthorized, "invalid_enrollment_token", "Enrollment code is invalid, expired, or has already been used.")
		return
	}
	certPEM, serial, expires, err := s.o.IssueNodeCertificate(ctx, tok.NodeID, req.CSRPEM)
	if err != nil {
		s.badRequest(c, err.Error())
		return
	}
	_ = s.st.UpdateNodeEnrollmentInfo(ctx, tok.NodeID, req.Hostname, req.OSInfo, req.Arch, req.AgentVersion)
	_ = s.st.InsertLog(ctx, "agent", "info", &tok.NodeID, nil, "node enrolled from "+c.ClientIP()+" (serial "+serial[:minInt(12, len(serial))]+")", nil)
	s.auditSystem(ctx, "agent.enrolled", "node", tok.NodeID, "agent", "node:"+req.Hostname, map[string]any{"ip": c.ClientIP(), "serial": serial})
	// Point the agent at the current web domain's gateway (auto-detected from
	// this enrollment request) rather than a possibly stale configured domain.
	gatewayURL := s.agentGatewayURL(c)
	c.JSON(http.StatusOK, protocol.EnrollResponse{
		NodeID: tok.NodeID, CertificatePEM: certPEM, CAPEM: string(s.ca.CertPEM), GatewayURL: gatewayURL, CertExpiresAt: expires,
	})
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// GET /api/v1/agent/artifacts/:appID?exp=&sha=&sig=
func (s *Server) handleAgentArtifact(c *gin.Context) {
	appID := c.Param("appID")
	if !s.o.VerifyArtifactToken(appID, c.Query("exp"), c.Query("sha"), c.Query("sig")) {
		abortErr(c, http.StatusForbidden, "invalid_token", "Artifact link is invalid or has expired.")
		return
	}
	path, meta, err := s.o.ArtifactFile(appID)
	if err != nil {
		s.notFound(c, "artifact")
		return
	}
	if meta.SHA256 != c.Query("sha") {
		abortErr(c, http.StatusConflict, "artifact_changed", "Artifact no longer matches the requested checksum.")
		return
	}
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", "attachment; filename=\"source.zip\"")
	c.File(path)
}
