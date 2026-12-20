//go:build linux

package dockerapi

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

// TestExecHijackIntegration verifies the exec hijack + demux path against a real
// Docker daemon. It is skipped automatically when no Docker socket is available.
func TestExecHijackIntegration(t *testing.T) {
	if _, err := os.Stat("/var/run/docker.sock"); err != nil {
		t.Skip("docker socket not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c := New("/var/run/docker.sock")
	if err := c.Ping(ctx); err != nil {
		t.Skipf("docker daemon not reachable: %v", err)
	}
	image := "node:24-bookworm-slim"
	if !c.ImageExists(ctx, image) {
		image = "redis:7-bookworm"
	}
	if !c.ImageExists(ctx, image) {
		t.Skip("no suitable local test image available")
	}
	name := "lk-dockerapi-test"
	_ = c.RemoveContainer(ctx, name, true, false)
	id, err := c.CreateContainer(ctx, name, ContainerConfig{
		Image:      image,
		Cmd:        []string{"sleep", "120"},
		HostConfig: HostConfig{RestartPolicy: RestartPolicy{Name: "no"}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	defer func() { _ = c.RemoveContainer(context.Background(), id, true, false) }()
	if err := c.StartContainer(ctx, id); err != nil {
		t.Fatalf("start: %v", err)
	}
	time.Sleep(500 * time.Millisecond)

	execID, err := c.ExecCreate(ctx, id, []string{"sh", "-c", "echo hello-out; echo hello-err >&2; exit 3"}, nil, "", false, false, "")
	if err != nil {
		t.Fatalf("exec create: %v", err)
	}
	t.Logf("exec id: %s", execID)
	sess, err := c.ExecStartHijack(ctx, execID, false)
	if err != nil {
		t.Fatalf("exec start hijack: %v", err)
	}
	var out, errOut []byte
	_ = sess.Conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	done := make(chan error, 1)
	go func() {
		done <- Demux(nil, sess.R, func(b []byte) { errOut = append(errOut, b...) }, func(b []byte) { out = append(out, b...) })
	}()
	select {
	case derr := <-done:
		t.Logf("demux finished: %v", derr)
	case <-time.After(8 * time.Second):
		// Try reading raw bytes to see what is on the wire.
		raw := make([]byte, 64)
		_ = sess.Conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, rerr := sess.R.Read(raw)
		t.Fatalf("demux blocked; raw read n=%d err=%v data=%q", n, rerr, raw[:n])
	}
	_ = sess.Close()
	running, code, ierr := c.ExecInspect(ctx, execID)
	t.Logf("stdout=%q stderr=%q running=%v exit=%d inspectErr=%v", out, errOut, running, code, ierr)
	if !errors.Is(io.EOF, io.EOF) { // keep io import
		t.Fatal("unreachable")
	}
	if string(out) != "hello-out\n" || code != 3 {
		t.Fatalf("unexpected exec result: stdout=%q code=%d", out, code)
	}
}
