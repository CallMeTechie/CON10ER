package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// securityHeaders sets headers that apply to every response. The script policy
// of the web interface is delivered by SvelteKit as a <meta> CSP with hashes;
// frame-ancestors can only be set as a header, so it is set here.
//
// Strict-Transport-Security is only sent on requests that arrived over HTTPS
// (directly or through a trusted proxy): browsers ignore it on plain HTTP,
// and plain-HTTP installations must keep working.
func securityHeaders(trusted []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			setSecurityHeaders(w.Header(), r, trusted)
			next.ServeHTTP(w, r)
		})
	}
}

// hstsMaxAge is one year, the common minimum for HSTS.
const hstsMaxAge = "max-age=31536000"

func setSecurityHeaders(h http.Header, r *http.Request, trusted []netip.Prefix) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	if isHTTPS(r, trusted) {
		h.Set("Strict-Transport-Security", hstsMaxAge)
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Cache-Control", "no-store")
	} else {
		h.Set("Content-Security-Policy", "frame-ancestors 'none'; base-uri 'self'; object-src 'none'; form-action 'self'")
	}
}

// maxAPIBody bounds the body of ordinary API requests. The largest regular
// payloads are stack drafts (Compose file and .env, 512 KiB each, JSON
// encoded); 4 MiB leaves room without letting a client fill the memory.
const maxAPIBody = 4 << 20

// limitRequestBodies bounds request bodies below /api/v1 before they are
// decoded. File writes have their own, larger limit; uploads are streamed
// and limited by their handler (CON10ER_FILES_MAX_UPLOAD).
func limitRequestBodies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Body == nil || r.Body == http.NoBody:
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/files/upload"):
		case r.Method == http.MethodPost && (r.URL.Path == "/api/v1/full-backups/uploads" || r.URL.Path == "/api/v1/setup/restore/upload"):
			// Komplettsicherung: streamed to disk, limited by the handler (5 GB).
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/files/content"):
			r.Body = http.MaxBytesReader(w, r.Body, maxWriteBody)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/support/requests/") && strings.HasSuffix(r.URL.Path, "/files"):
			// Attachments of support requests (0.6.0): up to 10 MB.
			r.Body = http.MaxBytesReader(w, r.Body, ticketMaxFile+64<<10)
		default:
			r.Body = http.MaxBytesReader(w, r.Body, maxAPIBody)
		}
		next.ServeHTTP(w, r)
	})
}

// requestLogger logs one line per request.
func requestLogger(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			level := slog.LevelInfo
			switch {
			case ww.Status() >= 500:
				level = slog.LevelError
			case r.URL.Path == "/healthz" || r.URL.Path == "/readyz":
				level = slog.LevelDebug
			}
			log.Log(r.Context(), level, "http request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.Status(),
				"bytes", ww.BytesWritten(),
				"duration_ms", time.Since(start).Milliseconds(),
				"request_id", middleware.GetReqID(r.Context()),
			)
		})
	}
}

// requestID assigns a random ID to every request (chi's default would expose
// the host name). It is returned in X-Request-Id and appears in logs and errors.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		id := hex.EncodeToString(b)
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), middleware.RequestIDKey, id)))
	})
}
