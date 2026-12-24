package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/orchestrator"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

var workerTypes = map[string]bool{"queue": true, "nodejs": true, "python": true, "laravel": true, "celery": true, "bullmq": true, "custom": true}

type workerRequest struct {
	ApplicationID string  `json:"application_id"`
	Name          string  `json:"name"`
	WorkerType    string  `json:"worker_type"`
	Command       string  `json:"command"`
	Replicas      int     `json:"replicas"`
	Concurrency   int     `json:"concurrency"`
	CPULimit      float64 `json:"cpu_limit"`
	MemoryLimitMB int     `json:"memory_limit_mb"`
	RestartPolicy string  `json:"restart_policy"`
}

var workerNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{1,48}$`)

func validateWorkerRequest(req *workerRequest, isCreate bool) map[string]string {
	f := map[string]string{}
	req.Name = strings.TrimSpace(req.Name)
	if !workerNameRe.MatchString(req.Name) {
		f["name"] = "Worker name must be 2-49 characters (letters, digits, spaces, dots, dashes, underscores)."
	}
	if req.WorkerType == "" {
		req.WorkerType = "custom"
	}
	if !workerTypes[req.WorkerType] {
		f["worker_type"] = "Unsupported worker type."
	}
	req.Command = strings.TrimSpace(req.Command)
	if req.Command == "" || len(req.Command) > 2000 || strings.ContainsAny(req.Command, "\x00") {
		f["command"] = "Command is required (max 2000 characters)."
	}
	if req.Replicas < 0 || req.Replicas > 10 {
		f["replicas"] = "Replicas must be between 0 and 10."
	}
	if req.Concurrency < 1 || req.Concurrency > 1000 {
		f["concurrency"] = "Concurrency must be between 1 and 1000."
	}
	if req.CPULimit < 0.05 || req.CPULimit > 32 {
		f["cpu_limit"] = "CPU limit must be between 0.05 and 32 cores."
	}
	if req.MemoryLimitMB < 32 || req.MemoryLimitMB > 131072 {
		f["memory_limit_mb"] = "Memory limit must be between 32 MB and 131072 MB."
	}
	switch req.RestartPolicy {
	case "no", "always", "on-failure", "unless-stopped":
	default:
		f["restart_policy"] = "Invalid restart policy."
	}
	return f
}

// GET /api/v1/workers
func (s *Server) handleListWorkers(c *gin.Context) {
	items, err := s.st.ListWorkers(c.Request.Context(), c.Query("application_id"))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"workers": items})
}

// POST /api/v1/workers
func (s *Server) handleCreateWorker(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	var req workerRequest
	if !bindJSON(c, &req) {
		return
	}
	if req.Replicas == 0 {
		req.Replicas = 1
	}
	if req.Concurrency == 0 {
		req.Concurrency = 1
	}
	if req.CPULimit == 0 {
		req.CPULimit = 0.25
	}
	if req.MemoryLimitMB == 0 {
		req.MemoryLimitMB = 256
	}
	if req.RestartPolicy == "" {
		req.RestartPolicy = "unless-stopped"
	}
	fields := validateWorkerRequest(&req, true)
	if req.ApplicationID == "" {
		fields["application_id"] = "Choose an application."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	app, err := s.st.ApplicationByID(ctx, req.ApplicationID)
	if err != nil {
		abortFieldErrors(c, map[string]string{"application_id": "Application not found."})
		return
	}
	w, err := s.st.CreateWorker(ctx, &store.Worker{
		ApplicationID: app.ID, Name: req.Name, WorkerType: req.WorkerType, Command: req.Command, Replicas: req.Replicas,
		Concurrency: req.Concurrency, CPULimit: req.CPULimit, MemoryLimitMB: req.MemoryLimitMB, RestartPolicy: req.RestartPolicy,
	})
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "worker.created", "worker", w.ID, map[string]any{"application_id": app.ID, "name": w.Name, "type": w.WorkerType})
	s.publish(c, "workers", "worker.updated", map[string]any{"worker_id": w.ID, "application_id": app.ID})
	c.JSON(http.StatusCreated, gin.H{"worker": w})
}

func (s *Server) loadWorker(c *gin.Context) (*store.Worker, bool) {
	w, err := s.st.WorkerByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "worker")
		return nil, false
	}
	return w, true
}

// GET /api/v1/workers/:id
func (s *Server) handleGetWorker(c *gin.Context) {
	ctx := c.Request.Context()
	w, ok := s.loadWorker(c)
	if !ok {
		return
	}
	envVars, _ := s.st.ListWorkerEnvVars(ctx, w.ID)
	masked := make([]gin.H, 0, len(envVars))
	for _, v := range envVars {
		masked = append(masked, s.envVarJSON(v))
	}
	resp := gin.H{"worker": w, "env": masked}
	if app, err := s.st.ApplicationByID(ctx, w.ApplicationID); err == nil {
		resp["application"] = app
	}
	c.JSON(http.StatusOK, resp)
}

// PATCH /api/v1/workers/:id
func (s *Server) handleUpdateWorker(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	w, ok := s.loadWorker(c)
	if !ok {
		return
	}
	var req workerRequest
	if !bindJSON(c, &req) {
		return
	}
	req.ApplicationID = w.ApplicationID
	fields := validateWorkerRequest(&req, false)
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	w.Name, w.WorkerType, w.Command, w.Replicas, w.Concurrency = req.Name, req.WorkerType, req.Command, req.Replicas, req.Concurrency
	w.CPULimit, w.MemoryLimitMB, w.RestartPolicy = req.CPULimit, req.MemoryLimitMB, req.RestartPolicy
	updated, err := s.st.UpdateWorker(c.Request.Context(), w)
	if err != nil {
		s.storeErr(c, err, "worker")
		return
	}
	s.audit(c, "worker.updated", "worker", w.ID, map[string]any{"name": w.Name})
	s.publish(c, "workers", "worker.updated", map[string]any{"worker_id": w.ID, "application_id": w.ApplicationID})
	c.JSON(http.StatusOK, gin.H{"worker": updated, "note": "Redeploy the worker to apply configuration changes."})
}

// DELETE /api/v1/workers/:id
func (s *Server) handleDeleteWorker(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	w, ok := s.loadWorker(c)
	if !ok {
		return
	}
	p := principal(c)
	if err := s.o.DeleteWorker(c.Request.Context(), w, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "worker.deleted", "worker", w.ID, map[string]any{"name": w.Name})
	s.publish(c, "workers", "worker.deleted", map[string]any{"worker_id": w.ID, "application_id": w.ApplicationID})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/workers/:id/actions/:action (start|stop|restart|deploy)
func (s *Server) handleWorkerAction(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	w, ok := s.loadWorker(c)
	if !ok {
		return
	}
	action := c.Param("action")
	p := principal(c)
	var err error
	switch action {
	case "deploy":
		if !s.require(c, authz.PermDeploy) {
			return
		}
		err = s.o.DeployWorker(c.Request.Context(), w, &p.Admin.ID)
	case "start", "stop", "restart":
		err = s.o.WorkerAction(c.Request.Context(), w, action, &p.Admin.ID)
	default:
		s.badRequest(c, "Unsupported worker action.")
		return
	}
	if err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "worker."+action, "worker", w.ID, map[string]any{"name": w.Name})
	s.publish(c, "workers", "worker.updated", map[string]any{"worker_id": w.ID, "action": action})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/workers/:id/env
func (s *Server) handleSetWorkerEnv(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	w, ok := s.loadWorker(c)
	if !ok {
		return
	}
	var req struct {
		Key      string `json:"key"`
		Value    string `json:"value"`
		IsSecret bool   `json:"is_secret"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Key = strings.TrimSpace(req.Key)
	fields := map[string]string{}
	if !envKeyRe.MatchString(req.Key) {
		fields["key"] = "Key must start with a letter or underscore and contain only letters, digits and underscores."
	}
	if len(req.Value) > 65536 {
		fields["value"] = "Value is too large (max 64 KB)."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	enc, err := s.box.EncryptString(req.Value)
	if err != nil {
		s.internal(c, err)
		return
	}
	v, err := s.st.UpsertWorkerEnvVar(c.Request.Context(), w.ID, req.Key, enc, req.IsSecret)
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "worker.env_set", "worker", w.ID, map[string]any{"key": v.Key, "secret": v.IsSecret})
	s.publish(c, "workers", "worker.updated", map[string]any{"worker_id": w.ID})
	c.JSON(http.StatusCreated, gin.H{"env": s.envVarJSON(*v)})
}

