package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/rfc2136"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// Wildcard certificates of CON10ER Edge (M36): one certificate for
// *.<domain> and <domain>, obtained with DNS-01. Four ways to write the
// challenge record:
//
//   - provider_api: the zone stays at the provider and CON10ER writes the
//     record through its API, with the access of the zone (M28), see
//     wildcard_provider.go.
//   - con10er_dns: the domain lies in a zone of the built-in DNS server;
//     the record is set there directly (no update protocol, no key).
//   - rfc2136: a DNS server of the customer; dynamic update signed with a
//     TSIG key that may only change _acme-challenge.
//   - cname: the zone stays at the provider; _acme-challenge.<domain> is a
//     CNAME into a zone of the built-in DNS server, where the record is set
//     (no provider token in CON10ER).
//
// Only CON10ER Edge uses them; GateControl as entrance would need its
// extension "DNS-01 für Routen-Zonen". Pro function (licence value
// wildcard_certs): without it, existing certificates keep serving until
// they expire, but nothing is set up or renewed.

const (
	wildcardSecretAAD = "edge-wildcard-tsig:"
	// wildcardChallengeTTL is how long a challenge record lives at most.
	wildcardChallengeTTL = 15 * time.Minute
)

var errWildcardNotFound = errStatus(http.StatusNotFound, "not_found", "Wildcard-Zertifikat nicht gefunden")

// wildcardTarget is the name the CNAME of a delegated domain points to:
// <domain with dashes>.acme.<zone>.
func wildcardTarget(domain, zone string) string {
	label := strings.ReplaceAll(domain, ".", "-")
	if len(label) > 63 {
		sum := sha256.Sum256([]byte(domain))
		label = label[:50] + "-" + hex.EncodeToString(sum[:6])
	}
	return label + ".acme." + zone
}

// providerLabels names the providers of zones with a wildcard at the provider.
var providerLabels = map[string]string{"cloudflare": "Cloudflare", "hetzner": "Hetzner", "inwx": "INWX", "ionos": "IONOS",
	"strato": "Strato", "desec": "deSEC", "ovh": "OVH"}

type providerCache struct {
	mu sync.Mutex
	m  map[string]providerGuess
}

type providerGuess struct {
	label string
	at    time.Time
}

var wildcardProviders = providerCache{m: map[string]providerGuess{}}

