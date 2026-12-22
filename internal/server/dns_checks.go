package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/store"
)

// Live checks of a zone (M28). Everything that claims "from outside" is
// either proven through public resolvers (they can only answer a unique
// test name if they reached this server on port 53) or labelled as a test
// from the server itself via its public address, which is no proof.

type checkItem struct {
	ID, State, Method, Name, Type, Server, Detail string
	Values                                        []string
	Ms                                            int
}

type dnsCheckResult struct {
	Kind       string
	CheckedAt  time.Time
	OK         bool
	ParentZone string
	Servers    []dnscheck.Server
	Rows       []dnscheck.Row
	Items      []checkItem
	Message    string
}

func (r dnsCheckResult) toAPI() api.DnsZoneCheck {
	out := api.DnsZoneCheck{Kind: api.DnsZoneCheckKind(r.Kind), CheckedAt: r.CheckedAt, Ok: r.OK, ParentZone: nonEmpty(r.ParentZone),
		Servers: []api.DnsCheckServer{}, Rows: []api.DnsCheckRow{}, Items: []api.DnsCheckItem{}, Message: nonEmpty(r.Message)}
	for _, s := range r.Servers {
		out.Servers = append(out.Servers, api.DnsCheckServer{Label: s.Label, Addr: s.Addr, Recursive: s.Recursive, Host: nonEmpty(s.Host)})
	}
	for _, row := range r.Rows {
		ar := api.DnsCheckRow{Name: row.Name, Type: row.Type, Values: row.Values, Visible: row.Visible, Total: row.Total, Cells: []api.DnsCheckCell{}}
		if ar.Values == nil {
			ar.Values = []string{}
		}
		if !row.StaleUntil.IsZero() {
			ar.StaleUntil = ptr(row.StaleUntil)
		}
		for _, c := range row.Cells {
			ac := api.DnsCheckCell{Server: c.Server, State: api.DnsCheckCellState(c.State), Ms: c.Ms, Error: nonEmpty(c.Error)}
			if len(c.Values) > 0 {
				ac.Values = ptr(c.Values)
			}
			if c.TTL > 0 {
				ac.Ttl = ptr(int(c.TTL))
			}
			ar.Cells = append(ar.Cells, ac)
		}
		out.Rows = append(out.Rows, ar)
	}
	for _, it := range r.Items {
		ai := api.DnsCheckItem{Id: it.ID, State: api.DnsCheckItemState(it.State), Name: nonEmpty(it.Name), Type: nonEmpty(it.Type),
			Server: nonEmpty(it.Server), Detail: nonEmpty(it.Detail)}
		if it.Method != "" {
			ai.Method = ptr(api.DnsCheckItemMethod(it.Method))
		}
		if len(it.Values) > 0 {
			ai.Values = ptr(it.Values)
		}
		if it.Ms > 0 {
			ai.Ms = ptr(it.Ms)
		}
		out.Items = append(out.Items, ai)
	}
	return out
}

