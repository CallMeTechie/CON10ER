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
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/hoststats"
	"github.com/callmetechie/con10er/internal/logging"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/pki"
	"github.com/callmetechie/con10er/internal/secrets"
	"github.com/callmetechie/con10er/internal/server"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
	"github.com/callmetechie/con10er/internal/webui"

	"github.com/google/uuid"
)

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	checkHealth := flag.Bool("healthcheck", false, "check /healthz of the running server (CON10ER_LISTEN) and exit 0 if it is healthy")
	flag.Parse()
	if *showVersion {
		fmt.Println("con10er-server", version.String())
		return
	}
	if *checkHealth {
		listen := strings.TrimSpace(os.Getenv("CON10ER_LISTEN"))
		if listen == "" {
			listen = ":8080"
		}
		if err := healthcheck(listen); err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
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

	box, err := secrets.LoadOrCreate(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return fmt.Errorf("secret key: %w", err)
	}
	authSvc, err := auth.NewService(auth.Options{
		DB: db, Logger: log, IdleTimeout: cfg.SessionIdle, MaxAge: cfg.SessionMaxAge, Secrets: box,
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
	if err := server.RegisterDirectEnvironments(ctx, db, registry, box, log); err != nil {
		return err
	}
	var hub *server.Hub
	if cfg.Agents {
		ca, err := pki.LoadOrCreateCA(filepath.Join(cfg.DataDir, "pki"))
		if err != nil {
			return fmt.Errorf("internal CA: %w", err)
		}
		log.Info("internal CA ready", "fingerprint", ca.Fingerprint())
		hub = server.NewHub(db, ca, registry, log)
		if err := hub.RegisterAgents(ctx); err != nil {
			return err
		}
	}
	localStats := hoststats.NewSampler("/proc", cfg.DataDir)
	go localStats.Run(ctx, 5*time.Second)
	recordingDir := ""
	if cfg.TerminalRecording {
		recordingDir = filepath.Join(cfg.DataDir, "recordings")
	}

	var runner *compose.Runner
	if bin, err := compose.Find(cfg.ComposeBinary); err != nil {
		log.Warn("stacks disabled", "error", err)
	} else {
		runner = &compose.Runner{Binary: bin, WorkDir: filepath.Join(cfg.DataDir, "work"), HostDir: cfg.StacksHostDir, Timeout: 30 * time.Minute}
		_ = os.RemoveAll(runner.WorkDir) // leftovers of an interrupted run
		log.Info("docker-compose found", "path", bin)
	}
	// Uploads are spooled on the data volume: the root file system may be
	// read-only and /tmp may live in memory.
	spoolDir := filepath.Join(cfg.DataDir, "spool")
	_ = os.RemoveAll(spoolDir) // leftovers of an interrupted upload
	if err := os.MkdirAll(spoolDir, 0o700); err != nil {
		return fmt.Errorf("upload spool: %w", err)
	}
	if err := db.FailRunningOperations(ctx, time.Now()); err != nil {
		return err
	}
	socketDir, err := makeSocketDir(cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(socketDir) }()
	if hub != nil {
		defer hub.CloseSockets()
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

			Hub:                  hub,
			PublicURL:            cfg.PublicURL,
			AgentImage:           cfg.AgentImage,
			TerminalRecordingDir: recordingDir,
			// Host terminals are always recorded.
			HostShellRecordingDir: filepath.Join(cfg.DataDir, "recordings"),
			HostShell: server.HostShellLimits{
				MaxSessions: cfg.HostShellMaxSessions, MaxDuration: cfg.HostShellMaxDuration, IdleTimeout: cfg.HostShellIdleTimeout,
			},
			LocalStats: localStats,
			Compose:    runner,
			Secrets:    box,
			SocketDir:  socketDir,

			Background:      ctx,
			GitPolling:      cfg.GitPolling,
			GitAllowPrivate: cfg.GitAllowPrivate,

			Files: server.FilesOptions{
				ReadOnly: cfg.FilesReadOnly, MaxUpload: cfg.FilesMaxUpload, HelperImage: cfg.FilesHelperImage,
				SpoolDir: spoolDir, CleanupInterval: 10 * time.Minute,
			},
			JobsDisabled:       !cfg.Jobs,
			JobWorkers:         cfg.JobWorkers,
			JobRetention:       time.Duration(cfg.JobRetentionDays) * 24 * time.Hour,
			ScanRetention:      time.Duration(cfg.ScanRetentionDays) * 24 * time.Hour,
			DefaultScanner:     cfg.Scanner,
			ScanGrypeImage:     cfg.ScannerGrypeImage,
			ScanTrivyImage:     cfg.ScannerTrivyImage,
			NotifyPolicy:       netguard.Policy{AllowPrivate: cfg.NotifyAllowPrivate, AllowHosts: cfg.NotifyAllowHosts},
			RegistryPolicy:     netguard.Policy{AllowPrivate: cfg.RegistryAllowPrivate, AllowHosts: cfg.RegistryAllowHosts},
			IDPPolicy:          netguard.Policy{AllowPrivate: cfg.IDPAllowPrivate, AllowHosts: cfg.IDPAllowHosts},
			RegistryPlainHTTP:  cfg.RegistryPlainHTTP,
			BackupImage:        cfg.ResticImage,
			DataDir:            cfg.DataDir,
			DBDSN:              cfg.DBDSN,
			PGDumpImage:        cfg.PGDumpImage,
			BackupPolicy:       netguard.Policy{AllowPrivate: cfg.BackupAllowPrivate, AllowHosts: cfg.BackupAllowHosts},
			AssistantPolicy:    netguard.Policy{AllowPrivate: cfg.AssistantAllowPrivate, AllowHosts: cfg.AssistantAllowHosts},
			MCPRateLimit:       cfg.MCPRateLimit,
			AssistantRetention: time.Duration(cfg.AssistantRetentionDays) * 24 * time.Hour,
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

// makeSocketDir creates the private directory for the per-agent Docker
// sockets. It prefers the temporary directory and falls back to the data
// directory when the root file system is read-only without a /tmp mount.
func makeSocketDir(dataDir string) (string, error) {
	dir, err := os.MkdirTemp("", "con10er-sock-")
	if err == nil {
		return dir, nil
	}
	run := filepath.Join(dataDir, "run")
	_ = os.RemoveAll(run) // sockets of an earlier run
	if err := os.MkdirAll(run, 0o700); err != nil {
		return "", fmt.Errorf("socket directory: %w", err)
	}
	return os.MkdirTemp(run, "sock-")
}

// setupLocalEnvironment makes sure the built-in local environment exists and
// is connected to the configured Docker host.
func setupLocalEnvironment(ctx context.Context, db *store.DB, reg *docker.Registry, host string, log *slog.Logger) error {
	env, err := db.GetLocalEnvironment(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound):
		env = store.Environment{ID: uuid.NewString(), Name: "local", Kind: store.EnvironmentLocal, DockerHost: host, CreatedAt: time.Now(),
			Connection: "socket"}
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
