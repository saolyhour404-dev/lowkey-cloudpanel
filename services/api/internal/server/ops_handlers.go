package server

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/orchestrator"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// ---------------------------------------------------------------------------
// Monitoring & alerts
// ---------------------------------------------------------------------------

// GET /api/v1/monitoring/overview
func (s *Server) handleMonitoringOverview(c *gin.Context) {
	ctx := c.Request.Context()
	nodes, err := s.loadNodeOverviews(ctx)
	if err != nil {
		s.internal(c, err)
		return
	}
	active, _ := s.st.ListAlerts(ctx, "active", 100)
	resolved, _ := s.st.ListAlerts(ctx, "resolved", 30)
	settings := s.o.GetSettings(ctx)
	series, _ := s.st.ClusterMetricsSince(ctx, time.Now().Add(-time.Hour), 60)
	c.JSON(http.StatusOK, gin.H{
		"nodes": nodes, "alerts_active": active, "alerts_resolved": resolved, "thresholds": settings.AlertThresholds, "series_1h": series,
	})
}

// GET /api/v1/alerts?status=active|resolved|all
func (s *Server) handleListAlerts(c *gin.Context) {
	status := c.Query("status")
	if status == "all" {
		status = ""
	}
	alerts, err := s.st.ListAlerts(c.Request.Context(), status, queryInt(c, "limit", 100))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"alerts": alerts})
}

// POST /api/v1/alerts/:id/acknowledge
func (s *Server) handleAcknowledgeAlert(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	p := principal(c)
	if err := s.st.AcknowledgeAlert(c.Request.Context(), c.Param("id"), p.Admin.ID); err != nil {
		s.storeErr(c, err, "active alert")
		return
	}
	s.audit(c, "alert.acknowledged", "alert", c.Param("id"), nil)
	s.hub.Publish(c.Request.Context(), "alerts", "alerts.updated", map[string]any{"alert_id": c.Param("id"), "status": "acknowledged"})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/alerts/:id/resolve
func (s *Server) handleResolveAlert(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	if err := s.st.ResolveAlert(c.Request.Context(), c.Param("id")); err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "alert.resolved_manually", "alert", c.Param("id"), nil)
	s.hub.Publish(c.Request.Context(), "alerts", "alerts.updated", map[string]any{"alert_id": c.Param("id"), "status": "resolved"})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ---------------------------------------------------------------------------
// System logs
// ---------------------------------------------------------------------------

func (s *Server) logFilterFromQuery(c *gin.Context) store.LogFilter {
	f := store.LogFilter{
		Limit: queryInt(c, "limit", 100), Offset: queryInt(c, "offset", 0),
		Source: c.Query("source"), Level: c.Query("level"), NodeID: c.Query("node_id"),
		ApplicationID: c.Query("application_id"), Search: c.Query("q"),
	}
	if v := c.Query("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.Since = &t
		}
	}
	if v := c.Query("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.Until = &t
		}
	}
	return f
}

// GET /api/v1/logs
func (s *Server) handleListLogs(c *gin.Context) {
	f := s.logFilterFromQuery(c)
	items, total, err := s.st.ListLogs(c.Request.Context(), f)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "limit": f.Limit, "offset": f.Offset})
}

// GET /api/v1/logs/export
func (s *Server) handleExportLogs(c *gin.Context) {
	f := s.logFilterFromQuery(c)
	f.Limit = 5000
	f.Offset = 0
	items, _, err := s.st.ListLogs(c.Request.Context(), f)
	if err != nil {
		s.internal(c, err)
		return
	}
	var b strings.Builder
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		fmt.Fprintf(&b, "%s %-5s %-8s %s\n", it.TS.Format(time.RFC3339), strings.ToUpper(it.Level), it.Source, it.Message)
	}
	c.Header("Content-Disposition", `attachment; filename="lowkey-logs-`+time.Now().UTC().Format("20060102-150405")+`.log"`)
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(b.String()))
}

// ---------------------------------------------------------------------------
// Backups & schedules
// ---------------------------------------------------------------------------

// GET /api/v1/backups
func (s *Server) handleListBackups(c *gin.Context) {
	items, err := s.st.ListBackups(c.Request.Context(), queryInt(c, "limit", 50))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"backups": items})
}

