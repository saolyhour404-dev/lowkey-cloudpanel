package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Application struct {
	ID                  string          `db:"id" json:"id"`
	ProjectID           string          `db:"project_id" json:"project_id"`
	EnvironmentID       string          `db:"environment_id" json:"environment_id"`
	Name                string          `db:"name" json:"name"`
	Slug                string          `db:"slug" json:"slug"`
	Description         string          `db:"description" json:"description"`
	NodeID              *string         `db:"node_id" json:"node_id"`
	NodeSelector        json.RawMessage `db:"node_selector" json:"node_selector"`
	LocationPreference  string          `db:"location_preference" json:"location_preference"`
	BuildMethod         string          `db:"build_method" json:"build_method"`
	SourceType          string          `db:"source_type" json:"source_type"`
	RepoURL             *string         `db:"repo_url" json:"repo_url"`
	RepoBranch          string          `db:"repo_branch" json:"repo_branch"`
	GitHubRepo          *string         `db:"github_repo" json:"github_repo"`
	DockerImage         *string         `db:"docker_image" json:"docker_image"`
	DockerTag           string          `db:"docker_tag" json:"docker_tag"`
	DockerfilePath      string          `db:"dockerfile_path" json:"dockerfile_path"`
	BaseDirectory       string          `db:"base_directory" json:"base_directory"`
	BuildCommand        *string         `db:"build_command" json:"build_command"`
	StartCommand        *string         `db:"start_command" json:"start_command"`
	InstallCommand      *string         `db:"install_command" json:"install_command"`
	PublishDirectory    *string         `db:"publish_directory" json:"publish_directory"`
	Runtime             *string         `db:"runtime" json:"runtime"`
	RuntimeVersion      *string         `db:"runtime_version" json:"runtime_version"`
	Port                int             `db:"port" json:"port"`
	HealthCheckPath     string          `db:"health_check_path" json:"health_check_path"`
	HealthCheckPort     *int            `db:"health_check_port" json:"health_check_port"`
	Replicas            int             `db:"replicas" json:"replicas"`
	CPULimit            float64         `db:"cpu_limit" json:"cpu_limit"`
	MemoryLimitMB       int             `db:"memory_limit_mb" json:"memory_limit_mb"`
	PidsLimit           int             `db:"pids_limit" json:"pids_limit"`
	RunAsUser           string          `db:"run_as_user" json:"run_as_user"`
	RestartPolicy       string          `db:"restart_policy" json:"restart_policy"`
	AutoDeploy          bool            `db:"auto_deploy" json:"auto_deploy"`
	ComposeFile         string          `db:"compose_file" json:"compose_file"`
	ComposeContent      *string         `db:"compose_content" json:"compose_content"`
	BuildArgs           json.RawMessage `db:"build_args" json:"build_args"`
	Extensions          []string        `db:"extensions" json:"extensions"`
	RegistryID          *string         `db:"registry_id" json:"registry_id"`
	Status              string          `db:"status" json:"status"`
	StatusMessage       *string         `db:"status_message" json:"status_message"`
	CurrentImage        *string         `db:"current_image" json:"current_image"`
	CurrentDeploymentID *string         `db:"current_deployment_id" json:"current_deployment_id"`
	DeployedCommit      *string         `db:"deployed_commit" json:"deployed_commit"`
	LastDeployedAt      *time.Time      `db:"last_deployed_at" json:"last_deployed_at"`
	PublicPort          *int            `db:"public_port" json:"public_port"`
	DefaultURL          *string         `db:"default_url" json:"default_url"`
	CreatedAt           time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt           time.Time       `db:"updated_at" json:"updated_at"`
	DeletedAt           *time.Time      `db:"deleted_at" json:"deleted_at,omitempty"`
}

// ApplicationListItem is a joined row used in list views.
type ApplicationListItem struct {
	Application
	ProjectName     string  `db:"project_name" json:"project_name"`
	EnvironmentName string  `db:"environment_name" json:"environment_name"`
	NodeName        *string `db:"node_name" json:"node_name"`
	ReplicaCount    int     `db:"replica_count" json:"replica_count"`
	DomainCount     int     `db:"domain_count" json:"domain_count"`
}

