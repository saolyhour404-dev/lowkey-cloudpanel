package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/orchestrator"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/version"
)

func parseRange(r string) (time.Duration, int) {
	switch r {
	case "1h":
		return time.Hour, 60
	case "6h":
		return 6 * time.Hour, 300
	case "7d":
		return 7 * 24 * time.Hour, 3600
	case "24h":
		return 24 * time.Hour, 900
	default:
		return 24 * time.Hour, 900
	}
}

type nodeOverview struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Status            string     `json:"status"`
	Location          string     `json:"location"`
	PublicIP          string     `json:"public_ip"`
	PrivateIP         *string    `json:"private_ip"`
	MaintenanceMode   bool       `json:"maintenance_mode"`
	Drain             bool       `json:"drain"`
	Connected         bool       `json:"connected"`
	CPUPercent        *float64   `json:"cpu_percent"`
	MemUsedMB         *int64     `json:"mem_used_mb"`
	MemTotalMB        *int64     `json:"mem_total_mb"`
	DiskUsedMB        *int64     `json:"disk_used_mb"`
	DiskTotalMB       *int64     `json:"disk_total_mb"`
	ContainerCount    *int       `json:"container_count"`
	RunningContainers *int       `json:"running_containers"`
	MetricsAt         *time.Time `json:"metrics_at"`
	LastHeartbeatAt   *time.Time `json:"last_heartbeat_at"`
}

