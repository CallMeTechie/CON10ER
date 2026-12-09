// Package server wires the HTTP routes of con10er-server.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/hoststats"
	"github.com/callmetechie/con10er/internal/secrets"
	"github.com/callmetechie/con10er/internal/store"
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

	// Files configures the container and volume file browser.
	Files FilesOptions
}

// New returns the root HTTP handler.
func New(o Options) http.Handler {
	r := chi.NewRouter()
	r.Use(requestID)
	r.Use(requestLogger(o.Logger))
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if err := ping(r.Context(), o.DB); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("database unavailable\n"))
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})

	o.HostShell = o.HostShell.withDefaults()
	o.Files = o.Files.withDefaults()
	h := &handlers{opts: o, log: o.Logger, ops: &opRegistry{}, shells: map[string]int{}, git: newGitState(), files: newFileState(),
		bg: o.Background}
	if h.bg == nil {
		h.bg = context.Background()
	}
	if o.GitPolling && o.Store != nil {
		go h.gitPoller(h.bg, o.GitPollTick)
	}
	if o.Files.CleanupInterval > 0 && o.Store != nil && o.Docker != nil {
		go h.cleanupHelpers(h.bg, o.Files.CleanupInterval)
	}
	cop := http.NewCrossOriginProtection()
	if o.Hub != nil {
		r.Post("/agent/v1/enroll", o.Hub.HandleEnroll)
		r.Get("/agent/v1/connect", o.Hub.HandleConnect)
	}
	// Git webhooks authenticate by signature: no session, CSRF or token.
	r.With(h.requestInfo).Post("/hooks/git/{stackId}", h.gitWebhook)
	r.Route("/api/v1", func(ar chi.Router) {
		ar.Use(h.requestInfo)
		ar.Use(h.authenticate)
		ar.Use(func(next http.Handler) http.Handler { return cop.Handler(next) })
		ar.Use(limitFileWrites)
		ar.Get("/environments/{envId}/containers/{containerId}/logs/stream", h.streamLogs)
		ar.Get("/environments/{envId}/containers/{containerId}/stats/stream", h.streamStats)
		ar.Get("/environments/{envId}/containers/{containerId}/exec", h.execTerminal)
		ar.Get("/environments/{envId}/host-shell", h.hostShell)
		h.fileRoutes(ar)
		ar.NotFound(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, http.StatusNotFound, "not_found", "no such API endpoint")
		})
		ar.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		})
		api.HandlerWithOptions(api.NewStrictHandlerWithOptions(h, nil, api.StrictHTTPServerOptions{
			RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
				var mbe *http.MaxBytesError
				if errors.As(err, &mbe) {
					writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "Die Anfrage ist zu groß")
					return
				}
				writeError(w, r, http.StatusBadRequest, "bad_request", err.Error())
			},
			ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
				var he *httpError
				if errors.As(err, &he) {
					writeError(w, r, he.Status, he.Code, he.Message)
					return
				}
				o.Logger.ErrorContext(r.Context(), "api handler failed", "error", err, "path", r.URL.Path)
				writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
			},
		}), api.ChiServerOptions{BaseRouter: ar})
	})
	r.Handle("/api/*", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, "not_found", "no such API endpoint")
	}))

	r.Handle("/*", spaHandler(o.WebUI))
	return r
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
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(api.Error{
		Code:      code,
		Message:   msg,
		RequestId: ptr(middleware.GetReqID(r.Context())),
	})
}

func ptr[T any](v T) *T { return &v }

// handlers implements api.StrictServerInterface.
type handlers struct {
	opts Options
	log  *slog.Logger
	ops  *opRegistry

	shellMu sync.Mutex
	shells  map[string]int // open host terminals per environment

	git   *gitState
	files *fileState
	bg    context.Context // parent of background work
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
