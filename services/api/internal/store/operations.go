package store

import (
	"context"
	"encoding/json"
	"time"
)

// ---------------------------------------------------------------------------
// Backups & schedules
// ---------------------------------------------------------------------------

type Backup struct {
	ID             string     `db:"id" json:"id"`
	Name           string     `db:"name" json:"name"`
	Type           string     `db:"type" json:"type"`
	TargetID       *string    `db:"target_id" json:"target_id"`
	NodeID         *string    `db:"node_id" json:"node_id"`
	Storage        string     `db:"storage" json:"storage"`
	FileName       string     `db:"file_name" json:"file_name"`
	SizeBytes      *int64     `db:"size_bytes" json:"size_bytes"`
	ChecksumSHA256 *string    `db:"checksum_sha256" json:"checksum_sha256"`
	Status         string     `db:"status" json:"status"`
	Verified       bool       `db:"verified" json:"verified"`
	VerifiedAt     *time.Time `db:"verified_at" json:"verified_at"`
	Error          *string    `db:"error" json:"error"`
	ScheduleID     *string    `db:"schedule_id" json:"schedule_id"`
	CreatedBy      *string    `db:"created_by" json:"created_by"`
	StartedAt      *time.Time `db:"started_at" json:"started_at"`
	FinishedAt     *time.Time `db:"finished_at" json:"finished_at"`
	CreatedAt      time.Time  `db:"created_at" json:"created_at"`
	// joined
	TargetName *string `db:"target_name" json:"target_name"`
	NodeName   *string `db:"node_name" json:"node_name"`
}

type BackupSchedule struct {
	ID                string     `db:"id" json:"id"`
	Name              string     `db:"name" json:"name"`
	Type              string     `db:"type" json:"type"`
	TargetID          *string    `db:"target_id" json:"target_id"`
	NodeID            *string    `db:"node_id" json:"node_id"`
	Cron              string     `db:"cron" json:"cron"`
	Timezone          string     `db:"timezone" json:"timezone"`
	Storage           string     `db:"storage" json:"storage"`
	S3ConfigEncrypted *string    `db:"s3_config_encrypted" json:"-"`
	HasS3Config       bool       `db:"-" json:"has_s3_config"`
	RetentionDays     int        `db:"retention_days" json:"retention_days"`
	Enabled           bool       `db:"enabled" json:"enabled"`
	LastRunAt         *time.Time `db:"last_run_at" json:"last_run_at"`
	CreatedAt         time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt         time.Time  `db:"updated_at" json:"updated_at"`
	// joined
	TargetName *string `db:"target_name" json:"target_name"`
	NodeName   *string `db:"node_name" json:"node_name"`
}

const backupCols = `id, name, type, target_id, node_id, storage, file_name, size_bytes, checksum_sha256, status, verified, verified_at, error, schedule_id, created_by, started_at, finished_at, created_at`

const backupSelect = `SELECT b.id, b.name, b.type, b.target_id, b.node_id, b.storage, b.file_name, b.size_bytes, b.checksum_sha256, b.status, b.verified, b.verified_at, b.error,
	b.schedule_id, b.created_by, b.started_at, b.finished_at, b.created_at, n.name AS node_name,
	CASE WHEN b.type = 'database' THEN (SELECT name FROM databases d WHERE d.id = b.target_id)
	     WHEN b.type = 'volume' THEN (SELECT name FROM storage_volumes v WHERE v.id = b.target_id) END AS target_name
	FROM backups b LEFT JOIN nodes n ON n.id = b.node_id`

func (s *Store) CreateBackup(ctx context.Context, b *Backup) (*Backup, error) {
	return collectOne[Backup](s.Pool.Query(ctx, `
		INSERT INTO backups (name, type, target_id, node_id, storage, file_name, schedule_id, created_by, status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'pending') RETURNING `+backupCols,
		b.Name, b.Type, b.TargetID, b.NodeID, b.Storage, b.FileName, b.ScheduleID, b.CreatedBy))
}

func (s *Store) BackupByID(ctx context.Context, id string) (*Backup, error) {
	return collectOne[Backup](s.Pool.Query(ctx, backupSelect+` WHERE b.id = $1`, id))
}

func (s *Store) ListBackups(ctx context.Context, limit int) ([]Backup, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return collectAll[Backup](s.Pool.Query(ctx, backupSelect+` ORDER BY b.created_at DESC LIMIT $1`, limit))
}

