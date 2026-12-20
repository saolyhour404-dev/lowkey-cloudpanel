// Command lowkey-api is the L0wkey Cloudpanel control plane server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/config"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/gateway"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/orchestrator"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/queue"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/realtime"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/server"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/version"
)

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "version", "--version", "-v":
		fmt.Printf("lowkey-api %s (commit %s, built %s, channel %s)\n", version.Version, version.Commit, version.BuildDate, version.Channel)
		return
	case "migrate":
		if err := runMigrate(context.Background(), true); err != nil {
			fmt.Fprintln(os.Stderr, "migration failed:", err)
			os.Exit(1)
		}
		return
	case "serve":
		if err := runServe(); err != nil {
			fmt.Fprintln(os.Stderr, "fatal:", err)
			os.Exit(1)
		}
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\nusage: lowkey-api [serve|migrate|version]\n", cmd)
		os.Exit(2)
	}
}

func newLogger(cfg *config.Config) *slog.Logger {
	level := slog.LevelInfo
	switch strings.ToLower(cfg.LogLevel) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	if cfg.Env == "production" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

func runMigrate(ctx context.Context, createKey bool) error {
	cfg, err := config.Load(createKey)
	if err != nil {
		return err
	}
	applied, err := store.Migrate(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	if len(applied) == 0 {
		fmt.Println("database schema is up to date")
	} else {
		fmt.Println("applied migrations:", strings.Join(applied, ", "))
	}
	return nil
}

func runServe() error {
	cfg, err := config.Load(true)
	if err != nil {
		return err
	}
	log := newLogger(cfg)
	log.Info("starting lowkey-api", "version", version.Version, "env", cfg.Env, "public_url", cfg.PublicURL)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.AutoMigrate {
		applied, merr := store.Migrate(ctx, cfg.DatabaseURL)
		if merr != nil {
			return fmt.Errorf("migrate database: %w", merr)
		}
		if len(applied) > 0 {
			log.Info("applied database migrations", "versions", applied)
		}
	}

	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()

	box, err := crypto.NewBox(cfg.MasterKey)
	if err != nil {
		return err
	}
	ca, err := crypto.LoadOrCreateCA(cfg.ConfigDir)
	if err != nil {
		return fmt.Errorf("load internal CA: %w", err)
	}

	redisOpts, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("parse LOWKEY_REDIS_URL: %w", err)
	}
	rdb := redis.NewClient(redisOpts)
	defer func() { _ = rdb.Close() }()
	pingCtx, cancelPing := context.WithTimeout(ctx, 5*time.Second)
	err = rdb.Ping(pingCtx).Err()
	cancelPing()
	if err != nil {
		return fmt.Errorf("connect to redis: %w", err)
	}

	qm, err := queue.New(cfg.RedisURL, cfg.WorkerConcurrency, log)
	if err != nil {
		return err
	}

	hub := realtime.NewHub(rdb, log, cfg.OriginAllowed)
	gw := gateway.New(cfg, st, ca, hub, log)
	o := orchestrator.New(cfg, st, box, ca, gw, hub, qm, log)
	gw.SetHandlers(o.OnAgentConnect, o.OnAgentDisconnect, o.OnAgentEvent, o.RotateNodeCert)
	o.RegisterJobs()

	if err := seedAdmin(ctx, cfg, st, log); err != nil {
		return fmt.Errorf("seed administrator: %w", err)
	}

	// Realtime hub (Redis subscription).
	go hub.Start(ctx)

	// Background jobs.
	if err := qm.RegisterPeriodic(); err != nil {
		return err
	}
	if err := qm.Start(); err != nil {
		return fmt.Errorf("start background queue: %w", err)
	}
	defer qm.Stop()

	// Agent gateway (mTLS WebSocket).
	if !cfg.DisableGateway {
		if err := gw.Start(); err != nil {
			return err
		}
		defer func() {
			sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer scancel()
			gw.Shutdown(sctx)
		}()
	} else {
		log.Warn("agent gateway is disabled (LOWKEY_DISABLE_GATEWAY=true)")
	}

	srv := server.New(cfg, st, o, gw, hub, rdb, box, ca, log)
	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("http api listening", "addr", cfg.HTTPAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		log.Info("shutdown signal received")
	case err := <-errCh:
		return fmt.Errorf("http server: %w", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Warn("http shutdown error", "error", err)
	}
	log.Info("lowkey-api stopped")
	return nil
}

// seedAdmin creates the initial owner account from environment variables when no
// administrator exists yet. Used by the installer for non-interactive installs.
func seedAdmin(ctx context.Context, cfg *config.Config, st *store.Store, log *slog.Logger) error {
	if cfg.SeedAdminEmail == "" || cfg.SeedAdminPassword == "" {
		return nil
	}
	n, err := st.CountAdmins(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if len(cfg.SeedAdminPassword) < 12 {
		return errors.New("LOWKEY_SEED_ADMIN_PASSWORD must be at least 12 characters")
	}
	hash, err := crypto.HashPassword(cfg.SeedAdminPassword)
	if err != nil {
		return err
	}
	admin, err := st.CreateFirstAdmin(ctx, strings.ToLower(strings.TrimSpace(cfg.SeedAdminEmail)), cfg.SeedAdminName, hash)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil
		}
		return err
	}
	meta, _ := json.Marshal(map[string]any{"email": admin.Email, "source": "environment_seed"})
	_ = st.InsertAudit(ctx, &store.AuditLog{ActorType: "system", ActorLabel: "installer", Action: "auth.admin_seeded", ResourceType: "administrator", ResourceID: admin.ID, Metadata: meta})
	log.Info("seeded initial administrator", "email", admin.Email)
	return nil
}