const appCols = `id, project_id, environment_id, name, slug, description, node_id, node_selector, location_preference,
	build_method, source_type, repo_url, repo_branch, github_repo, docker_image, docker_tag, dockerfile_path, base_directory,
	build_command, start_command, install_command, publish_directory, runtime, runtime_version, port, health_check_path,
	health_check_port, replicas, cpu_limit, memory_limit_mb, pids_limit, run_as_user, restart_policy, auto_deploy, compose_file,
	compose_content, build_args, extensions, registry_id, status, status_message, current_image, current_deployment_id,
	deployed_commit, last_deployed_at, public_port, default_url, created_at, updated_at, deleted_at`

const appColsPrefixed = `a.id, a.project_id, a.environment_id, a.name, a.slug, a.description, a.node_id, a.node_selector, a.location_preference,
	a.build_method, a.source_type, a.repo_url, a.repo_branch, a.github_repo, a.docker_image, a.docker_tag, a.dockerfile_path, a.base_directory,
	a.build_command, a.start_command, a.install_command, a.publish_directory, a.runtime, a.runtime_version, a.port, a.health_check_path,
	a.health_check_port, a.replicas, a.cpu_limit, a.memory_limit_mb, a.pids_limit, a.run_as_user, a.restart_policy, a.auto_deploy, a.compose_file,
	a.compose_content, a.build_args, a.extensions, a.registry_id, a.status, a.status_message, a.current_image, a.current_deployment_id,
	a.deployed_commit, a.last_deployed_at, a.public_port, a.default_url, a.created_at, a.updated_at, a.deleted_at`

type AppFilter struct {
	ProjectID string
	NodeID    string
	Status    string
	Search    string
}

