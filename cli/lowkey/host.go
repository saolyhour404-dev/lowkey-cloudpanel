package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func installDir() string {
	if v := os.Getenv("LOWKEY_INSTALL_DIR"); v != "" {
		return v
	}
	return "/opt/lowkey"
}

func requireHost() error {
	if runtime.GOOS != "linux" {
		return errors.New("this command is only available on the control plane host (Linux)")
	}
	if _, err := os.Stat(installDir()); err != nil {
		return fmt.Errorf("L0wkey installation not found at %s", installDir())
	}
	return nil
}

func requireRoot() error {
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		return errors.New("this command needs root privileges: run it with sudo")
	}
	return nil
}

type releaseManifest struct {
	Version    string `json:"version"`
	Channel    string `json:"channel"`
	ReleasedAt string `json:"released_at"`
	Commit     string `json:"commit"`
}

func readCurrentManifest() *releaseManifest {
	cur := filepath.Join(installDir(), "current")
	for _, p := range []string{filepath.Join(cur, "manifest.json"), filepath.Join(cur, "release.json")} {
		if b, err := os.ReadFile(p); err == nil {
			var m releaseManifest
			if json.Unmarshal(b, &m) == nil && m.Version != "" {
				return &m
			}
		}
	}
	if target, err := os.Readlink(cur); err == nil {
		base := filepath.Base(target)
		if base != "" {
			return &releaseManifest{Version: base}
		}
	}
	return nil
}

func installedVersion() string {
	if m := readCurrentManifest(); m != nil {
		return m.Version
	}
	return ""
}

// runHostScript executes a maintenance script bundled with the installation.
func runHostScript(name string, args ...string) error {
	candidates := []string{
		filepath.Join(installDir(), "bin", name),
		filepath.Join(installDir(), "current", "installer", name),
		filepath.Join(installDir(), "releases", "scripts", name),
	}
	var script string
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			script = c
			break
		}
	}
	if script == "" {
		return fmt.Errorf("maintenance script %s was not found in %s/bin (re-run the installer to restore it)", name, installDir())
	}
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "LOWKEY_INSTALL_DIR="+installDir())
	return cmd.Run()
}

func cmdStatus() *cobra.Command {
	var hostFlag bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the local platform status (release, services, health)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireHost(); err != nil {
				return err
			}
			fmt.Printf("Install directory: %s\n", installDir())
			if m := readCurrentManifest(); m != nil {
				fmt.Printf("Release:           %s (channel %s", m.Version, firstNonEmptyStr(m.Channel, "stable"))
				if m.ReleasedAt != "" {
					fmt.Printf(", released %s", m.ReleasedAt)
				}
				fmt.Println(")")
			} else {
				fmt.Println("Release:           unknown")
			}
			if runtime.GOOS == "linux" {
				fmt.Println("Services:")
				for _, svc := range []string{"lowkey-api", "lowkey-web", "caddy", "postgresql", "redis-server"} {
					out, _ := exec.Command("systemctl", "is-active", svc).Output()
					state := strings.TrimSpace(string(out))
					if state == "" {
						state = "not-found"
					}
					fmt.Printf("  %-16s %s\n", svc+":", state)
				}
			}
			// Local health endpoint (bypasses proxies).
			client := &http.Client{Timeout: 4 * time.Second}
			resp, err := client.Get("http://127.0.0.1:8080/api/v1/healthz")
			if err != nil {
				fmt.Println("Health:            unreachable via http://127.0.0.1:8080 (is lowkey-api running?)")
			} else {
				defer func() { _ = resp.Body.Close() }()
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				fmt.Printf("Health:            HTTP %d %s\n", resp.StatusCode, strings.TrimSpace(string(body)))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&hostFlag, "host", false, "accepted for compatibility (status always targets the local host)")
	return cmd
}

func cmdUpdate() *cobra.Command {
	var checkOnly bool
	var channel string
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update the platform to the latest signed release",
		Long:  "Downloads the signed release manifest, verifies checksums, backs up the database, applies migrations, switches releases atomically and runs health checks. Use --check to only report the available version.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireHost(); err != nil {
				return err
			}
			if !checkOnly {
				if err := requireRoot(); err != nil {
					return err
				}
			}
			scriptArgs := []string{}
			if checkOnly {
				scriptArgs = append(scriptArgs, "--check")
			}
			if channel != "" {
				scriptArgs = append(scriptArgs, "--channel", channel)
			}
			return runHostScript("update.sh", scriptArgs...)
		},
	}
	cmd.Flags().BoolVar(&checkOnly, "check", false, "only check whether a newer release is available")
	cmd.Flags().StringVar(&channel, "channel", "", "release channel: stable or beta")
	return cmd
}

