package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// DNS (M28): zones with a wildcard at the own DNS provider, or delegated to
// the DNS server built into CON10ER. The server's zones are rebuilt from
// the database every SyncInterval and right after every change; the serial
// rises when the zone data changes, and the secondaries get a NOTIFY.

// DNSOptions configures M28.
type DNSOptions struct {
	// Disabled switches the built-in DNS server off (CON10ER_DNS=off); zones
	// with a wildcard at the provider keep working.
	Disabled bool
	// Listen is the address of the DNS server (CON10ER_DNS_LISTEN, default
	// ":53"). It listens only while an authoritative zone exists.
	Listen string
	// Checker replaces the live checks (tests).
	Checker *dnscheck.Checker
	// Provider replaces the provider API clients (tests).
	Provider func(kind, token, zone string) (dnsprovider.Provider, error)
	// PublicIPs replaces the detection of the public addresses (tests).
	PublicIPs func(ctx context.Context) (v4, v6 netip.Addr)
	// SyncInterval is how often the zones are rebuilt (default 30s);
	// DynDNSInterval how often the public address is compared (default 5m).
	SyncInterval   time.Duration
	DynDNSInterval time.Duration
	// DelegationCache is how long an automatic delegation check (human
	// steps of plans) is reused (default 25s).
	DelegationCache time.Duration
	// ProbePort is the port the checks expect the DNS server on at the
	// public address (default 53; tests).
	ProbePort int
	// RouteHosts returns the host names of the routes (M25/M26) so that
	// authoritative zones answer for them; nil means gatewayRouteHosts.
	RouteHosts func(ctx context.Context) ([]RouteHost, error)
	// providerWait shortens the waiting for records at a provider (tests).
	providerWait providerWait
}

// RouteHost is a host name served by a project, for RecordsForZone.
type RouteHost struct {
	Hostname string
	// Project is the stack the name belongs to (shown as the record's source).
	Project string
	// IPv4 and IPv6 are the public addresses of GateControl; both empty
	// means the zone's server addresses.
	IPv4, IPv6 string
	// Verify is the value of the TXT record _gatecontrol-challenge.<name>
	// (gc-verify=<installation>) that the zone answers when it has no A or
	// AAAA record of the name pointing to IPv4/IPv6 ("" for none).
	Verify string
}

const (
	eventDNSDelegation = "dns.delegation.active"
	eventDNSDynDNS     = "dns.dyndns.updated"
	eventDNSFailed     = "dns.check.failed"

	dnsTokenAAD = "dns-token:"
	dnsTSIGAAD  = "dns-tsig:"
	dnsAlgo     = "hmac-sha256."
)

func init() {
	notificationEvents = append(notificationEvents,
		eventInfo{eventDNSDelegation, "Eine DNS-Delegation an CON10ER ist bei den Nameservern der übergeordneten Zone sichtbar geworden", sevInfo},
		eventInfo{eventDNSDynDNS, "DynDNS hat die Einträge einer Zone an eine neue öffentliche IP angepasst (oder ist dabei gescheitert)", sevWarning},
		eventInfo{eventDNSFailed, "Der eingebaute DNS-Server konnte nicht auf Port 53 lauschen", sevError},
	)
}

type dnsState struct {
	srv   *dnsserver.Server
	check *dnscheck.Checker
	kick  chan struct{}

	syncMu sync.Mutex // one rebuild at a time

	mu       sync.Mutex
	pubV4    netip.Addr
	pubV6    netip.Addr
	pubAt    time.Time
	cache    map[string]cachedCheck
	bindErr  string
	notified map[string]bool
	probes   map[string]*dnsProbe // live checks of wildcards by id
}

type cachedCheck struct {
	at  time.Time
	res dnsCheckResult
}

func (o DNSOptions) listen() string {
	if o.Listen == "" {
		return ":53"
	}
	return o.Listen
}

