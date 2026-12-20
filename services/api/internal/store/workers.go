package store

import (
	"context"
	"time"
)

type Worker struct {
	ID             string     `db:"id" json:"id"`
	ApplicationID  string     `db:"application_id" json:"application_id"`
	Name           string     `db:"name" json:"name"`
	WorkerType     string     `db:"worker_type" json:"worker_type"`
	Command        string     `db:"command" json:"command"`
	Replicas       int        `db:"replicas" json:"replicas"`
	Concurrency    int        `db:"concurrency" json:"concurrency"`
	CPULimit       float64    `db:"cpu_limit" json:"cpu_limit"`
	MemoryLimitMB  int        `db:"memory_limit_mb" json:"memory_limit_mb"`
	RestartPolicy  string     `db:"restart_policy" json:"restart_policy"`
	Status         string     `db:"status" json:"status"`
	ContainerNames []string   `db:"container_names" json:"container_names"`
	CreatedAt      time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at" json:"updated_at"`
	DeletedAt      *time.Time `db:"deleted_at" json:"deleted_at,omitempty"`
}

type WorkerWithMeta struct {
	Worker
	ApplicationName string  `db:"application_name" json:"application_name"`
	ProjectID       string  `db:"project_id" json:"project_id"`
	ProjectName     string  `db:"project_name" json:"project_name"`
	NodeID          *string `db:"node_id" json:"node_id"`
	NodeName        *string `db:"node_name" json:"node_name"`
	CurrentImage    *string `db:"current_image" json:"current_image"`
}

const workerCols = `id, application_id, name, worker_type, command, replicas, concurrency, cpu_limit, memory_limit_mb, restart_policy, status, container_names, created_at, updated_at, deleted_at`

const workerColsPrefixed = `w.id, w.application_id, w.name, w.worker_type, w.command, w.replicas, w.concurrency, w.cpu_limit, w.memory_limit_mb, w.restart_policy, w.status, w.container_names, w.created_at, w.updated_at, w.deleted_at`

func (s *Store) ListWorkers(ctx context.Context, applicationID string) ([]WorkerWithMeta, error) {
	q := `SELECT ` + workerColsPrefixed + `, a.name AS application_name, a.project_id, p.name AS project_name, a.node_id, n.name AS node_name, a.current_image
	      FROM workers w JOIN applications a ON a.id = w.application_id JOIN projects p ON p.id = a.project_id LEFT JOIN nodes n ON n.id = a.node_id
	      WHERE w.deleted_at IS NULL AND a.deleted_at IS NULL`
	var args []any
	if applicationID != "" {
		args = append(args, applicationID)
		q += ` AND w.application_id = $1`
	}
	q += ` ORDER BY w.created_at DESC`
	return collectAll[WorkerWithMeta](s.Pool.Query(ctx, q, args...))
}

func (s *Store) WorkerByID(ctx context.Context, id string) (*Worker, error) {
	return collectOne[Worker](s.Pool.Query(ctx, `SELECT `+workerCols+` FROM workers WHERE id = $1 AND deleted_at IS NULL`, id))
}

