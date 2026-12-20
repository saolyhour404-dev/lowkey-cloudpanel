package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// SSH keys
// ---------------------------------------------------------------------------

type SSHKey struct {
	ID                  string    `db:"id" json:"id"`
	Name                string    `db:"name" json:"name"`
	PublicKey           string    `db:"public_key" json:"public_key"`
	Fingerprint         string    `db:"fingerprint" json:"fingerprint"`
	PrivateKeyEncrypted *string   `db:"private_key_encrypted" json:"-"`
	CreatedAt           time.Time `db:"created_at" json:"created_at"`
	UpdatedAt           time.Time `db:"updated_at" json:"updated_at"`
}

const sshKeyCols = `id, name, public_key, fingerprint, private_key_encrypted, created_at, updated_at`

func (s *Store) ListSSHKeys(ctx context.Context) ([]SSHKey, error) {
	return collectAll[SSHKey](s.Pool.Query(ctx, `SELECT `+sshKeyCols+` FROM ssh_keys ORDER BY created_at DESC`))
}

func (s *Store) SSHKeyByID(ctx context.Context, id string) (*SSHKey, error) {
	return collectOne[SSHKey](s.Pool.Query(ctx, `SELECT `+sshKeyCols+` FROM ssh_keys WHERE id = $1`, id))
}

func (s *Store) CreateSSHKey(ctx context.Context, name, publicKey, fingerprint string, privateKeyEnc *string) (*SSHKey, error) {
	return collectOne[SSHKey](s.Pool.Query(ctx,
		`INSERT INTO ssh_keys (name, public_key, fingerprint, private_key_encrypted) VALUES ($1,$2,$3,$4) RETURNING `+sshKeyCols,
		name, publicKey, fingerprint, privateKeyEnc))
}

func (s *Store) DeleteSSHKey(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM ssh_keys WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// Firewall rules
// ---------------------------------------------------------------------------

type FirewallRule struct {
	ID        string    `db:"id" json:"id"`
	NodeID    string    `db:"node_id" json:"node_id"`
	Name      string    `db:"name" json:"name"`
	Action    string    `db:"action" json:"action"`
	Protocol  string    `db:"protocol" json:"protocol"`
	PortStart int       `db:"port_start" json:"port_start"`
	PortEnd   int       `db:"port_end" json:"port_end"`
	Source    string    `db:"source" json:"source"`
	Enabled   bool      `db:"enabled" json:"enabled"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

const firewallCols = `id, node_id, name, action, protocol, port_start, port_end, source, enabled, created_at, updated_at`

func (s *Store) ListFirewallRules(ctx context.Context, nodeID string) ([]FirewallRule, error) {
	if nodeID != "" {
		return collectAll[FirewallRule](s.Pool.Query(ctx, `SELECT `+firewallCols+` FROM firewall_rules WHERE node_id = $1 ORDER BY port_start, created_at`, nodeID))
	}
	return collectAll[FirewallRule](s.Pool.Query(ctx, `SELECT `+firewallCols+` FROM firewall_rules ORDER BY node_id, port_start`))
}

func (s *Store) FirewallRuleByID(ctx context.Context, id string) (*FirewallRule, error) {
	return collectOne[FirewallRule](s.Pool.Query(ctx, `SELECT `+firewallCols+` FROM firewall_rules WHERE id = $1`, id))
}

func (s *Store) CreateFirewallRule(ctx context.Context, r *FirewallRule) (*FirewallRule, error) {
	return collectOne[FirewallRule](s.Pool.Query(ctx, `
		INSERT INTO firewall_rules (node_id, name, action, protocol, port_start, port_end, source, enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+firewallCols,
		r.NodeID, r.Name, r.Action, r.Protocol, r.PortStart, r.PortEnd, r.Source, r.Enabled))
}

