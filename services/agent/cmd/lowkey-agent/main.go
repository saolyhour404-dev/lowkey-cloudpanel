// Command lowkey-agent is the L0wkey Cloudpanel worker node agent.
package main

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/agent"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/config"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/enroll"
)

var (
	version   = "0.1.0-dev"
	commit    = "dev"
	buildDate = "unknown"
)

func usage() {
	fmt.Fprintf(os.Stderr, `lowkey-agent %s — L0wkey Cloudpanel worker agent

Usage:
  lowkey-agent run    --config /etc/lowkey/agent/config.json
  lowkey-agent enroll --control-plane https://panel.example.com --enroll <one-time-code> [flags]
  lowkey-agent status --config /etc/lowkey/agent/config.json
  lowkey-agent version
`, version)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version", "--version", "-v":
		fmt.Printf("lowkey-agent %s (commit %s, built %s)\n", version, commit, buildDate)
	case "run":
		if err := cmdRun(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "enroll":
		if err := cmdEnroll(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "enrollment failed:", err)
			os.Exit(1)
		}
	case "status":
		if err := cmdStatus(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "help", "--help", "-h":
		usage()
	default:
		usage()
		os.Exit(2)
	}
}

func newLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cfgPath := fs.String("config", "/etc/lowkey/agent/config.json", "path to agent config.json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return fmt.Errorf("load config %s: %w", *cfgPath, err)
	}
	log := newLogger()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a := agent.New(cfg, version, log)
	return a.Run(ctx)
}

func cmdEnroll(args []string) error {
	fs := flag.NewFlagSet("enroll", flag.ContinueOnError)
	controlPlane := fs.String("control-plane", strings.TrimRight(os.Getenv("LOWKEY_CONTROL_PLANE"), "/"), "control plane URL (https://panel.example.com)")
	code := fs.String("enroll", os.Getenv("LOWKEY_ENROLL_CODE"), "short-lived one-time enrollment code (prefer LOWKEY_ENROLL_CODE or --enroll-file)")
	codeFile := fs.String("enroll-file", "", "file containing the enrollment code (keeps it out of process arguments)")
	configDir := fs.String("config-dir", "/etc/lowkey/agent", "directory for certificates and config.json")
	dataDir := fs.String("data-dir", "/opt/lowkey/data", "persistent data directory (volumes, databases, caddy state)")
	backupDir := fs.String("backup-dir", "/opt/lowkey/backups", "backup directory")
	buildsDir := fs.String("builds-dir", "/opt/lowkey/builds", "build workspace directory")
	agentPort := fs.Int("agent-port", 9443, "local mTLS status listener port")
	listenAddr := fs.String("listen-addr", "127.0.0.1", "local status listener bind address")
	caddyImage := fs.String("caddy-image", "caddy:2.8-alpine", "Caddy container image")
	timeout := fs.Duration("timeout", 60*time.Second, "enrollment request timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *controlPlane == "" {
		return fmt.Errorf("--control-plane is required (e.g. https://panel.example.com)")
	}
	enrollCode := strings.TrimSpace(*code)
	if *codeFile != "" {
		b, err := os.ReadFile(*codeFile)
		if err != nil {
			return fmt.Errorf("read enrollment code file: %w", err)
		}
		enrollCode = strings.TrimSpace(string(b))
	}
	if enrollCode == "" {
		return fmt.Errorf("an enrollment code is required (--enroll, --enroll-file or LOWKEY_ENROLL_CODE)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	nodeID, err := enroll.Run(ctx, enroll.Options{
		ControlPlaneURL: *controlPlane, EnrollCode: enrollCode, ConfigDir: *configDir,
		DataDir: *dataDir, BackupDir: *backupDir, BuildsDir: *buildsDir, AgentPort: *agentPort,
		ListenAddr: *listenAddr, CaddyImage: *caddyImage, AgentVersion: version,
		InsecureTLS: os.Getenv("LOWKEY_ENROLL_INSECURE") == "1",
	})
	if err != nil {
		return err
	}
	fmt.Printf("Node enrolled successfully.\n  node id: %s\n  config:  %s/config.json\n  certs:   %s/\n", nodeID, *configDir, *configDir)
	return nil
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	cfgPath := fs.String("config", "/etc/lowkey/agent/config.json", "path to agent config.json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	fmt.Printf("node_id:        %s\n", cfg.NodeID)
	fmt.Printf("gateway_url:    %s\n", cfg.GatewayURL)
	fmt.Printf("data_dir:       %s\n", cfg.DataDir)
	fmt.Printf("status_api:     https://%s:%d (mTLS)\n", cfg.ListenAddr, cfg.AgentPort)
	if b, err := os.ReadFile(cfg.CertPath("agent.crt")); err == nil {
		if block, _ := pem.Decode(b); block != nil {
			if cert, err := x509.ParseCertificate(block.Bytes); err == nil {
				fmt.Printf("certificate:    serial %x, expires %s\n", cert.SerialNumber, cert.NotAfter.Format(time.RFC3339))
			}
		}
	} else {
		fmt.Println("certificate:    not found (not enrolled?)")
	}
	return nil
}
