package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsserver"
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
	// ACMENameserver is the address (host:port) the proxy's ACME client
	// sends RFC 2136 updates to (CON10ER_DNS_ACME_NAMESERVER); empty = the
	// zone's public address on port 53.
	ACMENameserver string
	// DelegationCache is how long an automatic delegation check (human
	// steps of plans) is reused (default 25s).
	DelegationCache time.Duration
	// ProbePort is the port the checks expect the DNS server on at the
	// public address (default 53; tests).
	ProbePort int
	// RouteHosts returns the host names of the proxy routes (M25/M26) so
	// that authoritative zones answer for them; nil means proxyRouteHosts.
	RouteHosts func(ctx context.Context) ([]RouteHost, error)
}

// RouteHost is a host name served by a project, for RecordsForZone.
type RouteHost struct {
	Hostname string
	// Project is the stack the name belongs to (shown as the record's source).
	Project string
	// IPv4 and IPv6 are the addresses of the host the project runs on;
	// both empty means the zone's server addresses.
	IPv4, IPv6 string
	// CNAME is the tunnel target (<id>.cfargotunnel.com) of a host with a
	// tunnel (M29); it replaces the addresses.
	CNAME string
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
	st.srv = dnsserver.New(dnsserver.Options{Addr: o.listen(), Log: h.log, Update: h.dnsUpdate, OnTransfer: h.dnsTransferEvent})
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

func tsigName(purpose, zone string) string {
	if purpose == "update" {
		return "con10er-acme." + dnsserver.Fqdn(zone)
	}
	return "con10er-axfr." + dnsserver.Fqdn(zone)
}

func (h *handlers) openDNSSecret(z store.DNSZone, purpose string) string {
	sealed := z.TSIGSecret
	if purpose == "update" {
		sealed = z.UpdateSecret
	}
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
	if f := h.opts.DNS.Provider; f != nil {
		return f(z.Provider, token, z.Name)
	}
	p, err := dnsprovider.New(z.Provider, token, z.Name, dnsprovider.Options{})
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
// every name inside the zone gets A/AAAA records with the project host's
// addresses, or the zone's server addresses.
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
		if rh.CNAME != "" {
			out = append(out, ZoneRecord{Record: dnsserver.Record{Name: rel, Type: "CNAME", Value: dnsserver.Fqdn(rh.CNAME)}, Source: "project",
				Project: rh.Project})
			continue
		}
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
			if z.Notify {
				out.Notify = append(out.Notify, ip.Unmap().String())
			}
		}
	}
	if z.TransferTSIG && len(z.TSIGSecret) > 0 {
		out.TransferKey = tsigName("transfer", z.Name)
	}
	if len(z.UpdateSecret) > 0 {
		out.UpdateKey = tsigName("update", z.Name)
	}
	for _, r := range RecordsForZone(z.Name, v4, v6, routes) {
		out.Records = append(out.Records, r.Record)
		recs = append(recs, r)
	}
	for _, r := range stored {
		if r.ZoneID != z.ID {
			continue
		}
		rec := dnsserver.Record{Name: r.Name, Type: r.Type, TTL: u32(int64(r.TTL)), Value: r.Value}
		if r.Type == "TXT" && r.Source == store.DNSSourceACME {
			rec.TTL = 60
		}
		out.Records = append(out.Records, rec)
		recs = append(recs, ZoneRecord{Record: rec, Source: r.Source, ID: r.ID, Note: r.Note, ExpiresAt: r.ExpiresAt})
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
		for _, p := range []string{"transfer", "update"} {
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

// dnsUpdate stores accepted RFC 2136 changes (only _acme-challenge TXT).
func (h *handlers) dnsUpdate(ctx context.Context, zone string, ops []dnsserver.UpdateOp) error {
	ctx = withActor(ctx, actor{Type: "system", Name: "dns-update"})
	z, ok := h.zoneByName(ctx, zone)
	if !ok {
		return fmt.Errorf("zone %s unknown", zone)
	}
	recs, err := h.opts.Store.ListDNSRecords(ctx, z.ID)
	if err != nil {
		return err
	}
	n := 0
	for _, r := range recs {
		if r.Source == store.DNSSourceACME {
			n++
		}
	}
	now := time.Now()
	for _, op := range ops {
		rel := dnsserver.Relative(op.Name, z.Name)
		if op.Delete {
			if _, err := h.opts.Store.DeleteDNSRecordsWhere(ctx, z.ID, rel, "TXT", store.DNSSourceACME, op.Value); err != nil {
				return err
			}
			continue
		}
		if n >= dnsserver.MaxACMERecords {
			return fmt.Errorf("too many DNS-01 records in %s", z.Name)
		}
		exp := now.Add(24 * time.Hour)
		if err := h.opts.Store.CreateDNSRecord(ctx, store.DNSRecord{ID: uuid.NewString(), ZoneID: z.ID, Name: rel, Type: "TXT", Value: op.Value,
			TTL: 60, Source: store.DNSSourceACME, Note: "DNS-01", ExpiresAt: &exp, CreatedBy: "dns-update", CreatedAt: now}); err != nil {
			return err
		}
		n++
	}
	names := []string{}
	for _, op := range ops {
		names = appendUnique(names, op.Name)
	}
	h.audit(ctx, auditEntry{Action: "dns.update", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"names": names, "changes": len(ops)}})
	h.syncDNS(ctx)
	return nil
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
// current public address.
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

// ACMEDNSProvider is a DNS-01 provider for the certificates of the proxy
// (M27): CON10ER's own zones via RFC 2136, and zones with a wildcard at a
// provider whose API token may set the TXT records. It mirrors
// proxy.DNSProvider; wireDNSProxy registers dnsACMEProviders with
// registerACMEDNSSource.
type ACMEDNSProvider struct {
	ID       string
	Zone     string
	Provider string
	// Env are the lego variables of the provider.
	Env map[string]string
	// OwnServer marks the built-in DNS server as the target: a proxy on
	// this server's own host may reach it directly (localDNSProviders).
	OwnServer bool
}

// legoProviderEnv maps the API token of a zone with a wildcard at the
// provider to the variables of the matching lego provider. Hetzner tokens
// are tokens of the Hetzner Cloud API (as in internal/dnsprovider).
func legoProviderEnv(kind, token string) (string, map[string]string, bool) {
	switch kind {
	case dnsprovider.Cloudflare:
		return "cloudflare", map[string]string{"CF_DNS_API_TOKEN": token}, true
	case dnsprovider.Hetzner:
		return "hetzner", map[string]string{"HETZNER_API_TOKEN": token}, true
	case dnsprovider.IONOS:
		return "ionos", map[string]string{"IONOS_API_KEY": token}, true
	case dnsprovider.DeSEC:
		return "desec", map[string]string{"DESEC_TOKEN": token}, true
	case dnsprovider.INWX:
		user, pass, ok := strings.Cut(token, ":")
		if !ok || user == "" || pass == "" {
			return "", nil, false
		}
		return "inwx", map[string]string{"INWX_USERNAME": user, "INWX_PASSWORD": pass}, true
	}
	return "", nil, false
}

// dnsACMEProviders returns one RFC 2136 provider per authoritative zone
// and one API provider per zone with a wildcard at the provider that has
// "Zertifikate per DNS-01 über die API" switched on and a token.
//
// The name server address of RFC 2136 must be reachable from the proxy
// container: by default the zone's public IPv4 on port 53 (the published
// port of the DNS server); DNSOptions.ACMENameserver
// (CON10ER_DNS_ACME_NAMESERVER) replaces it. Without that setting, the
// proxy on this server's own host talks to the DNS server directly
// (localDNSProviders).
func (h *handlers) dnsACMEProviders(ctx context.Context) ([]ACMEDNSProvider, error) {
	if h.opts.Store == nil {
		return nil, nil
	}
	zones, err := h.opts.Store.ListDNSZones(ctx)
	if err != nil {
		return nil, err
	}
	var out []ACMEDNSProvider
	for _, z := range zones {
		if z.Mode == store.DNSModeProvider {
			if !z.ACMEDNS01 || len(z.Token) == 0 {
				continue
			}
			token, err := h.openDNSToken(z)
			if err != nil || token == "" {
				continue
			}
			if kind, env, ok := legoProviderEnv(z.Provider, token); ok {
				out = append(out, ACMEDNSProvider{ID: "dns-" + z.ID, Zone: z.Name, Provider: kind, Env: env})
			}
			continue
		}
		if z.Mode != store.DNSModeAuthoritative || h.opts.DNS.Disabled {
			continue
		}
		secret := h.openDNSSecret(z, "update")
		if secret == "" {
			continue
		}
		ns := h.opts.DNS.ACMENameserver
		if ns == "" {
			v4, v6 := h.serverIPs(ctx, z)
			switch {
			case v4 != "":
				ns = net.JoinHostPort(v4, "53")
			case v6 != "":
				ns = net.JoinHostPort(v6, "53")
			default:
				continue
			}
		}
		out = append(out, ACMEDNSProvider{ID: "dns-" + z.ID, Zone: z.Name, Provider: "rfc2136", Env: map[string]string{
			"RFC2136_NAMESERVER":     ns,
			"RFC2136_TSIG_KEY":       tsigName("update", z.Name),
			"RFC2136_TSIG_SECRET":    secret,
			"RFC2136_TSIG_ALGORITHM": dnsAlgo,
		}, OwnServer: h.opts.DNS.ACMENameserver == ""})
	}
	return out, nil
}
