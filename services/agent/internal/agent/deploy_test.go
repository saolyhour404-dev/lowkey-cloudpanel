package agent

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestAllocatePublicPort(t *testing.T) {
	port, err := allocatePublicPort()
	if err != nil {
		t.Fatalf("allocatePublicPort: %v", err)
	}
	if port < 1 || port > 65535 {
		t.Fatalf("port out of range: %d", port)
	}
	// The port must be bindable on all interfaces immediately after allocation.
	ln, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		t.Fatalf("allocated port %d is not bindable: %v", port, err)
	}
	_ = ln.Close()
}

func TestAllocateLoopbackPort(t *testing.T) {
	port, err := allocateLoopbackPort()
	if err != nil {
		t.Fatalf("allocateLoopbackPort: %v", err)
	}
	if port < 1 || port > 65535 {
		t.Fatalf("port out of range: %d", port)
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("allocated loopback port %d is not bindable: %v", port, err)
	}
	_ = ln.Close()
}

func TestSingleTopLevelDir(t *testing.T) {
	root := t.TempDir()
	// Empty root -> no auto descent.
	if got := singleTopLevelDir(root); got != "" {
		t.Fatalf("empty root returned %q", got)
	}
	// Single project folder (common when zipping a folder) -> descend.
	app := filepath.Join(root, "my-app")
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Hidden metadata directories must not block detection.
	if err := os.MkdirAll(filepath.Join(root, "__MACOSX"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := singleTopLevelDir(root); got != app {
		t.Fatalf("singleTopLevelDir = %q, want %q", got, app)
	}
	// Multiple top-level entries -> no auto descent.
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := singleTopLevelDir(root); got != "" {
		t.Fatalf("root with files returned %q", got)
	}
}