func randomLabel(prefix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func (h *handlers) probePort() string {
	if p := h.opts.DNS.ProbePort; p > 0 {
		return strconv.Itoa(p)
	}
	return "53"
}

func (h *handlers) CheckDNSZone(ctx context.Context, req api.CheckDNSZoneRequestObject) (api.CheckDNSZoneResponseObject, error) {
	z, err := h.loadDNSZone(ctx, auth.PermDNSRead, req.ZoneId)
	if err != nil {
		return nil, err
	}
	kind := string(req.Body.Kind)
	isAuth := z.Mode == store.DNSModeAuthoritative
	switch {
	case kind == "wildcard" && isAuth, kind != "wildcard" && !isAuth:
		return nil, badRequest("Diese Prüfung passt nicht zum Weg der Zone")
	}
	res := h.runZoneCheck(ctx, z, kind)
	return api.CheckDNSZone200JSONResponse(res.toAPI()), nil
}

// runZoneCheck runs a check, stores it with the zone and tells people when
// a delegation became visible.
func (h *handlers) runZoneCheck(ctx context.Context, z store.DNSZone, kind string) dnsCheckResult {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var res dnsCheckResult
	switch kind {
	case "prerequisites":
		res = h.checkPrerequisites(ctx, z)
	case "delegation":
		res = h.checkDelegation(ctx, z)
	case "wildcard":
		res = h.checkWildcard(ctx, z)
	case "final":
		res = h.checkFinal(ctx, z)
	case "transfer":
		res = h.checkTransfer(ctx, z)
	}
	res.Kind, res.CheckedAt = kind, time.Now().UTC()
	h.dns.mu.Lock()
	h.dns.cache[z.ID+"/"+kind] = cachedCheck{at: time.Now(), res: res}
	h.dns.mu.Unlock()
	// Store with the zone (fresh copy: another check may have run meanwhile).
	if cur, err := h.opts.Store.GetDNSZone(context.WithoutCancel(ctx), z.ID); err == nil {
		all := map[string]api.DnsZoneCheck{}
		_ = json.Unmarshal([]byte(cur.LastCheck), &all)
		prev, had := all[kind]
		all[kind] = res.toAPI()
		b, _ := json.Marshal(all)
		_ = h.opts.Store.SetDNSZoneStatus(context.WithoutCancel(ctx), z.ID, "last_check", string(b))
		if kind == "delegation" && res.OK && (!had || !prev.Ok) {
			h.notify(ctx, "", message{event: eventDNSDelegation, severity: sevInfo, title: "Delegation von " + z.Name + " ist sichtbar",
				body: "Die Nameserver von " + res.ParentZone + " verweisen jetzt auf CON10ER.", link: "/domains/dns"})
		}
	}
	return res
}

// cachedZoneCheck returns a recent result or runs the check.
func (h *handlers) cachedZoneCheck(ctx context.Context, z store.DNSZone, kind string, maxAge time.Duration) dnsCheckResult {
	h.dns.mu.Lock()
	c, ok := h.dns.cache[z.ID+"/"+kind]
	h.dns.mu.Unlock()
	if ok && time.Since(c.at) < maxAge {
		return c.res
	}
	return h.runZoneCheck(ctx, z, kind)
}

// delegationVisible tells whether the parent zone delegates z to CON10ER
// (the parent's name servers answer with our NS; without them, at least
// three public resolvers see it).
func (h *handlers) delegationVisible(ctx context.Context, z store.DNSZone, maxAge time.Duration) bool {
	res := h.cachedZoneCheck(ctx, z, "delegation", maxAge)
	if len(res.Rows) == 0 {
		return false
	}
	ns := res.Rows[0]
	for i, s := range res.Servers {
		if !s.Recursive && i < len(ns.Cells) {
			return ns.Cells[i].State == dnscheck.StateOK
		}
	}
	return ns.Visible >= 3
}

func (h *handlers) checkPrerequisites(ctx context.Context, z store.DNSZone) dnsCheckResult {
	res := dnsCheckResult{}
	v4, v6 := h.publicIPs(ctx, true)
	ip := checkItem{ID: "public_ip", State: "ok", Server: hostName(), Method: "resolver"}
	for _, a := range []netip.Addr{v4, v6} {
		if a.IsValid() {
			ip.Values = append(ip.Values, a.String())
		}
	}
	local := dnscheck.LocalAddrs()
	switch {
	case len(ip.Values) == 0:
		ip.State, ip.Detail = "error", "not_found"
	case v4.IsValid() && !slices.Contains(local, v4):
		ip.State, ip.Detail = "warning", "nat"
	default:
		ip.Detail = "no_nat"
	}
	res.Items = append(res.Items, ip)

	running, addrs, lerr := h.dns.srv.Status()
	lis := checkItem{ID: "listener", State: "ok", Method: "local", Values: addrs, Detail: h.opts.DNS.listen()}
	switch {
	case h.opts.DNS.Disabled:
		lis.State, lis.Detail = "error", "disabled"
	case !running && lerr != nil:
		lis.State, lis.Detail = "error", lerr.Error()
	case !running:
		lis.State, lis.Detail = "pending", "not_started"
	}
	res.Items = append(res.Items, lis)

	udp := checkItem{ID: "udp", Method: "self"}
	tcp := checkItem{ID: "tcp", Method: "self"}
	switch {
	case !running:
		udp.State, tcp.State = "pending", "pending"
		udp.Detail, tcp.Detail = "listener", "listener"
	case h.delegationVisible(ctx, z, 2*time.Minute):
		udp, tcp = h.resolverReachability(ctx, z)
	default:
		// Not delegated yet: only the server itself can try its public address.
		var targets []string
		for _, a := range []netip.Addr{v4, v6} {
			if a.IsValid() {
				targets = append(targets, net.JoinHostPort(a.String(), h.probePort()))
			}
		}
		if len(targets) == 0 {
			udp.State, tcp.State, udp.Detail, tcp.Detail = "pending", "pending", "no_public_ip", "no_public_ip"
		}
		probe := func(it *checkItem, network string) {
			it.State = "ok"
			for _, t := range targets {
				serial, rtt, err := h.dns.check.Probe(ctx, t, z.Name, network)
				it.Server = t
				it.Ms = int(rtt.Milliseconds())
				if err != nil {
					it.State, it.Detail = "error", shortErr(err)
					return
				}
				it.Values = append(it.Values, fmt.Sprint(serial))
			}
		}
		if len(targets) > 0 {
			probe(&udp, "udp")
			probe(&tcp, "tcp")
		}
	}
	res.Items = append(res.Items, udp, tcp)
	res.OK = lis.State == "ok" && udp.State == "ok" && tcp.State == "ok" && ip.State != "error"
	return res
}

func shortErr(err error) string {
	var ne net.Error
	if (errors.As(err, &ne) && ne.Timeout()) || strings.Contains(err.Error(), "timeout") {
		return "timeout"
	}
	return truncate(err.Error(), 160)
}

// resolverReachability serves unique test names and asks public resolvers
// for them. A small TXT proves UDP; a TXT larger than the UDP limit is only
// answerable after the resolver retried over TCP.
func (h *handlers) resolverReachability(ctx context.Context, z store.DNSZone) (udp, tcp checkItem) {
	udp = checkItem{ID: "udp", Method: "resolver"}
	tcp = checkItem{ID: "tcp", Method: "resolver"}
	token := randomLabel("c10-check-")
	big := strings.Repeat(token, 1+1500/len(token))[:1500]
	h.dns.srv.AddEphemeral(token+"."+z.Name, []string{token}, 3*time.Minute)
	h.dns.srv.AddEphemeral(token+"-tcp."+z.Name, []string{big}, 3*time.Minute)
	resolvers := h.dns.check.Resolvers
	if len(resolvers) > 2 {
		resolvers = resolvers[:2]
	}
	rows := h.dns.check.Check(ctx, []dnscheck.Expect{
		{Name: token + "." + z.Name, Type: "TXT", Values: []string{token}},
		{Name: token + "-tcp." + z.Name, Type: "TXT", Values: []string{big}},
	}, resolvers)
	fill := func(it *checkItem, row dnscheck.Row) {
		it.Name = row.Name
		var labels []string
		for _, c := range row.Cells {
			labels = append(labels, c.Server)
			if c.State == dnscheck.StateOK && it.Ms == 0 {
				it.Ms = c.Ms
			}
		}
		it.Server = strings.Join(labels, ", ")
		it.Values = []string{fmt.Sprintf("%d/%d", row.Visible, row.Total)}
		if row.Visible > 0 {
			it.State = "ok"
		} else {
			it.State, it.Detail = "error", "timeout"
		}
	}
	fill(&udp, rows[0])
	fill(&tcp, rows[1])
	return udp, tcp
}

func (h *handlers) checkDelegation(ctx context.Context, z store.DNSZone) dnsCheckResult {
	res := dnsCheckResult{}
	v4, v6 := h.serverIPs(ctx, z)
	ns := nameservers(z)
	exps := []dnscheck.Expect{{Name: z.Name, Type: "NS", Values: ns}}
	if v4 != "" {
		exps = append(exps, dnscheck.Expect{Name: nsName(z), Type: "A", Values: []string{v4}})
	}
	if v6 != "" {
		exps = append(exps, dnscheck.Expect{Name: nsName(z), Type: "AAAA", Values: []string{v6}})
	}
	servers := slices.Clone(h.dns.check.Resolvers)
	parent, ps, err := h.dns.check.ParentServers(ctx, z.Name)
	res.ParentZone = parent
	if err == nil && len(ps) > 0 {
		servers = append(servers, ps[0])
	} else if err != nil {
		res.Message = "Nameserver von " + parentOf(z.Name) + " nicht gefunden: " + shortErr(err)
	}
	res.Servers = servers
	res.Rows = h.dns.check.Check(ctx, exps, servers)
	res.OK = true
	for _, r := range res.Rows {
		if r.Visible < r.Total {
			res.OK = false
		}
	}
	return res
}

func (h *handlers) checkWildcard(ctx context.Context, z store.DNSZone) dnsCheckResult {
	res := dnsCheckResult{}
	v4, v6 := h.recordTargets(ctx, z)
	var exps []dnscheck.Expect
	for _, n := range z.WildcardNames {
		fq := strings.TrimSuffix(dnsserver.Absolute(n, z.Name), ".")
		if v4 != "" {
			exps = append(exps, dnscheck.Expect{Name: fq, Type: "A", Values: []string{v4}})
		}
		if v6 != "" {
			exps = append(exps, dnscheck.Expect{Name: fq, Type: "AAAA", Values: []string{v6}})
		}
	}
	if len(exps) == 0 {
		res.Message = "Keine Ziel-IP bekannt"
		return res
	}
	servers := slices.Clone(h.dns.check.Resolvers)
	if len(servers) > 2 {
		servers = servers[:2]
	}
	// The zone's own name servers (asked without recursion).
	if _, ps, err := h.dns.check.ParentServers(ctx, "x."+z.Name); err == nil && len(ps) > 0 {
		servers = append(servers, ps[0])
	}
	res.Servers = servers
	res.Rows = h.dns.check.Check(ctx, exps, servers)
	res.OK = true
	for _, r := range res.Rows {
		if r.Visible == 0 || r.Cells[len(r.Cells)-1].State != dnscheck.StateOK {
			res.OK = false
		}
	}
	if slices.Contains(z.WildcardNames, "*") && v4 != "" && len(h.dns.check.Resolvers) > 0 {
		name := randomLabel("zufall-") + "." + z.Name
		it := checkItem{ID: "random", Name: name, Type: "A", Server: h.dns.check.Resolvers[0].Label, Method: "resolver", State: "error"}
		if r, rtt, err := h.dns.check.Query(ctx, h.dns.check.Resolvers[0], name, dns.TypeA, "udp"); err == nil {
			it.Ms = int(rtt.Milliseconds())
			it.Values, _ = dnscheck.Values(r, name, dns.TypeA)
			if slices.Contains(it.Values, v4) {
				it.State = "ok"
			}
		} else {
			it.Detail = shortErr(err)
		}
		if it.State != "ok" {
			res.OK = false
		}
		res.Items = append(res.Items, it)
	}
	return res
}

func (h *handlers) checkFinal(ctx context.Context, z store.DNSZone) dnsCheckResult {
	res := dnsCheckResult{OK: true}
	resolvers := h.dns.check.Resolvers
	pick := func(i int) dnscheck.Server {
		if len(resolvers) == 0 {
			return dnscheck.Server{Label: "?", Addr: "127.0.0.1:53"}
		}
		return resolvers[i%len(resolvers)]
	}
	stored, _ := h.opts.Store.ListDNSRecords(ctx, z.ID)
	_, recs := h.zoneData(ctx, z, stored, h.routeHosts(ctx))
	first := func(typ string) (ZoneRecord, bool) {
		for _, src := range []string{"project", "manual", "system"} {
			for _, r := range recs {
				if r.Type == typ && r.Source == src && r.Name != "@" && !strings.HasPrefix(r.Name, "*") {
					return r, true
				}
			}
		}
		return ZoneRecord{}, false
	}
	ask := func(id string, s dnscheck.Server, name, typ string, want []string) {
		qt := dns.StringToType[typ]
		it := checkItem{ID: id, Name: name, Type: typ, Server: s.Label, Method: "resolver", State: "error"}
		if !s.Recursive {
			it.Method = "self"
		}
		r, rtt, err := h.dns.check.Query(ctx, s, name, qt, "udp")
		it.Ms = int(rtt.Milliseconds())
		if err != nil {
			it.Detail = shortErr(err)
		} else {
			if qt == dns.TypeSOA {
				for _, rr := range r.Answer {
					if soa, ok := rr.(*dns.SOA); ok {
						it.Values = []string{soa.Ns, fmt.Sprint(soa.Serial)}
					}
				}
			} else {
				it.Values, _ = dnscheck.Values(r, name, qt)
			}
			if len(it.Values) > 0 && (len(want) == 0 || containsAllNorm(typ, it.Values, want)) {
				it.State = "ok"
			}
		}
		if it.State != "ok" {
			res.OK = false
		}
		res.Items = append(res.Items, it)
	}
	ask("soa", pick(0), z.Name, "SOA", nil)
	ask("ns", pick(1), z.Name, "NS", nameservers(z))
	if r, ok := first("A"); ok {
		ask("a", pick(2), dnsserver.Absolute(r.Name, z.Name), "A", []string{r.Value})
	}
	if r, ok := first("AAAA"); ok {
		s := pick(3)
		if len(z.SecondaryIPs) > 0 && checkSecondaries(z.TenantID, z.SecondaryIPs[:1]) == nil {
			s = dnscheck.Server{Label: strings.Split(or(z.SecondaryName, "ns2"), ".")[0], Addr: net.JoinHostPort(z.SecondaryIPs[0], "53")}
		}
		ask("aaaa", s, dnsserver.Absolute(r.Name, z.Name), "AAAA", []string{r.Value})
	}
	token := randomLabel("test-")
	h.dns.srv.AddEphemeral(token+"."+z.Name, []string{"con10er-check"}, 3*time.Minute)
	ask("txt", pick(3), token+"."+z.Name, "TXT", []string{"con10er-check"})

	// A transfer without key from this server's public address must be refused.
	ax := checkItem{ID: "axfr", Name: z.Name, Type: "AXFR", Method: "self", State: "pending", Detail: "no_public_ip"}
	if v4, _ := h.publicIPs(ctx, false); v4.IsValid() {
		addr := net.JoinHostPort(v4.String(), h.probePort())
		ax.Server = addr
		start := time.Now()
		m := new(dns.Msg)
		m.SetAxfr(dns.Fqdn(z.Name))
		tr := &dns.Transfer{DialTimeout: 3 * time.Second, ReadTimeout: 3 * time.Second}
		n, err := 0, error(nil)
		if ch, e := tr.In(m, addr); e != nil {
			err = e
		} else {
			for env := range ch {
				if env.Error != nil {
					err = env.Error
					break
				}
				n += len(env.RR)
			}
		}
		ax.Ms = int(time.Since(start).Milliseconds())
		switch {
		case err == nil && n > 0:
			ax.State, ax.Detail = "error", "open"
			res.OK = false
		case err != nil && (strings.Contains(err.Error(), "REFUSED") || strings.Contains(err.Error(), "NOTAUTH") ||
			strings.Contains(strings.ToLower(err.Error()), "bad xfr rcode")):
			ax.State, ax.Detail = "ok", "refused"
		default:
			ax.State, ax.Detail = "warning", shortErr(errOr(err, "empty"))
		}
	}
	res.Items = append(res.Items, ax)
	return res
}

func errOr(err error, s string) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("%s", s)
}

