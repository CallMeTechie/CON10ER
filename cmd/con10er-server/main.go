// Command con10er-server runs the CON10ER API and web interface.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/logging"
	"github.com/callmetechie/con10er/internal/server"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
	"github.com/callmetechie/con10er/internal/webui"

	"github.com/google/uuid"
)

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("con10er-server", version.String())
		return
	}

	cfg, err := config.LoadServer()
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration error:\n"+err.Error())
		os.Exit(2)
	}
	log := logging.New(os.Stderr, cfg.LogFormat, cfg.LogLevel)
	slog.SetDefault(log)

	if err := run(cfg, log); err != nil {
		log.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
}

func run(cfg config.Server, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Info("starting con10er-server", "version", version.Version, "commit", version.Commit, "db", cfg.DBDriver)

	db, err := store.Open(ctx, cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	schema, err := db.Migrate(ctx, log)
	if err != nil {
		return err
	}
	log.Info("database ready", "schema_version", schema)

	authSvc, err := auth.NewService(auth.Options{
		DB: db, Logger: log, IdleTimeout: cfg.SessionIdle, MaxAge: cfg.SessionMaxAge,
	})
	if err != nil {
		return err
	}
	if err := authSvc.PrepareSetup(ctx); err != nil {
		return err
	}
	go authSvc.CleanupSessions(ctx, 15*time.Minute)

	registry := docker.NewRegistry()
	defer registry.Close()
	if cfg.LocalDocker {
		if err := setupLocalEnvironment(ctx, db, registry, cfg.DockerHost, log); err != nil {
			return err
		}
	}
	if err := server.AuditSystem(ctx, db, "system.start", "server", "", "con10er-server",
		map[string]any{"version": version.Version}); err != nil {
		log.Warn("writing audit event failed", "error", err)
	}

	srv := &http.Server{
		Addr: cfg.ListenAddr,
		Handler: server.New(server.Options{
			Logger:         log,
			DB:             db,
			DBDriver:       cfg.DBDriver,
			WebUI:          webui.FS(),
			StartedAt:      time.Now(),
			Store:          db,
			Auth:           authSvc,
			Docker:         registry,
			CookieSecure:   cfg.CookieSecure,
			TrustedProxies: cfg.TrustedProxies,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: log streams and terminals are long-lived responses.
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
		close(errc)
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// setupLocalEnvironment makes sure the built-in local environment exists and
// is connected to the configured Docker host.
func setupLocalEnvironment(ctx context.Context, db *store.DB, reg *docker.Registry, host string, log *slog.Logger) error {
	env, err := db.GetLocalEnvironment(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound):
		env = store.Environment{ID: uuid.NewString(), Name: "local", Kind: store.EnvironmentLocal, DockerHost: host, CreatedAt: time.Now()}
		if err := db.CreateEnvironment(ctx, env); err != nil {
			return fmt.Errorf("create local environment: %w", err)
		}
		log.Info("created local environment", "id", env.ID, "docker_host", host)
	case err != nil:
		return err
	case env.DockerHost != host:
		if err := db.UpdateEnvironmentHost(ctx, env.ID, host); err != nil {
			return err
		}
	}
	if err := reg.AddLocal(env.ID, host); err != nil {
		return err
	}
	c, _ := reg.Get(env.ID)
	if err := docker.Ping(ctx, c); err != nil {
		log.Warn("local Docker engine is not reachable yet", "docker_host", host, "error", err)
	} else {
		log.Info("connected to local Docker engine", "docker_host", host)
	}
	return nil
}
