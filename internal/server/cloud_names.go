package server

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"

	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// Who has a domain may use everything below it: cookies of shop.example reach
// a.shop.example, and a route for *.shop.example would take over the names of
// others. In CON10ER Cloud a domain, those below it and those above it
// therefore belong to one tenant, unless the operator allows more.

var (
	errDomainReserved = errStatus(http.StatusConflict, "domain_reserved", "Diese Domain gehört schon zu einem anderen Arbeitsbereich")
	errDomainConflict = errStatus(http.StatusConflict, "domain_conflict",
		"Diese Domain überschneidet sich mit der Domain eines anderen Arbeitsbereichs. Gehört sie dir, melde dich bitte beim Support: Der Betreiber kann sie für dich freigeben.")
	errDomainShared = errStatus(http.StatusBadRequest, "domain_public_suffix",
		"Das ist eine öffentliche Endung (wie co.uk), darunter haben viele ihre Adressen. Nimm deine eigene Domain, zum Beispiel beispiel.co.uk.")
)

// domainGrant lets a tenant use a domain and everything below it although
// another tenant has one above or below.
type domainGrant struct {
	Domain   string `json:"domain"`
	TenantID string `json:"tenantId"`
}

func belowDomain(name, domain string) bool {
	return domain != "" && (name == domain || strings.HasSuffix(name, "."+domain))
}

// namesOverlap reports whether two names cannot belong to different tenants:
// they are the same or one is below the other. Below a public suffix such as
// co.uk or github.io everybody has names. A wildcard there would take them
// all: customers never get one, see publicSuffix.
func namesOverlap(a, b string) bool {
	if a == b {
		return true
	}
	upper, lower := a, b
	if len(strings.TrimPrefix(a, "*.")) > len(strings.TrimPrefix(b, "*.")) {
		upper, lower = b, a
	}
	base, wild := strings.CutPrefix(upper, "*.")
	if !belowDomain(strings.TrimPrefix(lower, "*."), base) {
		return false
	}
	if wild {
		return true
	}
	return !publicSuffix(base)
}

// publicSuffix reports whether everybody may have names below a domain: com,
// co.uk, github.io, also a single label that is no known suffix.
func publicSuffix(domain string) bool {
	s, _ := publicsuffix.PublicSuffix(domain)
	return s == domain
}

// namePolicy prepares what a tenant may use, nil without CON10ER Cloud.
func (h *handlers) namePolicy(ctx context.Context, tenantID string) (store.NamePolicy, error) {
	if !h.opts.Cloud.Enabled {
		return nil, nil
	}
	if tenantID == "" {
		tenantID = store.DefaultTenantID
	}
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return nil, err
	}
	var customer *store.CloudTenant
	var slugs map[string]bool
	if h.guardedTenant(ctx, tenantID) {
		c, err := h.opts.Store.GetCloudTenant(store.Unscoped(ctx), tenantID)
		if err != nil {
			return nil, err
		}
		list, err := h.opts.Store.ListCloudTenants(store.Unscoped(ctx), store.CloudTenantFilter{})
		if err != nil {
			return nil, err
		}
		customer, slugs = &c, map[string]bool{}
		for _, t := range list {
			slugs[t.Slug] = true
		}
	}
	granted := func(tenant, name string) bool {
		name = strings.TrimPrefix(name, "*.")
		return slices.ContainsFunc(set.DomainGrants, func(g domainGrant) bool { return g.TenantID == tenant && belowDomain(name, g.Domain) })
	}
	// Names of the operator that are in no table.
	var own []store.NameClaim
	if set.AppDomain != "" {
		own = append(own, store.NameClaim{Name: set.AppDomain, TenantID: store.DefaultTenantID})
	}
	if u, err := url.Parse(h.opts.PublicURL); err == nil && u.Hostname() != "" && net.ParseIP(u.Hostname()) == nil {
		own = append(own, store.NameClaim{Name: strings.ToLower(u.Hostname()), TenantID: store.DefaultTenantID})
	}
	own = append(own, h.managementClaims(store.Unscoped(ctx))...)
	return func(names []string, others []store.NameClaim) error {
		for _, n := range names {
			if base, wild := strings.CutPrefix(n, "*."); wild && customer != nil && publicSuffix(base) {
				return errDomainShared
			}
			inApps := belowDomain(strings.TrimPrefix(n, "*."), set.AppDomain)
			if inApps && customer != nil && !ownsAppAddress(*customer, slugs, strings.TrimSuffix(n, "."+set.AppDomain)) {
				return errDomainReserved
			}
			for _, c := range slices.Concat(own, others) {
				if c.TenantID == tenantID {
					continue
				}
				if c.Name == n {
					return errDomainReserved
				}
				// Below the app domain the short name says whose a name is.
				if inApps || !namesOverlap(n, c.Name) || granted(tenantID, n) || granted(c.TenantID, c.Name) {
					continue
				}
				return errDomainConflict
			}
		}
		return nil
	}, nil
}