func (s *Store) DeleteFirewallRule(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM firewall_rules WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// Audit log
// ---------------------------------------------------------------------------

type AuditLog struct {
	ID           int64           `db:"id" json:"id"`
	TS           time.Time       `db:"ts" json:"ts"`
	AdminID      *string         `db:"admin_id" json:"admin_id"`
	ActorType    string          `db:"actor_type" json:"actor_type"`
	ActorLabel   string          `db:"actor_label" json:"actor_label"`
	Action       string          `db:"action" json:"action"`
	ResourceType string          `db:"resource_type" json:"resource_type"`
	ResourceID   string          `db:"resource_id" json:"resource_id"`
	Metadata     json.RawMessage `db:"metadata" json:"metadata"`
	IP           string          `db:"ip" json:"ip"`
	UserAgent    string          `db:"user_agent" json:"user_agent"`
}

type AuditFilter struct {
	Limit        int
	Offset       int
	ActionPrefix string
	ResourceType string
	ResourceID   string
	Search       string
	Since        *time.Time
	Until        *time.Time
	AdminID      string
}

const auditCols = `id, ts, admin_id, actor_type, actor_label, action, resource_type, resource_id, metadata, ip, user_agent`

func (s *Store) InsertAudit(ctx context.Context, a *AuditLog) error {
	if len(a.Metadata) == 0 {
		a.Metadata = json.RawMessage(`{}`)
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO audit_logs (admin_id, actor_type, actor_label, action, resource_type, resource_id, metadata, ip, user_agent)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		a.AdminID, a.ActorType, a.ActorLabel, a.Action, a.ResourceType, a.ResourceID, a.Metadata, a.IP, a.UserAgent)
	return err
}

func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]AuditLog, int, error) {
	where := ` WHERE 1=1`
	var args []any
	ph := func(v any) string {
		args = append(args, v)
		return "$" + itoa(len(args))
	}
	if f.ActionPrefix != "" {
		where += ` AND action LIKE ` + ph(f.ActionPrefix+"%")
	}
	if f.ResourceType != "" {
		where += ` AND resource_type = ` + ph(f.ResourceType)
	}
	if f.ResourceID != "" {
		where += ` AND resource_id = ` + ph(f.ResourceID)
	}
	if f.AdminID != "" {
		where += ` AND admin_id = ` + ph(f.AdminID)
	}
	if f.Search != "" {
		where += ` AND (action ILIKE ` + ph("%"+f.Search+"%") + ` OR actor_label ILIKE ` + ph("%"+f.Search+"%") + ` OR resource_id ILIKE ` + ph("%"+f.Search+"%") + `)`
	}
	if f.Since != nil {
		where += ` AND ts >= ` + ph(*f.Since)
	}
	if f.Until != nil {
		where += ` AND ts <= ` + ph(*f.Until)
	}
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	args = append(args, f.Limit, f.Offset)
	q := `SELECT ` + auditCols + ` FROM audit_logs` + where + ` ORDER BY ts DESC, id DESC LIMIT $` + itoa(len(args)-1) + ` OFFSET $` + itoa(len(args))
	items, err := collectAll[AuditLog](s.Pool.Query(ctx, q, args...))
	return items, total, err
}

func (s *Store) PruneAudit(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM audit_logs WHERE ts < $1`, before)
	return tag.RowsAffected(), err
}

// ---------------------------------------------------------------------------
// System log entries
// ---------------------------------------------------------------------------

type LogEntry struct {
	ID            int64           `db:"id" json:"id"`
	TS            time.Time       `db:"ts" json:"ts"`
	Source        string          `db:"source" json:"source"`
	Level         string          `db:"level" json:"level"`
	NodeID        *string         `db:"node_id" json:"node_id"`
	ApplicationID *string         `db:"application_id" json:"application_id"`
	Message       string          `db:"message" json:"message"`
	Metadata      json.RawMessage `db:"metadata" json:"metadata"`
	NodeName      *string         `db:"node_name" json:"node_name,omitempty"`
	AppName       *string         `db:"app_name" json:"app_name,omitempty"`
}

type LogFilter struct {
	Limit         int
	Offset        int
	Source        string
	Level         string
	NodeID        string
	ApplicationID string
	Search        string
	Since         *time.Time
	Until         *time.Time
}

func (s *Store) InsertLog(ctx context.Context, source, level string, nodeID, appID *string, message string, metadata json.RawMessage) error {
	if level == "" {
		level = "info"
	}
	if len(metadata) == 0 {
		metadata = json.RawMessage(`{}`)
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO log_entries (source, level, node_id, application_id, message, metadata) VALUES ($1,$2,$3,$4,$5,$6)`,
		source, level, nodeID, appID, message, metadata)
	return err
}

func (s *Store) ListLogs(ctx context.Context, f LogFilter) ([]LogEntry, int, error) {
	where := ` WHERE 1=1`
	var args []any
	ph := func(v any) string {
		args = append(args, v)
		return "$" + itoa(len(args))
	}
	if f.Source != "" {
		where += ` AND l.source = ` + ph(f.Source)
	}
	if f.Level != "" {
		where += ` AND l.level = ` + ph(f.Level)
	}
	if f.NodeID != "" {
		where += ` AND l.node_id = ` + ph(f.NodeID)
	}
	if f.ApplicationID != "" {
		where += ` AND l.application_id = ` + ph(f.ApplicationID)
	}
	if f.Search != "" {
		where += ` AND l.message ILIKE ` + ph("%"+f.Search+"%")
	}
	if f.Since != nil {
		where += ` AND l.ts >= ` + ph(*f.Since)
	}
	if f.Until != nil {
		where += ` AND l.ts <= ` + ph(*f.Until)
	}
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM log_entries l`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	args = append(args, f.Limit, f.Offset)
	q := `SELECT l.id, l.ts, l.source, l.level, l.node_id, l.application_id, l.message, l.metadata, n.name AS node_name, a.name AS app_name
	      FROM log_entries l LEFT JOIN nodes n ON n.id = l.node_id LEFT JOIN applications a ON a.id = l.application_id` + where +
		` ORDER BY l.ts DESC, l.id DESC LIMIT $` + itoa(len(args)-1) + ` OFFSET $` + itoa(len(args))
	items, err := collectAll[LogEntry](s.Pool.Query(ctx, q, args...))
	return items, total, err
}

func (s *Store) PruneLogs(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM log_entries WHERE ts < $1`, before)
	return tag.RowsAffected(), err
}

// SecurityEventFilter returns audit filter for security-relevant actions.
func SecurityActionPrefixes() []string {
	return []string{"auth.", "security.", "node.credentials", "firewall.", "sshkey."}
}

func MatchesAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
