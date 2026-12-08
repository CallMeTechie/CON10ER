// Package server wires the HTTP routes of con10er-server.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/callmetechie/con10er/internal/api"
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

	h := &handlers{opts: o}
	r.Route("/api/v1", func(ar chi.Router) {
		ar.NotFound(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, http.StatusNotFound, "not_found", "no such API endpoint")
		})
		ar.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		})
		api.HandlerWithOptions(api.NewStrictHandlerWithOptions(h, nil, api.StrictHTTPServerOptions{
			RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
				writeError(w, r, http.StatusBadRequest, "bad_request", err.Error())
			},
			ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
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
