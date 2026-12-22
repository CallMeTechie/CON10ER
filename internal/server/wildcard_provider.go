package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/store"
)

// The way provider_api of a wildcard certificate: CON10ER writes the TXT
// record _acme-challenge.<domain> through the API of the DNS provider, waits
// until every authoritative name server hands it out and removes it again.
// The access is that of the zone at the provider (dns_zones, mode provider);
// the wildcard only points to it. Other TXT records under the name belong to
// somebody else and are never touched.

const (
	providerCallTimeout = time.Minute
	// probePrefix marks the values of the live check, so that one left
	// behind by a restart can be removed later.
	probePrefix = "c10-probe-"
	// probeMaxAge is how long the live check leaves its value in place:
	// providers need up to a few minutes to publish it.
	probeMaxAge = 10 * time.Minute
)

// providerWait is how long and how often to look for a record.
type providerWait struct{ limit, check, pause time.Duration }

func (h *handlers) providerWait() providerWait {
	if w := h.opts.DNS.providerWait; w.limit > 0 {
		return w
	}
	return providerWait{limit: 3 * time.Minute, check: 10 * time.Second, pause: 3 * time.Second}
}

// dnsProbe is the value of a running live check.
type dnsProbe struct {
	mu     sync.Mutex
	zoneID string
	value  string
	since  time.Time
	timer  *time.Timer
}

// providerZoneFor returns the zone at a provider domain lies in, the
// closest one.
func providerZoneFor(domain string, zones []store.DNSZone) (store.DNSZone, bool) {
	var best store.DNSZone
	for _, z := range zones {
		if z.Mode == store.DNSModeProvider && dnsserver.InZone(domain, z.Name) && len(z.Name) > len(best.Name) {
			best = z
		}
	}
	return best, best.ID != ""
}

// plainError drops the HTTP status of an error, for messages.
func plainError(err error) error {
	var he *httpError
	if errors.As(err, &he) {
		return errors.New(he.Message)
	}
	return err
}

// challengeProvider opens the API access of a wildcard, as it is stored now.
func (h *handlers) challengeProvider(ctx context.Context, w store.EdgeWildcard) (dnsprovider.Provider, store.DNSZone, error) {
	z, err := h.opts.Store.GetDNSZone(store.Unscoped(ctx), w.ZoneID)
	switch {
	case isStoreNotFound(err), err == nil && w.TenantID != "" && z.TenantID != w.TenantID:
		return nil, z, errors.New("die Zone beim Anbieter gibt es in CON10ER nicht mehr: richte den API-Zugang neu ein")
	case err != nil:
		return nil, z, err
	case z.Mode != store.DNSModeProvider || !dnsserver.InZone(w.Domain, z.Name):
		return nil, z, fmt.Errorf("%s liegt nicht in der Zone %s beim Anbieter", w.Domain, z.Name)
	case !dnsprovider.HasAPI(z.Provider):
		return nil, z, errors.New("für den Anbieter der Zone " + z.Name + " gibt es keine API-Anbindung")
	case len(z.Token) == 0:
		return nil, z, errors.New("für die Zone " + z.Name + " ist kein API-Zugang hinterlegt")
	}
	p, err := h.dnsProvider(z)
	return p, z, plainError(err)
}

// challengeRel is the name of the challenge record inside the zone.
func challengeRel(domain string, z store.DNSZone) string {
	return dnsserver.Relative(edge.ChallengeName(domain), z.Name)
}

// leftoverCNAME says that a CNAME of another way is still there: no TXT
// record can live beside it.
func leftoverCNAME(ctx context.Context, p dnsprovider.Provider, domain string, z store.DNSZone) error {
	vals, err := p.Get(ctx, challengeRel(domain, z), "CNAME")
	if err != nil {
		return err
	}
	if len(vals) > 0 {
		return fmt.Errorf("unter %s steht noch ein CNAME auf %s: lösche ihn beim Anbieter, neben ihm ist kein TXT-Eintrag möglich",
			edge.ChallengeName(domain), vals[0])
	}
	return nil
}

func (h *handlers) providerSolver(w store.EdgeWildcard) edge.Solver {
	return &edge.DNS01{
		Check: func(ctx context.Context, d string) error {
			ctx, cancel := context.WithTimeout(ctx, providerCallTimeout)
			defer cancel()
			p, z, err := h.challengeProvider(ctx, w)
			if err != nil {
				return err
			}
			return leftoverCNAME(ctx, p, d, z)
		},
		Set: func(ctx context.Context, d, v string) error {
			ctx, cancel := context.WithTimeout(ctx, providerCallTimeout)
			defer cancel()
			p, z, err := h.challengeProvider(ctx, w)
			if err != nil {
				return err
			}
			return p.Add(ctx, challengeRel(d, z), "TXT", v, 60)
		},
		Unset: func(ctx context.Context, _, v string) error { return h.removeChallenge(ctx, w, v) },
		Visible: func(ctx context.Context, d, v string) error {
			return h.waitChallenge(ctx, d, v)
		},
	}
}