// wildcardProvider names the DNS provider of domain: from a zone with that
// name, else guessed from its name servers (cached for an hour).
func (h *handlers) wildcardProvider(ctx context.Context, domain string, zones []store.DNSZone) string {
	for _, z := range zones {
		if z.Name == domain && z.Mode != store.DNSModeAuthoritative {
			return providerLabels[z.Provider]
		}
	}
	wildcardProviders.mu.Lock()
	g, ok := wildcardProviders.m[domain]
	wildcardProviders.mu.Unlock()
	if ok && time.Since(g.at) < time.Hour {
		return g.label
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	label := h.dns.check.Provider(cctx, domain)
	wildcardProviders.mu.Lock()
	wildcardProviders.m[domain] = providerGuess{label: label, at: time.Now()}
	wildcardProviders.mu.Unlock()
	return label
}

// ownZoneFor returns the zone of the built-in DNS server domain lies in.
func ownZoneFor(domain string, zones []store.DNSZone) (store.DNSZone, bool) {
	var best store.DNSZone
	for _, z := range zones {
		if z.Mode == store.DNSModeAuthoritative && dnsserver.InZone(domain, z.Name) && len(z.Name) > len(best.Name) {
			best = z
		}
	}
	return best, best.ID != ""
}

func zoneByID(zones []store.DNSZone, id string) (store.DNSZone, bool) {
	for _, z := range zones {
		if z.ID == id {
			return z, true
		}
	}
	return store.DNSZone{}, false
}

func (h *handlers) wildcardRFC(w store.EdgeWildcard) rfc2136.Config {
	c := rfc2136.Config{Server: w.RFCServer, Zone: w.RFCZone, KeyName: w.RFCKeyName, Algorithm: w.RFCAlgorithm}
	if len(w.RFCSecret) > 0 && h.opts.Secrets != nil {
		if b, err := h.opts.Secrets.Open(w.RFCSecret, wildcardSecretAAD+w.ID); err == nil {
			c.Secret = string(b)
		}
	}
	return c
}

// ---- solvers ----

// wildcardSolver returns the DNS-01 solver of a wildcard certificate.
func (h *handlers) wildcardSolver(w store.EdgeWildcard, zones []store.DNSZone) edge.Solver {
	srv := h.dns.srv
	switch w.Method {
	case store.WildcardProvider:
		return h.providerSolver(w)
	case store.WildcardRFC2136:
		c := h.wildcardRFC(w)
		return &edge.DNS01{
			Set:   func(ctx context.Context, d, v string) error { return c.Add(ctx, edge.ChallengeName(d), v, 60) },
			Unset: func(ctx context.Context, d, v string) error { return c.Remove(ctx, edge.ChallengeName(d), v) },
			Check: func(context.Context, string) error {
				if c.Secret == "" {
					return errors.New("TSIG-Secret fehlt oder lässt sich nicht entschlüsseln: trag es neu ein")
				}
				return nil
			},
			Visible: func(ctx context.Context, d, v string) error {
				ctx, cancel := context.WithTimeout(ctx, time.Minute)
				defer cancel()
				return c.WaitVisible(ctx, edge.ChallengeName(d), v)
			},
		}
	case store.WildcardCNAME:
		z, _ := zoneByID(zones, w.ZoneID)
		target := wildcardTarget(w.Domain, z.Name)
		return &edge.DNS01{
			Set: func(_ context.Context, _, v string) error {
				srv.SetChallenge(target, v, wildcardChallengeTTL)
				return nil
			},
			Unset: func(_ context.Context, _, v string) error {
				srv.ClearChallenge(target, v)
				return nil
			},
			Check: func(ctx context.Context, d string) error {
				if z.ID == "" {
					return errors.New("die Zone im CON10ER-DNS für die Delegation gibt es nicht mehr")
				}
				if err := h.ownDNSReady(); err != nil {
					return err
				}
				return h.checkCNAME(ctx, d, target)
			},
		}
	default:
		z, _ := zoneByID(zones, w.ZoneID)
		return &edge.DNS01{
			Set: func(_ context.Context, d, v string) error {
				srv.SetChallenge(edge.ChallengeName(d), v, wildcardChallengeTTL)
				return nil
			},
			Unset: func(_ context.Context, d, v string) error {
				srv.ClearChallenge(edge.ChallengeName(d), v)
				return nil
			},
			Check: func(ctx context.Context, d string) error {
				z := z
				if fresh, err := h.opts.Store.GetDNSZone(store.Unscoped(ctx), w.ZoneID); err == nil {
					z = fresh // the state may have changed since the round
				}
				if z.ID == "" || !dnsserver.InZone(d, z.Name) {
					return fmt.Errorf("%s liegt in keiner Zone des CON10ER-DNS", d)
				}
				if err := h.ownDNSReady(); err != nil {
					return err
				}
				if z.State != store.DNSStateActive && !h.delegationVisible(ctx, z, 10*time.Minute) {
					return fmt.Errorf("die Zone %s ist noch nicht an CON10ER delegiert", z.Name)
				}
				return nil
			},
		}
	}
}

// ownDNSReady says why the built-in DNS server cannot answer challenges.
func (h *handlers) ownDNSReady() error {
	if h.opts.DNS.Disabled {
		return errors.New("der DNS-Server von CON10ER ist ausgeschaltet (CON10ER_DNS=off)")
	}
	if running, _, err := h.dns.srv.Status(); !running {
		msg := "der DNS-Server von CON10ER lauscht nicht auf Port 53"
		if err != nil {
			msg += " (" + err.Error() + ")"
		}
		return errors.New(msg)
	}
	return nil
}

// checkCNAME asks public resolvers for _acme-challenge.<domain> and
// compares with target. A wrong or missing CNAME is the message.
func (h *handlers) checkCNAME(ctx context.Context, domain, target string) error {
	name := edge.ChallengeName(domain)
	resolvers := h.dns.check.Resolvers
	if len(resolvers) > 2 {
		resolvers = resolvers[:2]
	}
	var lastErr error
	for _, r := range resolvers {
		m, _, err := h.dns.check.Query(ctx, r, name, dns.TypeCNAME, "udp")
		if err != nil {
			lastErr = err
			continue
		}
		vals, _ := dnscheck.Values(m, name, dns.TypeCNAME)
		switch {
		case len(vals) == 0:
			return fmt.Errorf("der CNAME %s ist noch nicht sichtbar (Ziel %s)", name, target)
		case !slices.Contains(vals, dnscheck.Normalize("CNAME", target)):
			return fmt.Errorf("der CNAME %s zeigt auf %s statt auf %s", name, strings.TrimSuffix(vals[0], "."), target)
		}
		return nil
	}
	if lastErr != nil {
		return fmt.Errorf("CNAME %s nicht prüfbar: %s", name, shortErr(lastErr))
	}
	return nil
}

// ---- Edge ----

// edgeWildcards are the wildcard certificates Edge obtains and serves.
func (h *handlers) edgeWildcards(ctx context.Context) []edge.Wildcard {
	list, err := h.opts.Store.ListEdgeWildcards(ctx)
	if err != nil || len(list) == 0 {
		return nil
	}
	zones, _ := h.opts.Store.ListDNSZones(ctx)
	licensed := h.licenseLimits().Has(license.WildcardCerts)
	var out []edge.Wildcard
	for _, w := range list {
		if !w.Enabled {
			continue
		}
		out = append(out, edge.Wildcard{Domain: w.Domain, Solver: h.wildcardSolver(w, zones), NoRenew: !licensed})
	}
	return out
}

// refreshEdgeWildcards hands the wildcards to Edge now (after a change),
// not only at the next round.
func (h *handlers) refreshEdgeWildcards(ctx context.Context) {
	uctx := store.Unscoped(ctx)
	if h.edge == nil || h.edge.certs == nil || h.ingressMode(uctx) != IngressEdge {
		return
	}
	h.edge.certs.SetWildcards(uctx, h.edgeWildcards(uctx))
}

// edgeCertRemoved forgets the cached state of a certificate Edge no longer needs.
func (h *handlers) edgeCertRemoved(ctx context.Context, name string) {
	uctx := store.Unscoped(ctx)
	if h.ingressMode(uctx) != IngressEdge {
		return
	}
	_ = h.opts.Store.DeleteProxyCertificate(uctx, name)
}

// ---- REST ----

func (h *handlers) toAPIWildcard(ctx context.Context, w store.EdgeWildcard, zones []store.DNSZone, certs []store.ProxyCertificate,
	rts []store.ProxyRoute) api.EdgeWildcard {
	out := api.EdgeWildcard{Id: w.ID, Domain: w.Domain, Method: api.EdgeWildcardMethod(w.Method), Enabled: w.Enabled,
		ChallengeName: edge.ChallengeName(w.Domain), CreatedBy: w.CreatedBy, CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
		Certificate: api.EdgeWildcardCertificate{Status: api.EdgeWildcardCertificateStatusNone}}
	if z, ok := zoneByID(zones, w.ZoneID); ok {
		out.ZoneId, out.ZoneName = ptr(z.ID), ptr(z.Name)
		if w.Method == store.WildcardCNAME {
			out.CnameTarget = ptr(wildcardTarget(w.Domain, z.Name))
		}
	}
	if z, ok := zoneByID(zones, w.ZoneID); ok && w.Method == store.WildcardProvider {
		out.Provider = nonEmpty(providerLabels[z.Provider])
	} else if w.Method != store.WildcardOwnDNS {
		out.Provider = nonEmpty(h.wildcardProvider(ctx, w.Domain, zones))
	}
	if w.Method == store.WildcardRFC2136 {
		out.Rfc2136 = &api.EdgeWildcardRfc2136{Server: w.RFCServer, Zone: nonEmpty(w.RFCZone), KeyName: w.RFCKeyName,
			Algorithm: api.EdgeWildcardRfc2136Algorithm(w.RFCAlgorithm), HasSecret: len(w.RFCSecret) > 0}
	}
	now := time.Now()
	name := edge.WildcardName(w.Domain)
	for _, c := range certs {
		if c.Name != name {
			continue
		}
		st := certStatus(c, now)
		if st == "paused" {
			st = "pending"
		}
		out.Certificate = api.EdgeWildcardCertificate{Status: api.EdgeWildcardCertificateStatus(st), NotAfter: c.NotAfter,
			Issuer: nonEmpty(c.Issuer), Error: nonEmpty(c.LastError), LastAttempt: c.LastAttempt}
	}
	switch {
	case !w.Enabled:
		out.State = api.EdgeWildcardStateSetup
	case out.Certificate.Status == api.EdgeWildcardCertificateStatusNone:
		out.State = api.EdgeWildcardStatePending
	default:
		out.State = api.EdgeWildcardState(out.Certificate.Status)
	}
	if w.LastCheck != "" {
		var c api.EdgeWildcardCheck
		if json.Unmarshal([]byte(w.LastCheck), &c) == nil {
			out.LastCheck = &c
		}
	}
	n := 0
	for _, r := range rts {
		if r.Kind == routes.KindHTTP && r.TLSMode != routes.TLSNone && edge.Covers(w.Domain, r.Hostname) {
			n++
		}
	}
	out.Routes = ptr(n)
	return out
}

func (h *handlers) wildcardResponse(ctx context.Context, w store.EdgeWildcard) api.EdgeWildcard {
	zones, _ := h.opts.Store.ListDNSZones(store.Unscoped(ctx))
	certs, _ := h.opts.Store.ListProxyCertificates(ctx)
	rts, _ := h.opts.Store.ListProxyRoutes(ctx, "")
	return h.toAPIWildcard(ctx, w, zones, certs, rts)
}

func (h *handlers) ListEdgeWildcards(ctx context.Context, _ api.ListEdgeWildcardsRequestObject) (api.ListEdgeWildcardsResponseObject, error) {
	if _, err := require(ctx, auth.PermDNSRead); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListEdgeWildcards(ctx)
	if err != nil {
		return nil, err
	}
	zones, _ := h.opts.Store.ListDNSZones(store.Unscoped(ctx))
	certs, _ := h.opts.Store.ListProxyCertificates(ctx)
	rts, _ := h.opts.Store.ListProxyRoutes(ctx, "")
	running, _, _ := h.dns.srv.Status()
	out := api.EdgeWildcardList{Licensed: h.licenseLimits().Has(license.WildcardCerts),
		Ingress: api.EdgeWildcardListIngress(h.ingressMode(store.Unscoped(ctx))), DnsServerRunning: running, Items: []api.EdgeWildcard{}}
	for _, w := range list {
		out.Items = append(out.Items, h.toAPIWildcard(ctx, w, zones, certs, rts))
	}
	return api.ListEdgeWildcards200JSONResponse(out), nil
}

// applyWildcardInput validates the way and sets it on w.
func (h *handlers) applyWildcardInput(ctx context.Context, w *store.EdgeWildcard, in api.EdgeWildcardInput) error {
	zones, err := h.opts.Store.ListDNSZones(ctx)
	if err != nil {
		return err
	}
	w.Method = string(in.Method)
	zoneID := strings.TrimSpace(deref(in.ZoneId))
	switch w.Method {
	case store.WildcardOwnDNS:
		z, ok := ownZoneFor(w.Domain, zones)
		if zoneID != "" {
			if zz, found := zoneByID(zones, zoneID); found && zz.Mode == store.DNSModeAuthoritative && dnsserver.InZone(w.Domain, zz.Name) {
				z, ok = zz, true
			} else {
				return badRequest(w.Domain + " liegt nicht in dieser Zone des CON10ER-DNS")
			}
		}
		if !ok {
			return badRequest(w.Domain + " liegt in keiner Zone des CON10ER-DNS. Nimm den Weg „Beim Anbieter per API“, die CNAME-Delegation oder RFC 2136.")
		}
		w.ZoneID = z.ID
		w.RFCServer, w.RFCZone, w.RFCKeyName, w.RFCAlgorithm, w.RFCSecret = "", "", "", "", nil
	case store.WildcardProvider:
		z, ok := providerZoneFor(w.Domain, zones)
		if zoneID != "" {
			z, ok = zoneByID(zones, zoneID)
			ok = ok && z.Mode == store.DNSModeProvider && dnsserver.InZone(w.Domain, z.Name)
		}
		if !ok {
			return badRequest("Für " + w.Domain + " ist noch keine Zone beim Anbieter eingerichtet: leg sie mit Anbieter und API-Zugang an")
		}
		if !dnsprovider.HasAPI(z.Provider) {
			return badRequest("Für den Anbieter der Zone " + z.Name + " gibt es keine API-Anbindung. Nimm die CNAME-Delegation oder RFC 2136.")
		}
		w.ZoneID = z.ID
		w.RFCServer, w.RFCZone, w.RFCKeyName, w.RFCAlgorithm, w.RFCSecret = "", "", "", "", nil
	case store.WildcardCNAME:
		var z store.DNSZone
		ok := false
		if zoneID != "" {
			z, ok = zoneByID(zones, zoneID)
			ok = ok && z.Mode == store.DNSModeAuthoritative
		} else {
			for _, x := range zones {
				if x.Mode == store.DNSModeAuthoritative {
					z, ok = x, true
					break
				}
			}
		}
		if !ok {
			return badRequest("Für die CNAME-Delegation braucht CON10ER eine eigene Zone (DNS & Zertifikate › DNS einrichten, " +
				"Weg „CON10ER als DNS-Server“)")
		}
		if dnsserver.InZone(w.Domain, z.Name) {
			return badRequest(w.Domain + " liegt selbst im CON10ER-DNS: nimm den Weg „Zone im CON10ER-DNS“")
		}
		w.ZoneID = z.ID
		w.RFCServer, w.RFCZone, w.RFCKeyName, w.RFCAlgorithm, w.RFCSecret = "", "", "", "", nil
	case store.WildcardRFC2136:
		r := in.Rfc2136
		if r == nil {
			return badRequest("rfc2136: DNS-Server und TSIG-Schlüssel fehlen")
		}
		alg, _ := rfc2136.Algorithm(string(deref(r.Algorithm)))
		cfg := rfc2136.Config{Server: strings.TrimSpace(r.Server), Zone: strings.TrimSuffix(strings.ToLower(strings.TrimSpace(deref(r.Zone))), "."),
			KeyName: strings.TrimSuffix(strings.TrimSpace(r.KeyName), "."), Algorithm: strings.TrimSuffix(alg, "."),
			Secret: strings.TrimSpace(deref(r.Secret))}
		keep := cfg.Secret == "" && w.Method == store.WildcardRFC2136 && len(w.RFCSecret) > 0
		check := cfg
		if keep {
			check.Secret = "kept"
		}
		if err := check.Validate(); err != nil {
			return badRequest("rfc2136: " + err.Error())
		}
		if cfg.Zone != "" && !dnsserver.InZone(w.Domain, cfg.Zone) {
			return badRequest("rfc2136: " + w.Domain + " liegt nicht in der Zone " + cfg.Zone)
		}
		if cfg.Secret != "" {
			if _, err := base64.StdEncoding.DecodeString(cfg.Secret); err != nil {
				return badRequest("rfc2136: das TSIG-Secret ist kein Base64")
			}
			if h.opts.Secrets == nil {
				return errStatus(http.StatusConflict, "no_secret_key", "Kein Schlüssel für Secrets konfiguriert: das TSIG-Secret lässt sich nicht verschlüsselt speichern")
			}
			w.RFCSecret = h.opts.Secrets.Seal([]byte(cfg.Secret), wildcardSecretAAD+w.ID)
		}
		w.ZoneID = ""
		w.RFCServer, w.RFCZone, w.RFCKeyName, w.RFCAlgorithm = cfg.Server, cfg.Zone, cfg.KeyName, cfg.Algorithm
	default:
		return badRequest("method muss provider_api, con10er_dns, rfc2136 oder cname sein")
	}
	if in.Enabled != nil {
		w.Enabled = *in.Enabled
	}
	return nil
}

func wildcardDetails(w store.EdgeWildcard) map[string]any {
	d := map[string]any{"domain": w.Domain, "method": w.Method, "enabled": w.Enabled}
	if w.ZoneID != "" {
		d["zoneId"] = w.ZoneID
	}
	if w.Method == store.WildcardRFC2136 {
		d["server"], d["zone"], d["keyName"], d["algorithm"] = w.RFCServer, w.RFCZone, w.RFCKeyName, w.RFCAlgorithm
	}
	return d
}

func (h *handlers) CreateEdgeWildcard(ctx context.Context, req api.CreateEdgeWildcardRequestObject) (api.CreateEdgeWildcardResponseObject, error) {
	if _, err := require(ctx, auth.PermDNSManage); err != nil {
		return nil, err
	}
	if err := h.requireFeature(license.WildcardCerts); err != nil {
		h.audit(ctx, auditEntry{Action: "edge.wildcard.create", ResourceType: "edge_wildcard", ResourceName: deref(req.Body.Domain),
			Outcome: outcomeDenied, Details: map[string]any{"reason": "license"}})
		return nil, err
	}
	domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(deref(req.Body.Domain))), ".")
	domain = strings.TrimPrefix(domain, "*.")
	if err := dnsserver.ValidZoneName(domain); err != nil {
		return nil, badRequest("domain: " + err.Error())
	}
	if err := h.checkWildcardOwner(ctx, tenantOfCtx(ctx), domain); err != nil {
		return nil, err
	}
	now := time.Now()
	w := store.EdgeWildcard{ID: uuid.NewString(), Domain: domain, CreatedBy: actorName(ctx), CreatedAt: now, UpdatedBy: actorName(ctx),
		UpdatedAt: now}
	if err := h.applyWildcardInput(ctx, &w, *req.Body); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateEdgeWildcard(ctx, w); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Für "+domain+" gibt es schon ein Wildcard-Zertifikat")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "edge.wildcard.create", ResourceType: "edge_wildcard", ResourceID: w.ID, ResourceName: "*." + domain,
		Outcome: outcomeSuccess, Details: wildcardDetails(w)})
	h.kickEdge()
	return api.CreateEdgeWildcard201JSONResponse(h.wildcardResponse(ctx, w)), nil
}

