package store

import (
	"context"
	"time"
)

type Project struct {
	ID          string     `db:"id" json:"id"`
	Name        string     `db:"name" json:"name"`
	Slug        string     `db:"slug" json:"slug"`
	Description string     `db:"description" json:"description"`
	CreatedAt   time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at" json:"updated_at"`
	DeletedAt   *time.Time `db:"deleted_at" json:"deleted_at,omitempty"`
}

type ProjectWithStats struct {
	Project
	AppCount        int `db:"app_count" json:"app_count"`
	RunningApps     int `db:"running_apps" json:"running_apps"`
	DatabaseCount   int `db:"database_count" json:"database_count"`
	WorkerCount     int `db:"worker_count" json:"worker_count"`
	DeploymentCount int `db:"deployment_count" json:"deployment_count"`
}

type Environment struct {
	ID        string    `db:"id" json:"id"`
	ProjectID string    `db:"project_id" json:"project_id"`
	Name      string    `db:"name" json:"name"`
	Slug      string    `db:"slug" json:"slug"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

const projectCols = `id, name, slug, description, created_at, updated_at, deleted_at`

func (s *Store) ListProjects(ctx context.Context) ([]ProjectWithStats, error) {
	return collectAll[ProjectWithStats](s.Pool.Query(ctx, `
		SELECT p.id, p.name, p.slug, p.description, p.created_at, p.updated_at, p.deleted_at,
		       (SELECT count(*) FROM applications a WHERE a.project_id = p.id AND a.deleted_at IS NULL)::int AS app_count,
		       (SELECT count(*) FROM applications a WHERE a.project_id = p.id AND a.deleted_at IS NULL AND a.status = 'running')::int AS running_apps,
		       (SELECT count(*) FROM databases d WHERE d.project_id = p.id AND d.deleted_at IS NULL)::int AS database_count,
		       (SELECT count(*) FROM workers w JOIN applications a ON a.id = w.application_id WHERE a.project_id = p.id AND w.deleted_at IS NULL AND a.deleted_at IS NULL)::int AS worker_count,
		       (SELECT count(*) FROM application_deployments ad JOIN applications a ON a.id = ad.application_id WHERE a.project_id = p.id)::int AS deployment_count
		FROM projects p WHERE p.deleted_at IS NULL ORDER BY p.created_at ASC`))
}

func (s *Store) ProjectByID(ctx context.Context, id string) (*Project, error) {
	return collectOne[Project](s.Pool.Query(ctx, `SELECT `+projectCols+` FROM projects WHERE id = $1 AND deleted_at IS NULL`, id))
}

func (s *Store) ProjectBySlug(ctx context.Context, slug string) (*Project, error) {
	return collectOne[Project](s.Pool.Query(ctx, `SELECT `+projectCols+` FROM projects WHERE slug = $1 AND deleted_at IS NULL`, slug))
}

func (s *Store) CreateProject(ctx context.Context, name, slug, description string) (*Project, error) {
	p, err := collectOne[Project](s.Pool.Query(ctx,
		`INSERT INTO projects (name, slug, description) VALUES ($1,$2,$3) RETURNING `+projectCols, name, slug, description))
	if err != nil {
		return nil, err
	}
	// Every project starts with a production environment.
	if _, err := s.Pool.Exec(ctx, `INSERT INTO environments (project_id, name, slug) VALUES ($1, 'Production', 'production') ON CONFLICT DO NOTHING`, p.ID); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Store) UpdateProject(ctx context.Context, id, name, description string) (*Project, error) {
	return collectOne[Project](s.Pool.Query(ctx,
		`UPDATE projects SET name = $2, description = $3, updated_at = now() WHERE id = $1 AND deleted_at IS NULL RETURNING `+projectCols, id, name, description))
}

func (s *Store) SoftDeleteProject(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE projects SET deleted_at = now(), updated_at = now() WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListEnvironments(ctx context.Context, projectID string) ([]Environment, error) {
	return collectAll[Environment](s.Pool.Query(ctx, `SELECT id, project_id, name, slug, created_at FROM environments WHERE project_id = $1 ORDER BY created_at ASC`, projectID))
}

func (s *Store) EnvironmentByID(ctx context.Context, id string) (*Environment, error) {
	return collectOne[Environment](s.Pool.Query(ctx, `SELECT id, project_id, name, slug, created_at FROM environments WHERE id = $1`, id))
}

func (s *Store) CreateEnvironment(ctx context.Context, projectID, name, slug string) (*Environment, error) {
	return collectOne[Environment](s.Pool.Query(ctx,
		`INSERT INTO environments (project_id, name, slug) VALUES ($1,$2,$3) RETURNING id, project_id, name, slug, created_at`, projectID, name, slug))
}