// removeChallenge removes one value CON10ER has set; it tries again when the
// provider does not answer, or the record would stay for good.
func (h *handlers) removeChallenge(ctx context.Context, w store.EdgeWildcard, value string) error {
	var err error
	for i := range 3 {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(h.providerWait().pause):
			}
		}
		err = func() error {
			ctx, cancel := context.WithTimeout(ctx, providerCallTimeout)
			defer cancel()
			p, z, err := h.challengeProvider(ctx, w)
			if err != nil {
				return err
			}
			return p.Remove(ctx, challengeRel(w.Domain, z), "TXT", value)
		}()
		if err == nil || dnsprovider.ReasonOf(err) != "" {
			break
		}
	}
	if err != nil {
		h.log.Warn("dns: challenge record not removed", "name", edge.ChallengeName(w.Domain), "error", err)
	}
	return err
}

// challengeState is where a challenge value can be seen.
type challengeState struct {
	servers, missing []string // host names of the authoritative servers
	silent           int      // servers that did not answer
	err              error    // the servers are not known
}

func (s challengeState) visible() bool {
	return s.err == nil && len(s.missing) == 0 && s.silent < len(s.servers)
}

func (s challengeState) message(name string) string {
	switch {
	case s.err != nil:
		return "die Nameserver für " + name + " sind nicht auffindbar: " + s.err.Error()
	case len(s.missing) > 0:
		return "der Eintrag " + name + " ist noch nicht sichtbar bei " + strings.Join(s.missing, ", ")
	default:
		return "die Nameserver für " + name + " antworten nicht (" + strings.Join(s.servers, ", ") + ")"
	}
}

// challengeAt asks the authoritative name servers of domain for value. A
// server that does not answer is left out as long as another one does.
func (h *handlers) challengeAt(ctx context.Context, domain, value string) challengeState {
	name := edge.ChallengeName(domain)
	_, servers, err := h.dns.check.ParentServers(ctx, name)
	if err != nil {
		return challengeState{err: err}
	}
	row := h.dns.check.Check(ctx, []dnscheck.Expect{{Name: name, Type: "TXT", Values: []string{value}}}, servers)[0]
	var st challengeState
	for i, c := range row.Cells {
		host := firstNonEmpty(servers[i].Host, servers[i].Addr)
		st.servers = append(st.servers, host)
		switch c.State {
		case dnscheck.StateOK:
		case dnscheck.StateError:
			st.silent++
		default:
			st.missing = append(st.missing, host)
		}
	}
	return st
}

// waitChallenge waits until all authoritative servers hand out the value:
// Let's Encrypt asks any of them.
func (h *handlers) waitChallenge(ctx context.Context, domain, value string) error {
	w := h.providerWait()
	st, err := h.pollChallenge(ctx, domain, value, w.limit)
	if err != nil {
		return err
	}
	if !st.visible() {
		return errors.New(st.message(edge.ChallengeName(domain)) + ". Prüfe, ob der Anbieter der Zone wirklich ihr DNS-Server ist.")
	}
	return nil
}

func (h *handlers) pollChallenge(ctx context.Context, domain, value string, limit time.Duration) (challengeState, error) {
	end := time.Now().Add(limit)
	for {
		st := h.challengeAt(ctx, domain, value)
		if ctx.Err() == nil && (st.visible() || time.Now().After(end)) {
			return st, nil
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-time.After(h.providerWait().pause):
		}
	}
}

// ---- live check ----

func (h *handlers) dnsProbeOf(id string) *dnsProbe {
	h.dns.mu.Lock()
	defer h.dns.mu.Unlock()
	if h.dns.probes == nil {
		h.dns.probes = map[string]*dnsProbe{}
	}
	p := h.dns.probes[id]
	if p == nil {
		p = &dnsProbe{}
		h.dns.probes[id] = p
	}
	return p
}