func (s *Store) SetBackupRunning(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE backups SET status='running', started_at=now(), error=NULL WHERE id=$1`, id)
	return err
}

func (s *Store) FinishBackup(ctx context.Context, id, fileName string, size int64, sha string, verified bool) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE backups SET status='completed', file_name=$2, size_bytes=$3, checksum_sha256=$4, verified=$5,
		       verified_at = CASE WHEN $5 THEN now() ELSE NULL END, error=NULL, finished_at=now() WHERE id=$1`,
		id, fileName, size, sha, verified)
	return err
}

func (s *Store) FailBackup(ctx context.Context, id, errMsg string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE backups SET status='failed', error=$2, finished_at=now() WHERE id=$1`, id, errMsg)
	return err
}

func (s *Store) MarkBackupVerified(ctx context.Context, id string, verified bool, sha *string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE backups SET verified=$2, verified_at = CASE WHEN $2 THEN now() ELSE verified_at END,
		       checksum_sha256 = COALESCE($3, checksum_sha256) WHERE id=$1`, id, verified, sha)
	return err
}

func (s *Store) DeleteBackup(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM backups WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// StuckBackups returns backups left in pending/running beyond the cutoff.
func (s *Store) StuckBackups(ctx context.Context, olderThan time.Duration) ([]Backup, error) {
	return collectAll[Backup](s.Pool.Query(ctx, backupSelect+`
		WHERE b.status IN ('pending','running') AND b.created_at < now() - ($1 * interval '1 second')`, int(olderThan.Seconds())))
}

const scheduleCols = `id, name, type, target_id, node_id, cron, timezone, storage, s3_config_encrypted, retention_days, enabled, last_run_at, created_at, updated_at`

func (s *Store) ListBackupSchedules(ctx context.Context) ([]BackupSchedule, error) {
	rows, err := collectAll[BackupSchedule](s.Pool.Query(ctx, `
		SELECT sc.id, sc.name, sc.type, sc.target_id, sc.node_id, sc.cron, sc.timezone, sc.storage, sc.s3_config_encrypted, sc.retention_days, sc.enabled, sc.last_run_at, sc.created_at, sc.updated_at,
		       n.name AS node_name,
		       CASE WHEN sc.type = 'database' THEN (SELECT name FROM databases d WHERE d.id = sc.target_id)
		            WHEN sc.type = 'volume' THEN (SELECT name FROM storage_volumes v WHERE v.id = sc.target_id) END AS target_name
		FROM backup_schedules sc LEFT JOIN nodes n ON n.id = sc.node_id ORDER BY sc.created_at DESC`))
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].HasS3Config = rows[i].S3ConfigEncrypted != nil && *rows[i].S3ConfigEncrypted != ""
	}
	return rows, nil
}

func (s *Store) BackupScheduleByID(ctx context.Context, id string) (*BackupSchedule, error) {
	sc, err := collectOne[BackupSchedule](s.Pool.Query(ctx, `SELECT `+scheduleCols+` FROM backup_schedules WHERE id = $1`, id))
	if err != nil {
		return nil, err
	}
	sc.HasS3Config = sc.S3ConfigEncrypted != nil && *sc.S3ConfigEncrypted != ""
	return sc, nil
}

func (s *Store) CreateBackupSchedule(ctx context.Context, sc *BackupSchedule) (*BackupSchedule, error) {
	return collectOne[BackupSchedule](s.Pool.Query(ctx, `
		INSERT INTO backup_schedules (name, type, target_id, node_id, cron, timezone, storage, s3_config_encrypted, retention_days, enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING `+scheduleCols,
		sc.Name, sc.Type, sc.TargetID, sc.NodeID, sc.Cron, sc.Timezone, sc.Storage, sc.S3ConfigEncrypted, sc.RetentionDays, sc.Enabled))
}

func (s *Store) UpdateBackupSchedule(ctx context.Context, sc *BackupSchedule) (*BackupSchedule, error) {
	return collectOne[BackupSchedule](s.Pool.Query(ctx, `
		UPDATE backup_schedules SET name=$2, type=$3, target_id=$4, node_id=$5, cron=$6, timezone=$7, storage=$8, s3_config_encrypted=$9, retention_days=$10, enabled=$11, updated_at=now()
		WHERE id=$1 RETURNING `+scheduleCols,
		sc.ID, sc.Name, sc.Type, sc.TargetID, sc.NodeID, sc.Cron, sc.Timezone, sc.Storage, sc.S3ConfigEncrypted, sc.RetentionDays, sc.Enabled))
}

