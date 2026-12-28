package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hibiken/asynq"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/queue"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// DeployOptions tunes a deployment start.
type DeployOptions struct {
	Trigger       string
	CreatedBy     *string
	CommitSHA     string
	CommitMessage string
	RollbackTo    *store.Deployment
	ImageOverride string
	SkipBuild     bool
}

// deploymentNodeLock serialises deployments per application.
func (o *Orchestrator) deploymentLock(appID string) *syncMutex {
	o.deployLocksMu.Lock()
	defer o.deployLocksMu.Unlock()
	m, ok := o.deployLocks[appID]
	if !ok {
		m = &syncMutex{}
		o.deployLocks[appID] = m
	}
	return m
}

// syncMutex is a tiny alias so the struct map stays readable.
type syncMutex = sync.Mutex

// CollectAppEnv decrypts environment variables into runtime and build maps.
func (o *Orchestrator) CollectAppEnv(ctx context.Context, app *store.Application) (runtimeEnv, buildEnv map[string]string, err error) {
	runtimeEnv = map[string]string{}
	buildEnv = map[string]string{}
	vars, err := o.st.ListAppEnvVars(ctx, app.ID)
	if err != nil {
		return nil, nil, err
	}
	for _, v := range vars {
		val, derr := o.box.DecryptString(v.ValueEncrypted)
		if derr != nil {
			return nil, nil, fmt.Errorf("decrypt environment variable %s: %w", v.Key, derr)
		}
		if v.Scope == "runtime" || v.Scope == "both" {
			runtimeEnv[v.Key] = val
		}
		if v.Scope == "build" || v.Scope == "both" {
			buildEnv[v.Key] = val
		}
	}
	if _, ok := runtimeEnv["PORT"]; !ok {
		runtimeEnv["PORT"] = fmt.Sprintf("%d", app.Port)
	}
	return runtimeEnv, buildEnv, nil
}

// CollectWorkerEnv decrypts application + worker environment variables.
func (o *Orchestrator) CollectWorkerEnv(ctx context.Context, app *store.Application, worker *store.Worker) (map[string]string, error) {
	env, _, err := o.CollectAppEnv(ctx, app)
	if err != nil {
		return nil, err
	}
	vars, err := o.st.ListWorkerEnvVars(ctx, worker.ID)
	if err != nil {
		return nil, err
	}
	for _, v := range vars {
		val, derr := o.box.DecryptString(v.ValueEncrypted)
		if derr != nil {
			return nil, fmt.Errorf("decrypt worker environment variable %s: %w", v.Key, derr)
		}
		env[v.Key] = val
	}
	env["WORKER_CONCURRENCY"] = fmt.Sprintf("%d", worker.Concurrency)
	env["LOWKEY_WORKER_CONCURRENCY"] = fmt.Sprintf("%d", worker.Concurrency)
	return env, nil
}

