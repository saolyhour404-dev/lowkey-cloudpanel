// Package config holds the worker agent's on-disk configuration.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Config is stored at /etc/lowkey/agent/config.json (mode 0600).
type Config struct {
	NodeID           string `json:"node_id"`
	GatewayURL       string `json:"gateway_url"`
	ControlPlaneURL  string `json:"control_plane_url,omitempty"`
	AgentPort        int    `json:"agent_port"`
	ListenAddr       string `json:"listen_addr"`
	DataDir          string `json:"data_dir"`
	BackupDir        string `json:"backup_dir"`
	BuildsDir        string `json:"builds_dir"`
	CertDir          string `json:"cert_dir"`
	DockerSocket     string `json:"docker_socket,omitempty"`
	CaddyImage       string `json:"caddy_image,omitempty"`
	MetricsInterval  int    `json:"metrics_interval_seconds,omitempty"`
	DeployScriptUser string `json:"deploy_user,omitempty"`
	HostCaddyfile    string `json:"host_caddyfile,omitempty"`
	HostCaddyImport  string `json:"host_caddy_import,omitempty"`
}

// Defaults fills unset fields with safe defaults.
func (c *Config) Defaults() {
	if c.AgentPort == 0 {
		c.AgentPort = 9443
	}
	if c.ListenAddr == "" {
		c.ListenAddr = "127.0.0.1"
	}
	if c.DataDir == "" {
		c.DataDir = "/opt/lowkey/data"
	}
	if c.BackupDir == "" {
		c.BackupDir = "/opt/lowkey/backups"
	}
	if c.BuildsDir == "" {
		c.BuildsDir = "/opt/lowkey/builds"
	}
	if c.CertDir == "" {
		c.CertDir = "/etc/lowkey/agent"
	}
	if c.DockerSocket == "" {
		c.DockerSocket = "/var/run/docker.sock"
	}
	if c.CaddyImage == "" {
		c.CaddyImage = "caddy:2.8-alpine"
	}
	if c.MetricsInterval == 0 {
		c.MetricsInterval = 10
	}
	if c.DeployScriptUser == "" {
		c.DeployScriptUser = "lowkey"
	}
}

func (c *Config) CertPath(name string) string { return filepath.Join(c.CertDir, name) }

func (c *Config) MetricsIntervalDuration() time.Duration {
	if c.MetricsInterval < 3 {
		return 10 * time.Second
	}
	return time.Duration(c.MetricsInterval) * time.Second
}

// Load reads config.json.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	c.Defaults()
	if c.NodeID == "" || c.GatewayURL == "" {
		return nil, errors.New("agent config is incomplete (node_id / gateway_url missing)")
	}
	return &c, nil
}

// Save writes config.json atomically with mode 0600.
func Save(path string, c *Config) error {
	c.Defaults()
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
