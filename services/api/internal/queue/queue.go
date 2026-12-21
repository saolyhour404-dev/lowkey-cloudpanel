// Package queue wraps Asynq (Redis-backed background jobs).
package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hibiken/asynq"
)

// Task types.
const (
	TaskNodeHealth      = "nodes:health"
	TaskAlertsEvaluate  = "alerts:evaluate"
	TaskCronDispatch    = "cron:dispatch"
	TaskCronRun         = "cron:run"
	TaskBackupSchedules = "backups:schedule"
	TaskBackupRecover   = "backups:recover"
	TaskBackupRun       = "backup:run"
	TaskRestoreRun      = "restore:run"
	TaskDeploymentRun   = "deployment:run"
	TaskDeploymentSweep = "deployments:sweep"
	TaskDomainsVerify   = "domains:verify"
	TaskDatabaseCreate  = "database:create"
	TaskMetricsPrune    = "metrics:prune"
	TaskWebhookDeliver  = "webhook:deliver"
	TaskLogPrune        = "logs:prune"
)

// Manager owns the Asynq client, server and periodic scheduler.
type Manager struct {
	Client    *asynq.Client
	Server    *asynq.Server
	Mux       *asynq.ServeMux
	Scheduler *asynq.Scheduler
	redisOpt  asynq.RedisConnOpt
	log       *slog.Logger
	ctx       context.Context
	cancel    context.CancelFunc
}

// New creates a Manager from a redis:// URL. It does not start processing yet.
func New(redisURL string, concurrency int, log *slog.Logger) (*Manager, error) {
	opt, err := asynq.ParseRedisURI(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse redis url for queue: %w", err)
	}
	if concurrency <= 0 {
		concurrency = 10
	}
	srv := asynq.NewServer(opt, asynq.Config{
		Concurrency: concurrency,
		Queues:      map[string]int{"critical": 6, "default": 3, "low": 1},
		Logger:      asynqLogger{log: log},
		ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
			log.Error("background task failed", "type", task.Type(), "error", err)
		}),
	})
	scheduler := asynq.NewScheduler(opt, &asynq.SchedulerOpts{
		Location: time.UTC,
		Logger:   asynqLogger{log: log},
	})
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		Client:    asynq.NewClient(opt),
		Server:    srv,
		Mux:       asynq.NewServeMux(),
		Scheduler: scheduler,
		redisOpt:  opt,
		log:       log,
		ctx:       ctx,
		cancel:    cancel,
	}, nil
}

// RegisterPeriodic schedules the platform's recurring tasks.
func (m *Manager) RegisterPeriodic() error {
	periodic := []struct {
		spec string
		typ  string
		opts []asynq.Option
	}{
		{"@every 30s", TaskNodeHealth, []asynq.Option{asynq.Queue("critical"), asynq.MaxRetry(1)}},
		{"@every 60s", TaskAlertsEvaluate, []asynq.Option{asynq.Queue("critical"), asynq.MaxRetry(1)}},
		{"@every 30s", TaskCronDispatch, []asynq.Option{asynq.Queue("critical"), asynq.MaxRetry(1)}},
		{"@every 60s", TaskBackupSchedules, []asynq.Option{asynq.Queue("default"), asynq.MaxRetry(1)}},
		{"@every 5m", TaskBackupRecover, []asynq.Option{asynq.Queue("low")}},
		{"@every 2m", TaskDeploymentSweep, []asynq.Option{asynq.Queue("default")}},
		{"@every 2m", TaskDomainsVerify, []asynq.Option{asynq.Queue("default"), asynq.MaxRetry(0), asynq.Timeout(3 * time.Minute)}},
		{"@every 1h", TaskMetricsPrune, []asynq.Option{asynq.Queue("low")}},
		{"@every 6h", TaskLogPrune, []asynq.Option{asynq.Queue("low")}},
	}
	for _, p := range periodic {
		task := asynq.NewTask(p.typ, []byte(`{}`))
		if _, err := m.Scheduler.Register(p.spec, task, p.opts...); err != nil {
			return fmt.Errorf("register periodic %s: %w", p.typ, err)
		}
	}
	return nil
}

// Start begins processing and scheduling. Periodic tasks must already be registered.
func (m *Manager) Start() error {
	if err := m.Server.Start(m.Mux); err != nil {
		return err
	}
	if err := m.Scheduler.Start(); err != nil {
		m.Server.Shutdown()
		return err
	}
	m.log.Info("background queue started")
	return nil
}

// Stop gracefully shuts down the scheduler, server and client.
func (m *Manager) Stop() {
	m.cancel()
	m.Scheduler.Shutdown()
	m.Server.Shutdown()
	_ = m.Client.Close()
}

// Enqueue adds a task. opts are optional asynq options (queue, max retry, delay...).
func (m *Manager) Enqueue(ctx context.Context, taskType string, payload any, opts ...asynq.Option) error {
	var raw []byte
	if payload == nil {
		raw = []byte(`{}`)
	} else {
		var err error
		raw, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	task := asynq.NewTask(taskType, raw)
	if len(opts) == 0 {
		opts = []asynq.Option{asynq.Queue("default"), asynq.MaxRetry(3)}
	}
	_, err := m.Client.EnqueueContext(ctx, task, opts...)
	if err != nil {
		return fmt.Errorf("enqueue %s: %w", taskType, err)
	}
	return nil
}

// Ping checks Redis connectivity.
func (m *Manager) Ping() error {
	conn := m.redisOpt.MakeRedisClient()
	if p, ok := conn.(interface{ Ping(context.Context) error }); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return p.Ping(ctx)
	}
	return nil
}

// IsNotFound reports whether an asynq error means the task was not found.
func IsNotFound(err error) bool { return errors.Is(err, asynq.ErrTaskNotFound) }

// decodeTask unmarshals a task payload into v.
func DecodeTask(task *asynq.Task, v any) error {
	if len(task.Payload()) == 0 {
		return nil
	}
	return json.Unmarshal(task.Payload(), v)
}

// Decode is the exported payload decoder used by handlers.
func Decode(task *asynq.Task, v any) error { return DecodeTask(task, v) }

type asynqLogger struct{ log *slog.Logger }

func (l asynqLogger) Debug(args ...any) { l.log.Debug("asynq", "msg", fmt.Sprint(args...)) }
func (l asynqLogger) Info(args ...any)  { l.log.Debug("asynq", "msg", fmt.Sprint(args...)) }
func (l asynqLogger) Warn(args ...any)  { l.log.Warn("asynq", "msg", fmt.Sprint(args...)) }
func (l asynqLogger) Error(args ...any) { l.log.Error("asynq", "msg", fmt.Sprint(args...)) }
func (l asynqLogger) Fatal(args ...any) { l.log.Error("asynq fatal", "msg", fmt.Sprint(args...)) }