// checkWildcardProvider goes the way of a certificate with a value of its
// own and names the step that fails: access, zone, right, visible. A record
// that is not visible yet stays for the next check, publishing takes the
// provider up to a few minutes.
func (h *handlers) checkWildcardProvider(ctx context.Context, w store.EdgeWildcard) dnsCheckResult {
	res := dnsCheckResult{}
	name := edge.ChallengeName(w.Domain)
	add := func(id, state, detail string) *checkItem {
		if r, n := utf8.DecodeRuneInString(detail); n > 0 {
			detail = string(unicode.ToUpper(r)) + detail[n:]
		}
		res.Items = append(res.Items, checkItem{ID: id, State: state, Detail: detail})
		if state == "error" {
			res.Message = detail
		}
		return &res.Items[len(res.Items)-1]
	}
	// refused reports an error of the provider at the step it belongs to.
	refused := func(err error, step string) {
		switch dnsprovider.ReasonOf(err) {
		case dnsprovider.ReasonAccess:
			step = "access"
		case dnsprovider.ReasonZone:
			step = "provider_zone"
		case dnsprovider.ReasonRight:
			step = "right"
		}
		if step != "access" && len(res.Items) == 0 {
			add("access", "ok", "")
		}
		add(step, "error", truncate(err.Error(), 400))
	}
	pr := h.dnsProbeOf(w.ID)
	pr.mu.Lock()
	defer pr.mu.Unlock()

	p, z, err := h.challengeProvider(ctx, w)
	if err != nil {
		refused(err, "access")
		return res
	}
	info, err := p.Verify(ctx)
	if err != nil {
		refused(err, "access")
		return res
	}
	add("access", "ok", "")
	add("provider_zone", "ok", info).Name = z.Name
	if err := leftoverCNAME(ctx, p, w.Domain, z); err != nil {
		refused(err, "cname")
		return res
	}
	rel := challengeRel(w.Domain, z)
	if pr.value != "" && pr.zoneID != z.ID {
		pr.value = "" // the way changed; the timer removes the old value
	}
	if pr.value == "" {
		// Values of checks that ended with a restart.
		if vals, err := p.Get(ctx, rel, "TXT"); err == nil {
			for _, v := range vals {
				if strings.HasPrefix(v, probePrefix) {
					_ = p.Remove(ctx, rel, "TXT", v)
				}
			}
		}
		value := randomLabel(probePrefix)
		if err := p.Add(ctx, rel, "TXT", value, 60); err != nil {
			_ = p.Remove(context.WithoutCancel(ctx), rel, "TXT", value)
			refused(err, "update")
			return res
		}
		pr.value, pr.zoneID, pr.since = value, z.ID, time.Now()
		pr.timer = time.AfterFunc(probeMaxAge+time.Minute, func() { h.dropProbe(w, pr, value) })
	}
	up := add("update", "ok", "")
	up.Name, up.Type = name, "TXT"

	st, err := h.pollChallenge(ctx, w.Domain, pr.value, h.providerWait().check)
	seen := err == nil && st.visible()
	if !seen && time.Since(pr.since) < probeMaxAge {
		// Not an error yet, and nothing to clean up: the next check looks again.
		msg := st.message(name)
		vis := add("visible", "warning", msg)
		vis.Name, vis.Type, vis.Server = name, "TXT", strings.Join(st.servers, ", ")
		res.Message = "Zugang und Rechte stimmen, " + msg + ". Der Anbieter braucht dafür bis zu einigen Minuten."
		return res
	}
	var vis *checkItem
	if seen {
		vis = add("visible", "ok", "")
	} else {
		vis = add("visible", "error", st.message(name)+
			", seit "+fmt.Sprint(int(time.Since(pr.since).Minutes()))+" Minuten. Prüfe, ob der Anbieter der Zone wirklich ihr DNS-Server ist.")
	}
	vis.Name, vis.Type, vis.Server = name, "TXT", strings.Join(st.servers, ", ")
	value := pr.value
	pr.value = ""
	if pr.timer != nil {
		pr.timer.Stop()
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), providerCallTimeout)
	defer cancel()
	if err := p.Remove(rctx, rel, "TXT", value); err != nil {
		refused(err, "cleanup")
	} else {
		add("cleanup", "ok", "").Name = name
	}
	res.OK = !slices.ContainsFunc(res.Items, func(it checkItem) bool { return it.State != "ok" })
	return res
}

// dropProbe removes the value of a live check nobody came back to.
func (h *handlers) dropProbe(w store.EdgeWildcard, pr *dnsProbe, value string) {
	if h.bg.Err() != nil {
		return
	}
	pr.mu.Lock()
	if pr.value == value {
		pr.value = ""
	}
	pr.mu.Unlock()
	_ = h.removeChallenge(h.bg, w, value)
}