func (s *Store) CreateWorker(ctx context.Context, w *Worker) (*Worker, error) {
	if w.ContainerNames == nil {
		w.ContainerNames = []string{}
	}
	return collectOne[Worker](s.Pool.Query(ctx, `
		INSERT INTO workers (application_id, name, worker_type, command, replicas, concurrency, cpu_limit, memory_limit_mb, restart_policy)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+workerCols,
		w.ApplicationID, w.Name, w.WorkerType, w.Command, w.Replicas, w.Concurrency, w.CPULimit, w.MemoryLimitMB, w.RestartPolicy))
}

func (s *Store) UpdateWorker(ctx context.Context, w *Worker) (*Worker, error) {
	return collectOne[Worker](s.Pool.Query(ctx, `
		UPDATE workers SET name=$2, worker_type=$3, command=$4, replicas=$5, concurrency=$6, cpu_limit=$7, memory_limit_mb=$8, restart_policy=$9, updated_at=now()
		WHERE id=$1 AND deleted_at IS NULL RETURNING `+workerCols,
		w.ID, w.Name, w.WorkerType, w.Command, w.Replicas, w.Concurrency, w.CPULimit, w.MemoryLimitMB, w.RestartPolicy))
}

func (s *Store) SetWorkerState(ctx context.Context, id, status string, containers []string) error {
	if containers == nil {
		containers = []string{}
	}
	_, err := s.Pool.Exec(ctx, `UPDATE workers SET status=$2, container_names=$3, updated_at=now() WHERE id=$1`, id, status, containers)
	return err
}

func (s *Store) SoftDeleteWorker(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE workers SET deleted_at=now(), updated_at=now() WHERE id=$1 AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// Cron jobs
// ---------------------------------------------------------------------------

type CronJob struct {
	ID            string     `db:"id" json:"id"`
	ApplicationID string     `db:"application_id" json:"application_id"`
	WorkerID      *string    `db:"worker_id" json:"worker_id"`
	Name          string     `db:"name" json:"name"`
	Schedule      string     `db:"schedule" json:"schedule"`
	Timezone      string     `db:"timezone" json:"timezone"`
	Command       string     `db:"command" json:"command"`
	Enabled       bool       `db:"enabled" json:"enabled"`
	LastRunAt     *time.Time `db:"last_run_at" json:"last_run_at"`
	LastStatus    *string    `db:"last_status" json:"last_status"`
	CreatedAt     time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt     time.Time  `db:"updated_at" json:"updated_at"`
	DeletedAt     *time.Time `db:"deleted_at" json:"deleted_at,omitempty"`
}

type CronJobWithMeta struct {
	CronJob
	ApplicationName string  `db:"application_name" json:"application_name"`
	ProjectID       string  `db:"project_id" json:"project_id"`
	ProjectName     string  `db:"project_name" json:"project_name"`
	NodeID          *string `db:"node_id" json:"node_id"`
	NodeName        *string `db:"node_name" json:"node_name"`
	CurrentImage    *string `db:"current_image" json:"current_image"`
}

const cronCols = `id, application_id, worker_id, name, schedule, timezone, command, enabled, last_run_at, last_status, created_at, updated_at, deleted_at`

const cronColsPrefixed = `c.id, c.application_id, c.worker_id, c.name, c.schedule, c.timezone, c.command, c.enabled, c.last_run_at, c.last_status, c.created_at, c.updated_at, c.deleted_at`

func (s *Store) ListCronJobs(ctx context.Context, applicationID string) ([]CronJobWithMeta, error) {
	q := `SELECT ` + cronColsPrefixed + `, a.name AS application_name, a.project_id, p.name AS project_name, a.node_id, n.name AS node_name, a.current_image
	      FROM cron_jobs c JOIN applications a ON a.id = c.application_id JOIN projects p ON p.id = a.project_id LEFT JOIN nodes n ON n.id = a.node_id
	      WHERE c.deleted_at IS NULL AND a.deleted_at IS NULL`
	var args []any
	if applicationID != "" {
		args = append(args, applicationID)
		q += ` AND c.application_id = $1`
	}
	q += ` ORDER BY c.created_at DESC`
	return collectAll[CronJobWithMeta](s.Pool.Query(ctx, q, args...))
}

func (s *Store) CronJobByID(ctx context.Context, id string) (*CronJob, error) {
	return collectOne[CronJob](s.Pool.Query(ctx, `SELECT `+cronCols+` FROM cron_jobs WHERE id = $1 AND deleted_at IS NULL`, id))
}

func (s *Store) CreateCronJob(ctx context.Context, c *CronJob) (*CronJob, error) {
	return collectOne[CronJob](s.Pool.Query(ctx, `
		INSERT INTO cron_jobs (application_id, worker_id, name, schedule, timezone, command, enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+cronCols,
		c.ApplicationID, c.WorkerID, c.Name, c.Schedule, c.Timezone, c.Command, c.Enabled))
}

func (s *Store) UpdateCronJob(ctx context.Context, c *CronJob) (*CronJob, error) {
	return collectOne[CronJob](s.Pool.Query(ctx, `
		UPDATE cron_jobs SET worker_id=$2, name=$3, schedule=$4, timezone=$5, command=$6, enabled=$7, updated_at=now()
		WHERE id=$1 AND deleted_at IS NULL RETURNING `+cronCols,
		c.ID, c.WorkerID, c.Name, c.Schedule, c.Timezone, c.Command, c.Enabled))
}

func (s *Store) SoftDeleteCronJob(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE cron_jobs SET deleted_at=now(), updated_at=now() WHERE id=$1 AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListEnabledCronJobs(ctx context.Context) ([]CronJob, error) {
	return collectAll[CronJob](s.Pool.Query(ctx, `SELECT `+cronCols+` FROM cron_jobs WHERE enabled = true AND deleted_at IS NULL`))
}

func (s *Store) SetCronJobLastRun(ctx context.Context, id string, at time.Time, status string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE cron_jobs SET last_run_at=$2, last_status=$3, updated_at=now() WHERE id=$1`, id, at, status)
	return err
}

type CronJobRun struct {
	ID         string     `db:"id" json:"id"`
	CronJobID  string     `db:"cron_job_id" json:"cron_job_id"`
	Status     string     `db:"status" json:"status"`
	Trigger    string     `db:"trigger" json:"trigger"`
	StartedAt  time.Time  `db:"started_at" json:"started_at"`
	FinishedAt *time.Time `db:"finished_at" json:"finished_at"`
	ExitCode   *int       `db:"exit_code" json:"exit_code"`
	Output     string     `db:"output" json:"output"`
	Error      *string    `db:"error" json:"error"`
	DurationMs *int       `db:"duration_ms" json:"duration_ms"`
	// joined
	JobName         string `db:"job_name" json:"job_name,omitempty"`
	ApplicationName string `db:"application_name" json:"application_name,omitempty"`
}

const cronRunCols = `id, cron_job_id, status, trigger, started_at, finished_at, exit_code, output, error, duration_ms`

func (s *Store) CreateCronRun(ctx context.Context, jobID, trigger string) (*CronJobRun, error) {
	return collectOne[CronJobRun](s.Pool.Query(ctx,
		`INSERT INTO cron_job_runs (cron_job_id, trigger) VALUES ($1,$2) RETURNING `+cronRunCols, jobID, trigger))
}

func (s *Store) FinishCronRun(ctx context.Context, id, status string, exitCode *int, output string, errMsg *string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE cron_job_runs SET status=$2, exit_code=$3, output=$4, error=$5, finished_at=now(),
		       duration_ms=(EXTRACT(EPOCH FROM (now() - started_at)) * 1000)::int WHERE id=$1`, id, status, exitCode, output, errMsg)
	return err
}

func (s *Store) CronRunByID(ctx context.Context, id string) (*CronJobRun, error) {
	return collectOne[CronJobRun](s.Pool.Query(ctx, `SELECT `+cronRunCols+` FROM cron_job_runs WHERE id = $1`, id))
}

func (s *Store) ListCronRuns(ctx context.Context, jobID string, limit int) ([]CronJobRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 25
	}
	return collectAll[CronJobRun](s.Pool.Query(ctx, `SELECT `+cronRunCols+` FROM cron_job_runs WHERE cron_job_id = $1 ORDER BY started_at DESC LIMIT $2`, jobID, limit))
}

func (s *Store) ListRecentCronRuns(ctx context.Context, limit int) ([]CronJobRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 25
	}
	return collectAll[CronJobRun](s.Pool.Query(ctx, `
		SELECT r.id, r.cron_job_id, r.status, r.trigger, r.started_at, r.finished_at, r.exit_code, r.output, r.error, r.duration_ms,
		       c.name AS job_name, a.name AS application_name
		FROM cron_job_runs r JOIN cron_jobs c ON c.id = r.cron_job_id JOIN applications a ON a.id = c.application_id
		ORDER BY r.started_at DESC LIMIT $1`, limit))
}

// FailStuckCronRuns marks runs left in 'running' beyond the cutoff as failed.
func (s *Store) FailStuckCronRuns(ctx context.Context, olderThan time.Duration) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE cron_job_runs SET status='failed', error='execution timed out or agent disconnected', finished_at=now()
		WHERE status='running' AND started_at < now() - ($1 * interval '1 second')`, int(olderThan.Seconds()))
	return tag.RowsAffected(), err
}
