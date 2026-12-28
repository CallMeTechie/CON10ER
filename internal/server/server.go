// Package server wires the HTTP routes of con10er-server.
package server

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/hoststats"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/kube"
	"github.com/callmetechie/con10er/internal/ldapauth"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/oidc"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/secrets"
	"github.com/callmetechie/con10er/internal/store"
	sw "github.com/callmetechie/con10er/internal/swarm"
	"github.com/callmetechie/con10er/internal/tlsserve"
	"github.com/callmetechie/con10er/internal/version"
)

// Pinger reports whether a dependency is reachable.
type Pinger interface {
	PingContext(ctx context.Context) error
}

// Options configures the HTTP handler.
type Options struct {
	Logger    *slog.Logger
	DB        Pinger
	DBDriver  string
	WebUI     fs.FS
	StartedAt time.Time

	// Store, Auth and Docker are required for everything beyond health and
	// system information.
	Store  *store.DB
	Auth   *auth.Service
	Docker *docker.Registry

	// InterfaceAddrs lists the addresses of the server's interfaces (for
	// tests; nil reads net.Interfaces).
	InterfaceAddrs func() ([]InterfaceAddr, error)

	// CookieSecure is "auto", "true" or "false".
	CookieSecure string
	// TrustedProxies may set X-Forwarded-For and X-Forwarded-Proto.
	TrustedProxies []netip.Prefix

	// Hub serves agent connections (nil disables remote environments).
	Hub *Hub
	// PublicURL is how agents reach the server; shown in enrollment commands.
	PublicURL string
	// TerminalRecordingDir stores asciicast recordings ("" disables recording).
	TerminalRecordingDir string
	// HostShellRecordingDir stores host terminal recordings; they are always
	// recorded, whatever TerminalRecordingDir says.
	HostShellRecordingDir string
	// HostShell limits the host terminal.
	HostShell HostShellLimits
	// LocalStats samples the server's own host for the local environment.
	LocalStats *hoststats.Sampler
	// AgentImage is the image shown in enrollment commands.
	AgentImage string
	// Compose runs docker-compose for stacks (nil disables stacks).
	Compose *compose.Runner
	// SwarmCLI runs docker stack deploy and rm for Swarm stacks (nil disables
	// deploying stacks to a swarm; everything else on Swarm works without it).
	SwarmCLI *sw.CLI
	// Secrets encrypts stack secrets.
	Secrets *secrets.Box
	// SocketDir holds per-agent Unix sockets for docker-compose.
	SocketDir string

	// Background bounds work that outlives requests (Git polling, webhook
	// jobs); nil means context.Background().
	Background context.Context
	// GitPolling runs the Git poller until Background is cancelled.
	GitPolling bool
	// GitPollTick is how often the poller looks for due stacks (default 30s).
	GitPollTick time.Duration
	// GitAllowPrivate permits repositories in private networks.
	GitAllowPrivate bool
	// GitAllowFile permits file:// repositories (tests only).
	GitAllowFile bool
	// GitHubAPIURL is the GitHub API the assistant's GitHub tools call
	// (default https://api.github.com; GitHub Enterprise: https://host/api/v3).
	// Its host must be an allowed target of the Tresor entry.
	GitHubAPIURL string
	// GitHubHTTP replaces the HTTP client of the GitHub tools (tests).
	GitHubHTTP *http.Client

	// Files configures the container and volume file browser.
	Files FilesOptions
	// JobWorkers is the number of jobs run at the same time (default 4).
	JobWorkers int
	// JobPollInterval is how often the runner looks for due jobs besides
	// being woken (default 5s).
	JobPollInterval time.Duration
	// ScheduleTick is the scheduler's longest sleep (default 15s).
	ScheduleTick time.Duration
	// JobsDisabled stops the runner, the scheduler and the cleanup; the
	// API still lists jobs but refuses new ones.
	JobsDisabled bool
	// JobRetention deletes finished jobs older than this (0 keeps them).
	JobRetention time.Duration
	// ScanRetention deletes scan runs older than this; the newest
	// successful run of each image is kept (0 keeps them).
	ScanRetention time.Duration
	// DefaultScanner is "grype" or "trivy" (default grype).
	DefaultScanner string
	// ScanGrypeImage and ScanTrivyImage override the scanner images.
	ScanGrypeImage string
	ScanTrivyImage string
	// ScanEngine replaces the Docker scan engine (tests).
	ScanEngine func(*client.Client) scan.Engine
	// NotifyPolicy limits where notifications may be sent.
	NotifyPolicy netguard.Policy
	// RegistryPolicy limits which registries update checks may reach.
	RegistryPolicy netguard.Policy
	// RegistryPlainHTTP lists registry hosts (host[:port]) reached over http.
	RegistryPlainHTTP []string
	// RegistryClient replaces the registry HTTP client and RegistryPolicy
	// (tests).
	RegistryClient *http.Client
	// IDPPolicy limits which hosts identity providers (OIDC discovery,
	// token and JWKS endpoints, LDAP servers) may live on.
	IDPPolicy netguard.Policy
	// IDPHTTPClient replaces the OIDC HTTP client and IDPPolicy (tests).
	IDPHTTPClient *http.Client
	// TenantIDPClient replaces the restricted HTTP client for the sign-in
	// providers of cloud tenants (tests).
	TenantIDPClient *http.Client
	// IDPLDAPDialer replaces the LDAP connection factory and IDPPolicy (tests).
	IDPLDAPDialer ldapauth.Dialer

	// BackupImage is the restic image run on the hosts (default
	// backup.DefaultImage).
	BackupImage string
	// DataDir is the server's data directory and DBDSN its database (for the
	// backup of the own database).
	DataDir string
	DBDSN   string
	// LogRing holds the most recent log lines for the support bundle (nil:
	// the bundle has no logs).
	LogRing interface{ Lines() []string }
	// Config is the server configuration without secrets, for the support
	// bundle (0.6.0).
	Config map[string]any
	// PGDumpImage overrides the pg_dump image (default
	// postgres:<server major>-alpine).
	PGDumpImage string
	// BackupPolicy limits which S3 and REST hosts repositories may use.
	BackupPolicy netguard.Policy
	// BackupResolver resolves repository hosts for BackupPolicy (tests).
	BackupResolver netguard.Resolver
	// BackupExecutor replaces how restic runs (tests); it receives the
	// container executor that would be used.
	BackupExecutor func(c *client.Client, ex *backup.ContainerExecutor) restic.Executor
	// BackupHost replaces the Docker operations of backup jobs (tests).
	BackupHost func(c *client.Client) backup.Host

	// AssistantPolicy limits where the chat model provider may be.
	AssistantPolicy netguard.Policy
	// AssistantHTTP replaces the provider HTTP client and AssistantPolicy
	// (tests).
	AssistantHTTP *http.Client
	// OAuthPolicy limits where Client ID Metadata Documents of OAuth
	// clients may be fetched from (default: public addresses only).
	// OAuthResolver and OAuthRootCAs replace the name lookup and the
	// trusted CAs (tests).
	OAuthPolicy   netguard.Policy
	OAuthResolver netguard.Resolver
	OAuthRootCAs  *x509.CertPool
	// MCPRateLimit is the number of MCP requests per minute and token
	// (default 120).
	MCPRateLimit int
	// AssistantRetention deletes chat conversations unused for this long
	// (0 keeps them).
	AssistantRetention time.Duration
	// ApprovalTick is how often expired approval requests are closed
	// (default 30s).
	ApprovalTick time.Duration
	// TLS runs the listeners and HTTPS in the server (M18); nil disables
	// the TLS settings endpoints.
	TLS *tlsserve.Manager
	// Updates configures the self-update (M19).
	Updates UpdateOptions

	// Gateway configures the GateControl connection, the gateways on the
	// hosts and the route sync (M25–M29).
	Gateway GatewayOptions
	// DNS configures the DNS zones and the built-in DNS server (M28).
	DNS DNSOptions
	// Edge configures CON10ER Edge, the built-in entrance (M30).
	Edge EdgeOptions
	// License configures the licence check with ACTIV.8 (M34).
	License LicenseOptions
	// Apps configures the app catalogs (M33).
	Apps AppOptions
	// PortProbe configures the port check before installs and deploys.
	PortProbe PortProbeOptions

	// HostLoadInterval is how often the CPU and memory usage of the hosts
	// is recorded for the dashboard (default 1 minute; negative disables).
	HostLoadInterval time.Duration

	// MonitoringInterval is how often hosts and containers are sampled and
	// alert rules evaluated (M32; default 1 minute, negative disables the
	// loops of monitoring).
	MonitoringInterval time.Duration
	// MonitoringResolver and MonitoringRootCAs replace the name lookup and
	// the trusted CAs of uptime checks (tests).
	MonitoringResolver netguard.Resolver
	MonitoringRootCAs  *x509.CertPool
	// MonitoringLocation is the time zone of quiet hours (default: local).
	MonitoringLocation *time.Location

	// RemoteSupport configures Fernsupport through the vendor's relay (0.6.0).
	RemoteSupport RemoteSupportOptions
	// VendorSupport configures hand-overs of support requests to the vendor (0.6.0).
	VendorSupport VendorSupportOptions
	// ExternalScan configures the external scan of domains (scanner module "external").
	ExternalScan ExternalScanOptions
	// Cloud configures CON10ER Cloud (0.11.0, CON10ER_CLOUD).
	Cloud CloudOptions
}