func (h *handlers) loadWildcard(ctx context.Context, perm, id string) (store.EdgeWildcard, error) {
	if _, err := require(ctx, perm); err != nil {
		return store.EdgeWildcard{}, err
	}
	w, err := h.opts.Store.GetEdgeWildcard(ctx, id)
	if isStoreNotFound(err) {
		return w, errWildcardNotFound
	}
	return w, err
}

func (h *handlers) UpdateEdgeWildcard(ctx context.Context, req api.UpdateEdgeWildcardRequestObject) (api.UpdateEdgeWildcardResponseObject, error) {
	w, err := h.loadWildcard(ctx, auth.PermDNSManage, req.WildcardId)
	if err != nil {
		return nil, err
	}
	if err := h.requireFeature(license.WildcardCerts); err != nil {
		h.audit(ctx, auditEntry{Action: "edge.wildcard.update", ResourceType: "edge_wildcard", ResourceID: w.ID, ResourceName: "*." + w.Domain,
			Outcome: outcomeDenied, Details: map[string]any{"reason": "license"}})
		return nil, err
	}
	old := w
	if err := h.applyWildcardInput(ctx, &w, *req.Body); err != nil {
		return nil, err
	}
	w.UpdatedBy, w.UpdatedAt = actorName(ctx), time.Now()
	if old.Method != w.Method || old.ZoneID != w.ZoneID || old.RFCServer != w.RFCServer || old.RFCKeyName != w.RFCKeyName {
		w.LastCheck = ""
		_ = h.opts.Store.SetEdgeWildcardCheck(ctx, w.ID, "")
	}
	if err := h.opts.Store.UpdateEdgeWildcard(ctx, w); err != nil {
		return nil, err
	}
	d := wildcardDetails(w)
	d["old"] = wildcardDetails(old)
	d["secretChanged"] = req.Body.Rfc2136 != nil && deref(req.Body.Rfc2136.Secret) != ""
	h.audit(ctx, auditEntry{Action: "edge.wildcard.update", ResourceType: "edge_wildcard", ResourceID: w.ID, ResourceName: "*." + w.Domain,
		Outcome: outcomeSuccess, Details: d})
	h.refreshEdgeWildcards(ctx)
	if h.edge != nil && h.edge.certs != nil && w.Enabled {
		h.edge.certs.Retry(edge.WildcardName(w.Domain)) // the new way is tried at once
	}
	h.kickEdge()
	return api.UpdateEdgeWildcard200JSONResponse(h.wildcardResponse(ctx, w)), nil
}

