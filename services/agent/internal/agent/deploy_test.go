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

func TestSetEnvValueOverridesPORT(t *testing.T) {
	env := []string{"HOST=0.0.0.0", "PORT=44831", "NODE_ENV=production"}
	got := setEnvValue(env, "PORT", "3000")
	want := []string{"HOST=0.0.0.0", "NODE_ENV=production", "PORT=3000"}
	if len(got) != len(want) {
		t.Fatalf("setEnvValue = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("setEnvValue[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	// Appending when the key is absent.
	if got := setEnvValue(nil, "PORT", "8080"); len(got) != 1 || got[0] != "PORT=8080" {
		t.Errorf("setEnvValue(nil) = %v, want [PORT=8080]", got)
	}
}

func TestChoosePublicPortKeepsStablePort(t *testing.T) {
	// The application's previous public port is reused when it is still free,
	// so the default access URL survives restarts and redeploys.
	got, err := choosePublicPort(34567, func(p int) bool { return p == 34567 }, func() (int, error) { return 40000, nil })
	if err != nil || got != 34567 {
		t.Fatalf("choosePublicPort with free wanted port = %d, %v; want 34567", got, err)
	}
	// When the old port is taken, a fresh port is allocated.
	got, err = choosePublicPort(34567, func(int) bool { return false }, func() (int, error) { return 40001, nil })
	if err != nil || got != 40001 {
		t.Fatalf("choosePublicPort with busy wanted port = %d, %v; want 40001", got, err)
	}
	// Out-of-range values are ignored and never probed.
	for _, invalid := range []int{0, -1, 70000} {
		called := false
		got, err = choosePublicPort(invalid, func(int) bool { called = true; return true }, func() (int, error) { return 40002, nil })
		if err != nil || got != 40002 || called {
			t.Errorf("choosePublicPort(%d) = %d, %v (probed=%v); want fresh 40002 from allocator", invalid, got, err, called)
		}
	}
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