func validateS3Input(in *struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
	UseSSL    bool   `json:"use_ssl"`
	Prefix    string `json:"prefix"`
}) map[string]string {
	f := map[string]string{}
	if len(in.Endpoint) > 300 || in.Endpoint == "" {
		f["endpoint"] = "S3 endpoint is required (e.g. s3.amazonaws.com or minio.example.com:9000)."
	} else if strings.Contains(in.Endpoint, "://") {
		u, err := url.Parse(in.Endpoint)
		if err != nil || u.Host == "" {
			f["endpoint"] = "Enter a valid S3 endpoint."
		} else {
			in.Endpoint = u.Host
			in.UseSSL = u.Scheme == "https"
		}
	}
	if in.Bucket == "" || len(in.Bucket) > 63 {
		f["bucket"] = "Bucket name is required."
	}
	if in.AccessKey == "" {
		f["access_key"] = "Access key is required."
	}
	if in.SecretKey == "" {
		f["secret_key"] = "Secret key is required."
	}
	if len(in.Prefix) > 200 {
		f["prefix"] = "Prefix is too long."
	}
	return f
}

// POST /api/v1/backups
func (s *Server) handleCreateBackup(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	var req struct {
		Type     string `json:"type"`
		TargetID string `json:"target_id"`
		Storage  string `json:"storage"`
		S3       *struct {
			Endpoint  string `json:"endpoint"`
			Region    string `json:"region"`
			Bucket    string `json:"bucket"`
			AccessKey string `json:"access_key"`
			SecretKey string `json:"secret_key"`
			UseSSL    bool   `json:"use_ssl"`
			Prefix    string `json:"prefix"`
		} `json:"s3"`
	}
	if !bindJSON(c, &req) {
		return
	}
	fields := map[string]string{}
	if req.Type != "platform" && req.Type != "database" && req.Type != "volume" {
		fields["type"] = "Backup type must be platform, database or volume."
	}
	if req.Storage == "" {
		req.Storage = "local"
	}
	var s3cfg *protocol.S3Config
	if req.Storage == "s3" {
		if req.S3 == nil {
			fields["s3"] = "S3 configuration is required for S3 storage."
		} else if sf := validateS3Input(req.S3); len(sf) > 0 {
			for k, v := range sf {
				fields["s3."+k] = v
			}
		} else {
			s3cfg = &protocol.S3Config{Endpoint: req.S3.Endpoint, Region: req.S3.Region, Bucket: req.S3.Bucket, AccessKey: req.S3.AccessKey, SecretKey: req.S3.SecretKey, UseSSL: req.S3.UseSSL, Prefix: req.S3.Prefix}
		}
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	p := principal(c)
	backup, err := s.o.StartBackup(c.Request.Context(), orchestrator.BackupRequest{
		Type: req.Type, TargetID: req.TargetID, Storage: req.Storage, S3: s3cfg, CreatedBy: &p.Admin.ID,
	})
	if err != nil {
		s.badRequest(c, err.Error())
		return
	}
	s.audit(c, "backup.started", "backup", backup.ID, map[string]any{"type": req.Type, "target_id": req.TargetID, "storage": req.Storage})
	c.JSON(http.StatusAccepted, gin.H{"backup": backup})
}

func (s *Server) loadBackup(c *gin.Context) (*store.Backup, bool) {
	b, err := s.st.BackupByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "backup")
		return nil, false
	}
	return b, true
}

// GET /api/v1/backups/:id
func (s *Server) handleGetBackup(c *gin.Context) {
	b, ok := s.loadBackup(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"backup": b})
}

// DELETE /api/v1/backups/:id
func (s *Server) handleDeleteBackup(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	b, ok := s.loadBackup(c)
	if !ok {
		return
	}
	if b.Status == "running" || b.Status == "pending" {
		s.conflict(c, "The backup is still in progress.")
		return
	}
	if err := s.o.DeleteBackup(c.Request.Context(), b); err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "backup.deleted", "backup", b.ID, map[string]any{"name": b.Name})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/backups/:id/verify
