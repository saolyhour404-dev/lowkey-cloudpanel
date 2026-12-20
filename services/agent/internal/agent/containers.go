package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/dockerapi"
)

type terminalHandle struct {
	sess   *dockerapi.ExecSession
	execID string
}

func (a *Agent) sendStreamData(streamID string, data []byte) {
	if len(data) == 0 {
		return
	}
	_ = a.gw.SendEvent(protocol.EventStreamData, protocol.StreamData{StreamID: streamID, Data: base64.StdEncoding.EncodeToString(data)})
}

func (a *Agent) sendStreamEnd(streamID, errMsg string) {
	_ = a.gw.SendEvent(protocol.EventStreamEnd, protocol.StreamEnd{StreamID: streamID, Error: errMsg})
}

func (a *Agent) rpcContainerList(ctx context.Context) (any, error) {
	list, err := a.docker.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.ContainerInfo, 0, len(list))
	for _, c := range list {
		ci := protocol.ContainerInfo{
			ID: c.ID, Name: c.Name(), Image: c.Image, State: c.State, Status: c.Status, Created: c.Created, Labels: c.Labels,
			Kind: firstNonEmpty(c.Labels["lowkey.kind"], "other"),
		}
		for _, p := range c.Ports {
			ci.Ports = append(ci.Ports, protocol.PortBinding{HostIP: p.IP, HostPort: p.PublicPort, ContainerPort: p.PrivatePort, Protocol: p.Type})
		}
		out = append(out, ci)
	}
	return out, nil
}

func (a *Agent) rpcContainerInspect(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		Container string `json:"container"`
	}
	if err := json.Unmarshal(params, &req); err != nil || req.Container == "" {
		return nil, errors.New("container is required")
	}
	j, err := a.docker.InspectContainer(ctx, req.Container)
	if err != nil {
		return nil, err
	}
	health := ""
	if j.State.Health != nil {
		health = j.State.Health.Status
	}
	return map[string]any{
		"id": j.ID, "name": strings.TrimPrefix(j.Name, "/"), "image": j.Config.Image, "state": j.State.Status, "running": j.State.Running,
		"started_at": j.State.StartedAt, "exit_code": j.State.ExitCode, "restart_count": j.RestartCount, "health": health,
		"ports": j.NetworkSettings.Ports, "labels": j.Config.Labels, "memory_limit": j.HostConfig.Memory, "nano_cpus": j.HostConfig.NanoCpus,
	}, nil
}

func (a *Agent) rpcContainerAction(ctx context.Context, params json.RawMessage) (any, error) {
	var req protocol.ContainerActionRequest
	if err := json.Unmarshal(params, &req); err != nil || req.Container == "" {
		return nil, errors.New("container and action are required")
	}
	if req.Container == caddyContainerName {
		return nil, errors.New("the lowkey-caddy reverse proxy container is managed by the platform")
	}
	ref := req.Container
	switch req.Action {
	case "start":
		return map[string]any{"ok": true}, a.docker.StartContainer(ctx, ref)
	case "stop":
		return map[string]any{"ok": true}, a.docker.StopContainer(ctx, ref, 20)
	case "restart":
		return map[string]any{"ok": true}, a.docker.RestartContainer(ctx, ref, 15)
	case "kill":
		return map[string]any{"ok": true}, a.docker.KillContainer(ctx, ref)
	case "remove":
		return map[string]any{"ok": true}, a.docker.RemoveContainer(ctx, ref, req.Force, false)
	default:
		return nil, fmt.Errorf("unsupported container action %q", req.Action)
	}
}

func (a *Agent) rpcContainerStats(ctx context.Context, params json.RawMessage) (any, error) {
	var req protocol.ContainerStatsRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, errors.New("invalid stats request")
	}
	if len(req.Containers) > 100 {
		return nil, errors.New("too many containers")
	}
	out := make([]protocol.ContainerStat, 0, len(req.Containers))
	for _, ref := range req.Containers {
		st, err := a.docker.StatsOnce(ctx, ref)
		if err != nil {
			out = append(out, protocol.ContainerStat{Container: ref, State: "missing"})
			continue
		}
		out = append(out, protocol.ContainerStat{
			Container: st.Container, CPUPercent: st.CPUPercent, MemUsedMB: st.MemUsedMB, MemLimitMB: st.MemLimitMB, MemPercent: st.MemPercent,
			NetRxBytes: st.NetRxBytes, NetTxBytes: st.NetTxBytes, Restarts: st.Restarts, State: st.State, Health: st.Health, UptimeSeconds: st.UptimeSeconds,
		})
	}
	return out, nil
}

func (a *Agent) rpcContainerLogs(ctx context.Context, params json.RawMessage) (any, error) {
	var req protocol.ContainerLogsRequest
	if err := json.Unmarshal(params, &req); err != nil || req.Container == "" {
		return nil, errors.New("container is required")
	}
	if req.Tail <= 0 || req.Tail > 5000 {
		req.Tail = 200
	}
	lines, err := a.docker.ContainerLogs(ctx, req.Container, req.Tail, req.Timestamps)
	if err != nil {
		return nil, err
	}
	return protocol.ContainerLogsResponse{Container: req.Container, Lines: lines}, nil
}

