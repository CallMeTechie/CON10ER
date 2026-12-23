package server

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/store"
)

// GetCloudAppDomain shows the operator whether the app domain is ready for
// customers: *.<domain> points to the entrance and one wildcard certificate
// covers all addresses. Zone, access and certificate live in the operator's
// tenant (see cloud_names.go: the name is reserved for it).
func (h *handlers) GetCloudAppDomain(ctx context.Context, _ api.GetCloudAppDomainRequestObject) (api.GetCloudAppDomainResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return nil, err
	}
	out := api.CloudAppDomain{Domain: set.AppDomain, OwnTenant: tenantOfCtx(ctx) == store.DefaultTenantID}
	out.Dns.State, out.Dns.Expected, out.Dns.Found = api.CloudAppDomainDnsStateNone, []string{}, []string{}
	out.Certificate.State = api.CloudAppDomainCertificateStateNone
	if set.AppDomain == "" {
		return api.GetCloudAppDomain200JSONResponse(out), nil
	}
	octx := store.WithTenant(store.Unscoped(ctx), store.DefaultTenantID)
	zones, err := h.opts.Store.ListDNSZones(octx)
	if err != nil {
		return nil, err
	}
	z, ok := providerZoneFor(set.AppDomain, zones)
	if ok {
		out.Zone = &api.CloudAppDomainZone{Id: z.ID, Name: z.Name, Provider: api.DnsProvider(z.Provider),
			// The button of the zone sets its own wildcard names.
			CanApply: z.Name == set.AppDomain && slices.Contains(z.WildcardNames, "*") && len(z.Token) > 0 && dnsprovider.HasAPI(z.Provider)}
	} else if z, ok = ownZoneFor(set.AppDomain, zones); !ok {
		z = store.DNSZone{}
	}
	v4, v6 := h.recordTargets(ctx, z)
	for _, ip := range []string{v4, v6} {
		if ip != "" {
			out.Dns.Expected = append(out.Dns.Expected, ip)
		}
	}
	out.Dns.State, out.Dns.Found = h.wildcardPointsTo(ctx, set.AppDomain, v4, v6)

	list, err := h.opts.Store.ListEdgeWildcards(octx)
	if err != nil {
		return nil, err
	}
	for _, w := range list {
		if w.Domain != set.AppDomain {
			continue
		}
		a := h.wildcardResponse(octx, w)
		out.Certificate.State = api.CloudAppDomainCertificateState(a.State)
		out.Certificate.Method, out.Certificate.NotAfter, out.Certificate.Message = &a.Method, a.Certificate.NotAfter, a.Certificate.Error
	}
	return api.GetCloudAppDomain200JSONResponse(out), nil
}

// wildcardPointsTo asks the public resolvers for a random name below domain
// and compares the answer with the addresses of the entrance.
func (h *handlers) wildcardPointsTo(ctx context.Context, domain, v4, v6 string) (api.CloudAppDomainDnsState, []string) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	name := randomLabel("c10-") + "." + domain
	found := []string{}
	for _, r := range h.dns.check.Resolvers {
		a, _, err := h.dns.check.Query(ctx, r, name, dns.TypeA, "udp")
		if err != nil {
			continue
		}
		aaaa, _, err := h.dns.check.Query(ctx, r, name, dns.TypeAAAA, "udp")
		if err != nil {
			continue
		}
		got4, _ := dnscheck.Values(a, name, dns.TypeA)
		got6, _ := dnscheck.Values(aaaa, name, dns.TypeAAAA)
		found = append(append(found, got4...), got6...)
		switch {
		case len(found) == 0:
			return api.CloudAppDomainDnsStateMissing, found
		case v4 == "" && v6 == "":
			return api.CloudAppDomainDnsStateUnknown, found
		// One family may be missing, but every address must lead here.
		case onlyIP(got4, v4) && onlyIP(got6, v6):
			return api.CloudAppDomainDnsStateOk, found
		}
		return api.CloudAppDomainDnsStateDifferent, found
	}
	return api.CloudAppDomainDnsStateUnknown, found
}

// onlyIP reports whether got holds no other address than want.
func onlyIP(got []string, want string) bool {
	w, _ := netip.ParseAddr(want)
	return !slices.ContainsFunc(got, func(s string) bool {
		ip, err := netip.ParseAddr(s)
		return err != nil || ip != w
	})
}
