package server

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/store"
)

// Domains per project (M26) and the DNS module (M28) share one view of DNS:
// hostnames in zones served by CON10ER count as set when CON10ER's own
// records answer them; all other names are asked at the public resolvers of
// the live checks. Zones with a provider token can get missing records set
// by CON10ER ("Jetzt setzen"). All records point to GateControl.

// dnsModuleResolver implements domains.Resolver with the DNS module.
type dnsModuleResolver struct{ h *handlers }

// Via implements domains.Resolver.
func (r dnsModuleResolver) Via() string {
	servers := r.servers()
	names := make([]string, 0, len(servers))
	for _, s := range servers {
		names = append(names, s.Label)
	}
	return strings.Join(names, ", ")
}

func (r dnsModuleResolver) servers() []dnscheck.Server {
	if r.h.dns == nil || r.h.dns.check == nil {
		return nil
	}
	s := r.h.dns.check.Resolvers
	if len(s) > 2 {
		s = s[:2]
	}
	return s
}

// Lookup implements domains.Resolver.
func (r dnsModuleResolver) Lookup(ctx context.Context, host string) (domains.Answer, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if a, ok := r.h.ownZoneAnswer(ctx, host); ok {
		return a, nil
	}
	servers := r.servers()
	if len(servers) == 0 {
		return domains.NetResolver{}.Lookup(ctx, host)
	}
	var lastErr error
	for _, s := range servers {
		var a domains.Answer
		nx := false
		ok := true
		for _, qt := range []uint16{dns.TypeA, dns.TypeAAAA} {
			m, _, err := r.h.dns.check.Query(ctx, s, host, qt, "udp")
			if err != nil {
				lastErr, ok = err, false
				break
			}
			if m.Rcode == dns.RcodeNameError {
				nx = true
				break
			}
			vals, _ := dnscheck.Values(m, host, qt)
			if qt == dns.TypeA {
				a.IPv4 = vals
			} else {
				a.IPv6 = vals
			}
		}
		if !ok {
			continue
		}
		slices.Sort(a.IPv4)
		slices.Sort(a.IPv6)
		a.NotFound = nx || len(a.IPv4)+len(a.IPv6) == 0
		return a, nil
	}
	if lastErr == nil {
		lastErr = errors.New("kein Resolver erreichbar")
	}
	return domains.Answer{}, lastErr
}