// GET /api/v1/workers/:id/logs?tail=200
func (s *Server) handleWorkerLogs(c *gin.Context) {
	ctx := c.Request.Context()
	w, ok := s.loadWorker(c)
	if !ok {
		return
	}
	app, err := s.st.ApplicationByID(ctx, w.ApplicationID)
	if err != nil || app.NodeID == nil {
		s.notFound(c, "application node")
		return
	}
	if len(w.ContainerNames) == 0 {
		s.conflict(c, "Worker has no containers. Deploy it first.")
		return
	}
	if !s.gw.IsConnected(*app.NodeID) {
		s.agentErr(c, errAgentOffline)
		return
	}
	tail := queryInt(c, "tail", 200)
	if tail < 1 || tail > 2000 {
		tail = 200
	}
	out := []gin.H{}
	for _, name := range w.ContainerNames {
		raw, lerr := s.o.CallAgentDirect(ctx, *app.NodeID, protocol.MContainerLogs, protocol.ContainerLogsRequest{Container: name, Tail: tail, Timestamps: true}, 20*time.Second)
		if lerr != nil {
			out = append(out, gin.H{"container": name, "lines": "", "error": lerr.Error()})
			continue
		}
		var res protocol.ContainerLogsResponse
		_ = json.Unmarshal(raw, &res)
		out = append(out, gin.H{"container": name, "lines": res.Lines})
	}
	c.JSON(http.StatusOK, gin.H{"containers": out})
}