// ownsAppAddress reports whether name below the app domain is one of the
// tenant: "<label>-<short name>". "a-b-c" could be of "c" or of "b-c": the
// longest short name wins.
func ownsAppAddress(c store.CloudTenant, slugs map[string]bool, name string) bool {
	if strings.Contains(name, ".") {
		return false
	}
	for i := 1; i < len(name); i++ {
		if name[i] == '-' && slugs[name[i+1:]] {
			return name[i+1:] == c.Slug
		}
	}
	return false
}

// checkRouteOwner keeps tenants from taking a hostname that belongs to
// another one, before anything else is done. The store checks again when it
// writes a route.
func (h *handlers) checkRouteOwner(ctx context.Context, tenantID, routeID string, names []string) error {
	policy, err := h.namePolicy(ctx, tenantID)
	if err != nil || policy == nil {
		return err
	}
	if tenantID == "" {
		tenantID = store.DefaultTenantID
	}
	all, err := h.opts.Store.ListNameClaims(store.Unscoped(ctx))
	if err != nil {
		return err
	}
	// A route keeps the names it has.
	names = slices.DeleteFunc(slices.Clone(names), func(n string) bool {
		return n == "" || routeID != "" && slices.ContainsFunc(all, func(c store.NameClaim) bool {
			return c.RouteID == routeID && c.TenantID == tenantID && c.Name == n
		})
	})
	err = policy(names, slices.DeleteFunc(all, func(c store.NameClaim) bool { return routeID != "" && c.RouteID == routeID }))
	if errors.Is(err, errDomainConflict) {
		h.tellOperators(ctx, "domain_conflict:"+tenantID, "Zwei Mandanten möchten dieselbe Domain nutzen",
			"„"+strings.Join(names, ", ")+"“ von "+h.cloudTenantName(ctx, tenantID)+" überschneidet sich mit der Domain eines anderen Mandanten. "+
				"Unter Einstellungen › Server › Cloud-Hosts lässt sie sich für einen Mandanten freigeben.",
			"domains", strings.Join(names, ", "), "tenant", h.cloudTenantName(ctx, tenantID))
	}
	return err
}

// askRouteOwner is checkRouteOwner for requests that takenGuard does not see
// as such: a domain given for an app, a stack or a wildcard certificate.
// Whose names exist is answered as rarely as there; asking again for the
// same name (the preview of an app) counts once.
func (h *handlers) askRouteOwner(ctx context.Context, tenantID, name string) error {
	p, ok := principalFrom(ctx)
	if !h.opts.Cloud.Enabled || !ok || p.Grants == nil || p.Grants.PlatformAdmin() {
		return h.checkRouteOwner(ctx, tenantID, "", []string{name})
	}
	l := h.taken.get(p.Grants.Tenant())
	last, _ := h.takenLast.Load(p.Grants.Tenant())
	if last != name && l.Tokens() < 1 {
		return errTakenOften
	}
	err := h.checkRouteOwner(ctx, tenantID, "", []string{name})
	if (errors.Is(err, errDomainReserved) || errors.Is(err, errDomainConflict)) && last != name {
		l.Allow()
		h.takenLast.Store(p.Grants.Tenant(), name)
	}
	return err
}

// checkZoneOwner is checkRouteOwner for a DNS zone. A customer may not have
// one for a public suffix.
func (h *handlers) checkZoneOwner(ctx context.Context, tenantID, name string) error {
	if publicSuffix(name) && h.guardedTenant(ctx, tenantID) {
		return errDomainShared
	}
	return h.checkRouteOwner(ctx, tenantID, "", []string{name})
}

// checkWildcardOwner is askRouteOwner for a certificate for *.domain.
func (h *handlers) checkWildcardOwner(ctx context.Context, tenantID, domain string) error {
	return h.askRouteOwner(ctx, tenantID, "*."+domain)
}

// fbNames are the policies for the names an import writes, prepared before
// its transaction: for routes by host, for zones by tenant.
type fbNames struct{ routes, zones map[string]store.NamePolicy }

