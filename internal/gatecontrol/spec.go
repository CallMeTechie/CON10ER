package gatecontrol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"github.com/callmetechie/con10er/internal/routes"
)

// Item is a route of CON10ER with what the mapping needs from outside:
// the GateControl ID of the gateway of its host (0: the host has no
// gateway) and the resolved target.
type Item struct {
	Route     routes.Route
	GatewayID int
	Target    Target
}

// BuildResult are the route specs for PUT routes plus, per CON10ER route,
// the external_ref it is sent under ("" when it is left out) and why a
// route cannot be applied as asked.
type BuildResult struct {
	Specs    []RouteSpec
	Ref      map[string]string // route ID → external_ref
	Problems map[string]string // route ID → explanation
}

// Hash identifies the specs (stable order) to skip unchanged syncs.
func (b BuildResult) Hash() string {
	raw, _ := json.Marshal(b.Specs)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}

// Build maps CON10ER routes to GateControl route specs:
//
//   - An HTTP hostname is one route in GateControl (one Caddy route per
//     domain). The route without path is its default target and carries
//     the options; routes of the same hostname with a path become its
//     paths (longest prefix wins in the gateway). Path routes without a
//     route without path, or on another host, are left out.
//   - A TCP route is an L4 route on its entry port (plain TCP forward).
//   - Disabled routes are sent with enabled false (GateControl keeps their
//     protection settings); routes of hosts without gateway are left out.
//   - TLS none turns the HTTPS redirect and HSTS off.
//   - From contract V0.2 on (v02): http.waf from the route or the default,
//     l4.tls terminate for TCP routes with TLS auto (TLS by GateControl).
//     Without V0.2 a TCP route with TLS auto cannot work and is left out.
func Build(items []Item, def routes.Defaults, v02 bool) BuildResult {
	res := BuildResult{Ref: map[string]string{}, Problems: map[string]string{}}
	byHost := map[string][]Item{}
	var hosts []string
	for _, it := range items {
		r := it.Route
		if it.GatewayID == 0 {
			res.Problems[r.ID] = "Der Host hat kein Gateway: die Route ist nur gespeichert"
			continue
		}
		if r.Kind == routes.KindTCP {
			l4 := &L4Spec{Protocol: "tcp", ListenPort: r.EntryPort, Target: it.Target}
			switch {
			case r.TLS == routes.TLSAuto && !v02:
				res.Problems[r.ID] = "TLS durch GateControl für TCP braucht GateControl mit con10er-v0.2"
				continue
			case r.TLS == routes.TLSAuto:
				l4.TLS = "terminate"
			case v02:
				l4.TLS = "none"
			}
			res.Specs = append(res.Specs, RouteSpec{ExternalRef: r.ID, Domain: r.Hostname, Type: "l4", GatewayID: it.GatewayID,
				Enabled: r.Enabled, L4: l4})
			res.Ref[r.ID] = r.ID
			continue
		}
		if _, ok := byHost[r.Hostname]; !ok {
			hosts = append(hosts, r.Hostname)
		}
		byHost[r.Hostname] = append(byHost[r.Hostname], it)
	}
	sort.Strings(hosts)
	for _, host := range hosts {
		group := byHost[host]
		mainIdx := slices.IndexFunc(group, func(it Item) bool { return it.Route.PathPrefix == "" })
		if mainIdx < 0 {
			for _, it := range group {
				res.Problems[it.Route.ID] = "Für " + host + " fehlt eine Route ohne Pfad: GateControl braucht ein Standardziel je Hostname"
			}
			continue
		}
		main := group[mainIdx]
		r := main.Route
		tls := r.TLS != routes.TLSNone
		maxBody := def.MaxUploadMB
		if r.Options.MaxUploadMB != nil {
			maxBody = *r.Options.MaxUploadMB
		}
		h := &HTTPSpec{Target: main.Target, Paths: []PathSpec{}, BackendHTTPS: r.Options.BackendHTTPS,
			HTTPSRedirect: tls && routes.BoolOr(r.Options.RedirectHTTPS, def.RedirectHTTPS),
			HSTS:          tls && routes.BoolOr(r.Options.HSTS, def.HSTS), MaxBodyMB: maxBody, RouteLogin: r.RouteLogin, IPAllow: []string{}}
		if v02 {
			waf := routes.BoolOr(r.Options.WAF, def.WAF)
			h.WAF = &waf
		}
		for _, c := range r.Options.IPAllow {
			if p, err := routes.ParseCIDR(strings.TrimSpace(c)); err == nil && !slices.Contains(h.IPAllow, p.String()) {
				h.IPAllow = append(h.IPAllow, p.String())
			}
		}
		res.Ref[r.ID] = r.ID
		for i, it := range group {
			if i == mainIdx {
				continue
			}
			pr := it.Route
			switch {
			case it.GatewayID != main.GatewayID:
				res.Problems[pr.ID] = "Die Route ohne Pfad für " + host + " liegt auf einem anderen Host"
				continue
			case !pr.Enabled:
				res.Ref[pr.ID] = r.ID
				continue
			}
			h.Paths = append(h.Paths, PathSpec{Prefix: pr.PathPrefix, Target: it.Target, StripPrefix: pr.StripPrefix})
			res.Ref[pr.ID] = r.ID
		}
		sort.Slice(h.Paths, func(i, j int) bool { return h.Paths[i].Prefix < h.Paths[j].Prefix })
		res.Specs = append(res.Specs, RouteSpec{ExternalRef: r.ID, Domain: host, Type: "http", GatewayID: main.GatewayID,
			Enabled: r.Enabled, HTTP: h})
	}
	sort.Slice(res.Specs, func(i, j int) bool { return res.Specs[i].ExternalRef < res.Specs[j].ExternalRef })
	return res
}