// startDNS starts the DNS server loop.
func (h *handlers) startDNS() {
	o := h.opts.DNS
	chk := o.Checker
	if chk == nil {
		chk = dnscheck.New()
	}
	st := &dnsState{check: chk, kick: make(chan struct{}, 1), cache: map[string]cachedCheck{}, notified: map[string]bool{}}
	st.srv = dnsserver.New(dnsserver.Options{Addr: o.listen(), Log: h.log, OnTransfer: h.dnsTransferEvent})
	h.dns = st
	if h.opts.Store == nil {
		return
	}
	syncEvery, dyn := o.SyncInterval, o.DynDNSInterval
	if syncEvery <= 0 {
		syncEvery = 30 * time.Second
	}
	if dyn <= 0 {
		dyn = 5 * time.Minute
	}
	ctx := withActor(h.bg, actor{Type: "system", Name: "dns"})
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		defer st.srv.Stop()
		t := time.NewTicker(syncEvery)
		defer t.Stop()
		d := time.NewTicker(dyn)
		defer d.Stop()
		h.syncDNS(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-st.kick:
			case <-t.C:
				if n, err := h.opts.Store.DeleteExpiredDNSRecords(ctx, time.Now()); err == nil && n > 0 {
					h.log.InfoContext(ctx, "removed expired DNS records", "count", n)
				}
			case <-d.C:
				h.dynDNS(ctx)
				h.pendingDelegations(ctx)
			}
			h.syncDNS(ctx)
		}
	}()
}

// kickDNS asks the loop to rebuild the zones now.
func (h *handlers) kickDNS() {
	if h.dns == nil {
		return
	}
	select {
	case h.dns.kick <- struct{}{}:
	default:
	}
}

// tsigName is the name of the transfer key of a zone (purpose "transfer",
// the only TSIG key; RFC 2136 updates are not supported).
func tsigName(_, zone string) string {
	return "con10er-axfr." + dnsserver.Fqdn(zone)
}

func (h *handlers) openDNSSecret(z store.DNSZone, purpose string) string {
	sealed := z.TSIGSecret
	if len(sealed) == 0 || h.opts.Secrets == nil {
		return ""
	}
	b, err := h.opts.Secrets.Open(sealed, dnsTSIGAAD+z.ID+":"+purpose)
	if err != nil {
		return ""
	}
	return string(b)
}

func (h *handlers) sealDNSSecret(zoneID, purpose string) []byte {
	if h.opts.Secrets == nil {
		return nil
	}
	return h.opts.Secrets.Seal([]byte(dnsserver.NewSecret()), dnsTSIGAAD+zoneID+":"+purpose)
}

func (h *handlers) openDNSToken(z store.DNSZone) (string, error) {
	if len(z.Token) == 0 {
		return "", badRequest("Für diese Zone ist kein API-Token hinterlegt")
	}
	if h.opts.Secrets == nil {
		return "", errSecretsMissing
	}
	b, err := h.opts.Secrets.Open(z.Token, dnsTokenAAD+z.ID)
	if err != nil {
		return "", badRequest("Das gespeicherte Token lässt sich nicht entschlüsseln; trage es neu ein")
	}
	return string(b), nil
}

func (h *handlers) dnsProvider(z store.DNSZone) (dnsprovider.Provider, error) {
	token, err := h.openDNSToken(z)
	if err != nil {
		return nil, err
	}
	return h.dnsProviderWith(z.Provider, token, z.Name)
}

// dnsProviderWith opens the API of a provider with an access that is not
// (yet) stored; zone may be empty to list zones.
func (h *handlers) dnsProviderWith(kind, token, zone string) (dnsprovider.Provider, error) {
	if f := h.opts.DNS.Provider; f != nil {
		return f(kind, token, zone)
	}
	p, err := dnsprovider.New(kind, token, zone, dnsprovider.Options{})
	if err != nil {
		return nil, badRequest(err.Error())
	}
	return p, nil
}

