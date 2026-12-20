// Package config loads and validates the control-plane configuration from the
// environment. Every value has a safe default where possible.
package config

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Env               string
	HTTPAddr          string
	PublicURL         string
	DatabaseURL       string
	RedisURL          string
	InstallDir        string
	ConfigDir         string
	DataDir           string
	BuildsDir         string
	BackupDir         string
	LogDir            string
	UploadsDir        string
	MasterKey         []byte
	GatewayAddr       string
	GatewayPublicURL  string
	GatewayHost       string
	GatewayIPs        []string
	AllowedOrigins    []string
	TrustedProxies    []string
	CookieSecure      bool
	AutoMigrate       bool
	DisableGateway    bool
	UpdateManifestURL string
	MaxFileTransferMB int64
	SessionTTL        time.Duration
	SessionMaxTTL     time.Duration
	EnrollmentTTL     time.Duration
	NodeCertTTL       time.Duration
	SeedAdminEmail    string
	SeedAdminPassword string
	SeedAdminName     string
	LogLevel          string
	WorkerConcurrency int
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return def
}

func envInt(key string, def int64) int64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func envList(key string) []string {
	var out []string
	for _, p := range strings.Split(os.Getenv(key), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Load reads configuration. If createMasterKey is true, a missing master key file
// is generated and written to disk with mode 0600.
func Load(createMasterKey bool) (*Config, error) {
	c := &Config{}
	c.Env = env("LOWKEY_ENV", "development")
	c.LogLevel = env("LOWKEY_LOG_LEVEL", "info")
	c.HTTPAddr = env("LOWKEY_HTTP_ADDR", ":8080")
	c.PublicURL = strings.TrimRight(env("LOWKEY_PUBLIC_URL", "http://localhost:3000"), "/")

	defaultInstall := "/opt/lowkey"
	if c.Env != "production" {
		if _, err := os.Stat("/opt/lowkey"); err != nil || runtime.GOOS == "windows" {
			defaultInstall = ".lowkey"
		}
	}
	c.InstallDir = env("LOWKEY_INSTALL_DIR", defaultInstall)
	c.ConfigDir = env("LOWKEY_CONFIG_DIR", filepath.Join(c.InstallDir, "config"))
	c.DataDir = env("LOWKEY_DATA_DIR", filepath.Join(c.InstallDir, "data"))
	c.BuildsDir = env("LOWKEY_BUILDS_DIR", filepath.Join(c.InstallDir, "builds"))
	c.BackupDir = env("LOWKEY_BACKUP_DIR", filepath.Join(c.InstallDir, "backups"))
	c.LogDir = env("LOWKEY_LOG_DIR", filepath.Join(c.InstallDir, "logs"))
	c.UploadsDir = env("LOWKEY_UPLOADS_DIR", filepath.Join(c.DataDir, "uploads"))

	c.DatabaseURL = env("LOWKEY_DATABASE_URL", "postgres://lowkey:lowkey@127.0.0.1:5432/lowkey?sslmode=disable")
	c.RedisURL = env("LOWKEY_REDIS_URL", "redis://127.0.0.1:6379/0")

	c.GatewayAddr = env("LOWKEY_AGENT_GATEWAY_ADDR", ":8443")
	c.GatewayIPs = append([]string{"127.0.0.1", "::1"}, envList("LOWKEY_AGENT_GATEWAY_IPS")...)
	c.AllowedOrigins = envList("LOWKEY_ALLOWED_ORIGINS")
	c.TrustedProxies = envList("LOWKEY_TRUSTED_PROXIES")
	c.AutoMigrate = envBool("LOWKEY_AUTO_MIGRATE", c.Env != "production")
	c.DisableGateway = envBool("LOWKEY_DISABLE_GATEWAY", false)
	c.UpdateManifestURL = env("LOWKEY_UPDATE_MANIFEST_URL", "")
	c.MaxFileTransferMB = envInt("LOWKEY_MAX_FILE_TRANSFER_MB", 16)
	if c.MaxFileTransferMB < 1 || c.MaxFileTransferMB > 256 {
		c.MaxFileTransferMB = 16
	}
	c.SessionTTL = time.Duration(envInt("LOWKEY_SESSION_TTL_HOURS", 12)) * time.Hour
	c.SessionMaxTTL = time.Duration(envInt("LOWKEY_SESSION_MAX_HOURS", 168)) * time.Hour
	c.EnrollmentTTL = time.Duration(envInt("LOWKEY_ENROLLMENT_TTL_MINUTES", 15)) * time.Minute
	c.NodeCertTTL = time.Duration(envInt("LOWKEY_NODE_CERT_TTL_DAYS", 365)) * 24 * time.Hour
	c.SeedAdminEmail = env("LOWKEY_SEED_ADMIN_EMAIL", "")
	c.SeedAdminPassword = env("LOWKEY_SEED_ADMIN_PASSWORD", "")
	c.SeedAdminName = env("LOWKEY_SEED_ADMIN_NAME", "Administrator")
	c.WorkerConcurrency = int(envInt("LOWKEY_WORKER_CONCURRENCY", 10))

	u, err := url.Parse(c.PublicURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid LOWKEY_PUBLIC_URL %q", c.PublicURL)
	}
	host := u.Hostname()
	c.GatewayHost = env("LOWKEY_AGENT_GATEWAY_HOST", host)
	if c.GatewayPublicURL == "" {
		gwHost := c.GatewayHost
		// The gateway port is always explicit in the agent-facing URL.
		if _, port, perr := net.SplitHostPort(c.GatewayAddr); perr == nil && port != "" {
			gwHost = net.JoinHostPort(gwHost, port)
		}
		scheme := "wss"
		if env("LOWKEY_AGENT_GATEWAY_SCHEME", "wss") == "ws" {
			scheme = "ws"
		}
		c.GatewayPublicURL = env("LOWKEY_AGENT_GATEWAY_PUBLIC_URL", scheme+"://"+gwHost+"/agent/v1/connect")
	}

	// Cookie Secure: explicit override or derived from the public URL scheme.
	c.CookieSecure = envBool("LOWKEY_COOKIE_SECURE", strings.HasPrefix(c.PublicURL, "https://"))

	if err := c.loadMasterKey(createMasterKey); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) loadMasterKey(create bool) error {
	raw := strings.TrimSpace(os.Getenv("LOWKEY_ENCRYPTION_KEY"))
	keyFile := env("LOWKEY_ENCRYPTION_KEY_FILE", filepath.Join(c.ConfigDir, "master.key"))
	if raw == "" {
		if b, err := os.ReadFile(keyFile); err == nil {
			raw = strings.TrimSpace(string(b))
		}
	}
	if raw == "" {
		if !create {
			return errors.New("master key not configured: set LOWKEY_ENCRYPTION_KEY or run with key creation enabled")
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return err
		}
		raw = base64.StdEncoding.EncodeToString(key)
		if err := os.MkdirAll(filepath.Dir(keyFile), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(keyFile, []byte(raw+"\n"), 0o600); err != nil {
			return fmt.Errorf("write master key: %w", err)
		}
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		key, err = base64.RawStdEncoding.DecodeString(raw)
	}
	if err != nil || len(key) != 32 {
		return errors.New("LOWKEY_ENCRYPTION_KEY must be 32 bytes base64-encoded")
	}
	c.MasterKey = key
	return nil
}

// OriginAllowed reports whether a browser Origin header is acceptable.
func (c *Config) OriginAllowed(origin string) bool {
	if origin == "" {
		return false
	}
	origin = strings.TrimRight(origin, "/")
	if origin == c.PublicURL {
		return true
	}
	if c.Env != "production" {
		u, err := url.Parse(origin)
		if err == nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1") {
			return true
		}
	}
	for _, o := range c.AllowedOrigins {
		if strings.TrimRight(o, "/") == origin {
			return true
		}
	}
	return false
}

// IsHTTPS reports whether the public URL uses https.
func (c *Config) IsHTTPS() bool { return strings.HasPrefix(c.PublicURL, "https://") }

// PublicHost returns the hostname of the public URL.
func (c *Config) PublicHost() string {
	u, _ := url.Parse(c.PublicURL)
	if u == nil {
		return ""
	}
	return u.Hostname()
}