func (h *handlers) DeleteEdgeWildcard(ctx context.Context, req api.DeleteEdgeWildcardRequestObject) (api.DeleteEdgeWildcardResponseObject, error) {
	w, err := h.loadWildcard(ctx, auth.PermDNSManage, req.WildcardId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteEdgeWildcard(ctx, w.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "edge.wildcard.delete", ResourceType: "edge_wildcard", ResourceID: w.ID, ResourceName: "*." + w.Domain,
		Outcome: outcomeSuccess, Details: wildcardDetails(w)})
	h.refreshEdgeWildcards(ctx)
	h.kickEdge()
	return api.DeleteEdgeWildcard204Response{}, nil
}

func (h *handlers) IssueEdgeWildcard(ctx context.Context, req api.IssueEdgeWildcardRequestObject) (api.IssueEdgeWildcardResponseObject, error) {
	w, err := h.loadWildcard(ctx, auth.PermDNSManage, req.WildcardId)
	if err != nil {
		return nil, err
	}
	entry := auditEntry{Action: "edge.wildcard.issue", ResourceType: "edge_wildcard", ResourceID: w.ID, ResourceName: "*." + w.Domain,
		Outcome: outcomeSuccess, Details: wildcardDetails(w)}
	if err := h.requireFeature(license.WildcardCerts); err != nil {
		entry.Outcome, entry.Details = outcomeDenied, map[string]any{"reason": "license"}
		h.audit(ctx, entry)
		return nil, err
	}
	if mode := h.ingressMode(store.Unscoped(ctx)); mode != IngressEdge {
		entry.Outcome, entry.Details = outcomeDenied, map[string]any{"reason": "ingress", "ingress": mode}
		h.audit(ctx, entry)
		return nil, errStatus(http.StatusConflict, "ingress_not_edge", "Wildcard-Zertifikate holt nur CON10ER Edge. Mit GateControl als "+
			"Eingang bräuchte GateControl die Erweiterung „DNS-01 für Routen-Zonen“ (Domains › Eingang).")
	}
	if !w.Enabled {
		w.Enabled, w.UpdatedBy, w.UpdatedAt = true, actorName(ctx), time.Now()
		if err := h.opts.Store.UpdateEdgeWildcard(ctx, w); err != nil {
			return nil, err
		}
	}
	h.audit(ctx, entry)
	h.refreshEdgeWildcards(ctx)
	if h.edge != nil && h.edge.certs != nil {
		h.edge.certs.Retry(edge.WildcardName(w.Domain))
	}
	h.kickEdge()
	return api.IssueEdgeWildcard200JSONResponse(h.wildcardResponse(ctx, w)), nil
}