// publicIPs returns the detected public addresses (cached for 5 minutes;
// fresh forces a new detection).
func (h *handlers) publicIPs(ctx context.Context, fresh bool) (netip.Addr, netip.Addr) {
	st := h.dns
	st.mu.Lock()
	if !fresh && time.Since(st.pubAt) < 5*time.Minute {
		v4, v6 := st.pubV4, st.pubV6
		st.mu.Unlock()
		return v4, v6
	}
	st.mu.Unlock()
	var v4, v6 netip.Addr
	if f := h.opts.DNS.PublicIPs; f != nil {
		v4, v6 = f(ctx)
	} else {
		v4, v6 = st.check.PublicIPs(ctx)
	}
	st.mu.Lock()
	st.pubV4, st.pubV6, st.pubAt = v4, v6, time.Now()
	st.mu.Unlock()
	return v4, v6
}

// serverIPs are the addresses the records of a zone point to: the
// configured ones, else the detected public ones.
func (h *handlers) serverIPs(ctx context.Context, z store.DNSZone) (v4, v6 string) {
	v4, v6 = z.TargetIPv4, z.TargetIPv6
	if v4 == "" || v6 == "" {
		p4, p6 := h.publicIPs(ctx, false)
		if v4 == "" && p4.IsValid() {
			v4 = p4.String()
		}
		if v6 == "" && p6.IsValid() {
			v6 = p6.String()
		}
	}
	return v4, v6
}

// recordTargets are the addresses the wildcard and project records of a
// zone point to: those of GateControl (the public entrance), else (no
// GateControl connection) the server addresses of the zone.
func (h *handlers) recordTargets(ctx context.Context, z store.DNSZone) (v4, v6 string) {
	switch h.ingressMode(store.Unscoped(ctx)) {
	case IngressGateControl:
		if a, b, ok := h.gcTargets(ctx); ok {
			return a, b
		}
	case IngressEdge:
		// CON10ER Edge: the own address of the zone's tenant, else the
		// addresses of the server (the zone's configured ones first).
		if t := h.opts.Store.ZoneTenant(store.Unscoped(ctx), z.ID); t != "" {
			if as, err := h.opts.Store.ListTenantAddresses(store.Unscoped(ctx), t); err == nil && len(as) > 0 {
				a, b, _ := h.edgeTargets(ctx, t)
				return a, b
			}
		}
	}
	return h.serverIPs(ctx, z)
}

// ZoneRecord is a record of an authoritative zone with its origin
// (system, project, manual or acme).
type ZoneRecord struct {
	dnsserver.Record
	Source, Project, ID, Note string
	ExpiresAt                 *time.Time
}

func nsName(z store.DNSZone) string { return "ns1." + z.Name }

func nameservers(z store.DNSZone) []string {
	out := []string{nsName(z)}
	if z.SecondaryName != "" {
		out = append(out, strings.TrimSuffix(strings.ToLower(z.SecondaryName), "."))
	}
	return out
}

// RecordsForZone turns the host names of projects into records of zone:
// every name inside the zone gets A/AAAA records with the addresses of
// GateControl, or the zone's server addresses.
func RecordsForZone(zone, v4, v6 string, hosts []RouteHost) []ZoneRecord {
	var out []ZoneRecord
	seen := map[string]bool{}
	for _, rh := range hosts {
		name := dnsserver.Fqdn(rh.Hostname)
		if !dnsserver.InZone(name, zone) || dnsserver.Fqdn(zone) == name || seen[name] {
			continue
		}
		seen[name] = true
		rel := dnsserver.Relative(name, zone)
		a, aaaa := v4, v6
		if rh.IPv4 != "" || rh.IPv6 != "" {
			// A host of its own: only its addresses, never the server's.
			a, aaaa = rh.IPv4, rh.IPv6
		}
		if a != "" {
			out = append(out, ZoneRecord{Record: dnsserver.Record{Name: rel, Type: "A", Value: a}, Source: "project", Project: rh.Project})
		}
		if aaaa != "" {
			out = append(out, ZoneRecord{Record: dnsserver.Record{Name: rel, Type: "AAAA", Value: aaaa}, Source: "project", Project: rh.Project})
		}
	}
	return out
}

