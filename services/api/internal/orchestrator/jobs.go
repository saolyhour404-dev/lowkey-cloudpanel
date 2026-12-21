package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hibiken/asynq"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/queue"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// RegisterJobs wires all background task handlers into the queue mux.
func (o *Orchestrator) RegisterJobs() {
	if o.q == nil {
		return
	}
	m := o.q.Mux
	m.HandleFunc(queue.TaskNodeHealth, o.jobNodeHealth)
	m.HandleFunc(queue.TaskAlertsEvaluate, o.jobAlertsEvaluate)
	m.HandleFunc(queue.TaskCronDispatch, o.jobCronDispatch)
	m.HandleFunc(queue.TaskCronRun, o.jobCronRun)
	m.HandleFunc(queue.TaskBackupSchedules, o.jobBackupSchedules)
	m.HandleFunc(queue.TaskBackupRun, o.jobBackupRun)
	m.HandleFunc(queue.TaskRestoreRun, o.jobRestoreRun)
	m.HandleFunc(queue.TaskBackupRecover, o.jobRecover)
	m.HandleFunc(queue.TaskDeploymentRun, o.jobDeploymentRun)
	m.HandleFunc(queue.TaskDeploymentSweep, o.jobDeploymentSweep)
	m.HandleFunc(queue.TaskDomainsVerify, o.jobDomainsVerify)
	m.HandleFunc(queue.TaskMetricsPrune, o.jobMetricsPrune)
	m.HandleFunc(queue.TaskLogPrune, o.jobLogPrune)
	m.HandleFunc(queue.TaskWebhookDeliver, o.jobWebhookDeliver)
	m.HandleFunc(queue.TaskDatabaseCreate, o.jobDatabaseCreate)
}

func (o *Orchestrator) jobDatabaseCreate(ctx context.Context, task *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskDatabaseCreate, &err)
	var p struct {
		DatabaseID string `json:"database_id"`
	}
	if err := queue.Decode(task, &p); err != nil || p.DatabaseID == "" {
		return fmt.Errorf("invalid database create payload")
	}
	return o.ProvisionDatabase(ctx, p.DatabaseID)
}

func (o *Orchestrator) recoverPanic(task string, errOut *error) {
	if r := recover(); r != nil {
		o.log.Error("background job panic", "task", task, "panic", r)
		if errOut != nil {
			*errOut = fmt.Errorf("panic: %v", r)
		}
	}
}

func (o *Orchestrator) jobNodeHealth(ctx context.Context, _ *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskNodeHealth, &err)
	settings := o.GetSettings(ctx)
	stale := time.Duration(settings.AlertThresholds.OfflineAfterSec) * time.Second
	if stale < 30*time.Second {
		stale = 90 * time.Second
	}
	marked, err := o.st.MarkStaleNodesOffline(ctx, stale)
	if err != nil {
		return err
	}
	for _, n := range marked {
		// If the agent socket is still alive, it is just slow: do not flap the node offline.
		if o.gw.IsConnected(n.ID) {
			_ = o.st.SetNodeStatus(ctx, n.ID, "online")
			continue
		}
		nid := n.ID
		_ = o.st.InsertLog(ctx, "system", "warn", &nid, nil, "node marked offline after missed heartbeats", nil)
		o.hub.Publish(ctx, "nodes", "node.offline", map[string]any{"node_id": n.ID, "node_name": n.Name})
	}
	return nil
}

func (o *Orchestrator) jobAlertsEvaluate(ctx context.Context, _ *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskAlertsEvaluate, &err)
	return o.EvaluateAlerts(ctx)
}

func (o *Orchestrator) jobCronDispatch(ctx context.Context, _ *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskCronDispatch, &err)
	return o.DispatchDueCronJobs(ctx)
}

type cronRunPayload struct {
	RunID string `json:"run_id"`
}

func (o *Orchestrator) jobCronRun(ctx context.Context, task *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskCronRun, &err)
	var p cronRunPayload
	if err := queue.Decode(task, &p); err != nil || p.RunID == "" {
		return fmt.Errorf("invalid cron run payload")
	}
	return o.ExecuteCronRun(ctx, p.RunID)
}

func (o *Orchestrator) jobBackupSchedules(ctx context.Context, _ *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskBackupSchedules, &err)
	return o.DispatchDueBackupSchedules(ctx)
}

func (o *Orchestrator) jobBackupRun(ctx context.Context, task *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskBackupRun, &err)
	var p backupJobPayload
	if err := queue.Decode(task, &p); err != nil || p.BackupID == "" {
		return fmt.Errorf("invalid backup payload")
	}
	return o.ExecuteBackup(ctx, p.BackupID, p.S3Enc)
}