func (s *Store) ListApplications(ctx context.Context, f AppFilter) ([]ApplicationListItem, error) {
	q := `SELECT ` + appColsPrefixed + `, p.name AS project_name, e.name AS environment_name, n.name AS node_name,
	        (SELECT count(*) FROM application_replicas r WHERE r.application_id = a.id)::int AS replica_count,
	        (SELECT count(*) FROM domains d WHERE d.application_id = a.id)::int AS domain_count
	      FROM applications a
	      JOIN projects p ON p.id = a.project_id
	      JOIN environments e ON e.id = a.environment_id
	      LEFT JOIN nodes n ON n.id = a.node_id
	      WHERE a.deleted_at IS NULL AND p.deleted_at IS NULL`
	var args []any
	add := func(cond string, vals ...any) {
		for _, v := range vals {
			args = append(args, v)
			cond = strings.Replace(cond, "?", "$"+itoa(len(args)), 1)
		}
		q += " AND (" + cond + ")"
	}
	if f.ProjectID != "" {
		add("a.project_id = ?", f.ProjectID)
	}
	if f.NodeID != "" {
		add("a.node_id = ?", f.NodeID)
	}
	if f.Status != "" {
		add("a.status = ?", f.Status)
	}
	if f.Search != "" {
		like := "%" + f.Search + "%"
		add("a.name ILIKE ? OR a.description ILIKE ? OR COALESCE(a.repo_url,'') ILIKE ?", like, like, like)
	}
	q += ` ORDER BY a.created_at DESC`
	return collectAll[ApplicationListItem](s.Pool.Query(ctx, q, args...))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func (s *Store) ApplicationByID(ctx context.Context, id string) (*Application, error) {
	return collectOne[Application](s.Pool.Query(ctx, `SELECT `+appCols+` FROM applications WHERE id = $1 AND deleted_at IS NULL`, id))
}

func (s *Store) ApplicationBySlug(ctx context.Context, projectID, slug string) (*Application, error) {
	return collectOne[Application](s.Pool.Query(ctx, `SELECT `+appCols+` FROM applications WHERE project_id = $1 AND slug = $2 AND deleted_at IS NULL`, projectID, slug))
}

func (s *Store) CreateApplication(ctx context.Context, a *Application) (*Application, error) {
	if a.NodeSelector == nil {
		a.NodeSelector = json.RawMessage(`{}`)
	}
	if a.BuildArgs == nil {
		a.BuildArgs = json.RawMessage(`{}`)
	}
	if a.Extensions == nil {
		a.Extensions = []string{}
	}
	return collectOne[Application](s.Pool.Query(ctx, `
		INSERT INTO applications (project_id, environment_id, name, slug, description, node_id, node_selector, location_preference,
			build_method, source_type, repo_url, repo_branch, github_repo, docker_image, docker_tag, dockerfile_path, base_directory,
			build_command, start_command, install_command, publish_directory, runtime, runtime_version, port, health_check_path,
			health_check_port, replicas, cpu_limit, memory_limit_mb, pids_limit, run_as_user, restart_policy, auto_deploy, compose_file,
			compose_content, build_args, extensions, registry_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34,$35,$36,$37,$38)
		RETURNING `+appCols,
		a.ProjectID, a.EnvironmentID, a.Name, a.Slug, a.Description, a.NodeID, a.NodeSelector, a.LocationPreference,
		a.BuildMethod, a.SourceType, a.RepoURL, a.RepoBranch, a.GitHubRepo, a.DockerImage, a.DockerTag, a.DockerfilePath, a.BaseDirectory,
		a.BuildCommand, a.StartCommand, a.InstallCommand, a.PublishDirectory, a.Runtime, a.RuntimeVersion, a.Port, a.HealthCheckPath,
		a.HealthCheckPort, a.Replicas, a.CPULimit, a.MemoryLimitMB, a.PidsLimit, a.RunAsUser, a.RestartPolicy, a.AutoDeploy, a.ComposeFile,
		a.ComposeContent, a.BuildArgs, a.Extensions, a.RegistryID))
}

// UpdateApplication persists the editable configuration fields of an application.
func (s *Store) UpdateApplication(ctx context.Context, a *Application) (*Application, error) {
	if a.NodeSelector == nil {
		a.NodeSelector = json.RawMessage(`{}`)
	}
	if a.BuildArgs == nil {
		a.BuildArgs = json.RawMessage(`{}`)
	}
	if a.Extensions == nil {
		a.Extensions = []string{}
	}
	return collectOne[Application](s.Pool.Query(ctx, `
		UPDATE applications SET name=$2, description=$3, node_id=$4, node_selector=$5, location_preference=$6, build_method=$7,
			source_type=$8, repo_url=$9, repo_branch=$10, github_repo=$11, docker_image=$12, docker_tag=$13, dockerfile_path=$14,
			base_directory=$15, build_command=$16, start_command=$17, install_command=$18, publish_directory=$19, runtime=$20,
			runtime_version=$21, port=$22, health_check_path=$23, health_check_port=$24, replicas=$25, cpu_limit=$26, memory_limit_mb=$27,
			pids_limit=$28, run_as_user=$29, restart_policy=$30, auto_deploy=$31, compose_file=$32, compose_content=$33, build_args=$34,
			extensions=$35, registry_id=$36, updated_at=now()
		WHERE id=$1 AND deleted_at IS NULL RETURNING `+appCols,
		a.ID, a.Name, a.Description, a.NodeID, a.NodeSelector, a.LocationPreference, a.BuildMethod, a.SourceType, a.RepoURL, a.RepoBranch,
		a.GitHubRepo, a.DockerImage, a.DockerTag, a.DockerfilePath, a.BaseDirectory, a.BuildCommand, a.StartCommand, a.InstallCommand,
		a.PublishDirectory, a.Runtime, a.RuntimeVersion, a.Port, a.HealthCheckPath, a.HealthCheckPort, a.Replicas, a.CPULimit,
		a.MemoryLimitMB, a.PidsLimit, a.RunAsUser, a.RestartPolicy, a.AutoDeploy, a.ComposeFile, a.ComposeContent, a.BuildArgs,
		a.Extensions, a.RegistryID))
}

func (s *Store) SetApplicationStatus(ctx context.Context, id, status string, message *string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE applications SET status = $2, status_message = $3, updated_at = now() WHERE id = $1`, id, status, message)
	return err
}

// SetApplicationDeployment records the current deployment after a successful deploy.
func (s *Store) SetApplicationDeployment(ctx context.Context, id, status, image, deploymentID, commit string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE applications SET status = $2, status_message = NULL, current_image = $3, current_deployment_id = $4,
		       deployed_commit = NULLIF($5,''), last_deployed_at = now(), updated_at = now() WHERE id = $1`,
		id, status, image, deploymentID, commit)
	return err
}

