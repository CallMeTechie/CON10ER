package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

type ctxKey int

const (
	ctxPrincipal ctxKey = iota
	ctxRequest
	ctxActor
)

// actor acts without a signed-in principal, e.g. a webhook delivery or the
// Git poller. It appears in audit events and as author of operations.
type actor struct {
	Type string // audit actor type: webhook or system
	Name string
}

func withActor(ctx context.Context, a actor) context.Context {
	return context.WithValue(ctx, ctxActor, a)
}

// actorName is the name recorded as author of drafts, revisions and operations.
func actorName(ctx context.Context) string {
	if p, ok := principalFrom(ctx); ok {
		if p.View != nil {
			// Changes in a borrowed view carry both names.
			if p.View.S.Kind == store.ViewAsUser {
				return p.View.Operator.Username + " für " + p.User.Username
			}
			// Vendor views: "Hersteller-Support (<Name>)".
			return p.View.Operator.Username
		}
		return p.User.Username
	}
	if a, ok := ctx.Value(ctxActor).(actor); ok {
		return a.Name
	}
	return "system"
}

// principal is the signed-in user of a request.
type principal struct {
	User    store.User
	Session store.Session // zero when authenticated with an API token
	// Token is set when the request carries an API token.
	Token *store.APIToken
	// Grants are the effective permissions (roles, bindings, token scope).
	Grants *auth.Grants
	// OAuthClient is the client ID when Token belongs to an OAuth grant.
	OAuthClient string
	// View is set while the session works in a borrowed view ("Ansicht
	// übernehmen", 0.6.0): User and Grants are then those of the view.
	View *viewCtx
}

// reqInfo gives strict handlers access to the raw request and response.
type reqInfo struct {
	w      http.ResponseWriter
	r      *http.Request
	meta   auth.ClientMeta
	secure bool
}

func principalFrom(ctx context.Context) (*principal, bool) {
	p, ok := ctx.Value(ctxPrincipal).(*principal)
	return p, ok
}

func reqFrom(ctx context.Context) *reqInfo {
	ri, _ := ctx.Value(ctxRequest).(*reqInfo)
	if ri == nil {
		return &reqInfo{}
	}
	return ri
}

// httpError is returned by handlers to produce a specific error response.
type httpError struct {
	Status  int
	Code    string
	Message string
	// Limit carries the fields of plan_limit and plan_feature (CON10ER Cloud).
	Limit *planLimit
}

func (e *httpError) Error() string { return e.Message }

func errStatus(status int, code, msg string) error {
	return &httpError{Status: status, Code: code, Message: msg}
}

var (
	errUnauthenticated = errStatus(http.StatusUnauthorized, "unauthenticated", "sign in required")
	errForbidden       = errStatus(http.StatusForbidden, "forbidden", "you do not have permission for this action")
	errNotFound        = errStatus(http.StatusNotFound, "not_found", "not found")
)

func badRequest(msg string) error { return errStatus(http.StatusBadRequest, "bad_request", msg) }

var errMFASetupRequired = errStatus(http.StatusForbidden, "mfa_setup_required",
	"Eine deiner Rollen verlangt einen zweiten Faktor. Bitte richte zuerst TOTP oder einen Passkey ein.")

var errPasswordChangeRequired = errStatus(http.StatusForbidden, "password_change_required",
	"Bitte lege zuerst ein eigenes Passwort fest (Einstellungen › Persönlich › Sicherheit)")

// requireAccount returns the signed-in principal. It is meant for endpoints
// that concern the own account and stay usable while a second factor still
// has to be set up.
func requireAccount(ctx context.Context) (*principal, error) {
	p, ok := principalFrom(ctx)
	if !ok {
		return nil, errUnauthenticated
	}
	return p, nil
}

var errSessionRequired = errStatus(http.StatusForbidden, "session_required", "Nur mit einer Anmeldesitzung möglich, nicht mit einem API-Token")

// requireSession is requireAccount for endpoints that API tokens must not use.
func requireSession(ctx context.Context) (*principal, error) {
	p, err := requireAccount(ctx)
	if err != nil {
		return nil, err
	}
	if p.Token != nil {
		return nil, errSessionRequired
	}
	return p, nil
}

// require returns the principal if it holds perm globally. With perm ""
// any signed-in user passes, unless a role demands a second factor that is
// not set up yet.
func require(ctx context.Context, perm string) (*principal, error) {
	p, err := requireAccount(ctx)
	if err != nil {
		return nil, err
	}
	if p.Grants.MFASetupRequired {
		return nil, errMFASetupRequired
	}
	if p.User.PasswordChangeRequired && p.Token == nil && p.View == nil {
		return nil, errPasswordChangeRequired
	}
	if perm != "" && !p.Grants.Has(perm) {
		return nil, errForbidden
	}
	return p, nil
}

// requireEnv returns the principal if it holds perm for an environment,
// globally or through an environment-scoped binding.
func requireEnv(ctx context.Context, perm, envID string) (*principal, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.AllowsEnv(envID) {
		// Hosts of other tenants do not exist for the caller (M35).
		return nil, errStatus(http.StatusNotFound, "not_found", "Umgebung nicht gefunden")
	}
	if !p.Grants.HasEnv(perm, envID) {
		return nil, errForbidden
	}
	return p, nil
}

// clientIP returns the client address, honouring X-Forwarded-For only from trusted proxies.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !isTrusted(host, trusted) {
		return host
	}
	// Walk X-Forwarded-For from the right, skipping trusted proxies.
	parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip := strings.TrimSpace(parts[i])
		if ip == "" {
			continue
		}
		if !isTrusted(ip, trusted) {
			return ip
		}
		host = ip
	}
	return host
}

func isTrusted(ip string, trusted []netip.Prefix) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func isHTTPS(r *http.Request, trusted []netip.Prefix) bool {
	if r.TLS != nil {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return isTrusted(host, trusted) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func isStoreNotFound(err error) bool { return errors.Is(err, store.ErrNotFound) }

func isStoreConflict(err error) bool { return errors.Is(err, store.ErrConflict) }