// ChallengeRecords returns the TXT records _gatecontrol-challenge.<name>
// for the managed routes of zone that have no A or AAAA record pointing to
// GateControl among existing: GateControl accepts the TXT value
// (gc-verify=<installation>) as proof of the domain instead.
func ChallengeRecords(zone string, hosts []RouteHost, existing []dnsserver.Record) []ZoneRecord {
	var out []ZoneRecord
	seen := map[string]bool{}
	for _, rh := range hosts {
		name := dnsserver.Fqdn(rh.Hostname)
		if rh.Verify == "" || !dnsserver.InZone(name, zone) || seen[name] {
			continue
		}
		seen[name] = true
		rel := dnsserver.Relative(name, zone)
		match := false
		for _, r := range existing {
			if r.Name == rel && (r.Type == "A" && rh.IPv4 != "" && r.Value == rh.IPv4 || r.Type == "AAAA" && rh.IPv6 != "" && r.Value == rh.IPv6) {
				match = true
			}
		}
		if match {
			continue
		}
		tname := challengePrefix
		if rel != "@" {
			tname += "." + rel
		}
		out = append(out, ZoneRecord{Record: dnsserver.Record{Name: tname, Type: "TXT", Value: rh.Verify}, Source: "project", Project: rh.Project,
			Note: "GateControl-Domainprüfung"})
	}
	return out
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// zoneData assembles an authoritative zone: generated records (NS, glue),
// project records and stored ones.
func (h *handlers) zoneData(ctx context.Context, z store.DNSZone, stored []store.DNSRecord, routes []RouteHost) (dnsserver.Zone, []ZoneRecord) {
	v4, v6 := h.serverIPs(ctx, z)
	out := dnsserver.Zone{Name: z.Name, Serial: u32(z.Serial), NS: nameservers(z), TTL: u32(int64(z.TTL)),
		Glue: map[string][]netip.Addr{}}
	var recs []ZoneRecord
	add := func(name string, ips ...string) {
		for _, s := range ips {
			if ip, err := netip.ParseAddr(s); err == nil {
				out.Glue[dnsserver.Fqdn(name)] = append(out.Glue[dnsserver.Fqdn(name)], ip.Unmap())
				typ := "A"
				if ip.Unmap().Is6() {
					typ = "AAAA"
				}
				recs = append(recs, ZoneRecord{Record: dnsserver.Record{Name: dnsserver.Relative(name, z.Name), Type: typ, Value: ip.Unmap().String()},
					Source: "system"})
			}
		}
	}
	for _, ns := range out.NS {
		recs = append(recs, ZoneRecord{Record: dnsserver.Record{Name: "@", Type: "NS", Value: dnsserver.Fqdn(ns)}, Source: "system"})
	}
	add(nsName(z), v4, v6)
	if z.SecondaryName != "" && dnsserver.InZone(z.SecondaryName, z.Name) {
		add(z.SecondaryName, z.SecondaryIPs...)
	}
	for _, s := range z.SecondaryIPs {
		if ip, err := netip.ParseAddr(s); err == nil {
			out.TransferFrom = append(out.TransferFrom, netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen()))
			if z.Notify && secondaryReachable(z.TenantID, ip) {
				out.Notify = append(out.Notify, ip.Unmap().String())
			}
		}
	}
	if z.TransferTSIG && len(z.TSIGSecret) > 0 {
		out.TransferKey = tsigName("transfer", z.Name)
	}
	rv4, rv6 := h.recordTargets(ctx, z)
	for _, r := range RecordsForZone(z.Name, rv4, rv6, routes) {
		out.Records = append(out.Records, r.Record)
		recs = append(recs, r)
	}
	for _, r := range stored {
		if r.ZoneID != z.ID {
			continue
		}
		rec := dnsserver.Record{Name: r.Name, Type: r.Type, TTL: u32(int64(r.TTL)), Value: r.Value}
		out.Records = append(out.Records, rec)
		recs = append(recs, ZoneRecord{Record: rec, Source: r.Source, ID: r.ID, Note: r.Note, ExpiresAt: r.ExpiresAt})
	}
	for _, r := range ChallengeRecords(z.Name, routes, out.Records) {
		out.Records = append(out.Records, r.Record)
		recs = append(recs, r)
	}
	return out, recs
}