func (a *Agent) rpcLogsSubscribe(raw json.RawMessage) (any, error) {
	var req struct {
		StreamID   string   `json:"stream_id"`
		Containers []string `json:"containers"`
		Tail       int      `json:"tail"`
		Timestamps bool     `json:"timestamps"`
	}
	if err := json.Unmarshal(raw, &req); err != nil || req.StreamID == "" || len(req.Containers) == 0 {
		return nil, errors.New("stream_id and containers are required")
	}
	if len(req.Containers) > 20 {
		return nil, errors.New("too many containers in one log stream")
	}
	if req.Tail <= 0 || req.Tail > 5000 {
		req.Tail = 200
	}
	ctx, cancel := a.registerStream(req.StreamID)
	multi := len(req.Containers) > 1
	go func() {
		defer cancel()
		var wg sync.WaitGroup
		for _, name := range req.Containers {
			wg.Add(1)
			go func(name string) {
				defer wg.Done()
				rc, err := a.docker.LogStreamFollow(ctx, name, req.Tail, req.Timestamps)
				if err != nil {
					a.sendStreamData(req.StreamID, []byte(fmt.Sprintf("[%s] log stream error: %v\n", name, err)))
					return
				}
				done := make(chan struct{})
				go func() {
					select {
					case <-ctx.Done():
						_ = rc.Close()
					case <-done:
					}
				}()
				prefix := ""
				if multi {
					prefix = name + " | "
				}
				emit := func(b []byte) {
					if prefix != "" {
						b = append([]byte(prefix), b...)
					}
					a.sendStreamData(req.StreamID, b)
				}
				_ = dockerapi.Demux(nil, rc, emit, emit)
				close(done)
				_ = rc.Close()
			}(name)
		}
		wg.Wait()
		a.sendStreamEnd(req.StreamID, "")
	}()
	return map[string]any{"ok": true, "stream_id": req.StreamID}, nil
}

func (a *Agent) rpcTerminalOpen(raw json.RawMessage) (any, error) {
	var req struct {
		StreamID  string   `json:"stream_id"`
		Container string   `json:"container"`
		Cmd       []string `json:"cmd"`
		Cols      int      `json:"cols"`
		Rows      int      `json:"rows"`
	}
	if err := json.Unmarshal(raw, &req); err != nil || req.StreamID == "" || req.Container == "" {
		return nil, errors.New("stream_id and container are required")
	}
	if req.Cols <= 0 || req.Cols > 500 {
		req.Cols = 100
	}
	if req.Rows <= 0 || req.Rows > 300 {
		req.Rows = 30
	}
	cmds := [][]string{req.Cmd}
	if len(req.Cmd) == 0 {
		cmds = [][]string{{"/bin/sh"}, {"/bin/bash"}, {"sh"}}
	}
	ctx, cancel := a.registerStream(req.StreamID)
	var execID string
	var sess *dockerapi.ExecSession
	var lastErr error
	for _, cmd := range cmds {
		id, err := a.docker.ExecCreate(ctx, req.Container, cmd, []string{"TERM=xterm-256color"}, "", true, true, "")
		if err != nil {
			lastErr = err
			continue
		}
		s, err := a.docker.ExecStartHijack(ctx, id, true)
		if err != nil {
			lastErr = err
			continue
		}
		execID, sess, lastErr = id, s, nil
		break
	}
	if sess == nil {
		cancel()
		return nil, fmt.Errorf("could not start a shell in the container: %v", lastErr)
	}
	_ = a.docker.ExecResize(ctx, execID, req.Cols, req.Rows)
	a.termMu.Lock()
	if a.terminals == nil {
		a.terminals = map[string]*terminalHandle{}
	}
	a.terminals[req.StreamID] = &terminalHandle{sess: sess, execID: execID}
	a.termMu.Unlock()

	go func() {
		defer func() {
			cancel()
			_ = sess.Close()
			a.termMu.Lock()
			delete(a.terminals, req.StreamID)
			a.termMu.Unlock()
		}()
		buf := make([]byte, 32*1024)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				a.sendStreamData(req.StreamID, buf[:n])
			}
			if err != nil {
				break
			}
		}
		// Reap the exec exit code.
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer waitCancel()
		_, code, _ := a.docker.ExecInspect(waitCtx, execID)
		msg := ""
		if code != 0 {
			msg = fmt.Sprintf("session ended (exit code %d)", code)
		}
		a.sendStreamEnd(req.StreamID, msg)
	}()
	return map[string]any{"ok": true, "stream_id": req.StreamID}, nil
}

func (a *Agent) handleTerminalInput(in *protocol.TerminalInput) {
	a.termMu.Lock()
	h := a.terminals[in.StreamID]
	a.termMu.Unlock()
	if h == nil {
		return
	}
	switch in.Type {
	case "input":
		data, err := base64.StdEncoding.DecodeString(in.Data)
		if err != nil || len(data) > 1<<20 {
			return
		}
		_, _ = h.sess.Write(data)
	case "resize":
		if in.Cols >= 10 && in.Cols <= 500 && in.Rows >= 2 && in.Rows <= 300 {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = a.docker.ExecResize(ctx, h.execID, in.Cols, in.Rows)
			cancel()
		}
	case "close":
		a.cancelStream(in.StreamID)
		_ = h.sess.Close()
	}
}

func (a *Agent) rpcImagePull(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.ImagePullRequest
	if err := json.Unmarshal(raw, &req); err != nil || strings.TrimSpace(req.Image) == "" {
		return nil, errors.New("image is required")
	}
	if len(req.Image) > 300 {
		return nil, errors.New("image reference is too long")
	}
	var auth *dockerapi.RegistryAuth
	if req.Registry != nil {
		auth = &dockerapi.RegistryAuth{Username: req.Registry.Username, Password: req.Registry.Password, ServerAddress: req.Registry.Server}
	}
	if err := a.docker.PullImage(ctx, req.Image, auth, nil); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}