func (s *Server) handleVerifyBackup(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	b, ok := s.loadBackup(c)
	if !ok {
		return
	}
	if b.Status != "completed" {
		s.badRequest(c, "Only completed backups can be verified.")
		return
	}
	okv, sha, err := s.o.VerifyStoredBackup(c.Request.Context(), b)
	if err != nil {
		abortErr(c, http.StatusUnprocessableEntity, "verification_error", "Verification failed: "+err.Error())
		return
	}
	_ = s.st.MarkBackupVerified(c.Request.Context(), b.ID, okv, strPtr(sha))
	s.audit(c, "backup.verified", "backup", b.ID, map[string]any{"verified": okv})
	if !okv {
		abortErr(c, http.StatusUnprocessableEntity, "verification_failed", "Backup checksum does not match the recorded value.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"verified": true, "sha256": sha})
}

// POST /api/v1/backups/:id/restore  {confirm}
func (s *Server) handleRestoreBackup(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	b, ok := s.loadBackup(c)
	if !ok {
		return
	}
	var req struct {
		Confirm string `json:"confirm"`
	}
	if !bindJSON(c, &req) {
		return
	}
	p := principal(c)
	if err := s.o.StartRestore(c.Request.Context(), b, req.Confirm, &p.Admin.ID); err != nil {
		s.badRequest(c, err.Error())
		return
	}
	s.audit(c, "backup.restore_started", "backup", b.ID, map[string]any{"type": b.Type, "target_id": b.TargetID})
	c.JSON(http.StatusAccepted, gin.H{"ok": true, "message": "Restore job queued. You will receive a notification when it completes."})
}

// GET /api/v1/backups/:id/download (platform backups on local storage only)
func (s *Server) handleDownloadBackup(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	b, ok := s.loadBackup(c)
	if !ok {
		return
	}
	if b.Type != "platform" || b.Storage != "local" {
		s.badRequest(c, "Only local platform backups can be downloaded. Node backups stay on their node or in S3.")
		return
	}
	path := filepath.Join(s.cfg.BackupDir, "platform", filepath.Base(b.FileName))
	if _, err := os.Stat(path); err != nil {
		s.notFound(c, "backup archive")
		return
	}
	s.audit(c, "backup.downloaded", "backup", b.ID, map[string]any{"name": b.Name})
	c.FileAttachment(path, filepath.Base(b.FileName))
}

// GET /api/v1/backup-schedules
func (s *Server) handleListBackupSchedules(c *gin.Context) {
	items, err := s.st.ListBackupSchedules(c.Request.Context())
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"schedules": items})
}

type scheduleRequest struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	TargetID      string `json:"target_id"`
	NodeID        string `json:"node_id"`
	Cron          string `json:"cron"`
	Timezone      string `json:"timezone"`
	Storage       string `json:"storage"`
	RetentionDays int    `json:"retention_days"`
	Enabled       *bool  `json:"enabled"`
	S3            *struct {
		Endpoint  string `json:"endpoint"`
		Region    string `json:"region"`
		Bucket    string `json:"bucket"`
		AccessKey string `json:"access_key"`
		SecretKey string `json:"secret_key"`
		UseSSL    bool   `json:"use_ssl"`
		Prefix    string `json:"prefix"`
	} `json:"s3"`
}

func validateScheduleRequest(req *scheduleRequest, isCreate bool, existing *store.BackupSchedule) map[string]string {
	f := map[string]string{}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 80 {
		f["name"] = "Schedule name is required (max 80 characters)."
	}
	if req.Type != "platform" && req.Type != "database" && req.Type != "volume" {
		f["type"] = "Type must be platform, database or volume."
	}
	if req.Type == "platform" {
		req.TargetID = ""
		req.NodeID = ""
	} else if req.TargetID == "" {
		f["target_id"] = "Choose a target for the backup."
	}
	if req.Timezone == "" {
		req.Timezone = "UTC"
	}
	if _, err := orchestrator.ValidateCron(req.Cron, req.Timezone); err != nil {
		f["cron"] = err.Error()
	}
	if req.Storage == "" {
		req.Storage = "local"
	}
	if req.Storage != "local" && req.Storage != "s3" {
		f["storage"] = "Storage must be local or s3."
	}
	if req.Storage == "s3" {
		hasExisting := existing != nil && existing.S3ConfigEncrypted != nil && *existing.S3ConfigEncrypted != ""
		if req.S3 == nil && !hasExisting {
			f["s3"] = "S3 configuration is required."
		} else if req.S3 != nil {
			if sf := validateS3Input(req.S3); len(sf) > 0 {
				for k, v := range sf {
					f["s3."+k] = v
				}
			}
		}
	}
	if req.RetentionDays == 0 {
		req.RetentionDays = 14
	}
	if req.RetentionDays < 1 || req.RetentionDays > 3650 {
		f["retention_days"] = "Retention must be between 1 and 3650 days."
	}
	return f
}

