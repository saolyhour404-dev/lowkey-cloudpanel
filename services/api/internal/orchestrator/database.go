package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/queue"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// DatabaseTypeInfo describes a supported managed database engine.
type DatabaseTypeInfo struct {
	Type           string   `json:"type"`
	Label          string   `json:"label"`
	Description    string   `json:"description"`
	DefaultVersion string   `json:"default_version"`
	Versions       []string `json:"versions"`
	DefaultPort    int      `json:"default_port"`
	DataDir        string   `json:"-"`
	HasUsername    bool     `json:"has_username"`
	MinMemoryMB    int      `json:"min_memory_mb"`
	ImageTemplate  string   `json:"-"`
}

// DatabaseCatalog lists supported managed database engines. MinMemoryMB is the
// smallest container memory limit the engine starts reliably with: MySQL 8.4
// and MongoDB 7 crash-loop below roughly 512 MB (WiredTiger reserves a 256 MB
// cache plus overhead).
var DatabaseCatalog = []DatabaseTypeInfo{
	{Type: "postgres", Label: "PostgreSQL", Description: "Relational database with pg_dump/pg_restore backups.", DefaultVersion: "16", Versions: []string{"16", "17", "15", "14"}, DefaultPort: 5432, DataDir: "/var/lib/postgresql/data", HasUsername: true, MinMemoryMB: 128},
	{Type: "mysql", Label: "MySQL", Description: "Popular relational database (Oracle MySQL).", DefaultVersion: "8.4", Versions: []string{"8.4", "8.0"}, DefaultPort: 3306, DataDir: "/var/lib/mysql", HasUsername: true, MinMemoryMB: 512},
	{Type: "mariadb", Label: "MariaDB", Description: "Community-developed MySQL-compatible database.", DefaultVersion: "11.4", Versions: []string{"11.4", "10.11"}, DefaultPort: 3306, DataDir: "/var/lib/mysql", HasUsername: true, MinMemoryMB: 256},
	{Type: "mongo", Label: "MongoDB", Description: "Document database with mongodump/mongorestore backups.", DefaultVersion: "7.0", Versions: []string{"7.0", "6.0"}, DefaultPort: 27017, DataDir: "/data/db", HasUsername: true, MinMemoryMB: 512},
	{Type: "redis", Label: "Redis", Description: "In-memory key/value store with password auth and RDB persistence.", DefaultVersion: "7.4", Versions: []string{"7.4", "7.2"}, DefaultPort: 6379, DataDir: "/data", HasUsername: false, MinMemoryMB: 64},
}

// DatabaseTypeInfoFor returns catalog info for a database type.
func DatabaseTypeInfoFor(t string) (*DatabaseTypeInfo, bool) {
	for i := range DatabaseCatalog {
		if DatabaseCatalog[i].Type == t {
			return &DatabaseCatalog[i], true
		}
	}
	return nil, false
}

