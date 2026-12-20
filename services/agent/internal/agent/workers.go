package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/dockerapi"
)

// rpcWorkerDeploy (re)creates a worker's containers from an application image.
func (a *Agent) rpcWorkerDeploy(ctx context.Context, raw json.RawMessage) (any, error) {
	var spec protocol.WorkerDeploySpec
	if err := json.Unmarshal(raw, &spec); err != nil || spec.WorkerID == "" || spec.Image == "" {
		return nil, errors.New("invalid worker.deploy request")
	}
	if spec.Replicas < 0 || spec.Replicas > 10 {
		return nil, errors.New("worker replicas must be between 0 and 10")
	}
	if strings.TrimSpace(spec.Command) == "" || len(spec.Command) > 4000 {
		return nil, errors.New("worker command is required")
	}
	if spec.RunAsUser != "" && !userSpecRe.MatchString(spec.RunAsUser) {
		return nil, errors.New("invalid run_as_user")
	}
	if err := a.docker.EnsureNetwork(ctx, networkName); err != nil {
		return nil, err
	}
	if !a.docker.ImageExists(ctx, spec.Image) {
		return nil, fmt.Errorf("image %q was not found on this node; deploy the application first", spec.Image)
	}
	prefix := "lk-w-" + sanitizeName(spec.Slug) + "-" + shortID(spec.WorkerID)
	// Remove existing worker containers before creating the new set.
	for _, old := range spec.Existing {
		if strings.HasPrefix(old, prefix) {
			cctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			_ = a.docker.RemoveContainer(cctx, old, true, false)
			cancel()
		}
	}
	// Also remove leftover containers with this prefix that the control plane did not list.
	if list, err := a.docker.ListContainers(ctx); err == nil {
		for _, c := range list {
			if strings.HasPrefix(c.Name(), prefix) {
				cctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				_ = a.docker.RemoveContainer(cctx, c.ID, true, false)
				cancel()
			}
		}
	}
	env := envSlice(spec.Env)
	sort.Strings(env)
	restart := spec.RestartPolicy
	if restart == "" {
		restart = "unless-stopped"
	}
	mem := spec.Limits.MemoryMB * 1024 * 1024
	var created []string
	for i := 0; i < spec.Replicas; i++ {
		name := fmt.Sprintf("%s-r%d", prefix, i)
		cfg := dockerapi.ContainerConfig{
			Image: spec.Image, Env: env, Cmd: []string{"sh", "-c", spec.Command}, User: spec.RunAsUser,
			Labels: map[string]string{
				"lowkey.managed": "true", "lowkey.kind": "worker", "lowkey.worker_id": spec.WorkerID,
				"lowkey.application_id": spec.ApplicationID, "lowkey.replica": fmt.Sprint(i),
			},
			HostConfig: dockerapi.HostConfig{
				Memory: mem, MemorySwap: mem, NanoCpus: int64(spec.Limits.CPUs * 1e9),
				RestartPolicy: dockerapi.RestartPolicy{Name: restart}, SecurityOpt: []string{"no-new-privileges:true"}, CapDrop: []string{"ALL"},
			},
			Networking: &dockerapi.NetworkingConfig{EndpointsConfig: map[string]*dockerapi.EndpointSettings{networkName: {Aliases: []string{name}}}},
		}
		id, err := a.docker.CreateContainer(ctx, name, cfg)
		if err != nil {
			return nil, fmt.Errorf("create worker container: %w", err)
		}
		if err := a.docker.StartContainer(ctx, id); err != nil {
			_ = a.docker.RemoveContainer(context.Background(), id, true, false)
			return nil, fmt.Errorf("start worker container: %w", err)
		}
		created = append(created, name)
	}
	if len(created) > 0 {
		// Give containers a moment, then verify they are still running.
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(3 * time.Second):
		}
		for _, name := range created {
			info, err := a.docker.InspectContainer(ctx, name)
			if err != nil || !info.State.Running {
				tail, _ := a.docker.ContainerLogs(context.Background(), name, 20, false)
				for _, n := range created {
					_ = a.docker.RemoveContainer(context.Background(), n, true, false)
				}
				msg := "worker container exited immediately; check the command and environment"
				if tail != "" {
					msg += ":\n" + strings.TrimSpace(tail)
				}
				return nil, errors.New(msg)
			}
		}
	}
	return protocol.WorkerDeployResult{Containers: created}, nil
}