func cmdRollback() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rollback",
		Short: "Switch back to the previously installed release",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireHost(); err != nil {
				return err
			}
			if err := requireRoot(); err != nil {
				return err
			}
			if !yes {
				if !confirm("Roll back to the previous release?") {
					return errors.New("rollback cancelled")
				}
			}
			return runHostScript("update.sh", "--rollback")
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	return cmd
}

func cmdRepair() *cobra.Command {
	return &cobra.Command{
		Use:   "repair",
		Short: "Re-verify and repair services, permissions, configuration links and health",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireHost(); err != nil {
				return err
			}
			if err := requireRoot(); err != nil {
				return err
			}
			return runHostScript("repair.sh")
		},
	}
}

func cmdLogs() *cobra.Command {
	var follow bool
	var lines int
	var service string
	cmd := &cobra.Command{
		Use:   "logs [api|web|caddy|update]",
		Short: "Show control plane logs (journalctl)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireHost(); err != nil {
				return err
			}
			svc := service
			if len(args) > 0 {
				svc = args[0]
			}
			if svc == "" {
				svc = "api"
			}
			switch svc {
			case "update":
				path := filepath.Join(installDir(), "logs", "update.log")
				data, err := os.ReadFile(path)
				if err != nil {
					return fmt.Errorf("read %s: %w", path, err)
				}
				fmt.Print(string(data))
				return nil
			case "api", "web", "caddy":
				unit := "lowkey-" + svc
				if svc == "caddy" {
					unit = "caddy"
				}
				cmdArgs := []string{"-u", unit, "-n", fmt.Sprint(lines), "--no-pager"}
				if follow {
					cmdArgs = append(cmdArgs, "-f")
				}
				c := exec.Command("journalctl", cmdArgs...)
				c.Stdout, c.Stderr, c.Stdin = os.Stdout, os.Stderr, os.Stdin
				return c.Run()
			default:
				return fmt.Errorf("unknown log target %q (choose api, web, caddy or update)", svc)
			}
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "follow log output")
	cmd.Flags().IntVarP(&lines, "lines", "n", 100, "number of lines to show")
	cmd.Flags().StringVar(&service, "service", "", "log target: api, web, caddy or update")
	return cmd
}

func cmdBackup() *cobra.Command {
	var to string
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "Create a verified platform backup (PostgreSQL + configuration)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireHost(); err != nil {
				return err
			}
			if err := requireRoot(); err != nil {
				return err
			}
			scriptArgs := []string{}
			if to != "" {
				scriptArgs = append(scriptArgs, "--to", to)
			}
			return runHostScript("backup.sh", scriptArgs...)
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "optional S3 destination: s3://bucket/prefix")
	return cmd
}

func cmdRestore() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "restore <archive.tar.gz>",
		Short: "Restore a platform backup (stops services, restores PostgreSQL and configuration)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireHost(); err != nil {
				return err
			}
			if err := requireRoot(); err != nil {
				return err
			}
			archive := args[0]
			if _, err := os.Stat(archive); err != nil {
				return fmt.Errorf("backup archive not found: %s", archive)
			}
			if !yes {
				if !confirm("Restore " + archive + "? This replaces the current database and configuration.") {
					return errors.New("restore cancelled")
				}
			}
			return runHostScript("restore.sh", archive, "--yes")
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	return cmd
}

func cmdUninstall() *cobra.Command {
	var yes, purge bool
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove the platform services and application files (keeps data unless --purge)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireHost(); err != nil {
				return err
			}
			if err := requireRoot(); err != nil {
				return err
			}
			scriptArgs := []string{}
			if yes {
				scriptArgs = append(scriptArgs, "--yes")
			}
			if purge {
				scriptArgs = append(scriptArgs, "--purge")
			}
			return runHostScript("uninstall.sh", scriptArgs...)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	cmd.Flags().BoolVar(&purge, "purge", false, "also delete configuration, data, backups and the platform database")
	return cmd
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
