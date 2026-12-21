package dockerapi

import (
	"encoding/json"
	"testing"
)

func TestContainerJSONPortHelpers(t *testing.T) {
	raw := `{
		"NetworkSettings": {
			"Ports": {
				"3000/tcp": [
					{"HostIp": "127.0.0.1", "HostPort": "40123"},
					{"HostIp": "0.0.0.0", "HostPort": "51234"}
				],
				"4000/tcp": [
					{"HostIp": "::", "HostPort": "52000"}
				]
			}
		}
	}`
	var info ContainerJSON
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		t.Fatalf("unmarshal container json: %v", err)
	}
	if got := info.HostPort(3000); got != 40123 {
		t.Errorf("HostPort(3000) = %d, want 40123", got)
	}
	if got := info.PublicHostPort(3000); got != 51234 {
		t.Errorf("PublicHostPort(3000) = %d, want 51234", got)
	}
	if got := info.PublicHostPort(4000); got != 52000 {
		t.Errorf("PublicHostPort(4000) = %d, want 52000", got)
	}
	if got := info.HostPort(3999); got != 0 {
		t.Errorf("HostPort(3999) = %d, want 0", got)
	}
}