// ---- live check ----

func (h *handlers) CheckEdgeWildcard(ctx context.Context, req api.CheckEdgeWildcardRequestObject) (api.CheckEdgeWildcardResponseObject, error) {
	w, err := h.loadWildcard(ctx, auth.PermDNSRead, req.WildcardId)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	zones, _ := h.opts.Store.ListDNSZones(store.Unscoped(ctx))
	var res dnsCheckResult
	switch w.Method {
	case store.WildcardProvider:
		res = h.checkWildcardProvider(ctx, w)
	case store.WildcardRFC2136:
		res = h.checkWildcardRFC(ctx, w)
	case store.WildcardCNAME:
		res = h.checkWildcardCNAME(ctx, w, zones)
	default:
		res = h.checkWildcardOwn(ctx, w, zones)
	}
	res.CheckedAt = time.Now().UTC()
	z := res.toAPI()
	out := api.EdgeWildcardCheck{CheckedAt: z.CheckedAt, Ok: z.Ok, Message: z.Message, Servers: z.Servers, Rows: z.Rows, Items: z.Items}
	if b, err := json.Marshal(out); err == nil {
		_ = h.opts.Store.SetEdgeWildcardCheck(store.Unscoped(ctx), w.ID, string(b))
	}
	return api.CheckEdgeWildcard200JSONResponse(out), nil
}

