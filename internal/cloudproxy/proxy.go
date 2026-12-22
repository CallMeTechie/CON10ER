// Package cloudproxy is the Docker API filter in front of the shared hosts of
// CON10ER Cloud. Several customers use one Docker daemon; each of them only
// sees and changes the containers, networks and volumes whose names begin with
// the customer's prefix.
//
// Everything that is not explicitly allowed is refused. Objects of others are
// answered with 404, forbidden requests with 403 and a short German reason.
package cloudproxy

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
)

// Policy is what one customer may do on the host. It is read again for every
// request.
type Policy struct {
	TenantID string
	// Prefix starts the name of every object of the customer, including the
	// final "-".
	Prefix string
	// Upper limits per container, 0 = none.
	MemoryBytes, NanoCPUs, Pids int64
	// MaxContainers is the limit per Compose project, 0 = none.
	MaxContainers int
	// Runtime is forced on every container, "" = the daemon's default.
	Runtime string
	// ReadOnly allows reading only (cancelled customers).
	ReadOnly bool
	// System is for CON10ER's own helpers (edge proxy, backups), never for
	// requests that carry customer input. It still reaches nothing but the
	// networks and volumes of this customer.
	System bool
}

// Images knows which images the customer pulled on this host.
type Images interface {
	Allowed(ctx context.Context, ref string) (bool, error)
	Pulled(ctx context.Context, ref, id string) error
}

// Proxy filters the Docker API for one customer on one host.
type Proxy struct {
	policy func(context.Context) (Policy, error)
	images Images
	dial   func(context.Context) (net.Conn, error)
	log    *slog.Logger
}

// New returns a filter. dial opens a connection to the Docker API of the host.
func New(policy func(context.Context) (Policy, error), images Images, dial func(context.Context) (net.Conn, error), log *slog.Logger) *Proxy {
	return &Proxy{policy: policy, images: images, dial: dial, log: log}
}

// Dial opens a connection to the filtered API.
func (p *Proxy) Dial(_ context.Context) (net.Conn, error) {
	return nil, errors.New("cloudproxy: not available yet")
}

// ServeHTTP answers one Docker API request.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": "CON10ER Cloud: nicht erlaubt"})
}
