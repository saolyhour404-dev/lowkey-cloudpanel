package server

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/config"
)

func TestPublicBaseURL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := &Server{cfg: &config.Config{Env: "production", PublicURL: "https://panel.lowkey.cyou"}}

	cases := []struct {
		name    string
		host    string
		headers map[string]string
		tls     bool
		want    string
	}{
		{
			name:    "web domain auto-detected from Host + X-Forwarded-Proto behind Caddy",
			host:    "panel.bayonstudio.dev",
			headers: map[string]string{"X-Forwarded-Proto": "https"},
			want:    "https://panel.bayonstudio.dev",
		},
		{
			name:    "X-Forwarded-Host wins over Host and takes the first proxy value",
			host:    "127.0.0.1:8080",
			headers: map[string]string{"X-Forwarded-Host": "panel.example.org, internal.proxy", "X-Forwarded-Proto": "https, http"},
			want:    "https://panel.example.org",
		},
		{
			name:    "http scheme is preserved",
			host:    "203.0.113.7",
			headers: map[string]string{"X-Forwarded-Proto": "http"},
			want:    "http://203.0.113.7",
		},
		{
			name: "direct plain HTTP request uses request host",
			host: "127.0.0.1:8080",
			want: "http://127.0.0.1:8080",
		},
		{
			name: "direct TLS request defaults to https",
			host: "panel.example.net:8443",
			tls:  true,
			want: "https://panel.example.net:8443",
		},
		{
			name: "IPv6 literal host",
			host: "[2001:db8::1]:8080",
			want: "http://[2001:db8::1]:8080",
		},
		{
			name:    "missing Host falls back to configured public URL",
			host:    "",
			headers: map[string]string{"X-Forwarded-Proto": "https"},
			want:    "https://panel.lowkey.cyou",
		},
		{
			name:    "invalid scheme falls back",
			host:    "panel.bayonstudio.dev",
			headers: map[string]string{"X-Forwarded-Proto": "javascript"},
			want:    "https://panel.lowkey.cyou",
		},
		{
			name: "host with shell metacharacters is rejected",
			host: "evil.com; rm -rf /",
			want: "https://panel.lowkey.cyou",
		},
		{
			name: "host with path or userinfo is rejected",
			host: "evil.com/steal",
			want: "https://panel.lowkey.cyou",
		},
		{
			name: "command substitution in host is rejected",
			host: "$(curl evil.sh)",
			want: "https://panel.lowkey.cyou",
		},
		{
			name: "backticks in host are rejected",
			host: "panel.`id`.example.com",
			want: "https://panel.lowkey.cyou",
		},
		{
			name: "underscore in host is rejected",
			host: "panel_bad.example.com",
			want: "https://panel.lowkey.cyou",
		},
		{
			name: "overlong host is rejected",
			host: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.example.com",
			want: "https://panel.lowkey.cyou",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			req := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
			req.Host = tc.host
			req.Header.Set("Host", tc.host)
			if tc.tls {
				req.TLS = &tls.ConnectionState{}
			}
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			c.Request = req
			if got := s.publicBaseURL(c); got != tc.want {
				t.Errorf("publicBaseURL() = %q, want %q", got, tc.want)
			}
		})
	}

	// A nil context safely falls back to the configured URL.
	if got := s.publicBaseURL(nil); got != "https://panel.lowkey.cyou" {
		t.Errorf("publicBaseURL(nil) = %q", got)
	}
}