func errItem(id string, err error) checkItem {
	if err != nil {
		return checkItem{ID: id, State: "error", Detail: err.Error()}
	}
	return checkItem{ID: id, State: "ok"}
}

// testTXT serves a unique value at name and asks the resolvers for it at
// asked (the same name or the CNAME in front of it).
func (h *handlers) testTXT(ctx context.Context, name, asked string, servers []dnscheck.Server) dnscheck.Row {
	token := randomLabel("c10-probe-")
	h.dns.srv.SetChallenge(name, token, 3*time.Minute)
	defer h.dns.srv.ClearChallenge(name, token)
	return h.dns.check.Check(ctx, []dnscheck.Expect{{Name: asked, Type: "TXT", Values: []string{token}}}, servers)[0]
}

func (h *handlers) checkWildcardOwn(ctx context.Context, w store.EdgeWildcard, zones []store.DNSZone) dnsCheckResult {
	res := dnsCheckResult{}
	srvItem := errItem("dns_server", h.ownDNSReady())
	z, ok := zoneByID(zones, w.ZoneID)
	deleg := checkItem{ID: "delegation", State: "ok", Name: z.Name}
	switch {
	case !ok:
		deleg.State, deleg.Detail = "error", "Zone nicht gefunden"
	case z.State != store.DNSStateActive && !h.delegationVisible(ctx, z, 2*time.Minute):
		deleg.State, deleg.Detail = "warning", "Delegation noch nicht sichtbar"
	}
	res.Items = []checkItem{srvItem, deleg}
	res.Servers = slices.Clone(h.dns.check.Resolvers)
	name := edge.ChallengeName(w.Domain)
	if srvItem.State == "ok" {
		res.Rows = []dnscheck.Row{h.testTXT(ctx, name, name, res.Servers)}
	}
	res.OK = srvItem.State == "ok" && deleg.State == "ok" && len(res.Rows) == 1 && res.Rows[0].Visible > 0
	return res
}

