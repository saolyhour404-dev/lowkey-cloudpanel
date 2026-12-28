package agent

import (
	"os"
	"strings"
	"testing"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
)

func TestRenderHostCaddyfileAutoRoute(t *testing.T) {
	req := &protocol.ProxyApplyRequest{
		AdminEmail: "admin@example.com",
		Routes: []protocol.ProxyRoute{{
			Domain:      "bayonstudio.dev",
			Upstreams:   []string{"http://127.0.0.1:40933"},
			SSLMode:     "auto",
			Headers:     map[string]string{"X-Frame-Options": "DENY"},
			BodyLimitMB: 10,
			TimeoutSec:  30,
			BasicAuth:   &protocol.ProxyBasicAuth{Username: "user", Hash: "$2a$14$hash"},
		}},
	}
	out, err := renderHostCaddyfile(req, nil)
	if err != nil {
		t.Fatalf("renderHostCaddyfile: %v", err)
	}
	for _, want := range []string{
		"http://bayonstudio.dev {",
		"https://bayonstudio.dev {",
		`tls "admin@example.com"`,
		"reverse_proxy 127.0.0.1:40933",
		"max_size 10485760",
		`"user" "$2a$14$hash"`,
		`X-Frame-Options "DENY"`,
		"dial_timeout 30s",
		"response_header_timeout 30s",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered Caddyfile missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "reverse_proxy 127.0.0.1:40933") != 2 {
		t.Errorf("expected route in both HTTP and HTTPS site blocks:\n%s", out)
	}
}

func TestRenderHostCaddyfileSSLNoneAndCustom(t *testing.T) {
	certs := map[string]hostCertPaths{
		"custom.example.com": {Cert: "/etc/caddy/lowkey-apps-certs/x.crt", Key: "/etc/caddy/lowkey-apps-certs/x.key"},
	}
	req := &protocol.ProxyApplyRequest{
		Routes: []protocol.ProxyRoute{
			{Domain: "plain.example.com", Upstreams: []string{"http://127.0.0.1:41000"}, SSLMode: "none"},
			{Domain: "custom.example.com", Upstreams: []string{"http://127.0.0.1:41001"}, SSLMode: "custom"},
			{Domain: "redir.example.com", RedirectTo: "https://example.org", RedirectCode: 301, SSLMode: "none"},
		},
	}
	out, err := renderHostCaddyfile(req, certs)
	if err != nil {
		t.Fatalf("renderHostCaddyfile: %v", err)
	}
	if strings.Contains(out, "https://plain.example.com") {
		t.Errorf("ssl_mode none must not create an HTTPS site block:\n%s", out)
	}
	for _, want := range []string{
		"http://plain.example.com {",
		`https://custom.example.com {`,
		`tls "/etc/caddy/lowkey-apps-certs/x.crt" "/etc/caddy/lowkey-apps-certs/x.key"`,
		`redir "https://example.org{uri}" 301`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered Caddyfile missing %q:\n%s", want, out)
		}
	}
}

func TestRenderHostCaddyfileErrors(t *testing.T) {
	if _, err := renderHostCaddyfile(&protocol.ProxyApplyRequest{Routes: []protocol.ProxyRoute{{Domain: "custom.example.com", Upstreams: []string{"http://127.0.0.1:1"}, SSLMode: "custom"}}}, nil); err == nil {
		t.Error("expected error for missing custom certificate")
	}
	if _, err := renderHostCaddyfile(&protocol.ProxyApplyRequest{Routes: []protocol.ProxyRoute{{Domain: "bad domain", Upstreams: []string{"http://127.0.0.1:1"}}}}, nil); err == nil {
		t.Error("expected error for invalid domain")
	}
	if _, err := renderHostCaddyfile(&protocol.ProxyApplyRequest{Routes: []protocol.ProxyRoute{
		{Domain: "same.example.com", Upstreams: []string{"http://127.0.0.1:1"}},
		{Domain: "same.example.com", Upstreams: []string{"http://127.0.0.1:2"}},
	}}, nil); err == nil {
		t.Error("expected error for duplicate domain")
	}
}

func TestIsLowkeyPanelCaddyfile(t *testing.T) {
	panel := ":80 {\n\thandle /api/* {\n\t\treverse_proxy 127.0.0.1:8080\n\t}\n\thandle {\n\t\treverse_proxy 127.0.0.1:3000\n\t}\n}\n"
	if !isLowkeyPanelCaddyfile(panel) {
		t.Error("expected control-plane Caddyfile to be detected")
	}
	if isLowkeyPanelCaddyfile(":80 {\n\treverse_proxy 127.0.0.1:8080\n}\n") {
		t.Error("missing dashboard upstream must not be treated as the panel Caddyfile")
	}
}

func TestEnsureHostCaddyLockedAddsImport(t *testing.T) {
	dir := t.TempDir()
	caddyfile := dir + "/Caddyfile"
	importFile := dir + "/lowkey-apps.caddy"
	if err := os.WriteFile(caddyfile, []byte(":80 {\n\trespond \"panel\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &Agent{}
	changed, err := a.ensureHostCaddyLocked(caddyfile, importFile)
	if err != nil {
		t.Fatalf("ensureHostCaddyLocked: %v", err)
	}
	if !changed {
		t.Error("expected caddyfile to be changed")
	}
	if _, err := os.Stat(importFile); err != nil {
		t.Errorf("import file was not created: %v", err)
	}
	content, _ := os.ReadFile(caddyfile)
	if !caddyfileHasImport(string(content), importFile) {
		t.Errorf("import line missing from Caddyfile:\n%s", content)
	}
	changed, err = a.ensureHostCaddyLocked(caddyfile, importFile)
	if err != nil || changed {
		t.Errorf("second ensure should be a no-op, changed=%v err=%v", changed, err)
	}
}

func TestCaddyfileHasImport(t *testing.T) {
	content := ":80 {\n\treverse_proxy 127.0.0.1:3000\n}\n\nimport /etc/caddy/lowkey-apps.caddy\n"
	if !caddyfileHasImport(content, "/etc/caddy/lowkey-apps.caddy") {
		t.Error("expected import to be detected")
	}
	if caddyfileHasImport(":80 {\n}\n", "/etc/caddy/lowkey-apps.caddy") {
		t.Error("unexpected import detection without import line")
	}
	if caddyfileHasImport("# import /etc/caddy/lowkey-apps.caddy\n", "/etc/caddy/lowkey-apps.caddy") {
		t.Error("commented import must not count")
	}
}