// POST /api/v1/backup-schedules
func (s *Server) handleCreateBackupSchedule(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	var req scheduleRequest
	if !bindJSON(c, &req) {
		return
	}
	fields := validateScheduleRequest(&req, true, nil)
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	// Verify target exists and resolve its node.
	var targetID *string
	var nodeID *string
	switch req.Type {
	case "database":
		db, err := s.st.DatabaseByID(ctx, req.TargetID)
		if err != nil {
			abortFieldErrors(c, map[string]string{"target_id": "Database not found."})
			return
		}
		targetID, nodeID = &db.ID, db.NodeID
	case "volume":
		vol, err := s.st.VolumeByID(ctx, req.TargetID)
		if err != nil {
			abortFieldErrors(c, map[string]string{"target_id": "Volume not found."})
			return
		}
		targetID, nodeID = &vol.ID, vol.NodeID
	}
	var s3Enc *string
	if req.Storage == "s3" && req.S3 != nil {
		enc, err := s.box.EncryptJSON(protocol.S3Config{Endpoint: req.S3.Endpoint, Region: req.S3.Region, Bucket: req.S3.Bucket, AccessKey: req.S3.AccessKey, SecretKey: req.S3.SecretKey, UseSSL: req.S3.UseSSL, Prefix: req.S3.Prefix})
		if err != nil {
			s.internal(c, err)
			return
		}
		s3Enc = &enc
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	sc, err := s.st.CreateBackupSchedule(ctx, &store.BackupSchedule{
		Name: req.Name, Type: req.Type, TargetID: targetID, NodeID: nodeID, Cron: strings.TrimSpace(req.Cron), Timezone: req.Timezone,
		Storage: req.Storage, S3ConfigEncrypted: s3Enc, RetentionDays: req.RetentionDays, Enabled: enabled,
	})
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "backup_schedule.created", "backup_schedule", sc.ID, map[string]any{"name": sc.Name, "type": sc.Type, "cron": sc.Cron})
	sc.HasS3Config = s3Enc != nil
	sc.S3ConfigEncrypted = nil
	c.JSON(http.StatusCreated, gin.H{"schedule": sc})
}

// PATCH /api/v1/backup-schedules/:id
func (s *Server) handleUpdateBackupSchedule(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	sc, err := s.st.BackupScheduleByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "backup schedule")
		return
	}
	var req scheduleRequest
	if !bindJSON(c, &req) {
		return
	}
	fields := validateScheduleRequest(&req, false, sc)
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	sc.Name, sc.Cron, sc.Timezone, sc.Storage, sc.RetentionDays = req.Name, strings.TrimSpace(req.Cron), req.Timezone, req.Storage, req.RetentionDays
	if req.Enabled != nil {
		sc.Enabled = *req.Enabled
	}
	if req.Storage == "s3" && req.S3 != nil {
		enc, err := s.box.EncryptJSON(protocol.S3Config{Endpoint: req.S3.Endpoint, Region: req.S3.Region, Bucket: req.S3.Bucket, AccessKey: req.S3.AccessKey, SecretKey: req.S3.SecretKey, UseSSL: req.S3.UseSSL, Prefix: req.S3.Prefix})
		if err != nil {
			s.internal(c, err)
			return
		}
		sc.S3ConfigEncrypted = &enc
	}
	updated, err := s.st.UpdateBackupSchedule(ctx, sc)
	if err != nil {
		s.storeErr(c, err, "backup schedule")
		return
	}
	s.audit(c, "backup_schedule.updated", "backup_schedule", sc.ID, map[string]any{"name": sc.Name})
	updated.HasS3Config = updated.S3ConfigEncrypted != nil
	updated.S3ConfigEncrypted = nil
	c.JSON(http.StatusOK, gin.H{"schedule": updated})
}

// DELETE /api/v1/backup-schedules/:id
func (s *Server) handleDeleteBackupSchedule(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	sc, err := s.st.BackupScheduleByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "backup schedule")
		return
	}
	if err := s.st.DeleteBackupSchedule(c.Request.Context(), sc.ID); err != nil {
		s.storeErr(c, err, "backup schedule")
		return
	}
	s.audit(c, "backup_schedule.deleted", "backup_schedule", sc.ID, map[string]any{"name": sc.Name})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ---------------------------------------------------------------------------
// Notification channels
// ---------------------------------------------------------------------------