// dnsZoneFor returns the most specific zone of the DNS module that contains host.
func (h *handlers) dnsZoneFor(ctx context.Context, host string) (store.DNSZone, bool) {
	var best store.DNSZone
	if h.opts.Store == nil {
		return best, false
	}
	zones, err := h.opts.Store.ListDNSZones(ctx)
	if err != nil {
		return best, false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	found := false
	for _, z := range zones {
		if (host == z.Name || strings.HasSuffix(host, "."+z.Name)) && len(z.Name) > len(best.Name) {
			best, found = z, true
		}
	}
	return best, found
}

// ownZoneAnswer answers host from the records of a zone CON10ER serves
// (generated, from routes, manual). ok is false for names outside them.
func (h *handlers) ownZoneAnswer(ctx context.Context, host string) (domains.Answer, bool) {
	if h.opts.DNS.Disabled {
		return domains.Answer{}, false
	}
	z, ok := h.dnsZoneFor(ctx, host)
	if !ok || z.Mode != store.DNSModeAuthoritative {
		return domains.Answer{}, false
	}
	stored, err := h.opts.Store.ListDNSRecords(ctx, z.ID)
	if err != nil {
		return domains.Answer{}, false
	}
	_, recs := h.zoneData(ctx, z, stored, h.routeHosts(ctx))
	rel := dnsserver.Relative(host, z.Name)
	wild := ""
	if i := strings.IndexByte(rel, '.'); i > 0 {
		wild = "*" + rel[i:]
	} else if rel != "@" {
		wild = "*"
	}
	var a domains.Answer
	match := func(name string) {
		for _, r := range recs {
			if r.Name != name {
				continue
			}
			switch r.Type {
			case "A":
				a.IPv4 = append(a.IPv4, r.Value)
			case "AAAA":
				a.IPv6 = append(a.IPv6, r.Value)
			case "CNAME":
				a.CNAME = strings.TrimSuffix(r.Value, ".")
			}
		}
	}
	match(rel)
	if len(a.IPv4)+len(a.IPv6) == 0 && a.CNAME == "" && wild != "" {
		match(wild)
	}
	slices.Sort(a.IPv4)
	slices.Sort(a.IPv6)
	a.NotFound = len(a.IPv4)+len(a.IPv6) == 0 && a.CNAME == ""
	return a, true
}

// enrichDNSStatus adds what the DNS module knows about host: its zone,
// whether CON10ER serves it and answers _gatecontrol-challenge for it.
func (h *handlers) enrichDNSStatus(ctx context.Context, st *api.DomainDnsStatus) {
	z, ok := h.dnsZoneFor(ctx, st.Hostname)
	if !ok {
		return
	}
	st.Zone = ptr(z.Name)
	if z.Mode == store.DNSModeAuthoritative {
		st.ZoneMode = ptr(api.DomainDnsStatusZoneModeAuthoritative)
		st.Provider = ptr("con10er")
		if stored, err := h.opts.Store.ListDNSRecords(ctx, z.ID); err == nil {
			_, recs := h.zoneData(ctx, z, stored, h.routeHosts(ctx))
			want := challengePrefix + "." + dnsserver.Relative(st.Hostname, z.Name)
			if st.Hostname == z.Name {
				want = challengePrefix
			}
			for _, r := range recs {
				if r.Type == "TXT" && r.Name == want {
					st.Challenge = ptr(true)
				}
			}
		}
	} else {
		st.ZoneMode = ptr(api.DomainDnsStatusZoneModeProvider)
		st.Provider = ptr(z.Provider)
	}
}

func (h *handlers) SetStackDomainDNSRecords(ctx context.Context, req api.SetStackDomainDNSRecordsRequestObject) (api.SetStackDomainDNSRecordsResponseObject, error) {
	s, env, err := h.domainStack(ctx, auth.PermStackRead, auth.PermProxyRead, req.StackId)
	if err != nil {
		return nil, err
	}
	if _, err := require(ctx, auth.PermDNSManage); err != nil {
		return nil, err
	}
	in, err := toDomainInput(ctx, *req.Body)
	if err != nil {
		return nil, err
	}
	if in.domain == "" {
		return nil, badRequest("Domain fehlt")
	}
	dc, err := h.loadDomainContext(ctx, s, env)
	if err != nil {
		return nil, err
	}
	recs, err := h.setDomainRecords(ctx, dc, in)
	if err != nil {
		return nil, err
	}
	return api.SetStackDomainDNSRecords200JSONResponse(recs), nil
}

// setDomainRecords sets the records of a proposal that are not visible yet
// at the provider of the domain's zone and returns their new state.
func (h *handlers) setDomainRecords(ctx context.Context, dc *domainContext, in domainInput) ([]api.DomainDnsRecord, error) {
	z, ok := h.dnsZoneFor(ctx, in.domain)
	if !ok || z.Mode != store.DNSModeProvider || len(z.Token) == 0 || !dnsprovider.HasAPI(z.Provider) {
		return nil, badRequest("Für " + in.domain + " gibt es keine Zone mit API-Token beim Anbieter; die Einträge setzt du selbst")
	}
	in.refresh = true
	prop, _, err := h.buildProposal(ctx, dc, in)
	if err != nil {
		return nil, err
	}
	p, err := h.dnsProvider(z)
	if err != nil {
		return nil, badRequest(err.Error())
	}
	var set []string
	for _, r := range prop.DnsRecords {
		if r.Status == api.DomainDnsRecordStatus(domains.DNSOK) {
			continue
		}
		rel := dnsserver.Relative(r.Name, z.Name)
		if err := p.Set(ctx, rel, string(r.Type), []string{r.Value}, max(z.TTL, 60)); err != nil {
			h.audit(ctx, auditEntry{Action: "dns.records.set", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name,
				Outcome: outcomeFailure, Details: map[string]any{"stack": dc.stack.Name, "set": set, "error": err.Error()}})
			return nil, badRequest("Beim Anbieter: " + err.Error())
		}
		set = append(set, rel+" "+string(r.Type)+" "+r.Value)
	}
	h.audit(ctx, auditEntry{Action: "dns.records.set", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"stack": dc.stack.Name, "domain": in.domain, "set": set}})
	recs := make([]humanDNSRecord, 0, len(prop.DnsRecords))
	for _, r := range prop.DnsRecords {
		recs = append(recs, humanDNSRecord{Name: r.Name, Type: string(r.Type), Value: r.Value})
	}
	out := h.dnsRecordsState(ctx, recs, true)
	if out == nil {
		out = []api.DomainDnsRecord{}
	}
	return out, nil
}

// dnsZoneInfo fills the DNS module fields of a proposal.
func (h *handlers) dnsZoneInfo(ctx context.Context, out *api.StackDomainProposal, domain string) {
	z, ok := h.dnsZoneFor(ctx, domain)
	if !ok {
		return
	}
	out.DnsZoneId = ptr(z.ID)
	out.Zone = ptr(z.Name)
	if z.Mode == store.DNSModeAuthoritative {
		out.DnsZoneMode = ptr(api.StackDomainProposalDnsZoneModeAuthoritative)
		out.DnsRecordsAutomatic = ptr(!h.opts.DNS.Disabled)
		out.ZoneProvider = ptr("con10er")
		return
	}
	out.DnsZoneMode = ptr(api.StackDomainProposalDnsZoneModeProvider)
	out.ZoneProvider = ptr(z.Provider)
	out.DnsCanSet = ptr(len(z.Token) > 0 && dnsprovider.HasAPI(z.Provider))
}

// detectedTargets are the public addresses the DNS module detected for this
// server; only for the local host, other hosts have their own.
func (h *handlers) detectedTargets(ctx context.Context, env store.Environment) domains.Targets {
	if env.Kind != store.EnvironmentLocal || h.dns == nil {
		return domains.Targets{}
	}
	var t domains.Targets
	v4, v6 := h.publicIPs(ctx, false)
	if v4.IsValid() {
		t.IPv4 = v4.String()
	}
	if v6.IsValid() {
		t.IPv6 = v6.String()
	}
	return t
}