func containsAllNorm(typ string, have, want []string) bool {
	for _, w := range want {
		if !slices.Contains(have, dnscheck.Normalize(typ, w)) {
			return false
		}
	}
	return true
}

func (h *handlers) checkTransfer(ctx context.Context, z store.DNSZone) dnsCheckResult {
	res := dnsCheckResult{OK: true}
	if len(z.SecondaryIPs) == 0 {
		res.OK, res.Message = false, "Kein zweiter Nameserver eingetragen"
		return res
	}
	if z.Notify {
		for target, err := range h.dns.srv.Notify(ctx, z.Name) {
			it := checkItem{ID: "notify", Server: target, State: "ok"}
			if err != nil {
				it.State, it.Detail = "warning", shortErr(err)
			}
			res.Items = append(res.Items, it)
		}
	}
	for _, ip := range z.SecondaryIPs {
		it := checkItem{ID: "serial", Server: ip, Name: z.Name, Type: "SOA", Method: "self", State: "error"}
		if err := checkSecondaries(z.TenantID, []string{ip}); err != nil {
			it.Detail, res.OK = "keine öffentliche Adresse", false
			res.Items = append(res.Items, it)
			continue
		}
		serial, rtt, err := h.dns.check.Probe(ctx, net.JoinHostPort(ip, "53"), z.Name, "udp")
		it.Ms = int(rtt.Milliseconds())
		switch {
		case err != nil:
			it.Detail = shortErr(err)
		case int64(serial) == z.Serial:
			it.State, it.Values = "ok", []string{fmt.Sprint(serial)}
		default:
			it.State, it.Values, it.Detail = "warning", []string{fmt.Sprint(serial), fmt.Sprint(z.Serial)}, "serial_differs"
		}
		if it.State != "ok" {
			res.OK = false
		}
		res.Items = append(res.Items, it)
	}
	tr := checkItem{ID: "transfer", State: "pending", Detail: "none_yet"}
	if cur, err := h.opts.Store.GetDNSZone(ctx, z.ID); err == nil && cur.LastTransfer != "" {
		var t transferInfo
		if json.Unmarshal([]byte(cur.LastTransfer), &t) == nil {
			tr.State, tr.Server, tr.Values, tr.Detail = "ok", t.Client, []string{fmt.Sprint(t.Serial), t.At.Format(time.RFC3339)}, ""
		}
	}
	if tr.State != "ok" {
		res.OK = false
	}
	res.Items = append(res.Items, tr)
	return res
}