// Notification channels subscribe to notification categories (not the dotted
// outgoing-webhook event names) because dispatchChannels matches on category.
var channelEvents = map[string]bool{"*": true, "deployment": true, "backup": true, "database": true, "cron": true, "alert": true}

func validateChannelEvents(events []string) ([]string, string) {
	if len(events) == 0 {
		return []string{}, ""
	}
	seen := map[string]bool{}
	out := []string{}
	for _, e := range events {
		e = strings.TrimSpace(e)
		if !channelEvents[e] {
			return nil, "Unknown notification category: " + e + " (use *, deployment, backup, database, cron or alert)"
		}
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out, ""
}

func validateChannelConfig(ctx *gin.Context, kind string, cfg *orchestrator.ChannelConfig, allowPrivate bool) map[string]string {
	f := map[string]string{}
	switch kind {
	case "webhook":
		if err := orchestrator.ValidateOutboundURL(ctx.Request.Context(), cfg.URL, allowPrivate); err != nil {
			f["url"] = err.Error()
		}
		if len(cfg.Secret) > 256 {
			f["secret"] = "Secret is too long."
		}
	case "slack":
		if err := orchestrator.ValidateOutboundURL(ctx.Request.Context(), cfg.WebhookURL, false); err != nil {
			f["webhook_url"] = "Enter a valid Slack incoming webhook URL."
		} else if u, _ := url.Parse(cfg.WebhookURL); u == nil || u.Hostname() != "hooks.slack.com" {
			f["webhook_url"] = "Slack webhooks must be hosted on hooks.slack.com."
		}
	case "discord":
		if err := orchestrator.ValidateOutboundURL(ctx.Request.Context(), cfg.WebhookURL, false); err != nil {
			f["webhook_url"] = "Enter a valid Discord webhook URL."
		} else if u, _ := url.Parse(cfg.WebhookURL); u == nil || (u.Hostname() != "discord.com" && u.Hostname() != "discordapp.com" && u.Hostname() != "ptb.discord.com" && u.Hostname() != "canary.discord.com") {
			f["webhook_url"] = "Discord webhooks must be hosted on discord.com."
		}
	case "email":
		host := strings.TrimSpace(cfg.SMTPHost)
		if host == "" || len(host) > 255 || strings.ContainsAny(host, " /:\\@") {
			f["smtp_host"] = "Enter the SMTP server hostname."
		} else if ip := net.ParseIP(host); ip != nil && orchestrator.IsBlockedIP(ip) && !allowPrivate {
			f["smtp_host"] = "Private or loopback SMTP hosts are blocked unless 'allow_private_webhooks' is enabled."
		}
		if cfg.SMTPPort == 0 {
			cfg.SMTPPort = 587
		}
		if cfg.SMTPPort < 1 || cfg.SMTPPort > 65535 {
			f["smtp_port"] = "Port must be between 1 and 65535."
		}
		if !validEmail(cfg.From) {
			f["from"] = "Enter a valid sender email address."
		}
		if len(cfg.To) == 0 {
			f["to"] = "Add at least one recipient."
		}
		for _, to := range cfg.To {
			if !validEmail(strings.TrimSpace(to)) {
				f["to"] = "Invalid recipient address: " + to
				break
			}
		}
		if len(cfg.To) > 20 {
			f["to"] = "Too many recipients (max 20)."
		}
	default:
		f["kind"] = "Kind must be webhook, slack, discord or email."
	}
	return f
}

// GET /api/v1/notification-channels
func (s *Server) handleListChannels(c *gin.Context) {
	channels, err := s.st.ListNotificationChannels(c.Request.Context())
	if err != nil {
		s.internal(c, err)
		return
	}
	out := make([]gin.H, 0, len(channels))
	for _, ch := range channels {
		item := gin.H{"id": ch.ID, "name": ch.Name, "kind": ch.Kind, "events": ch.Events, "enabled": ch.Enabled, "last_status": ch.LastStatus, "last_used_at": ch.LastUsedAt, "created_at": ch.CreatedAt}
		// Non-secret summary of the destination.
		var cfg orchestrator.ChannelConfig
		if s.box.DecryptJSON(ch.ConfigEncrypted, &cfg) == nil {
			switch ch.Kind {
			case "webhook", "slack", "discord":
				target := cfg.URL
				if target == "" {
					target = cfg.WebhookURL
				}
				if u, err := url.Parse(target); err == nil {
					item["target"] = u.Host
				}
			case "email":
				item["target"] = cfg.SMTPHost + " → " + strings.Join(cfg.To, ", ")
			}
		}
		out = append(out, item)
	}
	c.JSON(http.StatusOK, gin.H{"channels": out})
}

// POST /api/v1/notification-channels
func (s *Server) handleCreateChannel(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	var req struct {
		Name    string                     `json:"name"`
		Kind    string                     `json:"kind"`
		Config  orchestrator.ChannelConfig `json:"config"`
		Events  []string                   `json:"events"`
		Enabled *bool                      `json:"enabled"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	fields := validateChannelConfig(c, req.Kind, &req.Config, s.o.GetSettings(c.Request.Context()).AllowPrivateWebhooks)
	if req.Name == "" || len(req.Name) > 80 {
		fields["name"] = "Name is required (max 80 characters)."
	}
	events, evErr := validateChannelEvents(req.Events)
	if evErr != "" {
		fields["events"] = evErr
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	enc, err := s.box.EncryptJSON(req.Config)
	if err != nil {
		s.internal(c, err)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	ch, err := s.st.CreateNotificationChannel(c.Request.Context(), &store.NotificationChannel{Name: req.Name, Kind: req.Kind, ConfigEncrypted: enc, Events: events, Enabled: enabled})
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "notification_channel.created", "notification_channel", ch.ID, map[string]any{"name": ch.Name, "kind": ch.Kind})
	c.JSON(http.StatusCreated, gin.H{"channel": gin.H{"id": ch.ID, "name": ch.Name, "kind": ch.Kind, "events": ch.Events, "enabled": ch.Enabled}})
}

// PATCH /api/v1/notification-channels/:id
func (s *Server) handleUpdateChannel(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	ctx := c.Request.Context()
	ch, err := s.st.NotificationChannelByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "notification channel")
		return
	}
	var req struct {
		Name    string                      `json:"name"`
		Config  *orchestrator.ChannelConfig `json:"config"`
		Events  []string                    `json:"events"`
		Enabled *bool                       `json:"enabled"`
	}
	if !bindJSON(c, &req) {
		return
	}
	fields := map[string]string{}
	if strings.TrimSpace(req.Name) == "" || len(req.Name) > 80 {
		fields["name"] = "Name is required (max 80 characters)."
	}
	if req.Config != nil {
		for k, v := range validateChannelConfig(c, ch.Kind, req.Config, s.o.GetSettings(ctx).AllowPrivateWebhooks) {
			fields[k] = v
		}
		if len(fields) == 0 {
			enc, err := s.box.EncryptJSON(*req.Config)
			if err != nil {
				s.internal(c, err)
				return
			}
			ch.ConfigEncrypted = enc
		}
	}
	events, evErr := validateChannelEvents(req.Events)
	if evErr != "" {
		fields["events"] = evErr
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	ch.Name, ch.Events = strings.TrimSpace(req.Name), events
	if req.Enabled != nil {
		ch.Enabled = *req.Enabled
	}
	updated, err := s.st.UpdateNotificationChannel(ctx, ch)
	if err != nil {
		s.storeErr(c, err, "notification channel")
		return
	}
	s.audit(c, "notification_channel.updated", "notification_channel", ch.ID, map[string]any{"name": ch.Name})
	c.JSON(http.StatusOK, gin.H{"channel": gin.H{"id": updated.ID, "name": updated.Name, "kind": updated.Kind, "events": updated.Events, "enabled": updated.Enabled}})
}

// DELETE /api/v1/notification-channels/:id
func (s *Server) handleDeleteChannel(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	ch, err := s.st.NotificationChannelByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "notification channel")
		return
	}
	if err := s.st.DeleteNotificationChannel(c.Request.Context(), ch.ID); err != nil {
		s.storeErr(c, err, "notification channel")
		return
	}
	s.audit(c, "notification_channel.deleted", "notification_channel", ch.ID, map[string]any{"name": ch.Name})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/notification-channels/:id/test
func (s *Server) handleTestChannel(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	ch, err := s.st.NotificationChannelByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "notification channel")
		return
	}
	if err := s.o.TestChannel(c.Request.Context(), ch); err != nil {
		_ = s.st.SetChannelStatus(c.Request.Context(), ch.ID, "error: "+err.Error())
		abortErr(c, http.StatusBadGateway, "delivery_failed", "Test notification failed: "+err.Error())
		return
	}
	_ = s.st.SetChannelStatus(c.Request.Context(), ch.ID, "ok")
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

var _ = errors.New