// ValidateDatabaseSpec checks type/version and fills defaults.
func ValidateDatabaseSpec(typ, version string) (string, error) {
	info, ok := DatabaseTypeInfoFor(typ)
	if !ok {
		return "", fmt.Errorf("unsupported database type %q", typ)
	}
	if version == "" {
		version = info.DefaultVersion
	}
	for _, v := range info.Versions {
		if v == version {
			return version, nil
		}
	}
	return "", fmt.Errorf("unsupported %s version %q (supported: %s)", typ, version, strings.Join(info.Versions, ", "))
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// DatabaseIdentifier converts a display name into a safe SQL identifier.
func DatabaseIdentifier(name string) string {
	s := nonAlnum.ReplaceAllString(strings.ToLower(name), "_")
	s = strings.Trim(s, "_")
	if s == "" {
		s = "lowkey_db"
	}
	if s[0] < 'a' || s[0] > 'z' {
		s = "db_" + s
	}
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

// CreateDatabaseInput is the validated input for creating a managed database.
type CreateDatabaseInput struct {
	ProjectID      string
	EnvironmentID  string
	Name           string
	Type           string
	Version        string
	NodeID         string
	CPULimit       float64
	MemoryLimitMB  int
	StorageMB      int
	ExternalAccess bool
}

// StartDatabaseCreation validates input, reserves a node, stores the database
// record with status "creating" and enqueues provisioning on the selected node.
func (o *Orchestrator) StartDatabaseCreation(ctx context.Context, in CreateDatabaseInput) (*store.Database, error) {
	info, ok := DatabaseTypeInfoFor(in.Type)
	if !ok {
		return nil, fmt.Errorf("unsupported database type %q", in.Type)
	}
	version, err := ValidateDatabaseSpec(in.Type, in.Version)
	if err != nil {
		return nil, err
	}
	req := PlacementRequest{ManualNodeID: in.NodeID, CPUs: in.CPULimit, MemoryMB: int64(in.MemoryLimitMB), DiskMB: int64(in.StorageMB)}
	node, err := o.SelectNode(ctx, req)
	if err != nil {
		return nil, err
	}
	id := uuid.NewString()
	password, err := crypto.RandomToken(24)
	if err != nil {
		return nil, err
	}
	pwEnc, err := o.box.EncryptString(password)
	if err != nil {
		return nil, err
	}
	dbName := DatabaseIdentifier(in.Name)
	username := "lowkey"
	if !info.HasUsername {
		username = "default"
	}
	containerName := "lowkey-db-" + shortID(id)
	db := &store.Database{
		ID: id, ProjectID: in.ProjectID, EnvironmentID: in.EnvironmentID, Name: in.Name, Type: in.Type, Version: version,
		NodeID: &node.ID, CPULimit: in.CPULimit, MemoryLimitMB: in.MemoryLimitMB, StorageMB: in.StorageMB,
		DBName: dbName, Username: username, PasswordEncrypted: pwEnc, ExternalAccess: in.ExternalAccess,
		ContainerName: containerName, InternalHost: containerName, InternalPort: info.DefaultPort, Status: "creating",
	}
	created, err := o.st.CreateDatabase(ctx, db)
	if err != nil {
		return nil, err
	}
	if err := o.Enqueue(ctx, queue.TaskDatabaseCreate, map[string]string{"database_id": id},
		asynq.Queue("critical"), asynq.MaxRetry(0), asynq.Timeout(15*time.Minute)); err != nil {
		msg := "failed to enqueue database provisioning: " + err.Error()
		_ = o.st.SetDatabaseStatus(ctx, id, "failed", &msg)
		return nil, errors.New(msg)
	}
	o.hub.Publish(ctx, "databases", "database.updated", map[string]any{"database_id": id, "status": "creating"})
	return created, nil
}

// ProvisionDatabase provisions the container for a previously created database row.
func (o *Orchestrator) ProvisionDatabase(ctx context.Context, dbID string) error {
	db, err := o.st.DatabaseByID(ctx, dbID)
	if err != nil {
		return err
	}
	info, ok := DatabaseTypeInfoFor(db.Type)
	if !ok || db.NodeID == nil {
		return errors.New("database record is incomplete")
	}
	fail := func(msg string) error {
		_ = o.st.SetDatabaseStatus(ctx, dbID, "failed", &msg)
		o.hub.Publish(ctx, "databases", "database.updated", map[string]any{"database_id": dbID, "status": "failed", "error": msg})
		o.Notify(ctx, "error", "database", "Database provisioning failed: "+db.Name, msg, "/databases/"+dbID)
		return nil
	}
	if !o.gw.IsConnected(*db.NodeID) {
		return fail("selected node agent is offline")
	}
	password, err := o.box.DecryptString(db.PasswordEncrypted)
	if err != nil {
		return fail("failed to decrypt database password")
	}
	createReq := protocol.DatabaseCreateRequest{
		DatabaseID: db.ID, Type: db.Type, Version: db.Version, ContainerName: db.ContainerName, DataSubdir: "databases/" + db.ID,
		DBName: db.DBName, Username: db.Username, Password: password,
		Limits:         protocol.ResourceLimits{CPUs: db.CPULimit, MemoryMB: int64(db.MemoryLimitMB)},
		ExternalAccess: db.ExternalAccess, Network: "lowkey-net",
	}
	raw, callErr := o.gw.Call(ctx, *db.NodeID, protocol.MDatabaseCreate, createReq)
	if callErr != nil {
		return fail(AgentError(callErr).Error())
	}
	var res protocol.DatabaseCreateResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return fail("invalid database.create result from agent")
	}
	var extPort *int
	if res.ExternalPort > 0 {
		p := res.ExternalPort
		extPort = &p
	}
	if err := o.st.SetDatabaseRuntime(ctx, db.ID, res.ContainerName, db.ContainerName, info.DefaultPort, extPort); err != nil {
		return fail("failed to store database runtime information")
	}
	_ = o.st.SetDatabaseStatus(ctx, db.ID, "running", nil)
	o.hub.Publish(ctx, "databases", "database.updated", map[string]any{"database_id": db.ID, "status": "running"})
	o.Notify(ctx, "success", "database", "Database ready: "+db.Name, fmt.Sprintf("%s %s is running on node", info.Label, db.Version), "/databases/"+db.ID)
	return nil
}

// DatabaseAction starts, stops or restarts a managed database container.
func (o *Orchestrator) DatabaseAction(ctx context.Context, db *store.Database, action string, requestedBy *string) error {
	if action != "start" && action != "stop" && action != "restart" {
		return errors.New("unsupported action")
	}
	if db.NodeID == nil || db.ContainerName == "" {
		return errors.New("database has no provisioned container")
	}
	req := protocol.DatabaseActionRequest{DatabaseID: db.ID, ContainerName: db.ContainerName, Type: db.Type, Action: action}
	if _, err := o.callAgent(ctx, *db.NodeID, protocol.MDatabaseAction, req, 90*time.Second, requestedBy); err != nil {
		return AgentError(err)
	}
	status := "running"
	if action == "stop" {
		status = "stopped"
	}
	_ = o.st.SetDatabaseStatus(ctx, db.ID, status, nil)
	o.hub.Publish(ctx, "databases", "database.updated", map[string]any{"database_id": db.ID, "status": status})
	return nil
}

// DeleteDatabase removes the container and optionally the data directory.
// Without deleteData the data directory stays on the node so nothing is destroyed silently.
func (o *Orchestrator) DeleteDatabase(ctx context.Context, db *store.Database, deleteData bool, requestedBy *string) error {
	if db.NodeID != nil && o.gw.IsConnected(*db.NodeID) && db.ContainerName != "" {
		req := protocol.DatabaseActionRequest{DatabaseID: db.ID, ContainerName: db.ContainerName, Type: db.Type, Action: "remove", DeleteData: deleteData, DataSubdir: "databases/" + db.ID}
		if _, err := o.callAgent(ctx, *db.NodeID, protocol.MDatabaseAction, req, 90*time.Second, requestedBy); err != nil {
			return fmt.Errorf("remove database container: %w", AgentError(err))
		}
	} else if db.NodeID != nil {
		return errors.New("node agent is offline; cannot remove the database container")
	}
	if err := o.st.SoftDeleteDatabase(ctx, db.ID); err != nil {
		return err
	}
	o.hub.Publish(ctx, "databases", "database.deleted", map[string]any{"database_id": db.ID})
	return nil
}