// New returns the root HTTP handler.
func New(o Options) http.Handler {
	_, r := newServer(o)
	return r
}

func newServer(o Options) (*handlers, http.Handler) {
	r := chi.NewRouter()
	r.Use(requestID)
	r.Use(requestLogger(o.Logger))
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders(o.TrustedProxies))

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	// Ready: the database answers and the first round of CON10ER Edge
	// (project networks attached, routes applied) is done (0.8.0).
	ready := newReadiness()
	var hh *handlers
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if err := ping(r.Context(), o.DB); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("database unavailable\n"))
			return
		}
		if code, err := hh.readyCheck(); err != nil {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(err.Error() + "\n"))
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})

	o.HostShell = o.HostShell.withDefaults()
	o.Files = o.Files.withDefaults()
	h := &handlers{opts: o, log: o.Logger, ops: &opRegistry{}, taken: addrLimiter{every: takenEvery, burst: takenBurst}, shells: map[string]int{}, git: newGitState(), files: newFileState(),
		bg: o.Background, ready: ready}
	hh = h
	if h.bg == nil {
		h.bg = context.Background()
	}
	if o.GitPolling && o.Store != nil {
		go h.gitPoller(h.bg, o.GitPollTick)
	}
	if o.Files.CleanupInterval > 0 && o.Store != nil && o.Docker != nil {
		go h.cleanupHelpers(h.bg, o.Files.CleanupInterval)
	}
	h.notifier = newNotifier(o)
	h.tools = assistantTools()
	h.assistant = &assistantState{busy: map[string]bool{}, pauses: map[string]bool{}, limiters: map[string]*tokenLimiter{}}
	h.startApprovals()
	h.initOAuth()
	h.startVault()
	h.oidcCache = &oidc.Cache{}
	h.idpClient = (&netguard.Dialer{Policy: o.IDPPolicy, Timeout: 10 * time.Second}).Client(idpTimeout)
	h.tenantIDP = newTenantIDPClient(&netguard.Dialer{Timeout: 10 * time.Second})
	h.startJobSystem()
	h.startHostLoadSampler()
	h.startMonitoring()
	h.startUpdates()
	h.startLicense()
	h.initApps()
	h.startApps()
	h.startGatewayLoop()
	h.wireDNSGateControl()
	h.startDNS()
	h.startViewSweeper()
	h.startAuditCare()
	h.startFullBackup()
	h.startCloudSlots()
	h.startCloud()
	if o.Hub != nil {
		o.Hub.SetEventHandler(h.agentEvent)
		o.Hub.SetEnrollCheck(h.cloudEnrollCheck)
	}
	cop := http.NewCrossOriginProtection()
	if o.Hub != nil {
		r.With(h.requestInfo).Post("/agent/v1/enroll", o.Hub.HandleEnroll)
		r.Get("/agent/v1/connect", o.Hub.HandleConnect)
	}
	// Git webhooks authenticate by signature: no session, CSRF or token.
	r.With(h.requestInfo).Post("/hooks/git/{stackId}", h.gitWebhook)
	// MCP (Streamable HTTP) authenticates with API tokens of service accounts.
	r.With(h.requestInfo).HandleFunc("/mcp", h.serveMCP)
	// OAuth 2.1 for MCP clients (0.4.1): metadata, authorization, token and
	// revocation endpoints; the consent page is part of the web interface.
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		r.With(h.requestInfo).Get(p, h.oauthResourceMetadata)
		r.With(h.requestInfo).Options(p, h.oauthResourceMetadata)
	}
	r.With(h.requestInfo).Get("/.well-known/oauth-authorization-server", h.oauthServerMetadata)
	r.With(h.requestInfo).Options("/.well-known/oauth-authorization-server", h.oauthServerMetadata)
	r.With(h.requestInfo).Get("/oauth/authorize", h.oauthAuthorize)
	r.With(h.requestInfo).Post("/oauth/token", h.oauthToken)
	r.With(h.requestInfo).Options("/oauth/token", h.oauthToken)
	r.With(h.requestInfo).Post("/oauth/revoke", h.oauthRevoke)
	r.With(h.requestInfo).Options("/oauth/revoke", h.oauthRevoke)
	r.Route("/api/v1", func(ar chi.Router) {
		ar.Use(h.requestInfo)
		ar.Use(h.authenticate)
		ar.Use(func(next http.Handler) http.Handler { return cop.Handler(next) })
		ar.Use(limitRequestBodies)
		ar.Use(h.cloudGuard)
		ar.Use(h.takenGuard)
		ar.Get("/environments/{envId}/containers/{containerId}/logs/stream", h.streamLogs)
		ar.Get("/environments/{envId}/swarm/services/{serviceId}/logs/stream", h.streamServiceLogs)
		ar.Get("/environments/{envId}/containers/{containerId}/stats/stream", h.streamStats)
		ar.Get("/environments/{envId}/containers/{containerId}/exec", h.execTerminal)
		ar.Get("/environments/{envId}/host-shell", h.hostShell)
		h.kubernetesRoutes(ar)
		ar.Get("/auth/oidc/{providerId}/start", h.oidcStart)
		ar.Get("/auth/oidc/{providerId}/callback", h.oidcCallback)
		h.fileRoutes(ar)
		h.fullBackupRoutes(ar)
		ar.NotFound(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, http.StatusNotFound, "not_found", "no such API endpoint")
		})
		ar.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		})
		api.HandlerWithOptions(api.NewStrictHandlerWithOptions(h, nil, h.strictOptions()), api.ChiServerOptions{BaseRouter: ar})
	})
	r.Handle("/api/*", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, "not_found", "no such API endpoint")
	}))

	// Monitoring (M32): Prometheus export (token, off by default) and the
	// Atom feed of public status pages.
	r.Get("/metrics", h.serveMetrics)
	r.With(h.requestInfo).Get("/status/{slug}/feed.atom", h.statusFeed)
	r.Handle("/handbook-assets/*", handbookAssets())
	// Sign-in through CON10ER for routes of CON10ER Edge (M30).
	r.With(h.requestInfo).Get("/edge/sso", h.edgeSSO)
	if o.Cloud.Enabled {
		// Sign-in with the company account of a cloud tenant.
		r.With(h.requestInfo).Get("/sso/{slug}", h.cloudSSOStart)
	}
	r.Handle("/*", spaHandler(o.WebUI))
	h.startEdge(r)
	h.root = r
	// After h.root: requests over the relay enter the whole router.
	h.startRemoteSupport()
	h.startVendorSupport()
	h.startExternalLoop()
	return h, r
}