// SetApplicationPublicAccess records the default direct access port and URL
// (http://<node public ip>:<random port>) assigned to an application on deploy.
func (s *Store) SetApplicationPublicAccess(ctx context.Context, id string, publicPort *int, defaultURL *string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE applications SET public_port = $2, default_url = $3, updated_at = now() WHERE id = $1`, id, publicPort, defaultURL)
	return err
}

func (s *Store) SoftDeleteApplication(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE applications SET deleted_at = now(), updated_at = now() WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// Deployments
// ---------------------------------------------------------------------------

type Deployment struct {
	ID              string     `db:"id" json:"id"`
	ApplicationID   string     `db:"application_id" json:"application_id"`
	NodeID          *string    `db:"node_id" json:"node_id"`
	Status          string     `db:"status" json:"status"`
	Trigger         string     `db:"trigger" json:"trigger"`
	CommitSHA       *string    `db:"commit_sha" json:"commit_sha"`
	CommitMessage   *string    `db:"commit_message" json:"commit_message"`
	ImageRef        *string    `db:"image_ref" json:"image_ref"`
	RuntimeDetected *string    `db:"runtime_detected" json:"runtime_detected"`
	BuildMethodUsed *string    `db:"build_method_used" json:"build_method_used"`
	LogText         string     `db:"log_text" json:"-"`
	Error           *string    `db:"error" json:"error"`
	DurationMs      *int       `db:"duration_ms" json:"duration_ms"`
	RollbackOf      *string    `db:"rollback_of" json:"rollback_of"`
	CreatedBy       *string    `db:"created_by" json:"created_by"`
	CreatedAt       time.Time  `db:"created_at" json:"created_at"`
	StartedAt       *time.Time `db:"started_at" json:"started_at"`
	FinishedAt      *time.Time `db:"finished_at" json:"finished_at"`
	// joined
	ApplicationName string  `db:"application_name" json:"application_name,omitempty"`
	ProjectName     string  `db:"project_name" json:"project_name,omitempty"`
	NodeName        *string `db:"node_name" json:"node_name,omitempty"`
	CreatedByName   *string `db:"created_by_name" json:"created_by_name,omitempty"`
}

const deploymentCols = `id, application_id, node_id, status, trigger, commit_sha, commit_message, image_ref, runtime_detected,
	build_method_used, log_text, error, duration_ms, rollback_of, created_by, created_at, started_at, finished_at`

const deploymentColsPrefixed = `d.id, d.application_id, d.node_id, d.status, d.trigger, d.commit_sha, d.commit_message, d.image_ref, d.runtime_detected,
	d.build_method_used, d.log_text, d.error, d.duration_ms, d.rollback_of, d.created_by, d.created_at, d.started_at, d.finished_at`

func (s *Store) CreateDeployment(ctx context.Context, applicationID string, nodeID *string, trigger string, rollbackOf, createdBy *string) (*Deployment, error) {
	return collectOne[Deployment](s.Pool.Query(ctx, `
		INSERT INTO application_deployments (application_id, node_id, trigger, rollback_of, created_by)
		VALUES ($1,$2,$3,$4,$5) RETURNING `+deploymentCols, applicationID, nodeID, trigger, rollbackOf, createdBy))
}

func (s *Store) DeploymentByID(ctx context.Context, id string) (*Deployment, error) {
	return collectOne[Deployment](s.Pool.Query(ctx, `SELECT `+deploymentCols+` FROM application_deployments WHERE id = $1`, id))
}

type DeploymentListItem struct {
	Deployment
	ApplicationName string  `db:"application_name" json:"application_name"`
	ProjectName     string  `db:"project_name" json:"project_name"`
	NodeName        *string `db:"node_name" json:"node_name"`
}

type DeploymentFilter struct {
	ApplicationID string
	ProjectID     string
	NodeID        string
	Status        string
	Limit         int
	Offset        int
}

func (s *Store) ListDeployments(ctx context.Context, f DeploymentFilter) ([]DeploymentListItem, int, error) {
	where := ` WHERE 1=1`
	args := []any{}
	if f.ApplicationID != "" {
		args = append(args, f.ApplicationID)
		where += ` AND d.application_id = $` + itoa(len(args))
	}
	if f.ProjectID != "" {
		args = append(args, f.ProjectID)
		where += ` AND a.project_id = $` + itoa(len(args))
	}
	if f.NodeID != "" {
		args = append(args, f.NodeID)
		where += ` AND d.node_id = $` + itoa(len(args))
	}
	if f.Status != "" {
		args = append(args, f.Status)
		where += ` AND d.status = $` + itoa(len(args))
	}
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM application_deployments d JOIN applications a ON a.id = d.application_id`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 25
	}
	args = append(args, f.Limit, f.Offset)
	q := `SELECT ` + deploymentColsPrefixed + `, a.name AS application_name, p.name AS project_name, n.name AS node_name
	      FROM application_deployments d
	      JOIN applications a ON a.id = d.application_id
	      JOIN projects p ON p.id = a.project_id
	      LEFT JOIN nodes n ON n.id = d.node_id` + where + `
	      ORDER BY d.created_at DESC LIMIT $` + itoa(len(args)-1) + ` OFFSET $` + itoa(len(args))
	items, err := collectAll[DeploymentListItem](s.Pool.Query(ctx, q, args...))
	return items, total, err
}

