package server

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/tlsserve"
)

// Names CON10ER itself is reached by over Edge. Every hostname that points
// to the server arrives at Edge; without a route only these names (and
// local ones, see edge.LocalName) get the web interface and the API. Known
// names are
//
//   - the public address (CON10ER_PUBLIC_URL),
//   - the domains of the server's own Let's Encrypt certificate,
//   - the names of a custom certificate of the server (wildcards aside), and
//   - the additional names of the settings of Edge.
//
// Only the public address, the Let's Encrypt domains and the additional
// names say that CON10ER has a public name at all: without one of them
// nothing is limited, so the first setup works under every name.

// settingEdgePublicHost keeps the host of the public address last seen: when
// it changes, the old one becomes an additional name.
const settingEdgePublicHost = "edge.publicHost"

// maxManagementNames bounds the additional names.
const maxManagementNames = 20

// publicHost is the host of the public address, "" when there is none or it
// is no public name.
func (h *handlers) publicHost() string {
	u, err := url.Parse(h.opts.PublicURL)
	if err != nil {
		return ""
	}
	host := normDomain(u.Hostname())
	if edge.LocalName(host) {
		return ""
	}
	return host
}

// edgeNames returns the names CON10ER itself is reached by.
func (h *handlers) edgeNames(ctx context.Context, s edgeSettings) (edge.Names, error) {
	var n edge.Names
	add := func(names ...string) (public bool) {
		for _, x := range names {
			x = normDomain(x)
			if x == "" || strings.HasPrefix(x, "*.") {
				continue
			}
			if !slices.Contains(n.Hosts, x) {
				n.Hosts = append(n.Hosts, x)
			}
			public = public || !edge.LocalName(x)
		}
		return public
	}
	n.Restrict = add(h.publicHost())
	n.Restrict = add(s.ManagementNames...) || n.Restrict
	if m := h.opts.TLS; m != nil {
		ts, err := m.LoadSettings(ctx)
		if err != nil {
			return n, err
		}
		switch ts.Mode {
		case tlsserve.ModeACME:
			n.Restrict = add(ts.ACMEDomains...) || n.Restrict
		case tlsserve.ModeCustom:
			if c := m.Status(ctx).Certificate; c != nil {
				add(c.SANs...)
			}
		}
	}
	return n, nil
}

// applyEdgeNames tells Edge the names of CON10ER. When they cannot be read
// it keeps the ones it has.
func (h *handlers) applyEdgeNames(ctx context.Context, s edgeSettings) {
	n, err := h.edgeNames(ctx, s)
	if err != nil {
		h.log.Warn("edge: names of CON10ER unknown, keeping the last ones", "error", err)
		return
	}
	h.edge.srv.SetNames(n)
}

// keepOldPublicHost remembers the public address. After a change the old one
// stays an additional name of CON10ER, so that bookmarks, webhooks and a new
// address that does not work yet lock nobody out; it can be removed in the
// settings of the entrance.
func (h *handlers) keepOldPublicHost(ctx context.Context) error {
	host := h.publicHost()
	old, _, err := h.opts.Store.LookupSetting(ctx, settingEdgePublicHost)
	if err != nil || host == "" || host == old {
		return err
	}
	s, err := h.readEdgeSettings(ctx)
	if err != nil {
		return err // never write the defaults over settings that could not be read
	}
	if old != "" && !slices.Contains(s.ManagementNames, old) && len(s.ManagementNames) < maxManagementNames {
		s.ManagementNames = append(s.ManagementNames, old)
		if err := h.saveEdgeSettings(ctx, s); err != nil {
			return err
		}
		h.log.Info("edge: public address changed, the old name still reaches CON10ER", "old", old, "new", host)
		h.audit(ctx, auditEntry{Action: "ingress.update", ResourceType: "ingress", ResourceName: IngressEdge, Outcome: outcomeSuccess,
			Details: map[string]any{"publicHost": host, "managementNameAdded": old}})
	}
	return h.opts.Store.SetSetting(ctx, settingEdgePublicHost, host)
}

// cleanManagementNames checks the additional names of a request.
func cleanManagementNames(in []string) ([]string, error) {
	out := []string{}
	for _, x := range in {
		x = normDomain(x)
		if x == "" || slices.Contains(out, x) {
			continue
		}
		if !routes.ValidHostname(x) || strings.HasPrefix(x, "*.") {
			return nil, badRequest("Weitere Adressen der Oberfläche: kein gültiger Hostname (ohne https:// und ohne *): " + truncate(x, 100))
		}
		out = append(out, x)
	}
	if len(out) > maxManagementNames {
		return nil, badRequest("Weitere Adressen der Oberfläche: höchstens 20")
	}
	return out, nil
}

// managementClaims are the names of CON10ER as names of the operator, which
// no other tenant may use.
func (h *handlers) managementClaims(ctx context.Context) []store.NameClaim {
	n, _ := h.edgeNames(ctx, h.loadEdgeSettings(ctx))
	out := make([]store.NameClaim, 0, len(n.Hosts))
	for _, x := range n.Hosts {
		out = append(out, store.NameClaim{Name: x, TenantID: store.DefaultTenantID})
	}
	return out
}
