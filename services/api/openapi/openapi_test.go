package openapi

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestEmbeddedSpecIsComplete guards against shipping a placeholder spec: the
// embedded openapi.yaml served at GET /api/v1/openapi.yaml must parse as YAML
// and contain the full route table, including the domain verification paths.
func TestEmbeddedSpecIsComplete(t *testing.T) {
	data, err := FS.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatalf("read embedded openapi.yaml: %v", err)
	}
	var doc struct {
		OpenAPI string         `yaml:"openapi"`
		Info    map[string]any `yaml:"info"`
		Paths   map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("embedded openapi.yaml is not valid YAML: %v", err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.") {
		t.Fatalf("unexpected openapi version %q", doc.OpenAPI)
	}
	if len(doc.Paths) < 100 {
		t.Fatalf("embedded openapi.yaml looks incomplete: %d paths", len(doc.Paths))
	}
	for _, p := range []string{
		"/domains/{id}/verify-dns",
		"/domains/{id}/verify-certificate",
		"/domains/{id}/apply",
		"/ssl/certificates/{id}/verify",
		"/applications/{id}",
	} {
		if _, ok := doc.Paths[p]; !ok {
			t.Errorf("embedded openapi.yaml is missing path %s", p)
		}
	}
}