func (s *Store) SetDeploymentStarted(ctx context.Context, id, status string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE application_deployments SET status = $2, started_at = COALESCE(started_at, now()) WHERE id = $1`, id, status)
	return err
}

func (s *Store) SetDeploymentStatus(ctx context.Context, id, status string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE application_deployments SET status = $2 WHERE id = $1`, id, status)
	return err
}

func (s *Store) AppendDeploymentLog(ctx context.Context, id, chunk string) error {
	if chunk == "" {
		return nil
	}
	_, err := s.Pool.Exec(ctx, `UPDATE application_deployments SET log_text = log_text || $2 WHERE id = $1`, id, chunk)
	return err
}

type DeploymentFinish struct {
	Status          string
	ImageRef        *string
	CommitSHA       *string
	CommitMessage   *string
	RuntimeDetected *string
	BuildMethodUsed *string
	Error           *string
}

func (s *Store) FinishDeployment(ctx context.Context, id string, f DeploymentFinish) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE application_deployments SET status = $2, image_ref = COALESCE($3, image_ref), commit_sha = COALESCE($4, commit_sha),
		       commit_message = COALESCE($5, commit_message), runtime_detected = COALESCE($6, runtime_detected),
		       build_method_used = COALESCE($7, build_method_used), error = $8, finished_at = now(),
		       duration_ms = (EXTRACT(EPOCH FROM (now() - COALESCE(started_at, created_at))) * 1000)::int
		WHERE id = $1`, id, f.Status, f.ImageRef, f.CommitSHA, f.CommitMessage, f.RuntimeDetected, f.BuildMethodUsed, f.Error)
	return err
}

// AbandonedDeployments returns deployments stuck in an active state past the cutoff.
func (s *Store) AbandonedDeployments(ctx context.Context, olderThan time.Duration) ([]Deployment, error) {
	return collectAll[Deployment](s.Pool.Query(ctx, `
		SELECT `+deploymentCols+` FROM application_deployments
		WHERE status IN ('queued','building','deploying') AND created_at < now() - ($1 * interval '1 second')`,
		int(olderThan.Seconds())))
}

// ---------------------------------------------------------------------------
// Replicas
// ---------------------------------------------------------------------------

type Replica struct {
	ID            string    `db:"id" json:"id"`
	ApplicationID string    `db:"application_id" json:"application_id"`
	DeploymentID  *string   `db:"deployment_id" json:"deployment_id"`
	NodeID        *string   `db:"node_id" json:"node_id"`
	ReplicaIndex  int       `db:"replica_index" json:"replica_index"`
	ContainerName string    `db:"container_name" json:"container_name"`
	ContainerID   string    `db:"container_id" json:"container_id"`
	HostPort      int       `db:"host_port" json:"host_port"`
	Status        string    `db:"status" json:"status"`
	CreatedAt     time.Time `db:"created_at" json:"created_at"`
	UpdatedAt     time.Time `db:"updated_at" json:"updated_at"`
}

// ReplacementReplica is the input for replacing an application's replicas.
type ReplacementReplica struct {
	DeploymentID  *string
	NodeID        *string
	ReplicaIndex  int
	ContainerName string
	ContainerID   string
	HostPort      int
	Status        string
}

const replicaCols = `id, application_id, deployment_id, node_id, replica_index, container_name, container_id, host_port, status, created_at, updated_at`

func (s *Store) ReplaceReplicas(ctx context.Context, appID string, replicas []ReplacementReplica) error {
	return s.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM application_replicas WHERE application_id = $1`, appID); err != nil {
			return err
		}
		for _, r := range replicas {
			status := r.Status
			if status == "" {
				status = "running"
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO application_replicas (application_id, deployment_id, node_id, replica_index, container_name, container_id, host_port, status)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
				appID, r.DeploymentID, r.NodeID, r.ReplicaIndex, r.ContainerName, r.ContainerID, r.HostPort, status); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) ListReplicas(ctx context.Context, appID string) ([]Replica, error) {
	return collectAll[Replica](s.Pool.Query(ctx, `SELECT `+replicaCols+` FROM application_replicas WHERE application_id = $1 ORDER BY replica_index`, appID))
}