func (h *handlers) routeHosts(ctx context.Context) []RouteHost {
	if f := h.opts.DNS.RouteHosts; f != nil {
		list, err := f(ctx)
		if err != nil {
			h.log.WarnContext(ctx, "dns: route hosts", "error", err)
		}
		return list
	}
	return nil
}

// syncDNS rebuilds the zones of the DNS server, raises serials, starts or
// stops the listener and notifies secondaries.
func (h *handlers) syncDNS(ctx context.Context) {
	st := h.dns
	st.syncMu.Lock()
	defer st.syncMu.Unlock()
	zones, err := h.opts.Store.ListDNSZones(ctx)
	if err != nil {
		if ctx.Err() == nil {
			h.log.WarnContext(ctx, "dns: list zones", "error", err)
		}
		return
	}
	recs, err := h.opts.Store.ListDNSRecords(ctx, "")
	if err != nil {
		return
	}
	routes := h.routeHosts(ctx)
	var served []dnsserver.Zone
	var keys []dnsserver.Key
	var changed []string
	today := time.Now().UTC().Format("20060102")
	for _, z := range zones {
		if z.Mode != store.DNSModeAuthoritative {
			continue
		}
		data, _ := h.zoneData(ctx, z, recs, routes)
		hash := dnsserver.ContentHash(data)
		if hash != z.ContentHash || z.Serial == 0 {
			serial := int64(dnsserver.NextSerial(u32(z.Serial), today))
			if err := h.opts.Store.SetDNSZoneSerial(ctx, z.ID, serial, hash); err != nil {
				h.log.WarnContext(ctx, "dns: store serial", "error", err)
				continue
			}
			if z.Serial != 0 {
				changed = append(changed, z.Name)
			}
			data.Serial = u32(serial)
		}
		served = append(served, data)
		for _, p := range []string{"transfer"} {
			if s := h.openDNSSecret(z, p); s != "" {
				keys = append(keys, dnsserver.Key{Name: tsigName(p, z.Name), Algorithm: dnsAlgo, Secret: s})
			}
		}
	}
	st.srv.SetZones(served, keys)
	running, _, _ := st.srv.Status()
	switch {
	case len(served) > 0 && !h.opts.DNS.Disabled && !running:
		if err := st.srv.Start(); err != nil {
			st.mu.Lock()
			first := st.bindErr != err.Error()
			st.bindErr = err.Error()
			st.mu.Unlock()
			if first {
				h.log.WarnContext(ctx, "dns server cannot listen", "addr", h.opts.DNS.listen(), "error", err)
				h.notify(ctx, "", message{event: eventDNSFailed, severity: sevError, title: "DNS-Server lauscht nicht",
					body: fmt.Sprintf("%s: %v", h.opts.DNS.listen(), err), link: "/domains/dns"})
			}
		} else {
			st.mu.Lock()
			st.bindErr = ""
			st.mu.Unlock()
		}
	case len(served) == 0 && running:
		st.srv.Stop()
	}
	for _, name := range changed {
		go func(name string) {
			nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			defer cancel()
			for target, err := range st.srv.Notify(nctx, name) {
				if err != nil {
					h.log.InfoContext(nctx, "dns notify failed", "zone", name, "target", target, "error", err)
				}
			}
		}(name)
	}
}

