package store

import (
	"context"
	"encoding/json"
	"time"
)

type Integration struct {
	ID               string          `db:"id" json:"id"`
	Provider         string          `db:"provider" json:"provider"`
	Config           json.RawMessage `db:"config" json:"config"`
	SecretsEncrypted string          `db:"secrets_encrypted" json:"-"`
	Status           string          `db:"status" json:"status"`
	LastSyncedAt     *time.Time      `db:"last_synced_at" json:"last_synced_at"`
	CreatedAt        time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt        time.Time       `db:"updated_at" json:"updated_at"`
}

const integrationCols = `id, provider, config, secrets_encrypted, status, last_synced_at, created_at, updated_at`

func (s *Store) IntegrationByProvider(ctx context.Context, provider string) (*Integration, error) {
	return collectOne[Integration](s.Pool.Query(ctx, `SELECT `+integrationCols+` FROM integrations WHERE provider = $1`, provider))
}

func (s *Store) UpsertIntegration(ctx context.Context, provider string, config json.RawMessage, secretsEnc string) (*Integration, error) {
	if len(config) == 0 {
		config = json.RawMessage(`{}`)
	}
	return collectOne[Integration](s.Pool.Query(ctx, `
		INSERT INTO integrations (provider, config, secrets_encrypted, status, last_synced_at) VALUES ($1,$2,$3,'configured',now())
		ON CONFLICT (provider) DO UPDATE SET config = EXCLUDED.config, secrets_encrypted = EXCLUDED.secrets_encrypted, status = 'configured', last_synced_at = now(), updated_at = now()
		RETURNING `+integrationCols, provider, config, secretsEnc))
}

func (s *Store) DeleteIntegration(ctx context.Context, provider string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM integrations WHERE provider = $1`, provider)
	return err
}

// ---------------------------------------------------------------------------
// Registries
// ---------------------------------------------------------------------------

type Registry struct {
	ID                string    `db:"id" json:"id"`
	Name              string    `db:"name" json:"name"`
	URL               string    `db:"url" json:"url"`
	Username          string    `db:"username" json:"username"`
	PasswordEncrypted string    `db:"password_encrypted" json:"-"`
	CreatedAt         time.Time `db:"created_at" json:"created_at"`
	UpdatedAt         time.Time `db:"updated_at" json:"updated_at"`
}

const registryCols = `id, name, url, username, password_encrypted, created_at, updated_at`

func (s *Store) ListRegistries(ctx context.Context) ([]Registry, error) {
	return collectAll[Registry](s.Pool.Query(ctx, `SELECT `+registryCols+` FROM registries ORDER BY name`))
}

func (s *Store) RegistryByID(ctx context.Context, id string) (*Registry, error) {
	return collectOne[Registry](s.Pool.Query(ctx, `SELECT `+registryCols+` FROM registries WHERE id = $1`, id))
}

func (s *Store) CreateRegistry(ctx context.Context, name, url, username, passwordEnc string) (*Registry, error) {
	return collectOne[Registry](s.Pool.Query(ctx,
		`INSERT INTO registries (name, url, username, password_encrypted) VALUES ($1,$2,$3,$4) RETURNING `+registryCols, name, url, username, passwordEnc))
}

func (s *Store) UpdateRegistry(ctx context.Context, id, name, url, username, passwordEnc string) (*Registry, error) {
	return collectOne[Registry](s.Pool.Query(ctx,
		`UPDATE registries SET name=$2, url=$3, username=$4, password_encrypted=$5, updated_at=now() WHERE id=$1 RETURNING `+registryCols, id, name, url, username, passwordEnc))
}

func (s *Store) DeleteRegistry(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM registries WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// Node extensions
// ---------------------------------------------------------------------------

type NodeExtension struct {
	ID           string     `db:"id" json:"id"`
	NodeID       string     `db:"node_id" json:"node_id"`
	ExtensionKey string     `db:"extension_key" json:"extension_key"`
	Status       string     `db:"status" json:"status"`
	Version      *string    `db:"version" json:"version"`
	LastError    *string    `db:"last_error" json:"last_error"`
	InstalledAt  *time.Time `db:"installed_at" json:"installed_at"`
	UpdatedAt    time.Time  `db:"updated_at" json:"updated_at"`
	NodeName     string     `db:"node_name" json:"node_name,omitempty"`
}

const nodeExtCols = `id, node_id, extension_key, status, version, last_error, installed_at, updated_at`

func (s *Store) ListNodeExtensions(ctx context.Context, nodeID string) ([]NodeExtension, error) {
	if nodeID != "" {
		return collectAll[NodeExtension](s.Pool.Query(ctx, `
			SELECT e.id, e.node_id, e.extension_key, e.status, e.version, e.last_error, e.installed_at, e.updated_at, n.name AS node_name
			FROM node_extensions e JOIN nodes n ON n.id = e.node_id WHERE e.node_id = $1 AND n.deleted_at IS NULL ORDER BY e.extension_key`, nodeID))
	}
	return collectAll[NodeExtension](s.Pool.Query(ctx, `
		SELECT e.id, e.node_id, e.extension_key, e.status, e.version, e.last_error, e.installed_at, e.updated_at, n.name AS node_name
		FROM node_extensions e JOIN nodes n ON n.id = e.node_id WHERE n.deleted_at IS NULL ORDER BY n.name, e.extension_key`))
}

func (s *Store) UpsertNodeExtension(ctx context.Context, nodeID, key, status string, version, lastError *string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO node_extensions (node_id, extension_key, status, version, last_error, installed_at)
		VALUES ($1,$2,$3,$4,$5, CASE WHEN $3 = 'installed' THEN now() ELSE NULL END)
		ON CONFLICT (node_id, extension_key) DO UPDATE SET status = EXCLUDED.status, version = EXCLUDED.version, last_error = EXCLUDED.last_error,
		       installed_at = CASE WHEN EXCLUDED.status = 'installed' THEN now() ELSE node_extensions.installed_at END, updated_at = now()`,
		nodeID, key, status, version, lastError)
	return err
}