// ---------------------------------------------------------------------------
// Environment variables
// ---------------------------------------------------------------------------

type EnvVar struct {
	ID             string    `db:"id" json:"id"`
	ApplicationID  *string   `db:"application_id" json:"application_id"`
	WorkerID       *string   `db:"worker_id" json:"worker_id"`
	Key            string    `db:"key" json:"key"`
	ValueEncrypted string    `db:"value_encrypted" json:"-"`
	IsSecret       bool      `db:"is_secret" json:"is_secret"`
	Scope          string    `db:"scope" json:"scope"`
	CreatedAt      time.Time `db:"created_at" json:"created_at"`
	UpdatedAt      time.Time `db:"updated_at" json:"updated_at"`
}

const envVarCols = `id, application_id, worker_id, key, value_encrypted, is_secret, scope, created_at, updated_at`

func (s *Store) ListAppEnvVars(ctx context.Context, appID string) ([]EnvVar, error) {
	return collectAll[EnvVar](s.Pool.Query(ctx, `SELECT `+envVarCols+` FROM environment_variables WHERE application_id = $1 ORDER BY key`, appID))
}

func (s *Store) ListWorkerEnvVars(ctx context.Context, workerID string) ([]EnvVar, error) {
	return collectAll[EnvVar](s.Pool.Query(ctx, `SELECT `+envVarCols+` FROM environment_variables WHERE worker_id = $1 ORDER BY key`, workerID))
}

func (s *Store) EnvVarByID(ctx context.Context, id string) (*EnvVar, error) {
	return collectOne[EnvVar](s.Pool.Query(ctx, `SELECT `+envVarCols+` FROM environment_variables WHERE id = $1`, id))
}

func (s *Store) UpsertAppEnvVar(ctx context.Context, appID, key, valueEnc string, isSecret bool, scope string) (*EnvVar, error) {
	return collectOne[EnvVar](s.Pool.Query(ctx, `
		INSERT INTO environment_variables (application_id, key, value_encrypted, is_secret, scope) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (application_id, key) WHERE application_id IS NOT NULL
		DO UPDATE SET value_encrypted = EXCLUDED.value_encrypted, is_secret = EXCLUDED.is_secret, scope = EXCLUDED.scope, updated_at = now()
		RETURNING `+envVarCols, appID, key, valueEnc, isSecret, scope))
}

func (s *Store) UpsertWorkerEnvVar(ctx context.Context, workerID, key, valueEnc string, isSecret bool) (*EnvVar, error) {
	return collectOne[EnvVar](s.Pool.Query(ctx, `
		INSERT INTO environment_variables (worker_id, key, value_encrypted, is_secret, scope) VALUES ($1,$2,$3,$4,'runtime')
		ON CONFLICT (worker_id, key) WHERE worker_id IS NOT NULL
		DO UPDATE SET value_encrypted = EXCLUDED.value_encrypted, is_secret = EXCLUDED.is_secret, updated_at = now()
		RETURNING `+envVarCols, workerID, key, valueEnc, isSecret))
}

func (s *Store) UpdateEnvVar(ctx context.Context, id, valueEnc string, isSecret bool, scope string) (*EnvVar, error) {
	return collectOne[EnvVar](s.Pool.Query(ctx, `
		UPDATE environment_variables SET value_encrypted = $2, is_secret = $3, scope = $4, updated_at = now() WHERE id = $1 RETURNING `+envVarCols,
		id, valueEnc, isSecret, scope))
}

func (s *Store) DeleteEnvVar(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM environment_variables WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
