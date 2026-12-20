package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/config"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/gateway"
)

func newGatewayURLTestServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	ca, err := crypto.LoadOrCreateCA(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateCA: %v", err)
	}
	cfg := &config.Config{
		Env:              "production",
		PublicURL:        "https://panel.lowkey.cyou",
		GatewayHost:      "panel.lowkey.cyou",
		GatewayPublicURL: "wss://panel.lowkey.cyou:8443/agent/v1/connect",
		GatewayAddr:      ":8443",
		GatewayIPs:       []string{"127.0.0.1"},
		ConfigDir:        dir,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw := gateway.New(cfg, nil, ca, nil, log)
	// Simulate the gateway having started with the old domain certificate.
	if !gw.EnsureHost("panel.lowkey.cyou") {
		t.Fatal("could not seed gateway certificate")
	}
	return &Server{cfg: cfg, ca: ca, gw: gw}
}

func gatewayReq(host, proto, forwardedHost string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent/enroll", nil)
	req.Host = host
	req.Header.Set("Host", host)
	if proto != "" {
		req.Header.Set("X-Forwarded-Proto", proto)
	}
	if forwardedHost != "" {
		req.Header.Set("X-Forwarded-Host", forwardedHost)
	}
	c.Request = req
	return c
}

func TestAgentGatewayURL(t *testing.T) {
	s := newGatewayURLTestServer(t)

	// Configured host is the stale old domain, but the agent enrolled through the
	// new web domain: the returned gateway URL must use the new domain and the
	// gateway certificate must be extended to cover it.
	if got, want := s.agentGatewayURL(gatewayReq("panel.bayonstudio.dev", "https", "")), "wss://panel.bayonstudio.dev:8443/agent/v1/connect"; got != want {
		t.Errorf("agentGatewayURL(new domain) = %q, want %q", got, want)
	}
	if !s.gw.EnsureHost("panel.bayonstudio.dev") {
		t.Error("gateway certificate was not extended to cover the new domain")
	}
	// Same result on a repeat enrollment.
	if got, want := s.agentGatewayURL(gatewayReq("panel.bayonstudio.dev", "https", "")), "wss://panel.bayonstudio.dev:8443/agent/v1/connect"; got != want {
		t.Errorf("agentGatewayURL(new domain, repeat) = %q, want %q", got, want)
	}

	// X-Forwarded-Host (reverse proxy) is honoured.
	if got, want := s.agentGatewayURL(gatewayReq("127.0.0.1:8080", "https", "panel.bayonstudio.dev")), "wss://panel.bayonstudio.dev:8443/agent/v1/connect"; got != want {
		t.Errorf("agentGatewayURL(X-Forwarded-Host) = %q, want %q", got, want)
	}

	// Request arriving via the configured gateway host keeps the configured URL.
	if got := s.agentGatewayURL(gatewayReq("panel.lowkey.cyou", "https", "")); got != s.cfg.GatewayPublicURL {
		t.Errorf("agentGatewayURL(configured host) = %q, want %q", got, s.cfg.GatewayPublicURL)
	}

	// localhost, loopback and malformed hosts fall back to the configured URL.
	for _, host := range []string{"localhost:3000", "127.0.0.1:8080", "[::1]:8080", "bad host", "evil.com;id"} {
		if got := s.agentGatewayURL(gatewayReq(host, "https", "")); got != s.cfg.GatewayPublicURL {
			t.Errorf("agentGatewayURL(%q) = %q, want fallback %q", host, got, s.cfg.GatewayPublicURL)
		}
	}

	// gatewayURLForHost keeps the configured scheme and port, including ws and IPv6.
	s.cfg.GatewayPublicURL = "ws://panel.example.com:9443/agent/v1/connect"
	if got, want := s.gatewayURLForHost("new.example.com"), "ws://new.example.com:9443/agent/v1/connect"; got != want {
		t.Errorf("gatewayURLForHost = %q, want %q", got, want)
	}
	if got, want := s.gatewayURLForHost("2001:db8::1"), "ws://[2001:db8::1]:9443/agent/v1/connect"; got != want {
		t.Errorf("gatewayURLForHost(ipv6) = %q, want %q", got, want)
	}
	// Port falls back to GatewayAddr when the public URL has no explicit port.
	s.cfg.GatewayPublicURL = "wss://panel.example.com/agent/v1/connect"
	s.cfg.GatewayAddr = ":18443"
	if got, want := s.gatewayURLForHost("new.example.com"), "wss://new.example.com:18443/agent/v1/connect"; got != want {
		t.Errorf("gatewayURLForHost(no port in public URL) = %q, want %q", got, want)
	}

	// Without a gateway instance the configured URL is returned.
	s.gw = nil
	if got := s.agentGatewayURL(gatewayReq("panel.bayonstudio.dev", "https", "")); got != s.cfg.GatewayPublicURL {
		t.Errorf("agentGatewayURL(nil gateway) = %q, want %q", got, s.cfg.GatewayPublicURL)
	}
}
