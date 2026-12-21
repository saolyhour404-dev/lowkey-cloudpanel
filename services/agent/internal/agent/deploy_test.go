package agent

import (
	"fmt"
	"net"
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
