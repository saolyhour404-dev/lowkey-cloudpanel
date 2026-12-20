package config

import "testing"

func TestOriginAllowed(t *testing.T) {
	prod := &Config{Env: "production", PublicURL: "https://panel.example.com", AllowedOrigins: []string{"https://alt.example.com"}}
	cases := []struct {
		origin string
		want   bool
	}{
		{"https://panel.example.com", true},
		{"https://panel.example.com/", true},
		{"https://alt.example.com", true},
		{"http://panel.example.com", false},
		{"https://evil.example.com", false},
		{"https://panel.example.com.evil.com", false},
		{"http://localhost:3000", false},
		{"http://127.0.0.1:3000", false},
		{"", false},
		{"null", false},
	}
	for _, tc := range cases {
		if got := prod.OriginAllowed(tc.origin); got != tc.want {
			t.Errorf("production OriginAllowed(%q) = %v, want %v", tc.origin, got, tc.want)
		}
	}

	dev := &Config{Env: "development", PublicURL: "http://localhost:3000"}
	if !dev.OriginAllowed("http://localhost:3000") {
		t.Error("development should allow its public URL")
	}
	if !dev.OriginAllowed("http://localhost:3001") || !dev.OriginAllowed("http://127.0.0.1:4173") {
		t.Error("development should allow localhost/127.0.0.1 origins for the dev server and tooling")
	}
	if dev.OriginAllowed("https://evil.example.com") || dev.OriginAllowed("") {
		t.Error("development must not allow arbitrary external origins")
	}
}

func TestIsHTTPSAndPublicHost(t *testing.T) {
	c := &Config{PublicURL: "https://panel.example.com"}
	if !c.IsHTTPS() {
		t.Error("https URL should report IsHTTPS")
	}
	if c.PublicHost() != "panel.example.com" {
		t.Errorf("PublicHost = %q", c.PublicHost())
	}
	c.PublicURL = "http://203.0.113.10:8080"
	if c.IsHTTPS() {
		t.Error("http URL must not report IsHTTPS")
	}
	if c.PublicHost() != "203.0.113.10" {
		t.Errorf("PublicHost = %q", c.PublicHost())
	}
}
