// Command con10er-server runs the CON10ER API and web interface.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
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
	"github.com/callmetechie/con10er/internal/selfupdate"
	"github.com/callmetechie/con10er/internal/server"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/supportlink"
	"github.com/callmetechie/con10er/internal/swarm"
	"github.com/callmetechie/con10er/internal/tlsserve"
	"github.com/callmetechie/con10er/internal/version"
	"github.com/callmetechie/con10er/internal/webui"

	"github.com/google/uuid"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == selfupdate.HelperCommand {
		os.Exit(updateHelper(os.Args[2:]))
	}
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
	// The newest log lines also stay in memory for the support bundle (0.6.0).
	ring := logging.NewRing(5000)
	log := logging.New(io.MultiWriter(os.Stderr, ring), cfg.LogFormat, cfg.LogLevel)
	slog.SetDefault(log)
	logRing = ring

	restart := &atomic.Bool{}
	if err := run(cfg, log, restart); err != nil {
		log.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
	if restart.Load() {
		reexec(log)
	}
}

// reexec replaces the process with the (updated) binary, keeping PID,
// arguments and environment; systemd and other supervisors keep tracking it.
func reexec(log *slog.Logger) {
	exe, err := os.Executable()
	if err == nil {
		if p, perr := filepath.EvalSymlinks(exe); perr == nil {
			exe = p
		}
		log.Info("restarting with the updated binary", "path", exe)
		err = syscall.Exec(exe, os.Args, os.Environ()) //nolint:gosec // our own, verified binary
	}
	log.Error("restart failed; please restart the service", "error", err)
	os.Exit(1)
}

// tlsFromEnv returns the TLS settings fixed by CON10ER_TLS_MODE (nil: the
// web interface decides).
func tlsFromEnv(cfg config.Server) *tlsserve.Settings {
	if cfg.TLSMode == "" {
		return nil
	}
	s := tlsserve.Settings{Mode: cfg.TLSMode, HTTPSPort: cfg.TLSPort, HTTPPort: cfg.TLSHTTPPort, Redirect: cfg.TLSRedirect,
		HSTS: cfg.TLSHSTS, CertSource: tlsserve.SourceFiles, CertFile: cfg.TLSCertFile, KeyFile: cfg.TLSKeyFile,
		ACMEDomains: cfg.TLSACMEDomains, ACMEEmail: cfg.TLSACMEEmail}
	switch cfg.TLSACMEDirectory {
	case "", tlsserve.DirectoryProduction, tlsserve.DirectoryStaging:
		s.ACMEDirectory = cfg.TLSACMEDirectory
	default:
		s.ACMEDirectory, s.ACMEDirectoryURL = tlsserve.DirectoryCustom, cfg.TLSACMEDirectory
	}
	s.Normalize()
	return &s
}