func (h *handlers) checkWildcardCNAME(ctx context.Context, w store.EdgeWildcard, zones []store.DNSZone) dnsCheckResult {
	res := dnsCheckResult{}
	z, ok := zoneByID(zones, w.ZoneID)
	if !ok {
		res.Message = "Die Zone im CON10ER-DNS für die Delegation gibt es nicht mehr"
		return res
	}
	target := wildcardTarget(w.Domain, z.Name)
	name := edge.ChallengeName(w.Domain)
	resolvers := slices.Clone(h.dns.check.Resolvers)
	servers := slices.Clone(resolvers)
	authIdx := -1
	if _, ps, err := h.dns.check.ParentServers(ctx, name); err == nil && len(ps) > 0 {
		servers = append(servers, ps[0])
		authIdx = len(servers) - 1
	}
	res.Servers = servers
	cname := h.dns.check.Check(ctx, []dnscheck.Expect{{Name: name, Type: "CNAME", Values: []string{target}}}, servers)[0]
	srvErr := h.ownDNSReady()
	var txt dnscheck.Row
	if srvErr == nil {
		txt = h.testTXT(ctx, target, name, resolvers)
	} else {
		txt = dnscheck.Row{Expect: dnscheck.Expect{Name: name, Type: "TXT", Values: []string{}}}
		for _, s := range resolvers {
			txt.Cells = append(txt.Cells, dnscheck.Cell{Server: s.Label, State: dnscheck.StateError, Error: srvErr.Error()})
		}
		txt.Total = len(txt.Cells)
		res.Message = srvErr.Error()
	}
	if authIdx >= 0 {
		// The provider only hands out the CNAME; the TXT record behind it
		// comes from CON10ER. Its cell repeats the CNAME result.
		c := cname.Cells[authIdx]
		txt.Cells = append(txt.Cells, dnscheck.Cell{Server: c.Server, State: c.State, Ms: c.Ms, Error: c.Error})
		txt.Total++
		if c.State == dnscheck.StateOK && txt.Visible > 0 {
			txt.Visible++
		}
	}
	res.Rows = []dnscheck.Row{cname, txt}
	for _, c := range cname.Cells {
		if c.State == dnscheck.StateDifferent && len(c.Values) > 0 {
			res.Message = fmt.Sprintf("Der CNAME zeigt bei %s auf %s statt auf %s", c.Server, strings.TrimSuffix(c.Values[0], "."), target)
			break
		}
	}
	authOK := cname.Visible >= 2
	if authIdx >= 0 {
		authOK = cname.Cells[authIdx].State == dnscheck.StateOK
	}
	res.OK = srvErr == nil && authOK && txt.Visible > 0
	return res
}

