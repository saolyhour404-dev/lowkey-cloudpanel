package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/hibiken/asynq"
	"github.com/robfig/cron/v3"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/queue"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// ValidateCron validates a 5-field cron expression (or descriptor) and timezone.
func ValidateCron(schedule, timezone string) (*time.Location, error) {
	if strings.TrimSpace(schedule) == "" {
		return nil, fmt.Errorf("cron schedule is required")
	}
	if len(schedule) > 120 {
		return nil, fmt.Errorf("cron schedule is too long")
	}
	if _, err := cron.ParseStandard(schedule); err != nil {
		return nil, fmt.Errorf("invalid cron expression: %v", err)
	}
	if timezone == "" {
		timezone = "UTC"
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone %q", timezone)
	}
	return loc, nil
}

// NextCronRun computes the next run time after ref in loc.
func NextCronRun(schedule string, loc *time.Location, ref time.Time) (time.Time, error) {
	sched, err := cron.ParseStandard(schedule)
	if err != nil {
		return time.Time{}, err
	}
	return sched.Next(ref.In(loc)), nil
}

// DispatchDueCronJobs creates runs for jobs whose next scheduled time has passed.
func (o *Orchestrator) DispatchDueCronJobs(ctx context.Context) error {
	jobs, err := o.st.ListEnabledCronJobs(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for i := range jobs {
		job := jobs[i]
		loc, err := time.LoadLocation(job.Timezone)
		if err != nil {
			loc = time.UTC
		}
		ref := job.CreatedAt
		if job.LastRunAt != nil {
			ref = *job.LastRunAt
		}
		next, err := NextCronRun(job.Schedule, loc, ref)
		if err != nil {
			continue
		}
		if next.After(now) {
			continue
		}
		run, err := o.st.CreateCronRun(ctx, job.ID, "schedule")
		if err != nil {
			o.log.Warn("create cron run failed", "job_id", job.ID, "error", err)
			continue
		}
		_ = o.st.SetCronJobLastRun(ctx, job.ID, now, "running")
		if err := o.Enqueue(ctx, queue.TaskCronRun, map[string]string{"run_id": run.ID},
			asynq.Queue("default"), asynq.MaxRetry(0), asynq.Timeout(20*time.Minute)); err != nil {
			errMsg := "failed to enqueue cron run: " + err.Error()
			_ = o.st.FinishCronRun(ctx, run.ID, "failed", nil, "", &errMsg)
			_ = o.st.SetCronJobLastRun(ctx, job.ID, now, "failed")
			o.log.Error("enqueue cron run failed", "error", err)
		}
	}
	return nil
}

// ExecuteCronRun runs a cron job's command in a one-off container from the app image.
func (o *Orchestrator) ExecuteCronRun(ctx context.Context, runID string) error {
	run, err := o.st.CronRunByID(ctx, runID)
	if err != nil {
		return err
	}
	if run.Status != "running" {
		return nil
	}
	job, err := o.st.CronJobByID(ctx, run.CronJobID)
	if err != nil {
		msg := "cron job no longer exists"
		_ = o.st.FinishCronRun(ctx, run.ID, "failed", nil, "", &msg)
		return nil
	}
	app, err := o.st.ApplicationByID(ctx, job.ApplicationID)
	if err != nil {
		return o.failCronRun(ctx, job, run, "application no longer exists")
	}
	if app.CurrentImage == nil || *app.CurrentImage == "" {
		return o.failCronRun(ctx, job, run, "application has no deployed image")
	}
	if app.NodeID == nil || !o.gw.IsConnected(*app.NodeID) {
		return o.failCronRun(ctx, job, run, "application node is offline")
	}
	env, _, err := o.CollectAppEnv(ctx, app)
	if err != nil {
		return o.failCronRun(ctx, job, run, "failed to decrypt environment: "+err.Error())
	}
	req := protocol.CronRunRequest{
		RunID: run.ID, Image: *app.CurrentImage, Command: job.Command, Env: env,
		Limits:    protocol.ResourceLimits{CPUs: app.CPULimit, MemoryMB: int64(app.MemoryLimitMB)},
		RunAsUser: app.RunAsUser, TimeoutSec: 900,
	}
	raw, callErr := o.gw.Call(ctx, *app.NodeID, protocol.MCronRun, req)
	if callErr != nil {
		return o.failCronRun(ctx, job, run, AgentError(callErr).Error())
	}
	var res protocol.CronRunResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return o.failCronRun(ctx, job, run, "invalid cron.run result")
	}
	output := res.Output
	if len(output) > 512*1024 {
		output = output[:512*1024] + "\n...[output truncated]"
	}
	exit := res.ExitCode
	status := "success"
	var errMsg *string
	if res.ExitCode != 0 {
		status = "failed"
		msg := fmt.Sprintf("command exited with code %d", res.ExitCode)
		errMsg = &msg
	}
	_ = o.st.FinishCronRun(ctx, run.ID, status, &exit, output, errMsg)
	_ = o.st.SetCronJobLastRun(ctx, job.ID, time.Now(), status)
	o.hub.Publish(ctx, "cron", "cron.run.finished", map[string]any{"cron_job_id": job.ID, "run_id": run.ID, "status": status, "exit_code": exit})
	if status == "failed" {
		o.Notify(ctx, "error", "cron", fmt.Sprintf("Cron job failed: %s", job.Name),
			fmt.Sprintf("%s (%s) — %s", job.Name, job.Schedule, *errMsg), "/cron")
		o.FireWebhook(ctx, "cron.failed", map[string]any{"cron_job_id": job.ID, "name": job.Name, "exit_code": exit, "error": *errMsg})
	} else {
		o.FireWebhook(ctx, "cron.succeeded", map[string]any{"cron_job_id": job.ID, "name": job.Name, "exit_code": exit})
	}
	return nil
}

func (o *Orchestrator) failCronRun(ctx context.Context, job *store.CronJob, run *store.CronJobRun, msg string) error {
	errMsg := msg
	_ = o.st.FinishCronRun(ctx, run.ID, "failed", nil, "", &errMsg)
	_ = o.st.SetCronJobLastRun(ctx, job.ID, time.Now(), "failed")
	o.Notify(ctx, "error", "cron", fmt.Sprintf("Cron job failed: %s", job.Name), msg, "/cron")
	o.FireWebhook(ctx, "cron.failed", map[string]any{"cron_job_id": job.ID, "name": job.Name, "error": msg})
	return nil
}

// TriggerCronJobNow creates and executes a manual run synchronously (used by the API).
func (o *Orchestrator) TriggerCronJobNow(ctx context.Context, job *store.CronJob) (*store.CronJobRun, error) {
	run, err := o.st.CreateCronRun(ctx, job.ID, "manual")
	if err != nil {
		return nil, err
	}
	_ = o.st.SetCronJobLastRun(ctx, job.ID, time.Now(), "running")
	// Enqueue so execution survives request cancellation.
	if err := o.Enqueue(ctx, queue.TaskCronRun, map[string]string{"run_id": run.ID},
		asynq.Queue("critical"), asynq.MaxRetry(0), asynq.Timeout(20*time.Minute)); err != nil {
		errMsg := "failed to enqueue cron run: " + err.Error()
		_ = o.st.FinishCronRun(ctx, run.ID, "failed", nil, "", &errMsg)
		return nil, fmt.Errorf("%s", errMsg)
	}
	return run, nil
}