// StartDeployment creates a queued deployment, picks a node and enqueues execution.
func (o *Orchestrator) StartDeployment(ctx context.Context, app *store.Application, opts DeployOptions) (*store.Deployment, error) {
	if opts.Trigger == "" {
		opts.Trigger = "manual"
	}
	if app.DeletedAt != nil {
		return nil, errors.New("application has been deleted")
	}

	// Determine placement.
	nodeID := ""
	if opts.RollbackTo != nil && opts.RollbackTo.NodeID != nil {
		// Prefer the node the rollback target ran on if it is still online.
		if n, err := o.st.NodeByID(ctx, *opts.RollbackTo.NodeID); err == nil && o.gw.IsConnected(n.ID) && n.Status != "disabled" && !n.MaintenanceMode {
			nodeID = n.ID
		}
	}
	var node *store.Node
	var err error
	if nodeID != "" {
		node, err = o.st.NodeByID(ctx, nodeID)
	} else {
		manual := ""
		if app.NodeID != nil {
			manual = *app.NodeID
		}
		req := PlacementRequest{
			ApplicationID:  app.ID,
			ManualNodeID:   manual,
			NodeSelector:   app.NodeSelector,
			Location:       app.LocationPreference,
			RequireBuild:   app.SourceType != "image" && app.BuildMethod != "image" && opts.ImageOverride == "" && opts.RollbackTo == nil,
			RequireCompose: app.BuildMethod == "compose" || app.SourceType == "compose",
			CPUs:           app.CPULimit * float64(maxInt(app.Replicas, 1)),
			MemoryMB:       int64(app.MemoryLimitMB * maxInt(app.Replicas, 1)),
		}
		node, err = o.SelectNode(ctx, req)
	}
	if err != nil {
		return nil, err
	}

	rollbackOf := (*string)(nil)
	if opts.RollbackTo != nil {
		rollbackOf = &opts.RollbackTo.ID
	}
	dep, err := o.st.CreateDeployment(ctx, app.ID, &node.ID, opts.Trigger, rollbackOf, opts.CreatedBy)
	if err != nil {
		return nil, err
	}

	// Persist resolved node and commit metadata on the deployment.
	if _, err := o.st.Pool.Exec(ctx, `
		UPDATE application_deployments SET commit_sha = NULLIF($2,''), commit_message = NULLIF($3,'') WHERE id = $1`,
		dep.ID, firstNonEmpty(opts.CommitSHA, commitOf(opts.RollbackTo)), opts.CommitMessage); err != nil {
		o.log.Warn("failed to store deployment metadata", "error", err)
	}
	if _, err := o.st.Pool.Exec(ctx, `UPDATE applications SET node_id = $2, updated_at = now() WHERE id = $1`, app.ID, node.ID); err != nil {
		o.log.Warn("failed to store application node", "error", err)
	}

	msg := "Deployment queued"
	_ = o.st.SetApplicationStatus(ctx, app.ID, "deploying", &msg)

	payload := deploymentJobPayload{
		DeploymentID:  dep.ID,
		Trigger:       opts.Trigger,
		ImageOverride: firstNonEmpty(opts.ImageOverride, imageOf(opts.RollbackTo)),
		SkipBuild:     opts.SkipBuild || opts.RollbackTo != nil,
	}
	if err := o.Enqueue(ctx, queue.TaskDeploymentRun, payload,
		asynq.Queue("critical"), asynq.MaxRetry(0), asynq.Timeout(60*time.Minute)); err != nil {
		errMsg := "failed to enqueue deployment: " + err.Error()
		_ = o.st.FinishDeployment(ctx, dep.ID, store.DeploymentFinish{Status: "failed", Error: &errMsg})
		_ = o.st.SetApplicationStatus(ctx, app.ID, "failed", &errMsg)
		return nil, errors.New(errMsg)
	}

	o.hub.Publish(ctx, "deployments", "deployment.created", map[string]any{
		"deployment_id": dep.ID, "application_id": app.ID, "status": "queued",
	})
	o.hub.Publish(ctx, "deployment:"+dep.ID, "queued", map[string]any{"deployment_id": dep.ID})
	return dep, nil
}

type deploymentJobPayload struct {
	DeploymentID  string `json:"deployment_id"`
	Trigger       string `json:"trigger"`
	ImageOverride string `json:"image_override,omitempty"`
	SkipBuild     bool   `json:"skip_build,omitempty"`
}

func commitOf(d *store.Deployment) string {
	if d != nil && d.CommitSHA != nil {
		return *d.CommitSHA
	}
	return ""
}