func (h *handlers) checkWildcardRFC(ctx context.Context, w store.EdgeWildcard) dnsCheckResult {
	res := dnsCheckResult{}
	c := h.wildcardRFC(w)
	if c.Secret == "" {
		res.Message = "TSIG-Secret fehlt oder lässt sich nicht entschlüsseln: trag es neu ein"
		res.Items = []checkItem{{ID: "update", State: "error", Detail: res.Message}}
		return res
	}
	c.Timeout = 8 * time.Second
	name := edge.ChallengeName(w.Domain)
	zone, err := c.FindZone(ctx, name)
	zi := errItem("zone", err)
	zi.Server, zi.Name = c.Addr(), strings.TrimSuffix(zone, ".")
	res.Items = append(res.Items, zi)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	c.Zone = zone
	token := randomLabel("c10-probe-")
	err = c.Add(ctx, name, token, 30)
	up := errItem("update", err)
	up.Name, up.Type, up.Server = name, "TXT", c.Addr()
	res.Items = append(res.Items, up)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = c.WaitVisible(vctx, name, token)
	cancel()
	vis := errItem("visible", err)
	vis.Name, vis.Type, vis.Server = name, "TXT", c.Addr()
	rm := errItem("cleanup", c.Remove(context.WithoutCancel(ctx), name, token))
	rm.Name = name
	res.Items = append(res.Items, vis, rm)
	res.OK = vis.State == "ok" && rm.State == "ok"
	if !res.OK {
		res.Message = firstNonEmpty(vis.Detail, rm.Detail)
	}
	return res
}

func firstNonEmpty(list ...string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}
