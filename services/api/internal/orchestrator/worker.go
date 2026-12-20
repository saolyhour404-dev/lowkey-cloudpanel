package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// DeployWorker (re)starts a worker's containers from the application's current image.
func (o *Orchestrator) DeployWorker(ctx context.Context, worker *store.Worker, requestedBy *string) error {
	app, err := o.st.ApplicationByID(ctx, worker.ApplicationID)
	if err != nil {
		return errors.New("application not found")
	}
	if app.CurrentImage == nil || *app.CurrentImage == "" {
		return errors.New("deploy the application first so a runtime image exists for workers")
	}
	if app.NodeID == nil {
		return errors.New("application is not assigned to a node")
	}
	env, err := o.CollectWorkerEnv(ctx, app, worker)
	if err != nil {
		return err
	}
	slug := DatabaseIdentifier(app.Slug + "_" + worker.Name)
	spec := protocol.WorkerDeploySpec{
		WorkerID: worker.ID, ApplicationID: app.ID, Name: worker.Name, Slug: slug, Image: *app.CurrentImage,
		Command: worker.Command, Replicas: worker.Replicas, Concurrency: worker.Concurrency,
		Limits:        protocol.ResourceLimits{CPUs: worker.CPULimit, MemoryMB: int64(worker.MemoryLimitMB)},
		RestartPolicy: worker.RestartPolicy, Env: env, RunAsUser: app.RunAsUser, Existing: worker.ContainerNames,
	}
	_ = o.st.SetWorkerState(ctx, worker.ID, "deploying", worker.ContainerNames)
	raw, callErr := o.callAgent(ctx, *app.NodeID, protocol.MWorkerDeploy, spec, 5*time.Minute, requestedBy)
	if callErr != nil {
		msg := AgentError(callErr).Error()
		_ = o.st.SetWorkerState(ctx, worker.ID, "failed", worker.ContainerNames)
		_ = o.st.InsertLog(ctx, "system", "error", app.NodeID, &app.ID, fmt.Sprintf("worker %s deploy failed: %s", worker.Name, msg), nil)
		return errors.New("deploy worker: " + msg)
	}
	var res protocol.WorkerDeployResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return errors.New("invalid worker.deploy result")
	}
	status := "running"
	if worker.Replicas == 0 || len(res.Containers) == 0 {
		status = "stopped"
	}
	_ = o.st.SetWorkerState(ctx, worker.ID, status, res.Containers)
	o.hub.Publish(ctx, "workers", "worker.updated", map[string]any{"worker_id": worker.ID, "status": status})
	return nil
}

// WorkerAction starts, stops or restarts worker containers.
func (o *Orchestrator) WorkerAction(ctx context.Context, worker *store.Worker, action string, requestedBy *string) error {
	if action != "start" && action != "stop" && action != "restart" {
		return errors.New("unsupported action")
	}
	app, err := o.st.ApplicationByID(ctx, worker.ApplicationID)
	if err != nil || app.NodeID == nil {
		return errors.New("application node not found")
	}
	if len(worker.ContainerNames) == 0 {
		return errors.New("worker has no containers; deploy it first")
	}
	req := protocol.WorkerActionRequest{WorkerID: worker.ID, Containers: worker.ContainerNames, Action: action}
	if _, err := o.callAgent(ctx, *app.NodeID, protocol.MWorkerAction, req, 60*time.Second, requestedBy); err != nil {
		return AgentError(err)
	}
	status := "running"
	if action == "stop" {
		status = "stopped"
	}
	_ = o.st.SetWorkerState(ctx, worker.ID, status, worker.ContainerNames)
	o.hub.Publish(ctx, "workers", "worker.updated", map[string]any{"worker_id": worker.ID, "status": status})
	return nil
}

// DeleteWorker removes the worker containers (if the node is online) and soft-deletes the worker.
func (o *Orchestrator) DeleteWorker(ctx context.Context, worker *store.Worker, requestedBy *string) error {
	app, err := o.st.ApplicationByID(ctx, worker.ApplicationID)
	if err == nil && app.NodeID != nil && len(worker.ContainerNames) > 0 && o.gw.IsConnected(*app.NodeID) {
		req := protocol.WorkerActionRequest{WorkerID: worker.ID, Containers: worker.ContainerNames, Action: "remove"}
		if _, err := o.callAgent(ctx, *app.NodeID, protocol.MWorkerAction, req, 60*time.Second, requestedBy); err != nil {
			return fmt.Errorf("remove worker containers: %w", AgentError(err))
		}
	}
	if err := o.st.SoftDeleteWorker(ctx, worker.ID); err != nil {
		return err
	}
	o.hub.Publish(ctx, "workers", "worker.deleted", map[string]any{"worker_id": worker.ID})
	return nil
}