func (s *Server) loadNodeOverviews(ctx context.Context) ([]nodeOverview, error) {
	rows, err := s.st.Pool.Query(ctx, `
		SELECT n.id, n.name, n.status, n.location, n.public_ip, n.private_ip, n.maintenance_mode, n.drain,
		       m.cpu_percent, m.mem_used_mb, m.mem_total_mb, m.disk_used_mb, m.disk_total_mb, m.container_count, m.running_containers, m.ts, n.last_heartbeat_at
		FROM nodes n
		LEFT JOIN LATERAL (SELECT * FROM node_metrics nm WHERE nm.node_id = n.id ORDER BY nm.ts DESC LIMIT 1) m ON true
		WHERE n.deleted_at IS NULL ORDER BY n.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	connected := s.gw.ConnectedNodes()
	out := []nodeOverview{}
	for rows.Next() {
		var n nodeOverview
		if err := rows.Scan(&n.ID, &n.Name, &n.Status, &n.Location, &n.PublicIP, &n.PrivateIP, &n.MaintenanceMode, &n.Drain,
			&n.CPUPercent, &n.MemUsedMB, &n.MemTotalMB, &n.DiskUsedMB, &n.DiskTotalMB, &n.ContainerCount, &n.RunningContainers, &n.MetricsAt, &n.LastHeartbeatAt); err != nil {
			return nil, err
		}
		n.Connected = connected[n.ID]
		out = append(out, n)
	}
	return out, rows.Err()
}

// GET /api/v1/dashboard/summary
func (s *Server) handleDashboardSummary(c *gin.Context) {
	ctx := c.Request.Context()
	var stats struct {
		ApplicationsTotal      int   `json:"applications_total" db:"applications_total"`
		ApplicationsRunning    int   `json:"applications_running" db:"applications_running"`
		DeploymentsToday       int   `json:"deployments_today" db:"deployments_today"`
		DeploymentsFailedToday int   `json:"deployments_failed_today" db:"deployments_failed_today"`
		NodesTotal             int   `json:"nodes_total" db:"nodes_total"`
		NodesOnline            int   `json:"nodes_online" db:"nodes_online"`
		DatabasesTotal         int   `json:"databases_total" db:"databases_total"`
		DatabasesRunning       int   `json:"databases_running" db:"databases_running"`
		WorkersTotal           int   `json:"workers_total" db:"workers_total"`
		CronJobsEnabled        int   `json:"cron_jobs_enabled" db:"cron_jobs_enabled"`
		DomainsTotal           int   `json:"domains_total" db:"domains_total"`
		ActiveAlerts           int   `json:"active_alerts" db:"active_alerts"`
		UnreadNotifications    int   `json:"unread_notifications" db:"unread_notifications"`
		CPUCoresTotal          int   `json:"cpu_cores_total" db:"cpu_cores_total"`
		MemoryTotalMB          int64 `json:"memory_total_mb" db:"memory_total_mb"`
	}
	row := s.st.Pool.QueryRow(ctx, `
		SELECT
		 (SELECT count(*) FROM applications WHERE deleted_at IS NULL)::int AS applications_total,
		 (SELECT count(*) FROM applications WHERE deleted_at IS NULL AND status = 'running')::int AS applications_running,
		 (SELECT count(*) FROM application_deployments WHERE created_at >= date_trunc('day', now()))::int AS deployments_today,
		 (SELECT count(*) FROM application_deployments WHERE created_at >= date_trunc('day', now()) AND status = 'failed')::int AS deployments_failed_today,
		 (SELECT count(*) FROM nodes WHERE deleted_at IS NULL)::int AS nodes_total,
		 (SELECT count(*) FROM nodes WHERE deleted_at IS NULL AND status = 'online')::int AS nodes_online,
		 (SELECT count(*) FROM databases WHERE deleted_at IS NULL)::int AS databases_total,
		 (SELECT count(*) FROM databases WHERE deleted_at IS NULL AND status = 'running')::int AS databases_running,
		 (SELECT count(*) FROM workers w JOIN applications a ON a.id = w.application_id WHERE w.deleted_at IS NULL AND a.deleted_at IS NULL)::int AS workers_total,
		 (SELECT count(*) FROM cron_jobs c JOIN applications a ON a.id = c.application_id WHERE c.deleted_at IS NULL AND a.deleted_at IS NULL AND c.enabled)::int AS cron_jobs_enabled,
		 (SELECT count(*) FROM domains)::int AS domains_total,
		 (SELECT count(*) FROM alerts WHERE status IN ('active','acknowledged'))::int AS active_alerts,
		 (SELECT count(*) FROM notifications WHERE read_at IS NULL)::int AS unread_notifications,
		 (SELECT COALESCE(sum(cpu_cores),0) FROM nodes WHERE deleted_at IS NULL)::int AS cpu_cores_total,
		 (SELECT COALESCE(sum(total_memory_mb),0) FROM nodes WHERE deleted_at IS NULL)::int8 AS memory_total_mb
	`)
	if err := row.Scan(&stats.ApplicationsTotal, &stats.ApplicationsRunning, &stats.DeploymentsToday, &stats.DeploymentsFailedToday,
		&stats.NodesTotal, &stats.NodesOnline, &stats.DatabasesTotal, &stats.DatabasesRunning, &stats.WorkersTotal, &stats.CronJobsEnabled,
		&stats.DomainsTotal, &stats.ActiveAlerts, &stats.UnreadNotifications, &stats.CPUCoresTotal, &stats.MemoryTotalMB); err != nil {
		s.internal(c, err)
		return
	}

	nodes, err := s.loadNodeOverviews(ctx)
	if err != nil {
		s.internal(c, err)
		return
	}
	var usage struct {
		CPUPercent  float64 `json:"cpu_percent"`
		MemUsedMB   int64   `json:"mem_used_mb"`
		MemTotalMB  int64   `json:"mem_total_mb"`
		DiskUsedMB  int64   `json:"disk_used_mb"`
		DiskTotalMB int64   `json:"disk_total_mb"`
	}
	for _, n := range nodes {
		if n.CPUPercent != nil {
			usage.CPUPercent += *n.CPUPercent
		}
		if n.MemUsedMB != nil {
			usage.MemUsedMB += *n.MemUsedMB
		}
		if n.MemTotalMB != nil {
			usage.MemTotalMB += *n.MemTotalMB
		}
		if n.DiskUsedMB != nil {
			usage.DiskUsedMB += *n.DiskUsedMB
		}
		if n.DiskTotalMB != nil {
			usage.DiskTotalMB += *n.DiskTotalMB
		}
	}
	if len(nodes) > 0 {
		usage.CPUPercent = usage.CPUPercent / float64(len(nodes))
	}

	since := time.Now().Add(-24 * time.Hour)
	series, err := s.st.ClusterMetricsSince(ctx, since, 900)
	if err != nil {
		series = nil
	}
	deployments, total, _ := s.st.ListDeployments(ctx, store.DeploymentFilter{Limit: 6})
	activity, _, _ := s.st.ListAudit(ctx, store.AuditFilter{Limit: 8})
	alerts, _ := s.st.ListAlerts(ctx, "active", 6)

	c.JSON(http.StatusOK, gin.H{
		"stats":              stats,
		"usage":              usage,
		"resources":          gin.H{"range": "24h", "series": series},
		"nodes":              nodes,
		"recent_deployments": deployments,
		"deployments_total":  total,
		"recent_activity":    activity,
		"alerts":             alerts,
		"generated_at":       time.Now().UTC(),
	})
}

// GET /api/v1/monitoring/series?range=24h
func (s *Server) handleMonitoringSeries(c *gin.Context) {
	dur, bucket := parseRange(c.Query("range"))
	series, err := s.st.ClusterMetricsSince(c.Request.Context(), time.Now().Add(-dur), bucket)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"range": c.Query("range"), "series": series})
}

// GET /api/v1/search?q=
func (s *Server) handleSearch(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	result := gin.H{
		"applications": []gin.H{}, "nodes": []gin.H{}, "databases": []gin.H{}, "domains": []gin.H{},
		"projects": []gin.H{}, "workers": []gin.H{},
	}
	if len(q) < 1 || len(q) > 100 {
		c.JSON(http.StatusOK, result)
		return
	}
	ctx := c.Request.Context()
	like := "%" + q + "%"

	if rows, err := s.st.Pool.Query(ctx, `
		SELECT a.id, a.name, a.status, p.name FROM applications a JOIN projects p ON p.id = a.project_id
		WHERE a.deleted_at IS NULL AND (a.name ILIKE $1 OR p.name ILIKE $1) ORDER BY a.name LIMIT 6`, like); err == nil {
		items := []gin.H{}
		for rows.Next() {
			var id, name, status, project string
			if rows.Scan(&id, &name, &status, &project) == nil {
				items = append(items, gin.H{"id": id, "name": name, "status": status, "subtitle": project})
			}
		}
		rows.Close()
		result["applications"] = items
	}
	if rows, err := s.st.Pool.Query(ctx, `
		SELECT id, name, status, public_ip, location FROM nodes WHERE deleted_at IS NULL AND (name ILIKE $1 OR public_ip ILIKE $1 OR location ILIKE $1) ORDER BY name LIMIT 6`, like); err == nil {
		items := []gin.H{}
		for rows.Next() {
			var id, name, status, ip, loc string
			if rows.Scan(&id, &name, &status, &ip, &loc) == nil {
				items = append(items, gin.H{"id": id, "name": name, "status": status, "subtitle": strings.TrimSpace(ip + " · " + loc)})
			}
		}
		rows.Close()
		result["nodes"] = items
	}
	if rows, err := s.st.Pool.Query(ctx, `
		SELECT id, name, type, status FROM databases WHERE deleted_at IS NULL AND name ILIKE $1 ORDER BY name LIMIT 6`, like); err == nil {
		items := []gin.H{}
		for rows.Next() {
			var id, name, typ, status string
			if rows.Scan(&id, &name, &typ, &status) == nil {
				items = append(items, gin.H{"id": id, "name": name, "status": status, "subtitle": typ})
			}
		}
		rows.Close()
		result["databases"] = items
	}
	if rows, err := s.st.Pool.Query(ctx, `SELECT id, domain, status, COALESCE(application_id::text,'') FROM domains WHERE domain ILIKE $1 ORDER BY domain LIMIT 6`, like); err == nil {
		items := []gin.H{}
		for rows.Next() {
			var id, domain, status, appID string
			if rows.Scan(&id, &domain, &status, &appID) == nil {
				items = append(items, gin.H{"id": id, "name": domain, "status": status, "subtitle": "domain", "application_id": appID})
			}
		}
		rows.Close()
		result["domains"] = items
	}
	if rows, err := s.st.Pool.Query(ctx, `SELECT id, name, slug FROM projects WHERE deleted_at IS NULL AND (name ILIKE $1 OR slug ILIKE $1) ORDER BY name LIMIT 6`, like); err == nil {
		items := []gin.H{}
		for rows.Next() {
			var id, name, slug string
			if rows.Scan(&id, &name, &slug) == nil {
				items = append(items, gin.H{"id": id, "name": name, "status": "", "subtitle": slug})
			}
		}
		rows.Close()
		result["projects"] = items
	}
	if rows, err := s.st.Pool.Query(ctx, `SELECT w.id, w.name, w.status, w.application_id FROM workers w JOIN applications a ON a.id = w.application_id WHERE w.deleted_at IS NULL AND a.deleted_at IS NULL AND w.name ILIKE $1 LIMIT 6`, like); err == nil {
		items := []gin.H{}
		for rows.Next() {
			var id, name, status, appID string
			if rows.Scan(&id, &name, &status, &appID) == nil {
				items = append(items, gin.H{"id": id, "name": name, "status": status, "subtitle": "worker", "application_id": appID})
			}
		}
		rows.Close()
		result["workers"] = items
	}
	c.JSON(http.StatusOK, result)
}

// GET /api/v1/activity
func (s *Server) handleActivity(c *gin.Context) {
	f := store.AuditFilter{
		Limit: queryInt(c, "limit", 50), Offset: queryInt(c, "offset", 0),
		ActionPrefix: c.Query("action_prefix"), ResourceType: c.Query("resource_type"), ResourceID: c.Query("resource_id"),
		Search: c.Query("search"), AdminID: c.Query("admin_id"),
	}
	if v := c.Query("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.Since = &t
		}
	}
	if v := c.Query("until"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.Until = &t
		}
	}
	items, total, err := s.st.ListAudit(c.Request.Context(), f)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "limit": f.Limit, "offset": f.Offset})
}

// GET /api/v1/notifications
func (s *Server) handleListNotifications(c *gin.Context) {
	unread := queryBool(c, "unread")
	limit, offset := queryInt(c, "limit", 30), queryInt(c, "offset", 0)
	items, total, err := s.st.ListNotifications(c.Request.Context(), unread, limit, offset)
	if err != nil {
		s.internal(c, err)
		return
	}
	unreadCount, _ := s.st.CountUnreadNotifications(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "unread_count": unreadCount})
}

// POST /api/v1/notifications/:id/read
func (s *Server) handleReadNotification(c *gin.Context) {
	if err := s.st.MarkNotificationRead(c.Request.Context(), c.Param("id")); err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/notifications/read-all
func (s *Server) handleReadAllNotifications(c *gin.Context) {
	if err := s.st.MarkAllNotificationsRead(c.Request.Context()); err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// DELETE /api/v1/notifications/:id
func (s *Server) handleDeleteNotification(c *gin.Context) {
	if err := s.st.DeleteNotification(c.Request.Context(), c.Param("id")); err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GET /api/v1/healthz (public)
func (s *Server) handleHealthz(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	checks := gin.H{}
	healthy := true
	if err := s.st.Ping(ctx); err != nil {
		checks["database"] = "error"
		healthy = false
	} else {
		checks["database"] = "ok"
	}
	if err := s.rdb.Ping(ctx).Err(); err != nil {
		checks["redis"] = "error"
		healthy = false
	} else {
		checks["redis"] = "ok"
	}
	status := "ok"
	code := http.StatusOK
	if !healthy {
		status = "degraded"
		code = http.StatusServiceUnavailable
	}
	c.JSON(code, gin.H{"status": status, "version": version.Version, "time": time.Now().UTC(), "checks": checks})
}

// GET /api/v1/system/info
func (s *Server) handleSystemInfo(c *gin.Context) {
	ctx := c.Request.Context()
	dbOK := s.st.Ping(ctx) == nil
	redisOK := s.rdb.Ping(ctx).Err() == nil
	hostname, _ := os.Hostname()
	caddyRows, _ := s.st.Pool.Query(ctx, `SELECT status, count(*)::int FROM nodes WHERE deleted_at IS NULL GROUP BY status`)
	statusCounts := map[string]int{}
	if caddyRows != nil {
		for caddyRows.Next() {
			var st string
			var n int
			if caddyRows.Scan(&st, &n) == nil {
				statusCounts[st] = n
			}
		}
		caddyRows.Close()
	}
	c.JSON(http.StatusOK, gin.H{
		"version": version.Version, "commit": version.Commit, "build_date": version.BuildDate, "channel": version.Channel,
		"environment": s.cfg.Env, "public_url": s.cfg.PublicURL, "secure_transport": s.cfg.IsHTTPS(),
		"uptime_seconds": int(time.Since(s.startedAt).Seconds()), "started_at": s.startedAt.UTC(),
		"database_ok": dbOK, "redis_ok": redisOK,
		"agent_gateway":              gin.H{"connected_agents": len(s.gw.ConnectedNodes()), "public_url": s.cfg.GatewayPublicURL},
		"checks":                     gin.H{"database": dbOK, "redis": redisOK},
		"node_status_counts":         statusCounts,
		"host":                       gin.H{"hostname": hostname, "os": runtime.GOOS, "arch": runtime.GOARCH},
		"paths":                      gin.H{"data_dir": s.cfg.DataDir, "config_dir": s.cfg.ConfigDir, "backup_dir": s.cfg.BackupDir},
		"update_manifest_configured": s.cfg.UpdateManifestURL != "",
		"features":                   gin.H{"github_integration": true, "s3_backups": true, "agent_mtls": true},
	})
}

// GET /api/v1/settings
func (s *Server) handleGetSettings(c *gin.Context) {
	settings := s.o.GetSettings(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"settings": settings})
}

// PUT /api/v1/settings
func (s *Server) handlePutSettings(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	var in orchestrator.PlatformSettings
	if !bindJSON(c, &in) {
		return
	}
	fields := map[string]string{}
	if in.PlatformName == "" || len(in.PlatformName) > 80 {
		fields["platform_name"] = "Platform name is required (max 80 characters)."
	}
	if in.WorkspaceName == "" || len(in.WorkspaceName) > 80 {
		fields["workspace_name"] = "Workspace name is required (max 80 characters)."
	}
	th := &in.AlertThresholds
	if th.CPUPercent < 10 || th.CPUPercent > 100 {
		fields["cpu_percent"] = "CPU threshold must be between 10 and 100."
	}
	if th.MemoryPercent < 10 || th.MemoryPercent > 100 {
		fields["memory_percent"] = "Memory threshold must be between 10 and 100."
	}
	if th.DiskPercent < 10 || th.DiskPercent > 100 {
		fields["disk_percent"] = "Disk threshold must be between 10 and 100."
	}
	if th.SSLExpiryDays < 1 || th.SSLExpiryDays > 90 {
		fields["ssl_expiry_days"] = "SSL expiry warning must be between 1 and 90 days."
	}
	if th.OfflineAfterSec < 30 || th.OfflineAfterSec > 900 {
		fields["offline_after_seconds"] = "Offline threshold must be between 30 and 900 seconds."
	}
	if th.DeploymentMinutes < 5 || th.DeploymentMinutes > 240 {
		fields["deployment_timeout_minutes"] = "Deployment timeout must be between 5 and 240 minutes."
	}
	if in.MetricsRetentionDays < 1 || in.MetricsRetentionDays > 90 {
		fields["metrics_retention_days"] = "Metrics retention must be between 1 and 90 days."
	}
	if in.LogRetentionDays < 1 || in.LogRetentionDays > 365 {
		fields["log_retention_days"] = "Log retention must be between 1 and 365 days."
	}
	if in.AuditRetentionDays < 7 || in.AuditRetentionDays > 3650 {
		fields["audit_retention_days"] = "Audit retention must be between 7 and 3650 days."
	}
	if in.BackupRetentionDays < 1 || in.BackupRetentionDays > 3650 {
		fields["backup_retention_days"] = "Backup retention must be between 1 and 3650 days."
	}
	if in.ACMEEmail != "" && !validEmail(strings.ToLower(strings.TrimSpace(in.ACMEEmail))) {
		fields["acme_email"] = "Enter a valid email address for ACME registration."
	}
	if in.UpdateChannel != "stable" && in.UpdateChannel != "beta" {
		fields["update_channel"] = "Channel must be stable or beta."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	in.ACMEEmail = strings.TrimSpace(in.ACMEEmail)
	in.InstallerDomain = strings.TrimSpace(in.InstallerDomain)
	p := principal(c)
	if err := s.o.SaveSettings(c.Request.Context(), in, &p.Admin.ID); err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "settings.updated", "system_settings", "platform", map[string]any{"platform_name": in.PlatformName})
	s.publish(c, "settings", "settings.updated", map[string]any{"platform_name": in.PlatformName})
	c.JSON(http.StatusOK, gin.H{"settings": in})
}

// POST /api/v1/system/check-updates
func (s *Server) handleCheckUpdates(c *gin.Context) {
	if s.cfg.UpdateManifestURL == "" {
		c.JSON(http.StatusOK, gin.H{"configured": false, "current": version.Version, "message": "Update manifest URL is not configured. Set LOWKEY_UPDATE_MANIFEST_URL and use 'lowkey update --check'."})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.UpdateManifestURL, nil)
	if err != nil {
		s.badRequest(c, "Invalid update manifest URL configuration.")
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"configured": true, "current": version.Version, "error": "Could not reach the update manifest endpoint."})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	var manifest struct {
		Version    string `json:"version"`
		Channel    string `json:"channel"`
		ReleasedAt string `json:"released_at"`
		Notes      string `json:"notes"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(http.MaxBytesReader(c.Writer, resp.Body, 1<<20)).Decode(&manifest) != nil || manifest.Version == "" {
		c.JSON(http.StatusOK, gin.H{"configured": true, "current": version.Version, "error": "Update manifest is invalid or unreachable."})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"configured": true, "current": version.Version, "latest": manifest.Version, "channel": manifest.Channel,
		"released_at": manifest.ReleasedAt, "notes": manifest.Notes, "update_available": manifest.Version != version.Version,
	})
}