func (h *handlers) fbNamePolicies(ctx context.Context, plan *fbPlan, settings fbPlanSettings) (fbNames, error) {
	n := fbNames{zones: map[string]store.NamePolicy{}}
	var err error
	if n.routes, err = h.opts.Store.RoutePolicies(ctx, slices.Collect(maps.Values(settings.Environments))...); err != nil {
		return n, err
	}
	for _, it := range plan.Items {
		if it.Table != "dns_zones" && it.Table != "edge_wildcards" {
			continue
		}
		if _, ok := n.zones[it.targetTenant]; ok {
			continue
		}
		if n.zones[it.targetTenant], err = h.namePolicy(ctx, it.targetTenant); err != nil {
			return n, err
		}
	}
	return n, nil
}

// fbCheckOwners checks the names of the written items inside the
// transaction. With a guard those that belong to others are added to bad and
// left out like any other refused item, else the import ends.
func (h *handlers) fbCheckOwners(ctx context.Context, tx *sql.Tx, plan *fbPlan, written []*fbItem, names fbNames, g *fbGuard, bad map[*fbItem]error) error {
	for _, it := range written {
		if bad[it] != nil {
			continue
		}
		one := &fbPlan{Items: []*fbItem{it}, server: plan.server}
		err := h.fbCheckNames(ctx, tx, one, names.routes)
		if err == nil {
			err = h.fbCheckZones(ctx, tx, one, names.zones)
		}
		var refused *httpError
		if err != nil && (g == nil || !errors.As(err, &refused)) {
			return err
		}
		if err != nil {
			bad[it] = err
		}
	}
	return nil
}

// fbCheckZones checks imported DNS zones and wildcard certificates in the
// transaction of the import, after they are written. policies are those of
// namePolicy for the tenants that get something, prepared before the
// transaction.
func (h *handlers) fbCheckZones(ctx context.Context, tx *sql.Tx, plan *fbPlan, policies map[string]store.NamePolicy) error {
	for _, it := range plan.Items {
		if it.Action != fbActNew && it.Action != fbActCopy && it.Action != fbActReplace {
			continue
		}
		var column, prefix string
		switch it.Table {
		case "dns_zones":
			column = "name"
		case "edge_wildcards":
			column, prefix = "domain", "*."
		default:
			continue
		}
		rows, err := h.opts.Store.SelectRows(ctx, tx, it.Table, "id = ?", it.finalID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			policy := policies[r.Str("tenant_id")]
			if policy == nil {
				continue
			}
			names := []string{prefix + r.Str(column)}
			if prefix == "" && publicSuffix(names[0]) {
				names = append(names, "*."+names[0]) // refused for customers
			}
			if err := h.opts.Store.CheckNames(ctx, tx, names, policy); err != nil {
				return err
			}
		}
	}
	return nil
}

// fbCheckNames checks the names of imported routes in the transaction of the
// import.
func (h *handlers) fbCheckNames(ctx context.Context, tx *sql.Tx, plan *fbPlan, policies map[string]store.NamePolicy) error {
	if !h.opts.Cloud.Enabled {
		return nil
	}
	var list []store.ProxyRoute
	for _, it := range plan.Items {
		if it.Table != "proxy_routes" || it.Action != fbActNew && it.Action != fbActCopy && it.Action != fbActReplace {
			continue
		}
		rows, err := h.opts.Store.SelectRows(ctx, tx, "proxy_routes", "id = ?", it.finalID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			list = append(list, store.ProxyRoute{ID: r.Str("id"), EnvironmentID: r.Str("environment_id"), Kind: r.Str("kind"),
				Hostname: r.Str("hostname"), Options: r.Str("options")})
		}
	}
	if len(list) == 0 {
		return nil
	}
	return routeConflict(h.opts.Store.CheckRouteNames(ctx, tx, list, policies))
}

// cleanGrants normalises the domains that the operator allows, and forgets
// those of tenants that are gone.
func (h *handlers) cleanGrants(ctx context.Context, in []domainGrant) ([]domainGrant, error) {
	if len(in) > 500 {
		return nil, errors.New("höchstens 500 freigegebene Domains")
	}
	var out []domainGrant
	for _, g := range in {
		g.Domain = strings.TrimPrefix(normDomain(g.Domain), "*.")
		if g.Domain == "" || !strings.Contains(g.Domain, ".") || !routes.ValidHostname(g.Domain) {
			return nil, errors.New("ungültige Domain: " + g.Domain)
		}
		if _, err := h.opts.Store.GetTenant(store.Unscoped(ctx), g.TenantID); isStoreNotFound(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out, nil
}