// GET /api/v1/workers/:id/metrics
func (s *Server) handleWorkerMetrics(c *gin.Context) {
	ctx := c.Request.Context()
	w, ok := s.loadWorker(c)
	if !ok {
		return
	}
	app, err := s.st.ApplicationByID(ctx, w.ApplicationID)
	if err != nil || app.NodeID == nil || len(w.ContainerNames) == 0 || !s.gw.IsConnected(*app.NodeID) {
		c.JSON(http.StatusOK, gin.H{"stats": []protocol.ContainerStat{}, "offline": true})
		return
	}
	raw, err := s.o.CallAgentDirect(ctx, *app.NodeID, protocol.MContainerStats, protocol.ContainerStatsRequest{Containers: w.ContainerNames}, 30*time.Second)
	if err != nil {
		s.agentErr(c, err)
		return
	}
	var stats []protocol.ContainerStat
	_ = json.Unmarshal(raw, &stats)
	c.JSON(http.StatusOK, gin.H{"stats": stats, "offline": false})
}

// ---------------------------------------------------------------------------
// Cron jobs
// ---------------------------------------------------------------------------

type cronRequest struct {
	ApplicationID string `json:"application_id"`
	WorkerID      string `json:"worker_id"`
	Name          string `json:"name"`
	Schedule      string `json:"schedule"`
	Timezone      string `json:"timezone"`
	Command       string `json:"command"`
	Enabled       *bool  `json:"enabled"`
}

// GET /api/v1/cron-jobs
func (s *Server) handleListCronJobs(c *gin.Context) {
	items, err := s.st.ListCronJobs(c.Request.Context(), c.Query("application_id"))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"cron_jobs": items})
}

// POST /api/v1/cron-jobs
func (s *Server) handleCreateCronJob(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	var req cronRequest
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Schedule = strings.TrimSpace(req.Schedule)
	req.Command = strings.TrimSpace(req.Command)
	if req.Timezone == "" {
		req.Timezone = "UTC"
	}
	fields := map[string]string{}
	if req.ApplicationID == "" {
		fields["application_id"] = "Choose an application."
	}
	if req.Name == "" || len(req.Name) > 80 {
		fields["name"] = "Name is required (max 80 characters)."
	}
	if _, err := orchestrator.ValidateCron(req.Schedule, req.Timezone); err != nil {
		fields["schedule"] = err.Error()
	}
	if req.Command == "" || len(req.Command) > 4000 || strings.ContainsRune(req.Command, 0) {
		fields["command"] = "Command is required (max 4000 characters)."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	if _, err := s.st.ApplicationByID(ctx, req.ApplicationID); err != nil {
		abortFieldErrors(c, map[string]string{"application_id": "Application not found."})
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	job, err := s.st.CreateCronJob(ctx, &store.CronJob{
		ApplicationID: req.ApplicationID, Name: req.Name, Schedule: req.Schedule, Timezone: req.Timezone, Command: req.Command, Enabled: enabled,
	})
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "cron.created", "cron_job", job.ID, map[string]any{"application_id": job.ApplicationID, "name": job.Name, "schedule": job.Schedule})
	s.publish(c, "cron", "cron.updated", map[string]any{"cron_job_id": job.ID, "application_id": job.ApplicationID})
	c.JSON(http.StatusCreated, gin.H{"cron_job": job})
}

func (s *Server) loadCronJob(c *gin.Context) (*store.CronJob, bool) {
	job, err := s.st.CronJobByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "cron job")
		return nil, false
	}
	return job, true
}