func (o *Orchestrator) jobRestoreRun(ctx context.Context, task *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskRestoreRun, &err)
	var p struct {
		BackupID string `json:"backup_id"`
	}
	if err := queue.Decode(task, &p); err != nil || p.BackupID == "" {
		return fmt.Errorf("invalid restore payload")
	}
	return o.ExecuteRestore(ctx, p.BackupID)
}

func (o *Orchestrator) jobRecover(ctx context.Context, _ *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskBackupRecover, &err)
	// Stuck backups.
	if stuck, err := o.st.StuckBackups(ctx, 90*time.Minute); err == nil {
		for _, b := range stuck {
			_ = o.st.FailBackup(ctx, b.ID, "backup timed out or the worker stopped before completion")
			o.Notify(ctx, "error", "backup", "Backup failed: "+b.Name, "The backup job timed out before completion.", "/backups")
		}
	}
	// Stuck cron runs.
	if n, err := o.st.FailStuckCronRuns(ctx, 20*time.Minute); err == nil && n > 0 {
		o.log.Warn("marked stuck cron runs as failed", "count", n)
	}
	// Abandoned deployments.
	_ = o.sweepDeployments(ctx, 2*time.Hour)
	// Retention pruning for backups.
	_ = o.PruneOldBackups(ctx)
	return nil
}

func (o *Orchestrator) jobDeploymentRun(ctx context.Context, task *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskDeploymentRun, &err)
	var p deploymentJobPayload
	if err := queue.Decode(task, &p); err != nil || p.DeploymentID == "" {
		return fmt.Errorf("invalid deployment payload")
	}
	return o.ExecuteDeployment(ctx, p.DeploymentID)
}

func (o *Orchestrator) jobDeploymentSweep(ctx context.Context, _ *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskDeploymentSweep, &err)
	return o.sweepDeployments(ctx, 2*time.Hour)
}

func (o *Orchestrator) jobDomainsVerify(ctx context.Context, _ *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskDomainsVerify, &err)
	o.VerifyDomainsScheduled(ctx)
	return nil
}

func (o *Orchestrator) sweepDeployments(ctx context.Context, olderThan time.Duration) error {
	deps, err := o.st.AbandonedDeployments(ctx, olderThan)
	if err != nil {
		return err
	}
	for _, d := range deps {
		msg := "deployment timed out or was interrupted"
		_ = o.st.FinishDeployment(ctx, d.ID, store.DeploymentFinish{Status: "failed", Error: &msg})
		if app, aerr := o.st.ApplicationByID(ctx, d.ApplicationID); aerr == nil {
			if app.CurrentImage != nil && *app.CurrentImage != "" {
				_ = o.st.SetApplicationStatus(ctx, app.ID, "degraded", &msg)
			} else if app.Status == "deploying" {
				_ = o.st.SetApplicationStatus(ctx, app.ID, "failed", &msg)
			}
			o.publishDeploymentUpdate(ctx, d.ID, app.ID, "failed", msg)
			o.Notify(ctx, "error", "deployment", "Deployment failed: "+app.Name, msg, "/applications/"+app.ID)
		}
	}
	return nil
}

func (o *Orchestrator) jobMetricsPrune(ctx context.Context, _ *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskMetricsPrune, &err)
	settings := o.GetSettings(ctx)
	days := settings.MetricsRetentionDays
	if days < 1 {
		days = 7
	}
	_, err = o.st.PruneNodeMetrics(ctx, time.Now().AddDate(0, 0, -days))
	return err
}

func (o *Orchestrator) jobLogPrune(ctx context.Context, _ *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskLogPrune, &err)
	settings := o.GetSettings(ctx)
	logDays := settings.LogRetentionDays
	if logDays < 1 {
		logDays = 14
	}
	auditDays := settings.AuditRetentionDays
	if auditDays < 7 {
		auditDays = 180
	}
	_, _ = o.st.PruneLogs(ctx, time.Now().AddDate(0, 0, -logDays))
	_, _ = o.st.PruneAudit(ctx, time.Now().AddDate(0, 0, -auditDays))
	return nil
}

func (o *Orchestrator) jobWebhookDeliver(ctx context.Context, task *asynq.Task) (err error) {
	defer o.recoverPanic(queue.TaskWebhookDeliver, &err)
	var p webhookJobPayload
	if err := queue.Decode(task, &p); err != nil || p.WebhookID == "" {
		return fmt.Errorf("invalid webhook payload")
	}
	return o.DeliverWebhook(ctx, p.WebhookID, p.Event, json.RawMessage(p.Data))
}