func (s *Store) DeleteBackupSchedule(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM backup_schedules WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetScheduleLastRun(ctx context.Context, id string, at time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE backup_schedules SET last_run_at=$2, updated_at=now() WHERE id=$1`, id, at)
	return err
}

// ---------------------------------------------------------------------------
// Alerts
// ---------------------------------------------------------------------------

type Alert struct {
	ID             string          `db:"id" json:"id"`
	Type           string          `db:"type" json:"type"`
	Severity       string          `db:"severity" json:"severity"`
	NodeID         *string         `db:"node_id" json:"node_id"`
	ApplicationID  *string         `db:"application_id" json:"application_id"`
	Title          string          `db:"title" json:"title"`
	Message        string          `db:"message" json:"message"`
	Status         string          `db:"status" json:"status"`
	Metadata       json.RawMessage `db:"metadata" json:"metadata"`
	FirstSeenAt    time.Time       `db:"first_seen_at" json:"first_seen_at"`
	LastSeenAt     time.Time       `db:"last_seen_at" json:"last_seen_at"`
	ResolvedAt     *time.Time      `db:"resolved_at" json:"resolved_at"`
	AcknowledgedAt *time.Time      `db:"acknowledged_at" json:"acknowledged_at"`
	AcknowledgedBy *string         `db:"acknowledged_by" json:"acknowledged_by"`
	NodeName       *string         `db:"node_name" json:"node_name,omitempty"`
	AppName        *string         `db:"app_name" json:"app_name,omitempty"`
}

const alertCols = `id, type, severity, node_id, application_id, title, message, status, metadata, first_seen_at, last_seen_at, resolved_at, acknowledged_at, acknowledged_by`

// ListAlerts returns alerts filtered by status ("active" matches active+acknowledged) or all when empty.
func (s *Store) ListAlerts(ctx context.Context, status string, limit int) ([]Alert, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT a.id, a.type, a.severity, a.node_id, a.application_id, a.title, a.message, a.status, a.metadata, a.first_seen_at, a.last_seen_at,
	             a.resolved_at, a.acknowledged_at, a.acknowledged_by, n.name AS node_name, app.name AS app_name
	      FROM alerts a LEFT JOIN nodes n ON n.id = a.node_id LEFT JOIN applications app ON app.id = a.application_id`
	var args []any
	switch status {
	case "active":
		q += ` WHERE a.status IN ('active','acknowledged')`
	case "resolved":
		q += ` WHERE a.status = 'resolved'`
	case "":
	default:
		args = append(args, status)
		q += ` WHERE a.status = $1`
	}
	args = append(args, limit)
	q += ` ORDER BY (a.status <> 'resolved') DESC, a.last_seen_at DESC LIMIT $` + itoa(len(args))
	return collectAll[Alert](s.Pool.Query(ctx, q, args...))
}

func (s *Store) AlertByID(ctx context.Context, id string) (*Alert, error) {
	return collectOne[Alert](s.Pool.Query(ctx, `SELECT `+alertCols+` FROM alerts WHERE id = $1`, id))
}

func (s *Store) CreateAlert(ctx context.Context, a *Alert) (*Alert, error) {
	if len(a.Metadata) == 0 {
		a.Metadata = json.RawMessage(`{}`)
	}
	return collectOne[Alert](s.Pool.Query(ctx, `
		INSERT INTO alerts (type, severity, node_id, application_id, title, message, metadata)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+alertCols,
		a.Type, a.Severity, a.NodeID, a.ApplicationID, a.Title, a.Message, a.Metadata))
}

func (s *Store) TouchAlert(ctx context.Context, id, message string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE alerts SET last_seen_at = now(), message = $2 WHERE id = $1`, id, message)
	return err
}

func (s *Store) ResolveAlert(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE alerts SET status='resolved', resolved_at=now() WHERE id=$1 AND status <> 'resolved'`, id)
	return err
}

func (s *Store) AcknowledgeAlert(ctx context.Context, id, adminID string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE alerts SET status='acknowledged', acknowledged_at=now(), acknowledged_by=$2 WHERE id=$1 AND status='active'`, id, adminID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// Notifications
// ---------------------------------------------------------------------------

type Notification struct {
	ID        string     `db:"id" json:"id"`
	Type      string     `db:"type" json:"type"`
	Category  string     `db:"category" json:"category"`
	Title     string     `db:"title" json:"title"`
	Message   string     `db:"message" json:"message"`
	Link      *string    `db:"link" json:"link"`
	ReadAt    *time.Time `db:"read_at" json:"read_at"`
	CreatedAt time.Time  `db:"created_at" json:"created_at"`
}

const notificationCols = `id, type, category, title, message, link, read_at, created_at`

func (s *Store) CreateNotification(ctx context.Context, typ, category, title, message, link string) (*Notification, error) {
	var linkPtr *string
	if link != "" {
		linkPtr = &link
	}
	return collectOne[Notification](s.Pool.Query(ctx,
		`INSERT INTO notifications (type, category, title, message, link) VALUES ($1,$2,$3,$4,$5) RETURNING `+notificationCols,
		typ, category, title, message, linkPtr))
}

func (s *Store) ListNotifications(ctx context.Context, unreadOnly bool, limit, offset int) ([]Notification, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := ""
	if unreadOnly {
		where = ` WHERE read_at IS NULL`
	}
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM notifications`+where).Scan(&total); err != nil {
		return nil, 0, err
	}
	items, err := collectAll[Notification](s.Pool.Query(ctx, `SELECT `+notificationCols+` FROM notifications`+where+` ORDER BY created_at DESC LIMIT $1 OFFSET $2`, limit, offset))
	return items, total, err
}

func (s *Store) CountUnreadNotifications(ctx context.Context) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE read_at IS NULL`).Scan(&n)
	return n, err
}

func (s *Store) MarkNotificationRead(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE notifications SET read_at = COALESCE(read_at, now()) WHERE id = $1`, id)
	return err
}

func (s *Store) MarkAllNotificationsRead(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `UPDATE notifications SET read_at = now() WHERE read_at IS NULL`)
	return err
}

func (s *Store) DeleteNotification(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM notifications WHERE id = $1`, id)
	return err
}

// ---------------------------------------------------------------------------
// Notification channels & outgoing webhooks
// ---------------------------------------------------------------------------

type NotificationChannel struct {
	ID              string     `db:"id" json:"id"`
	Name            string     `db:"name" json:"name"`
	Kind            string     `db:"kind" json:"kind"`
	ConfigEncrypted string     `db:"config_encrypted" json:"-"`
	Events          []string   `db:"events" json:"events"`
	Enabled         bool       `db:"enabled" json:"enabled"`
	LastStatus      *string    `db:"last_status" json:"last_status"`
	LastUsedAt      *time.Time `db:"last_used_at" json:"last_used_at"`
	CreatedAt       time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt       time.Time  `db:"updated_at" json:"updated_at"`
}

const channelCols = `id, name, kind, config_encrypted, events, enabled, last_status, last_used_at, created_at, updated_at`

func (s *Store) ListNotificationChannels(ctx context.Context) ([]NotificationChannel, error) {
	return collectAll[NotificationChannel](s.Pool.Query(ctx, `SELECT `+channelCols+` FROM notification_channels ORDER BY created_at`))
}

func (s *Store) NotificationChannelByID(ctx context.Context, id string) (*NotificationChannel, error) {
	return collectOne[NotificationChannel](s.Pool.Query(ctx, `SELECT `+channelCols+` FROM notification_channels WHERE id = $1`, id))
}

func (s *Store) CreateNotificationChannel(ctx context.Context, ch *NotificationChannel) (*NotificationChannel, error) {
	if ch.Events == nil {
		ch.Events = []string{}
	}
	return collectOne[NotificationChannel](s.Pool.Query(ctx,
		`INSERT INTO notification_channels (name, kind, config_encrypted, events, enabled) VALUES ($1,$2,$3,$4,$5) RETURNING `+channelCols,
		ch.Name, ch.Kind, ch.ConfigEncrypted, ch.Events, ch.Enabled))
}

func (s *Store) UpdateNotificationChannel(ctx context.Context, ch *NotificationChannel) (*NotificationChannel, error) {
	if ch.Events == nil {
		ch.Events = []string{}
	}
	return collectOne[NotificationChannel](s.Pool.Query(ctx,
		`UPDATE notification_channels SET name=$2, kind=$3, config_encrypted=$4, events=$5, enabled=$6, updated_at=now() WHERE id=$1 RETURNING `+channelCols,
		ch.ID, ch.Name, ch.Kind, ch.ConfigEncrypted, ch.Events, ch.Enabled))
}

func (s *Store) DeleteNotificationChannel(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM notification_channels WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetChannelStatus(ctx context.Context, id, status string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE notification_channels SET last_status=$2, last_used_at=now() WHERE id=$1`, id, status)
	return err
}

type Webhook struct {
	ID              string     `db:"id" json:"id"`
	Name            string     `db:"name" json:"name"`
	URL             string     `db:"url" json:"url"`
	SecretEncrypted string     `db:"secret_encrypted" json:"-"`
	Events          []string   `db:"events" json:"events"`
	Enabled         bool       `db:"enabled" json:"enabled"`
	LastTriggeredAt *time.Time `db:"last_triggered_at" json:"last_triggered_at"`
	LastStatus      *string    `db:"last_status" json:"last_status"`
	CreatedAt       time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt       time.Time  `db:"updated_at" json:"updated_at"`
}

const webhookCols = `id, name, url, secret_encrypted, events, enabled, last_triggered_at, last_status, created_at, updated_at`

func (s *Store) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	return collectAll[Webhook](s.Pool.Query(ctx, `SELECT `+webhookCols+` FROM webhooks ORDER BY created_at`))
}

func (s *Store) WebhookByID(ctx context.Context, id string) (*Webhook, error) {
	return collectOne[Webhook](s.Pool.Query(ctx, `SELECT `+webhookCols+` FROM webhooks WHERE id = $1`, id))
}

func (s *Store) CreateWebhook(ctx context.Context, w *Webhook) (*Webhook, error) {
	if w.Events == nil {
		w.Events = []string{}
	}
	return collectOne[Webhook](s.Pool.Query(ctx,
		`INSERT INTO webhooks (name, url, secret_encrypted, events, enabled) VALUES ($1,$2,$3,$4,$5) RETURNING `+webhookCols,
		w.Name, w.URL, w.SecretEncrypted, w.Events, w.Enabled))
}

func (s *Store) UpdateWebhook(ctx context.Context, w *Webhook) (*Webhook, error) {
	if w.Events == nil {
		w.Events = []string{}
	}
	return collectOne[Webhook](s.Pool.Query(ctx,
		`UPDATE webhooks SET name=$2, url=$3, secret_encrypted=$4, events=$5, enabled=$6, updated_at=now() WHERE id=$1 RETURNING `+webhookCols,
		w.ID, w.Name, w.URL, w.SecretEncrypted, w.Events, w.Enabled))
}

func (s *Store) DeleteWebhook(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM webhooks WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetWebhookStatus(ctx context.Context, id, status string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE webhooks SET last_status=$2, last_triggered_at=now() WHERE id=$1`, id, status)
	return err
}

type WebhookDelivery struct {
	ID          string    `db:"id" json:"id"`
	WebhookID   string    `db:"webhook_id" json:"webhook_id"`
	Event       string    `db:"event" json:"event"`
	URL         string    `db:"url" json:"url"`
	StatusCode  *int      `db:"status_code" json:"status_code"`
	Success     bool      `db:"success" json:"success"`
	Error       *string   `db:"error" json:"error"`
	DurationMs  *int      `db:"duration_ms" json:"duration_ms"`
	CreatedAt   time.Time `db:"created_at" json:"created_at"`
	WebhookName string    `db:"webhook_name" json:"webhook_name,omitempty"`
}

const deliveryCols = `id, webhook_id, event, url, status_code, success, error, duration_ms, created_at`

func (s *Store) RecordWebhookDelivery(ctx context.Context, d *WebhookDelivery) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO webhook_deliveries (webhook_id, event, url, status_code, success, error, duration_ms) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		d.WebhookID, d.Event, d.URL, d.StatusCode, d.Success, d.Error, d.DurationMs)
	return err
}