func (h *handlers) zoneByName(ctx context.Context, name string) (store.DNSZone, bool) {
	zones, err := h.opts.Store.ListDNSZones(ctx)
	if err != nil {
		return store.DNSZone{}, false
	}
	for _, z := range zones {
		if strings.EqualFold(z.Name, strings.TrimSuffix(name, ".")) {
			return z, true
		}
	}
	return store.DNSZone{}, false
}

type transferInfo struct {
	Client  string    `json:"client"`
	Serial  int64     `json:"serial"`
	At      time.Time `json:"at"`
	Allowed bool      `json:"allowed"`
	Reason  string    `json:"reason,omitempty"`
}

// dnsTransferEvent remembers the last served transfer of a zone.
func (h *handlers) dnsTransferEvent(e dnsserver.TransferEvent) {
	if !e.Allowed {
		return
	}
	ctx, cancel := context.WithTimeout(h.bg, 5*time.Second)
	defer cancel()
	z, ok := h.zoneByName(ctx, e.Zone)
	if !ok {
		return
	}
	b, _ := json.Marshal(transferInfo{Client: e.Client.String(), Serial: int64(e.Serial), At: time.Now().UTC(), Allowed: true})
	_ = h.opts.Store.SetDNSZoneStatus(ctx, z.ID, "last_transfer", string(b))
}