// GET /api/v1/cron-jobs/:id
func (s *Server) handleGetCronJob(c *gin.Context) {
	job, ok := s.loadCronJob(c)
	if !ok {
		return
	}
	runs, _ := s.st.ListCronRuns(c.Request.Context(), job.ID, queryInt(c, "limit", 25))
	resp := gin.H{"cron_job": job, "runs": runs}
	if app, err := s.st.ApplicationByID(c.Request.Context(), job.ApplicationID); err == nil {
		resp["application"] = app
	}
	c.JSON(http.StatusOK, resp)
}

// PATCH /api/v1/cron-jobs/:id
func (s *Server) handleUpdateCronJob(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	job, ok := s.loadCronJob(c)
	if !ok {
		return
	}
	var req cronRequest
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Schedule = strings.TrimSpace(req.Schedule)
	req.Command = strings.TrimSpace(req.Command)
	if req.Timezone == "" {
		req.Timezone = job.Timezone
	}
	fields := map[string]string{}
	if req.Name == "" || len(req.Name) > 80 {
		fields["name"] = "Name is required (max 80 characters)."
	}
	if _, err := orchestrator.ValidateCron(req.Schedule, req.Timezone); err != nil {
		fields["schedule"] = err.Error()
	}
	if req.Command == "" || len(req.Command) > 4000 || strings.ContainsRune(req.Command, 0) {
		fields["command"] = "Command is required (max 4000 characters)."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	job.Name, job.Schedule, job.Timezone, job.Command = req.Name, req.Schedule, req.Timezone, req.Command
	if req.Enabled != nil {
		job.Enabled = *req.Enabled
	}
	updated, err := s.st.UpdateCronJob(c.Request.Context(), job)
	if err != nil {
		s.storeErr(c, err, "cron job")
		return
	}
	s.audit(c, "cron.updated", "cron_job", job.ID, map[string]any{"name": job.Name, "enabled": job.Enabled})
	s.publish(c, "cron", "cron.updated", map[string]any{"cron_job_id": job.ID, "application_id": job.ApplicationID})
	c.JSON(http.StatusOK, gin.H{"cron_job": updated})
}

// DELETE /api/v1/cron-jobs/:id
func (s *Server) handleDeleteCronJob(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	job, ok := s.loadCronJob(c)
	if !ok {
		return
	}
	if err := s.st.SoftDeleteCronJob(c.Request.Context(), job.ID); err != nil {
		s.storeErr(c, err, "cron job")
		return
	}
	s.audit(c, "cron.deleted", "cron_job", job.ID, map[string]any{"name": job.Name})
	s.publish(c, "cron", "cron.updated", map[string]any{"cron_job_id": job.ID, "application_id": job.ApplicationID, "deleted": true})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/cron-jobs/:id/run
func (s *Server) handleRunCronJob(c *gin.Context) {
	if !s.require(c, authz.PermDeploy) {
		return
	}
	job, ok := s.loadCronJob(c)
	if !ok {
		return
	}
	run, err := s.o.TriggerCronJobNow(c.Request.Context(), job)
	if err != nil {
		s.badRequest(c, err.Error())
		return
	}
	s.audit(c, "cron.run_triggered", "cron_job", job.ID, map[string]any{"run_id": run.ID})
	s.publish(c, "cron", "cron.run.started", map[string]any{"cron_job_id": job.ID, "run_id": run.ID})
	c.JSON(http.StatusAccepted, gin.H{"run": run})
}

// GET /api/v1/cron-jobs/:id/runs
func (s *Server) handleCronJobRuns(c *gin.Context) {
	job, ok := s.loadCronJob(c)
	if !ok {
		return
	}
	runs, err := s.st.ListCronRuns(c.Request.Context(), job.ID, queryInt(c, "limit", 25))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"runs": runs})
}

// GET /api/v1/cron-runs/recent
func (s *Server) handleRecentCronRuns(c *gin.Context) {
	runs, err := s.st.ListRecentCronRuns(c.Request.Context(), queryInt(c, "limit", 25))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"runs": runs})
}

// GET /api/v1/cron-runs/:id
func (s *Server) handleCronRun(c *gin.Context) {
	run, err := s.st.CronRunByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "cron run")
		return
	}
	c.JSON(http.StatusOK, gin.H{"run": run})
}