func (s *Store) ListWebhookDeliveries(ctx context.Context, webhookID string, limit int) ([]WebhookDelivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if webhookID != "" {
		return collectAll[WebhookDelivery](s.Pool.Query(ctx,
			`SELECT `+deliveryCols+` FROM webhook_deliveries WHERE webhook_id = $1 ORDER BY created_at DESC LIMIT $2`, webhookID, limit))
	}
	return collectAll[WebhookDelivery](s.Pool.Query(ctx, `
		SELECT d.id, d.webhook_id, d.event, d.url, d.status_code, d.success, d.error, d.duration_ms, d.created_at, w.name AS webhook_name
		FROM webhook_deliveries d JOIN webhooks w ON w.id = d.webhook_id ORDER BY d.created_at DESC LIMIT $1`, limit))
}

// ---------------------------------------------------------------------------
// System settings
// ---------------------------------------------------------------------------

func (s *Store) GetSetting(ctx context.Context, key string) (json.RawMessage, error) {
	var v json.RawMessage
	err := s.Pool.QueryRow(ctx, `SELECT value FROM system_settings WHERE key = $1`, key).Scan(&v)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return v, nil
}

func (s *Store) SetSetting(ctx context.Context, key string, value json.RawMessage, adminID *string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO system_settings (key, value, updated_by) VALUES ($1,$2,$3)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now(), updated_by = EXCLUDED.updated_by`, key, value, adminID)
	return err
}

func (s *Store) ListSettings(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := s.Pool.Query(ctx, `SELECT key, value FROM system_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]json.RawMessage{}
	for rows.Next() {
		var k string
		var v json.RawMessage
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}