func imageOf(d *store.Deployment) string {
	if d != nil && d.ImageRef != nil {
		return *d.ImageRef
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// handleDeployProgressEvent streams deploy progress into logs and the realtime hub.
func (o *Orchestrator) handleDeployProgressEvent(nodeID string, params json.RawMessage) {
	var p protocol.DeployProgress
	if err := json.Unmarshal(params, &p); err != nil || p.StreamID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	line := fmt.Sprintf("[%s] %s\n", p.Phase, p.Message)
	_ = o.st.AppendDeploymentLog(ctx, p.StreamID, line)
	o.hub.Publish(ctx, "deployment:"+p.StreamID, "log", map[string]any{"deployment_id": p.StreamID, "line": line})
	o.hub.Publish(ctx, "deployment:"+p.StreamID, "progress", map[string]any{"deployment_id": p.StreamID, "phase": p.Phase, "message": p.Message, "percent": p.Percent})
}

// ExecuteDeployment runs the deployment pipeline via the target node's agent.
func (o *Orchestrator) ExecuteDeployment(ctx context.Context, deploymentID string) error {
	dep, err := o.st.DeploymentByID(ctx, deploymentID)
	if err != nil {
		return err
	}
	if dep.Status != "queued" {
		return nil // already handled (cancelled or swept)
	}
	app, err := o.st.ApplicationByID(ctx, dep.ApplicationID)
	if err != nil {
		errMsg := "application no longer exists"
		_ = o.st.FinishDeployment(ctx, dep.ID, store.DeploymentFinish{Status: "failed", Error: &errMsg})
		return nil
	}
	lock := o.deploymentLock(app.ID)
	lock.Lock()
	defer lock.Unlock()

	// Re-check after acquiring the lock: a cancel may have raced.
	dep, err = o.st.DeploymentByID(ctx, dep.ID)
	if err != nil || dep.Status != "queued" {
		return nil
	}

	settings := o.GetSettings(ctx)
	timeout := time.Duration(settings.AlertThresholds.DeploymentMinutes) * time.Minute
	if timeout < 5*time.Minute {
		timeout = 45 * time.Minute
	}
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	fail := func(msg string) error {
		o.failDeployment(dctx, app, dep, msg)
		return nil
	}

	if dep.NodeID == nil {
		return fail("deployment has no target node")
	}
	node, err := o.st.NodeByID(dctx, *dep.NodeID)
	if err != nil {
		return fail("target node not found")
	}
	if !o.gw.IsConnected(node.ID) {
		return fail(fmt.Sprintf("node %q is offline", node.Name))
	}

	_ = o.st.SetDeploymentStarted(dctx, dep.ID, "building")
	_ = o.st.AppendDeploymentLog(dctx, dep.ID, fmt.Sprintf("==> Deploying %s to node %s (%s)\n", app.Name, node.Name, node.PublicIP))
	o.publishDeploymentUpdate(dctx, dep.ID, app.ID, "building", "")

	runtimeEnv, buildEnv, err := o.CollectAppEnv(dctx, app)
	if err != nil {
		return fail("failed to collect environment variables: " + err.Error())
	}

	spec, err := o.buildDeploySpec(dctx, app, dep, node, runtimeEnv, buildEnv)
	if err != nil {
		return fail(err.Error())
	}

	// Streams: progress events are routed by deployment ID.
	raw, callErr := o.gw.Call(dctx, node.ID, protocol.MDeployRun, spec)
	if callErr != nil {
		return fail(AgentError(callErr).Error())
	}

	var result protocol.DeployResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return fail("invalid deploy result from agent: " + err.Error())
	}
	if result.Status != "running" {
		msg := "agent reported deployment failure"
		if result.Logs != "" {
			msg = firstLine(result.Logs)
		}
		return fail(msg)
	}

	_ = o.st.SetDeploymentStatus(dctx, dep.ID, "deploying")
	o.publishDeploymentUpdate(dctx, dep.ID, app.ID, "deploying", "")

	// Replace replicas with what the agent actually started.
	reps := make([]store.ReplacementReplica, 0, len(result.Replicas))
	for _, r := range result.Replicas {
		status := r.Status
		if status == "" {
			status = "running"
		}
		reps = append(reps, store.ReplacementReplica{
			DeploymentID: &dep.ID, NodeID: &node.ID, ReplicaIndex: r.Index, ContainerName: r.ContainerName,
			ContainerID: r.ContainerID, HostPort: r.HostPort, Status: status,
		})
	}
	if err := o.st.ReplaceReplicas(dctx, app.ID, reps); err != nil {
		return fail("failed to record replicas: " + err.Error())
	}

	// Default access: the agent publishes the first replica on the node's public
	// interface with a random host port. Persist the resulting URL so the app is
	// reachable at http://<node public ip>:<random port> right after deploy.
	var publicPort *int
	var defaultURL *string
	for _, r := range result.Replicas {
		if r.PublicHostPort > 0 {
			p := r.PublicHostPort
			publicPort = &p
			if ip := strings.TrimSpace(node.PublicIP); ip != "" {
				u := DefaultAccessURL(ip, p)
				defaultURL = &u
			}
			break
		}
	}
	// Compose deployments report no replicas and keep any existing value untouched;
	// for replica-based deployments store the fresh port/URL (or clear a stale one
	// if an older agent did not publish a public port).
	if len(result.Replicas) > 0 {
		if err := o.st.SetApplicationPublicAccess(dctx, app.ID, publicPort, defaultURL); err != nil {
			o.log.Warn("store default access url", "application_id", app.ID, "error", err)
		}
	}

	finish := store.DeploymentFinish{
		Status:          "running",
		ImageRef:        strPtr(result.ImageRef),
		CommitSHA:       strPtr(firstNonEmpty(result.CommitSHA, deref(dep.CommitSHA))),
		CommitMessage:   strPtr(firstNonEmpty(result.CommitMessage, deref(dep.CommitMessage))),
		RuntimeDetected: strPtr(result.RuntimeDetected),
		BuildMethodUsed: strPtr(result.BuildMethodUsed),
	}
	if err := o.st.FinishDeployment(dctx, dep.ID, finish); err != nil {
		o.log.Error("finish deployment", "error", err)
	}
	_ = o.st.SetApplicationDeployment(dctx, app.ID, "running", result.ImageRef, dep.ID, deref(dep.CommitSHA))
	_ = o.st.AppendDeploymentLog(dctx, dep.ID, fmt.Sprintf("==> Deployment successful (%s, %d replica(s))\n", result.ImageRef, len(result.Replicas)))
	if defaultURL != nil {
		_ = o.st.AppendDeploymentLog(dctx, dep.ID, fmt.Sprintf("==> Default access URL: %s\n", *defaultURL))
	}

	// Attach the app's domains to this node (needed for proxy rendering) and sync.
	_, _ = o.st.Pool.Exec(dctx, `UPDATE domains SET node_id = $2, updated_at = now() WHERE application_id = $1 AND (node_id IS NULL OR node_id <> $2)`, app.ID, node.ID)
	if err := o.SyncNodeProxy(dctx, node.ID, nil); err != nil {
		o.log.Warn("proxy sync after deploy failed", "node_id", node.ID, "error", err)
		_ = o.st.AppendDeploymentLog(dctx, dep.ID, "[proxy] warning: "+err.Error()+"\n")
	}

	o.publishDeploymentUpdate(dctx, dep.ID, app.ID, "running", "")
	notifyBody := fmt.Sprintf("%s is running on %s", app.Name, node.Name)
	if defaultURL != nil {
		notifyBody += " — " + *defaultURL
	}
	o.Notify(dctx, "success", "deployment", fmt.Sprintf("Deployment succeeded: %s", app.Name), notifyBody, "/applications/"+app.ID)
	webhookData := map[string]any{
		"application_id": app.ID, "application": app.Name, "deployment_id": dep.ID, "node": node.Name, "image": result.ImageRef,
	}
	if defaultURL != nil {
		webhookData["default_url"] = *defaultURL
	}
	o.FireWebhook(dctx, "deployment.succeeded", webhookData)
	return nil
}

func (o *Orchestrator) failDeployment(ctx context.Context, app *store.Application, dep *store.Deployment, msg string) {
	o.log.Warn("deployment failed", "deployment_id", dep.ID, "application", app.Name, "error", msg)
	_ = o.st.AppendDeploymentLog(ctx, dep.ID, "==> Deployment failed: "+msg+"\n")
	_ = o.st.FinishDeployment(ctx, dep.ID, store.DeploymentFinish{Status: "failed", Error: &msg})
	if app.CurrentImage != nil && *app.CurrentImage != "" {
		// Keep the previous working version running.
		_ = o.st.SetApplicationStatus(ctx, app.ID, "degraded", &msg)
	} else {
		_ = o.st.SetApplicationStatus(ctx, app.ID, "failed", &msg)
	}
	o.publishDeploymentUpdate(ctx, dep.ID, app.ID, "failed", msg)
	o.Notify(ctx, "error", "deployment", fmt.Sprintf("Deployment failed: %s", app.Name), msg, "/applications/"+app.ID)
	o.FireWebhook(ctx, "deployment.failed", map[string]any{
		"application_id": app.ID, "application": app.Name, "deployment_id": dep.ID, "error": msg,
	})
}

func (o *Orchestrator) publishDeploymentUpdate(ctx context.Context, depID, appID, status, errMsg string) {
	payload := map[string]any{"deployment_id": depID, "application_id": appID, "status": status}
	if errMsg != "" {
		payload["error"] = errMsg
	}
	o.hub.Publish(ctx, "deployments", "deployment.updated", payload)
	o.hub.Publish(ctx, "deployment:"+depID, "status", payload)
	o.hub.Publish(ctx, "applications", "application.updated", map[string]any{"application_id": appID, "status": status})
}

func (o *Orchestrator) buildDeploySpec(ctx context.Context, app *store.Application, dep *store.Deployment, node *store.Node, runtimeEnv, buildEnv map[string]string) (*protocol.DeploySpec, error) {
	spec := &protocol.DeploySpec{
		DeploymentID:     dep.ID,
		ApplicationID:    app.ID,
		Slug:             app.Slug,
		Name:             app.Name,
		BuildMethod:      app.BuildMethod,
		SourceType:       app.SourceType,
		RepoURL:          deref(app.RepoURL),
		RepoBranch:       app.RepoBranch,
		CommitSHA:        deref(dep.CommitSHA),
		DockerImage:      deref(app.DockerImage),
		DockerTag:        app.DockerTag,
		DockerfilePath:   app.DockerfilePath,
		BaseDirectory:    app.BaseDirectory,
		BuildCommand:     deref(app.BuildCommand),
		StartCommand:     deref(app.StartCommand),
		InstallCommand:   deref(app.InstallCommand),
		PublishDirectory: deref(app.PublishDirectory),
		Runtime:          deref(app.Runtime),
		RuntimeVersion:   deref(app.RuntimeVersion),
		Port:             app.Port,
		HealthCheckPath:  app.HealthCheckPath,
		Replicas:         app.Replicas,
		Limits:           protocol.ResourceLimits{CPUs: app.CPULimit, MemoryMB: int64(app.MemoryLimitMB), PidsLimit: int64(app.PidsLimit)},
		RunAsUser:        app.RunAsUser,
		RestartPolicy:    app.RestartPolicy,
		Env:              runtimeEnv,
		BuildEnv:         buildEnv,
		Extensions:       app.Extensions,
		ComposeFile:      app.ComposeFile,
		ComposeContent:   deref(app.ComposeContent),
		// Publish the first replica on the public interface for default IP:port
		// access, reusing the application's existing public port when possible
		// so the access URL stays stable across restarts and deployments.
		PublicAccess: app.Port > 0,
	}
	if app.PublicPort != nil && *app.PublicPort > 0 && *app.PublicPort <= 65535 {
		spec.PublicPort = *app.PublicPort
	}

	// Build args: stored JSON overrides plus "both"/"build" scoped env vars.
	spec.BuildArgs = map[string]string{}
	if len(app.BuildArgs) > 0 {
		_ = json.Unmarshal(app.BuildArgs, &spec.BuildArgs)
	}
	for k, v := range buildEnv {
		if _, exists := spec.BuildArgs[k]; !exists {
			spec.BuildArgs[k] = v
		}
	}

	// Source-specific fields.
	switch app.SourceType {
	case "git":
		if app.RepoURL == nil || *app.RepoURL == "" {
			return nil, errors.New("repository URL is not configured")
		}
		if app.GitHubRepo != nil && *app.GitHubRepo != "" {
			if tok, err := o.GitHubInstallationToken(ctx); err == nil && tok != "" {
				spec.GitHubToken = tok
			}
		}
	case "upload", "cli":
		meta, err := o.ArtifactMeta(app.ID)
		if err != nil {
			return nil, fmt.Errorf("uploaded source artifact is missing: %w", err)
		}
		spec.ArtifactURL = o.ArtifactDownloadURL(app.ID, meta.SHA256)
		spec.ArtifactSHA256 = meta.SHA256
		// For compose uploads, compose_content may be stored on the application.
	case "image":
		if app.DockerImage == nil || *app.DockerImage == "" {
			return nil, errors.New("docker image is not configured")
		}
	case "compose":
		if app.RepoURL == nil || *app.RepoURL == "" {
			return nil, errors.New("repository URL is not configured for compose application")
		}
	}

	// Volumes.
	vols, err := o.st.ListVolumes(ctx, "", app.ID)
	if err != nil {
		return nil, err
	}
	for _, v := range vols {
		if v.MountPath == "" {
			continue
		}
		if v.NodeID != nil && *v.NodeID != node.ID {
			return nil, fmt.Errorf("volume %q lives on another node; deploy to that node instead", v.Name)
		}
		spec.Volumes = append(spec.Volumes, protocol.VolumeMount{
			VolumeID: v.ID, HostPath: "volumes/" + v.ID, MountPath: v.MountPath,
		})
	}

	// Runtime extension definitions are rendered by the control plane so the agent
	// does not duplicate the catalog.
	if len(app.Extensions) > 0 {
		spec.ExtensionDefs = extensionDefs(app.Extensions)
	}

	// Registry credentials.
	if app.RegistryID != nil {
		reg, rerr := o.st.RegistryByID(ctx, *app.RegistryID)
		if rerr != nil {
			return nil, errors.New("configured registry no longer exists")
		}
		pw, derr := o.box.DecryptString(reg.PasswordEncrypted)
		if derr != nil {
			return nil, errors.New("failed to decrypt registry credentials")
		}
		spec.Registry = &protocol.RegistryAuth{Server: reg.URL, Username: reg.Username, Password: pw}
	}

	// Existing replicas are removed by the agent after a successful rollout.
	if reps, rerr := o.st.ListReplicas(ctx, app.ID); rerr == nil {
		for _, r := range reps {
			spec.ExistingContainers = append(spec.ExistingContainers, r.ContainerName)
		}
	}
	return spec, nil
}

// CancelDeployment marks a queued/active deployment as cancelled.
func (o *Orchestrator) CancelDeployment(ctx context.Context, dep *store.Deployment) error {
	if dep.Status != "queued" && dep.Status != "building" && dep.Status != "deploying" {
		return errors.New("deployment is not active")
	}
	// A running agent build cannot be forcefully aborted safely; the deployment is
	// marked cancelled and any result arriving later is ignored by the UI.
	var errMsg *string
	if dep.Status != "queued" {
		o.log.Warn("cancelling active deployment (agent work may finish in background)", "deployment_id", dep.ID)
	}
	_ = o.st.FinishDeployment(ctx, dep.ID, store.DeploymentFinish{Status: "cancelled", Error: errMsg})
	msg := "Deployment cancelled"
	_ = o.st.AppendDeploymentLog(ctx, dep.ID, "==> Deployment cancelled by administrator\n")
	if app, err := o.st.ApplicationByID(ctx, dep.ApplicationID); err == nil {
		if app.CurrentImage != nil && *app.CurrentImage != "" {
			_ = o.st.SetApplicationStatus(ctx, app.ID, "running", &msg)
		} else {
			_ = o.st.SetApplicationStatus(ctx, app.ID, "stopped", &msg)
		}
	}
	if _, err := o.st.Pool.Exec(ctx, `
		UPDATE application_deployments SET status = 'cancelled' WHERE id = $1 AND status IN ('building','deploying')`, dep.ID); err != nil {
		return err
	}
	o.publishDeploymentUpdate(ctx, dep.ID, dep.ApplicationID, "cancelled", "")
	return nil
}

// RollbackApplication starts a new deployment using a previous deployment's image.
func (o *Orchestrator) RollbackApplication(ctx context.Context, app *store.Application, targetDeploymentID string, createdBy *string) (*store.Deployment, error) {
	var target *store.Deployment
	var err error
	if targetDeploymentID != "" {
		target, err = o.st.DeploymentByID(ctx, targetDeploymentID)
		if err != nil {
			return nil, errors.New("rollback target deployment not found")
		}
		if target.ApplicationID != app.ID {
			return nil, errors.New("rollback target belongs to another application")
		}
	} else {
		// Latest successful deployment different from the current one.
		row := o.st.Pool.QueryRow(ctx, `
			SELECT id FROM application_deployments
			WHERE application_id = $1 AND status = 'running' AND image_ref IS NOT NULL AND image_ref <> ''
			  AND ($2 = '' OR id::text <> $2)
			ORDER BY created_at DESC LIMIT 1`, app.ID, deref(app.CurrentDeploymentID))
		var id string
		if err := row.Scan(&id); err != nil {
			return nil, errors.New("no previous successful deployment available for rollback")
		}
		target, err = o.st.DeploymentByID(ctx, id)
		if err != nil {
			return nil, err
		}
	}
	if target.ImageRef == nil || *target.ImageRef == "" {
		return nil, errors.New("target deployment has no image to roll back to")
	}
	if target.Status != "running" {
		return nil, errors.New("only successful deployments can be rolled back to")
	}
	if app.CurrentDeploymentID != nil && *app.CurrentDeploymentID == target.ID {
		return nil, errors.New("target deployment is already the current deployment")
	}
	return o.StartDeployment(ctx, app, DeployOptions{Trigger: "rollback", CreatedBy: createdBy, RollbackTo: target})
}

// AppAction starts, stops or restarts an application's containers.
func (o *Orchestrator) AppAction(ctx context.Context, app *store.Application, action string, requestedBy *string) error {
	if action != "start" && action != "stop" && action != "restart" {
		return errors.New("unsupported action")
	}
	if app.NodeID == nil {
		return errors.New("application has not been deployed to a node yet")
	}
	reps, err := o.st.ListReplicas(ctx, app.ID)
	if err != nil {
		return err
	}
	if len(reps) == 0 {
		return errors.New("application has no running containers; deploy it first")
	}
	names := make([]string, 0, len(reps))
	for _, r := range reps {
		names = append(names, r.ContainerName)
	}
	req := protocol.AppActionRequest{ApplicationID: app.ID, Containers: names, Action: action}
	if _, err := o.callAgent(ctx, *app.NodeID, protocol.MAppAction, req, 60*time.Second, requestedBy); err != nil {
		return AgentError(err)
	}
	status := "running"
	if action == "stop" {
		status = "stopped"
	}
	if err := o.st.SetApplicationStatus(ctx, app.ID, status, nil); err != nil {
		return err
	}
	o.hub.Publish(ctx, "applications", "application.updated", map[string]any{"application_id": app.ID, "status": status})
	return nil
}

// ScaleApplication changes the replica count by redeploying the current image.
func (o *Orchestrator) ScaleApplication(ctx context.Context, app *store.Application, replicas int, requestedBy *string) (*store.Deployment, error) {
	if replicas < 1 || replicas > 20 {
		return nil, errors.New("replicas must be between 1 and 20")
	}
	if app.CurrentImage == nil || *app.CurrentImage == "" {
		return nil, errors.New("deploy the application before scaling it")
	}
	app.Replicas = replicas
	if _, err := o.st.UpdateApplication(ctx, app); err != nil {
		return nil, err
	}
	return o.StartDeployment(ctx, app, DeployOptions{Trigger: "scale", CreatedBy: requestedBy, ImageOverride: *app.CurrentImage, SkipBuild: true})
}

// DeleteApplication removes an application's containers from its node and soft-deletes it.
// Volumes (and their data) are preserved unless deleteVolumes is explicitly requested.
func (o *Orchestrator) DeleteApplication(ctx context.Context, app *store.Application, deleteVolumes bool, requestedBy *string) error {
	if app.NodeID != nil {
		reps, _ := o.st.ListReplicas(ctx, app.ID)
		if len(reps) > 0 && o.gw.IsConnected(*app.NodeID) {
			names := make([]string, 0, len(reps))
			for _, r := range reps {
				names = append(names, r.ContainerName)
			}
			req := protocol.AppActionRequest{ApplicationID: app.ID, Containers: names, Action: "remove"}
			if _, err := o.callAgent(ctx, *app.NodeID, protocol.MAppAction, req, 90*time.Second, requestedBy); err != nil {
				return fmt.Errorf("remove containers: %w", AgentError(err))
			}
		}
		if deleteVolumes {
			vols, _ := o.st.ListVolumes(ctx, "", app.ID)
			for _, v := range vols {
				if v.NodeID != nil && o.gw.IsConnected(*v.NodeID) {
					_, _ = o.callAgent(ctx, *v.NodeID, protocol.MFilesDelete, protocol.FileDeleteRequest{Subdir: "volumes", Volume: v.ID, Path: ".", Recursive: true}, 60*time.Second, requestedBy)
				}
				_ = o.st.SoftDeleteVolume(ctx, v.ID)
			}
		}
	}
	// Workers and cron jobs are removed with the application (cascade on hard delete).
	if err := o.st.SoftDeleteApplication(ctx, app.ID); err != nil {
		return err
	}
	// Domains attached to the application are removed; sync the proxy afterwards.
	domains, _ := o.st.ListDomains(ctx, app.ID, "", "")
	var nodeID *string
	if len(domains) > 0 {
		nodeID = domains[0].NodeID
	}
	_, _ = o.st.Pool.Exec(ctx, `DELETE FROM domains WHERE application_id = $1`, app.ID)
	_, _ = o.st.Pool.Exec(ctx, `DELETE FROM application_replicas WHERE application_id = $1`, app.ID)
	if nodeID != nil && o.gw.IsConnected(*nodeID) {
		_ = o.SyncNodeProxy(ctx, *nodeID, requestedBy)
	}
	o.hub.Publish(ctx, "applications", "application.deleted", map[string]any{"application_id": app.ID})
	return nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}