func ping(ctx context.Context, p Pinger) error {
	if p == nil {
		return errors.New("no database")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return p.PingContext(ctx)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	writeErrorBody(w, r, status, api.Error{Code: code, Message: msg})
}

func writeErrorBody(w http.ResponseWriter, r *http.Request, status int, e api.Error) {
	e.RequestId = ptr(middleware.GetReqID(r.Context()))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(e)
}

func ptr[T any](v T) *T { return &v }

// handlers implements api.StrictServerInterface.
type handlers struct {
	opts Options
	log  *slog.Logger
	ops  *opRegistry
	// entries remembers which addresses answered (stackEntry).
	entries entryReady
	// ready gates /readyz until the first round of Edge (edge_networks.go).
	ready *readiness

	shellMu sync.Mutex
	shells  map[string]int // open host terminals per environment
	cloud   cloudState

	git   *gitState
	files *fileState
	bg    context.Context // parent of background work
	// auditCare wakes startAuditCare.
	auditCare chan struct{}

	kinds     map[string]jobKind
	runner    *jobs.Runner
	scheduler *jobs.Scheduler
	notifier  *notifier
	loops     sync.WaitGroup // background loops of the job system

	assistant *assistantState
	digests   chatDigests
	oauth     *oauthState
	// apiRouter serves API tools in-process (see internalAPI).
	apiOnce   sync.Once
	apiRouter http.Handler
	secretsMu sync.Mutex
	secrets   *secretCache

	approvalMu sync.Mutex // serialises decisions
	tools      []toolDef
	oidcCache  *oidc.Cache  // discovered OIDC providers by ID
	idpClient  *http.Client // outbound client for identity providers
	// tenantIDP is the client for providers of cloud tenants: public https addresses only.
	tenantIDP *http.Client

	upd *updateState // self-update (M19)

	gc   *gcState   // GateControl, gateways and route sync (M25–M29)
	edge *edgeState // CON10ER Edge (M30)
	// ingressSeen is the entrance read last (see lastIngress).
	ingressSeen atomic.Pointer[string]
	dns         *dnsState   // DNS zones and server (M28)
	dom         domainState // domains per project (M26)

	lic *license.Manager // edition and licence (M34)

	assess assessHosts // containers of hosts, for scan assessments

	taken     addrLimiter  // see takenGuard
	takenLast sync.Map     // tenant → name counted last, see askRouteOwner
	prof      profileState // rate limits of profile e-mails (0.4.2)

	apps  *appState // app templates (M33)
	ports portState // port check: one probe per host at a time
	mon   *monState // monitoring (M32)

	kubeOnce sync.Once
	kube     *kube.Registry // Kubernetes clients (M22), see kubeRegistry

	plat platformState // Edge and gateways on Swarm and Kubernetes (M31)

	rs   *rsState     // Fernsupport: relay connections of the grants (0.6.0)
	vs   *vendorState // support requests at the vendor (0.6.0)
	fb   *fbState     // Komplettsicherung (0.7.0)
	root http.Handler // the whole router (requests over the relay enter here)

	extMu sync.Mutex
	ext   extState // external scan: domains being checked
}

var _ api.StrictServerInterface = (*handlers)(nil)

func (h *handlers) GetSystemInfo(context.Context, api.GetSystemInfoRequestObject) (api.GetSystemInfoResponseObject, error) {
	return api.GetSystemInfo200JSONResponse{
		Name:      "CON10ER",
		Version:   version.Version,
		Commit:    version.Commit,
		BuildDate: version.BuildDate,
		GoVersion: version.GoVersion(),
		Database:  api.SystemInfoDatabase(h.opts.DBDriver),
		StartedAt: h.opts.StartedAt.UTC(),
	}, nil
}

func (h *handlers) GetSystemHealth(ctx context.Context, _ api.GetSystemHealthRequestObject) (api.GetSystemHealthResponseObject, error) {
	check := api.HealthCheck{Name: "database", Status: api.HealthStatusOk}
	if err := ping(ctx, h.opts.DB); err != nil {
		h.opts.Logger.WarnContext(ctx, "database health check failed", "error", err)
		check.Status = api.HealthStatusError
		check.Message = ptr("database unavailable")
		return api.GetSystemHealth503JSONResponse{Status: api.HealthStatusError, Checks: []api.HealthCheck{check}}, nil
	}
	return api.GetSystemHealth200JSONResponse{Status: api.HealthStatusOk, Checks: []api.HealthCheck{check}}, nil
}