// rpcWorkerAction starts, stops, restarts or removes worker containers.
func (a *Agent) rpcWorkerAction(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.WorkerActionRequest
	if err := json.Unmarshal(raw, &req); err != nil || len(req.Containers) == 0 {
		return nil, errors.New("containers are required")
	}
	for _, name := range req.Containers {
		var err error
		switch req.Action {
		case "start":
			err = a.docker.StartContainer(ctx, name)
		case "stop":
			err = a.docker.StopContainer(ctx, name, 20)
		case "restart":
			err = a.docker.RestartContainer(ctx, name, 15)
		case "remove":
			err = a.docker.RemoveContainer(ctx, name, true, false)
		default:
			return nil, fmt.Errorf("unsupported worker action %q", req.Action)
		}
		lower := ""
		if err != nil {
			lower = strings.ToLower(err.Error())
		}
		if err != nil && !(req.Action == "remove" && strings.Contains(lower, "no such container")) {
			return nil, fmt.Errorf("%s %s: %w", req.Action, name, err)
		}
	}
	return map[string]any{"ok": true}, nil
}

// rpcCronRun executes a one-off cron command in a container created from the app image.
func (a *Agent) rpcCronRun(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.CronRunRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.RunID == "" || req.Image == "" || strings.TrimSpace(req.Command) == "" {
		return nil, errors.New("invalid cron.run request")
	}
	if req.RunAsUser != "" && !userSpecRe.MatchString(req.RunAsUser) {
		return nil, errors.New("invalid run_as_user")
	}
	timeout := time.Duration(req.TimeoutSec) * time.Second
	if timeout <= 0 || timeout > 2*time.Hour {
		timeout = 15 * time.Minute
	}
	if err := a.docker.EnsureNetwork(ctx, networkName); err != nil {
		return nil, err
	}
	if !a.docker.ImageExists(ctx, req.Image) {
		return nil, fmt.Errorf("image %q was not found on this node", req.Image)
	}
	name := "lk-cron-" + shortID(req.RunID)
	mem := req.Limits.MemoryMB * 1024 * 1024
	if mem <= 0 {
		mem = 256 * 1024 * 1024
	}
	cfg := dockerapi.ContainerConfig{
		Image: req.Image, Env: envSlice(req.Env), Cmd: []string{"sh", "-c", req.Command}, User: req.RunAsUser,
		Labels:     map[string]string{"lowkey.managed": "true", "lowkey.kind": "cron", "lowkey.run_id": req.RunID},
		HostConfig: dockerapi.HostConfig{Memory: mem, MemorySwap: mem, NanoCpus: int64(req.Limits.CPUs * 1e9), RestartPolicy: dockerapi.RestartPolicy{Name: "no"}, SecurityOpt: []string{"no-new-privileges:true"}, CapDrop: []string{"ALL"}},
		Networking: &dockerapi.NetworkingConfig{EndpointsConfig: map[string]*dockerapi.EndpointSettings{networkName: {Aliases: []string{name}}}},
	}
	id, err := a.docker.CreateContainer(ctx, name, cfg)
	if err != nil {
		return nil, fmt.Errorf("create cron container: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_ = a.docker.RemoveContainer(cctx, id, true, false)
		cancel()
	}()
	if err := a.docker.StartContainer(ctx, id); err != nil {
		return nil, fmt.Errorf("start cron container: %w", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type waitRes struct {
		code int
		err  error
	}
	ch := make(chan waitRes, 1)
	go func() {
		code, werr := a.docker.WaitContainer(waitCtx, id)
		ch <- waitRes{code, werr}
	}()
	var exitCode int
	select {
	case <-ctx.Done():
		_ = a.docker.KillContainer(context.Background(), id)
		return nil, errors.New("cron execution cancelled")
	case <-waitCtx.Done():
		_ = a.docker.KillContainer(context.Background(), id)
		return nil, fmt.Errorf("cron command timed out after %s", timeout)
	case r := <-ch:
		if r.err != nil {
			return nil, fmt.Errorf("waiting for cron container: %w", r.err)
		}
		exitCode = r.code
	}
	lctx, lcancel := context.WithTimeout(context.Background(), 20*time.Second)
	output, lerr := a.docker.ContainerLogs(lctx, id, 4000, true)
	lcancel()
	if lerr != nil {
		output = "(logs could not be retrieved: " + lerr.Error() + ")"
	}
	return protocol.CronRunResult{ExitCode: exitCode, Output: output}, nil
}