// acmeClient trusts the system roots plus CON10ER_TLS_ACME_CA_FILE.
func acmeClient(caFile string) (*http.Client, error) {
	if caFile == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(caFile) //nolint:gosec // operator-provided path
	if err != nil {
		return nil, fmt.Errorf("CON10ER_TLS_ACME_CA_FILE: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("CON10ER_TLS_ACME_CA_FILE: no PEM certificates found")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &http.Client{Transport: tr, Timeout: 60 * time.Second}, nil
}

// updateOptions configures the self-update; the signature check can only be
// switched off in test builds.
func updateOptions(cfg config.Server, restart func()) (server.UpdateOptions, error) {
	o := server.UpdateOptions{CheckDisabled: !cfg.UpdateCheck, DockerHost: cfg.DockerHost, Restart: restart}
	if cfg.UpdateInsecureSkipVerify {
		v, err := selfupdate.InsecureVerifier()
		if err != nil {
			return o, fmt.Errorf("CON10ER_UPDATE_INSECURE_SKIP_VERIFY: %w", err)
		}
		o.Verifier = v
	}
	if cfg.UpdateAPIURL != "" {
		if !selfupdate.InsecureAllowed {
			return o, errors.New("CON10ER_UPDATE_API_URL: only available in test builds")
		}
		o.GitHub = &selfupdate.GitHub{APIURL: cfg.UpdateAPIURL, RawURL: cfg.UpdateAPIURL + "/raw",
			Client: &http.Client{Timeout: 30 * time.Second}}
	}
	return o, nil
}

// logRing keeps the newest log lines for the support bundle.
var logRing *logging.Ring

// configSnapshot is the configuration for the support bundle: secrets are left
// out (the secret key is never marshalled, passwords in the database DSN are
// replaced).
func configSnapshot(cfg config.Server) map[string]any {
	out := map[string]any{}
	b, err := json.Marshal(cfg)
	if err != nil {
		return out
	}
	_ = json.Unmarshal(b, &out)
	if dsn, ok := out["DBDSN"].(string); ok && dsn != "" {
		out["DBDSN"] = redactDSN(dsn)
	}
	return out
}

// redactDSN hides the password of a database DSN (URL or key=value form).
func redactDSN(dsn string) string {
	if u, err := url.Parse(dsn); err == nil && u.User != nil {
		if _, ok := u.User.Password(); ok {
			u.User = url.UserPassword(u.User.Username(), "REDACTED")
		}
		return u.String()
	}
	parts := strings.Fields(dsn)
	for i, p := range parts {
		if k, _, ok := strings.Cut(p, "="); ok && strings.EqualFold(k, "password") {
			parts[i] = k + "=REDACTED"
		}
	}
	return strings.Join(parts, " ")
}

func run(cfg config.Server, log *slog.Logger, restart *atomic.Bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	updates, err := updateOptions(cfg, func() { restart.Store(true); stop() })
	if err != nil {
		return err
	}
	if updates.Verifier != nil {
		log.Warn("TEST BUILD: the signature check of updates is switched off")
	}
	acmeHTTP, err := acmeClient(cfg.TLSACMECAFile)
	if err != nil {
		return err
	}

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
	var swarmCLI *swarm.CLI
	if bin, err := swarm.FindCLI(cfg.DockerCLI); err != nil {
		log.Info("swarm stacks disabled (docker CLI not found)", "error", err)
	} else {
		swarmCLI = &swarm.CLI{Binary: bin, WorkDir: filepath.Join(cfg.DataDir, "work"), Timeout: 5 * time.Minute}
		log.Info("docker CLI found", "path", bin)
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

	tlsOpts := tlsserve.Options{Listen: cfg.ListenAddr, Env: tlsFromEnv(cfg), DB: db, Box: box, Log: log, ACMEClient: acmeHTTP}
	if cfg.TLSPortsSet {
		// Without CON10ER_TLS_MODE the ports are the defaults of the web interface.
		tlsOpts.DefaultHTTPSPort, tlsOpts.DefaultHTTPPort = cfg.TLSPort, cfg.TLSHTTPPort
	}
	tlsMgr := tlsserve.New(tlsOpts)
	handler := server.New(server.Options{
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
		SwarmCLI:   swarmCLI,
		Secrets:    box,
		SocketDir:  socketDir,

		Background:      ctx,
		GitPolling:      cfg.GitPolling,
		GitAllowPrivate: cfg.GitAllowPrivate,
		GitHubAPIURL:    cfg.GitHubAPIURL,

		Files: server.FilesOptions{
			ReadOnly: cfg.FilesReadOnly, MaxUpload: cfg.FilesMaxUpload, HelperImage: cfg.FilesHelperImage,
			SpoolDir: spoolDir, CleanupInterval: 10 * time.Minute,
		},
		Cloud:              server.CloudOptions{Enabled: cfg.Cloud},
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
		OAuthPolicy:        netguard.Policy{AllowHosts: cfg.OAuthAllowHosts},
		RegistryPlainHTTP:  cfg.RegistryPlainHTTP,
		BackupImage:        cfg.ResticImage,
		DataDir:            cfg.DataDir,
		DBDSN:              cfg.DBDSN,
		LogRing:            logRing,
		Config:             configSnapshot(cfg),
		PGDumpImage:        cfg.PGDumpImage,
		BackupPolicy:       netguard.Policy{AllowPrivate: cfg.BackupAllowPrivate, AllowHosts: cfg.BackupAllowHosts},
		AssistantPolicy:    netguard.Policy{AllowPrivate: cfg.AssistantAllowPrivate, AllowHosts: cfg.AssistantAllowHosts},
		MCPRateLimit:       cfg.MCPRateLimit,
		AssistantRetention: time.Duration(cfg.AssistantRetentionDays) * 24 * time.Hour,
		TLS:                tlsMgr,
		Updates:            updates,
		Gateway:            server.GatewayOptions{Image: cfg.GatewayImage, UIUpstream: cfg.ProxyUIUpstream, ListenAddr: cfg.ListenAddr},
		DNS:                server.DNSOptions{Disabled: cfg.DNSDisabled, Listen: cfg.DNSListen},
		Edge: server.EdgeOptions{HTTPAddr: cfg.EdgeHTTPAddr, HTTPSAddr: cfg.EdgeHTTPSAddr, ACMEDirectory: cfg.EdgeACMEDirectory,
			ACMEClient: acmeHTTP, ServerIPs: parseAddrs(cfg.EdgeServerIPs, log), KubeAgentImage: cfg.EdgeKubeAgentImage},
		License:   server.LicenseOptions{BaseURL: cfg.LicenseURL, ShopURL: cfg.ShopURL},
		Apps:      server.AppOptions{CatalogURL: cfg.AppCatalogURL},
		PortProbe: server.PortProbeOptions{Disabled: cfg.PortProbeDisabled},
		RemoteSupport: server.RemoteSupportOptions{RelayURL: cfg.SupportRelayURL,
			VendorKeys: mustKeys(cfg.SupportVendorKeys)},
		VendorSupport: server.VendorSupportOptions{URL: cfg.VendorSupportURL},
		ExternalScan:  server.ExternalScanOptions{Endpoint: cfg.ExternalScanURL},
	})
	tlsMgr.SetHandler(handler)
	if err := tlsMgr.Start(ctx); err != nil {
		return err
	}

	<-ctx.Done()
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return tlsMgr.Shutdown(shutdownCtx)
}

// parseAddrs reads CON10ER_EDGE_SERVER_IPS; invalid entries are logged and skipped.
func parseAddrs(list []string, log *slog.Logger) []netip.Addr {
	var out []netip.Addr
	for _, s := range list {
		a, err := netip.ParseAddr(s)
		if err != nil {
			log.Warn("CON10ER_EDGE_SERVER_IPS: not an IP address", "value", s)
			continue
		}
		out = append(out, a.Unmap())
	}
	return out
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

// mustKeys parses keys the configuration already validated.
func mustKeys(s string) supportlink.Keys {
	k, _ := supportlink.ParseKeys(s)
	return k
}