// ---------------------------------------------------------------------------
// Administrators
// ---------------------------------------------------------------------------

// GET /api/v1/administrators
func (s *Server) handleListAdmins(c *gin.Context) {
	admins, err := s.st.ListAdmins(c.Request.Context())
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"administrators": admins})
}

// POST /api/v1/administrators
func (s *Server) handleCreateAdmin(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	p := principal(c)
	var req struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	fields := map[string]string{}
	if req.Name == "" || len(req.Name) > 100 {
		fields["name"] = "Name is required."
	}
	if !validEmail(req.Email) {
		fields["email"] = "Enter a valid email address."
	}
	if len(req.Password) < 12 {
		fields["password"] = "Password must be at least 12 characters."
	}
	if !authz.ValidRole(req.Role) {
		fields["role"] = "Choose a valid role."
	}
	if req.Role == "owner" && p.Admin.Role != "owner" {
		fields["role"] = "Only an owner can create another owner."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	hash, err := crypto.HashPassword(req.Password)
	if err != nil {
		s.badRequest(c, err.Error())
		return
	}
	admin, err := s.st.CreateAdmin(c.Request.Context(), req.Email, req.Name, hash, req.Role)
	if err != nil {
		if store.IsUniqueViolation(err) {
			s.conflict(c, "An administrator with this email already exists.")
			return
		}
		s.internal(c, err)
		return
	}
	s.audit(c, "admin.created", "administrator", admin.ID, map[string]any{"email": admin.Email, "role": admin.Role})
	c.JSON(http.StatusCreated, gin.H{"administrator": admin})
}

// PATCH /api/v1/administrators/:id
func (s *Server) handleUpdateAdmin(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	p := principal(c)
	id := c.Param("id")
	var req struct {
		Role     *string `json:"role"`
		IsActive *bool   `json:"is_active"`
	}
	if !bindJSON(c, &req) {
		return
	}
	target, err := s.st.AdminByID(c.Request.Context(), id)
	if err != nil {
		s.notFound(c, "administrator")
		return
	}
	if target.Role == "owner" && p.Admin.Role != "owner" {
		s.forbidden(c)
		return
	}
	if req.Role != nil {
		if !authz.ValidRole(*req.Role) {
			s.badRequest(c, "Invalid role.")
			return
		}
		if *req.Role == "owner" && p.Admin.Role != "owner" {
			s.forbidden(c)
			return
		}
		// Never demote the last owner.
		if target.Role == "owner" && *req.Role != "owner" {
			if !s.hasAnotherActiveOwner(c, target.ID) {
				s.badRequest(c, "At least one active owner is required.")
				return
			}
		}
		if _, err := s.st.Pool.Exec(c.Request.Context(), `UPDATE administrators SET role = $2, updated_at = now() WHERE id = $1`, id, *req.Role); err != nil {
			s.internal(c, err)
			return
		}
	}
	if req.IsActive != nil {
		if target.ID == p.Admin.ID && !*req.IsActive {
			s.badRequest(c, "You cannot deactivate your own account.")
			return
		}
		if target.Role == "owner" && !*req.IsActive && !s.hasAnotherActiveOwner(c, target.ID) {
			s.badRequest(c, "At least one active owner is required.")
			return
		}
		if err := s.st.SetAdminActive(c.Request.Context(), id, *req.IsActive); err != nil {
			s.internal(c, err)
			return
		}
		if !*req.IsActive {
			_ = s.st.RevokeAllSessionsForAdmin(c.Request.Context(), id, "")
		}
	}
	s.audit(c, "admin.updated", "administrator", id, nil)
	updated, _ := s.st.AdminByID(c.Request.Context(), id)
	c.JSON(http.StatusOK, gin.H{"administrator": updated})
}

func (s *Server) hasAnotherActiveOwner(c *gin.Context, excludeID string) bool {
	var n int
	_ = s.st.Pool.QueryRow(c.Request.Context(), `SELECT count(*) FROM administrators WHERE role = 'owner' AND is_active = true AND id <> $1`, excludeID).Scan(&n)
	return n > 0
}

// DELETE /api/v1/administrators/:id
func (s *Server) handleDeleteAdmin(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	p := principal(c)
	id := c.Param("id")
	if id == p.Admin.ID {
		s.badRequest(c, "You cannot delete your own account.")
		return
	}
	target, err := s.st.AdminByID(c.Request.Context(), id)
	if err != nil {
		s.notFound(c, "administrator")
		return
	}
	if target.Role == "owner" {
		if p.Admin.Role != "owner" {
			s.forbidden(c)
			return
		}
		if !s.hasAnotherActiveOwner(c, target.ID) {
			s.badRequest(c, "At least one active owner is required.")
			return
		}
	}
	if err := s.st.DeleteAdmin(c.Request.Context(), id); err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "admin.deleted", "administrator", id, map[string]any{"email": target.Email})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

var _ = errors.New