type dynState struct {
	IPv4      string     `json:"ipv4,omitempty"`
	IPv6      string     `json:"ipv6,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	ChangedAt *time.Time `json:"changedAt,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// dynDNS keeps the wildcard records of provider zones with DynDNS at the
// current public address of GateControl (which may change when GateControl
// itself has a dynamic IP; hosts behind a gateway need no DynDNS). Without
// a GateControl connection it follows the public address of this server
// (e.g. behind an own reverse proxy).
func (h *handlers) dynDNS(ctx context.Context) {
	zones, err := h.opts.Store.ListDNSZones(ctx)
	if err != nil {
		return
	}
	var due []store.DNSZone
	for _, z := range zones {
		if z.Mode == store.DNSModeProvider && z.DynDNS && len(z.Token) > 0 && dnsprovider.HasAPI(z.Provider) {
			due = append(due, z)
		}
	}
	if len(due) == 0 {
		return
	}
	v4, v6 := h.publicIPs(ctx, true)
	if _, ok, _ := h.loadGCConnection(ctx); ok {
		v4, v6 = netip.Addr{}, netip.Addr{}
		if info, err := h.refreshGCInfo(ctx); err == nil {
			v4, _ = netip.ParseAddr(info.PublicIPv4)
			v6, _ = netip.ParseAddr(info.PublicIPv6)
		}
	}
	for _, z := range due {
		h.dynDNSZone(ctx, z, v4, v6)
	}
}

func (h *handlers) dynDNSZone(ctx context.Context, z store.DNSZone, v4, v6 netip.Addr) {
	var s dynState
	_ = json.Unmarshal([]byte(z.DynDNSState), &s)
	now := time.Now().UTC()
	s.CheckedAt = &now
	want4, want6 := "", ""
	if v4.IsValid() {
		want4 = v4.String()
	}
	if v6.IsValid() {
		want6 = v6.String()
	}
	if want4 == "" && want6 == "" {
		s.Error = "Öffentliche IP nicht ermittelt"
	} else if want4 != s.IPv4 || want6 != s.IPv6 {
		err := h.setWildcard(ctx, z, want4, want6)
		if err != nil {
			s.Error = err.Error()
			h.notify(ctx, "", message{event: eventDNSDynDNS, severity: sevWarning, title: "DynDNS für " + z.Name + " fehlgeschlagen",
				body: err.Error(), link: "/domains/dns"})
		} else {
			old := s.IPv4 + " " + s.IPv6
			s.IPv4, s.IPv6, s.ChangedAt, s.Error = want4, want6, &now, ""
			h.audit(ctx, auditEntry{Action: "dns.dyndns", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name,
				Outcome: outcomeSuccess, Details: map[string]any{"ipv4": want4, "ipv6": want6, "old": strings.TrimSpace(old)}})
			h.notify(ctx, "", message{event: eventDNSDynDNS, severity: sevInfo, title: "DynDNS: " + z.Name + " zeigt auf die neue IP",
				body: strings.TrimSpace(want4 + " " + want6), link: "/domains/dns"})
		}
	} else {
		s.Error = ""
	}
	b, _ := json.Marshal(s)
	_ = h.opts.Store.SetDNSZoneStatus(ctx, z.ID, "dyndns_state", string(b))
}

// pendingDelegations checks zones whose delegation is not visible yet, so
// that people hear about it (notification) without keeping the page open.
func (h *handlers) pendingDelegations(ctx context.Context) {
	zones, err := h.opts.Store.ListDNSZones(ctx)
	if err != nil {
		return
	}
	for _, z := range zones {
		if z.Mode != store.DNSModeAuthoritative || time.Since(z.CreatedAt) > 14*24*time.Hour {
			continue
		}
		var last map[string]json.RawMessage
		_ = json.Unmarshal([]byte(z.LastCheck), &last)
		var d struct {
			Ok bool `json:"ok"`
		}
		_ = json.Unmarshal(last["delegation"], &d)
		if !d.Ok {
			h.runZoneCheck(ctx, z, "delegation")
		}
	}
}

// setWildcard sets A/AAAA of every wildcard name of a provider zone.
func (h *handlers) setWildcard(ctx context.Context, z store.DNSZone, v4, v6 string) error {
	p, err := h.dnsProvider(z)
	if err != nil {
		return err
	}
	for _, name := range z.WildcardNames {
		if v4 != "" {
			if err := p.Set(ctx, name, "A", []string{v4}, max(z.TTL, 60)); err != nil {
				return err
			}
		}
		if v6 != "" {
			if err := p.Set(ctx, name, "AAAA", []string{v6}, max(z.TTL, 60)); err != nil {
				return err
			}
		}
	}
	return nil
}

func hostName() string {
	n, _ := os.Hostname()
	return n
}

func validIPList(list []string) ([]string, error) {
	var out []string
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		ip, err := netip.ParseAddr(s)
		if err != nil || !ip.IsValid() || ip.IsUnspecified() {
			return nil, badRequest("Ungültige IP-Adresse: " + s)
		}
		out = append(out, ip.Unmap().String())
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// secondaryReachable reports whether this server may send queries to a
// second name server. In the network of the server only the operator has any.
func secondaryReachable(tenant string, ip netip.Addr) bool {
	if tenant == store.DefaultTenantID {
		blocked, reason := netguard.Classify(ip, true)
		return !blocked || reason != "metadata" && reason != "multicast"
	}
	blocked, _ := netguard.Classify(ip, false)
	return !blocked
}

func checkSecondaries(tenant string, ips []string) error {
	for _, s := range ips {
		if ip, err := netip.ParseAddr(s); err != nil || !secondaryReachable(tenant, ip) {
			return badRequest("secondaryIps: " + s + " ist keine öffentliche Adresse")
		}
	}
	return nil
}

func validHostName(n string) bool {
	n = strings.TrimSuffix(strings.TrimSpace(n), ".")
	_, ok := dns.IsDomainName(n)
	return ok && n != "" && dnsserver.ValidZoneName(n) == nil
}

// u32 clamps v into the range of uint32 (serials, TTLs).
func u32(v int64) uint32 {
	switch {
	case v < 0:
		return 0
	case v > math.MaxUint32:
		return math.MaxUint32
	}
	return uint32(v)
}
