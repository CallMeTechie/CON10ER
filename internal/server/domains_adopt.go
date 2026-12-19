package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// Taking over existing routes (0.8.1): a stack whose services got routes
// outside its Domains tab (Domains page, routes API) has no saved domain
// decision, so the tab used to offer a new domain as if there were none.
// The decision is now built from those routes; applying it afterwards
// rebuilds the same routes.

// routeAdoption is the domain decision the routes of a project form.
type routeAdoption struct {
	domain  string
	choices []savedChoice
	err     string
}

// adoptRoutes derives the decision from the routes that target the
// project: the main route gives the domain; every other route must be a
// subdomain, path or TCP route of it, one per service.
func adoptRoutes(dc *domainContext) routeAdoption {
	var ad routeAdoption
	if len(dc.project) == 0 {
		ad.err = "Es gibt keine Routen für diesen Stack"
		return ad
	}
	if dc.parseErr != "" {
		ad.err = dc.parseErr
		return ad
	}
	ad.domain = routeDomain(dc.project)
	byService := map[string]store.ProxyRoute{}
	for _, r := range dc.project {
		if !slices.ContainsFunc(dc.services, func(s domains.Service) bool { return s.Name == r.TargetService }) {
			ad.err = fmt.Sprintf("Die Route %s zielt auf den Dienst %s, den compose.yaml nicht kennt", r.Hostname, r.TargetService)
			return ad
		}
		if _, dup := byService[r.TargetService]; dup {
			ad.err = fmt.Sprintf("Der Dienst %s hat mehrere Routen; eine Domain-Entscheidung kennt eine Route je Dienst", r.TargetService)
			return ad
		}
		if !r.Enabled {
			ad.err = fmt.Sprintf("Die Route %s ist ausgeschaltet", r.Hostname)
			return ad
		}
		byService[r.TargetService] = r
	}
	for _, svc := range dc.services {
		r, ok := byService[svc.Name]
		if !ok {
			ad.choices = append(ad.choices, savedChoice{Service: svc.Name, Mode: api.StackDomainChoiceMode(domains.ModeInternal)})
			continue
		}
		c := savedChoice{Service: svc.Name, Port: ptr(r.TargetPort), RouteLogin: ptr(r.RouteLogin)}
		opts := toRoute(r).Options
		c.IpAllow = ptr(append([]string{}, opts.IPAllow...))
		label, inDomain := "", r.Hostname == ad.domain
		if !inDomain && strings.HasSuffix(r.Hostname, "."+ad.domain) {
			label, inDomain = strings.TrimSuffix(r.Hostname, "."+ad.domain), true
		}
		switch {
		case !inDomain || (label != "" && !domains.ValidLabel(label)):
			ad.err = fmt.Sprintf("Die Route %s gehört nicht zur Domain %s", r.Hostname, ad.domain)
			return ad
		case r.Kind == routes.KindTCP:
			c.Mode, c.Label, c.EntryPort, c.Tls = api.StackDomainChoiceMode(domains.ModeTCP), ptr(label), ptr(r.EntryPort), ptr(r.TLSMode != routes.TLSNone)
		case r.PathPrefix != "":
			if label != "" {
				ad.err = fmt.Sprintf("Die Pfad-Route %s%s liegt nicht auf %s", r.Hostname, r.PathPrefix, ad.domain)
				return ad
			}
			c.Mode, c.Path, c.StripPrefix = api.StackDomainChoiceMode(domains.ModePath), ptr(r.PathPrefix), ptr(r.StripPrefix)
		case label == "":
			c.Mode = api.StackDomainChoiceMode(domains.ModeMain)
		default:
			c.Mode, c.Label = api.StackDomainChoiceMode(domains.ModeSubdomain), ptr(label)
		}
		if c.Mode == api.StackDomainChoiceMode(domains.ModeMain) || c.Mode == api.StackDomainChoiceMode(domains.ModeSubdomain) {
			c.Aliases, c.RedirectAliases = ptr(append([]string{}, opts.Aliases...)), ptr(opts.RedirectAliases)
		}
		ad.choices = append(ad.choices, c)
	}
	return ad
}

// useProjectRoutes makes every route of the project a route of the stack
// for planning (it reuses them instead of seeing them as conflicts).
func (dc *domainContext) useProjectRoutes() {
	dc.routes = slices.Clone(dc.project)
	var others []store.ProxyRoute
	for _, o := range dc.others {
		if !slices.ContainsFunc(dc.project, func(r store.ProxyRoute) bool { return r.ID == o.ID }) {
			others = append(others, o)
		}
	}
	dc.others = others
}

// sameRoute compares what a route does (not its ID, source, note or times).
func sameRoute(a, b store.ProxyRoute) bool {
	norm := func(r store.ProxyRoute) store.ProxyRoute {
		r.ID, r.Source, r.Note, r.CreatedBy, r.CreatedAt, r.UpdatedAt, r.Sync, r.TenantID = "", "", "", "", time.Time{}, time.Time{}, store.RouteSync{}, ""
		o := toRoute(r).Options
		if len(o.IPAllow) == 0 {
			o.IPAllow = nil
		}
		if len(o.Aliases) == 0 {
			o.Aliases = nil
		}
		raw, _ := json.Marshal(o)
		r.Options = string(raw)
		if len(r.LoginGroups) == 0 {
			r.LoginGroups = nil
		}
		return r
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

// checkAdoption makes sure applying the adopted decision rebuilds exactly
// the routes there are: same IDs, nothing new, nothing removed or changed.
func (h *handlers) checkAdoption(ctx context.Context, dc *domainContext, ad routeAdoption) ([]domains.Choice, error) {
	dc.proposal = domains.Propose(dc.services, domains.Options{})
	cs, err := effectiveChoices(dc.proposal, nil, ad.choices)
	if err != nil {
		return nil, err
	}
	if err := domains.Check(ad.domain, cs); err != nil {
		return nil, err
	}
	planned := planRoutes(dc, ad.domain, cs)
	if len(planned) != len(dc.project) || len(removedRoutes(dc, planned)) > 0 {
		return nil, fmt.Errorf("die Routen lassen sich nicht als Domain %s abbilden", ad.domain)
	}
	now := time.Now().UTC()
	for _, p := range planned {
		if !p.existing {
			return nil, fmt.Errorf("für %s gäbe es eine neue Route", p.route.Hostname)
		}
		r, err := h.domainRoute(ctx, dc, ad.domain, p, now, "")
		if err != nil {
			return nil, err
		}
		if !sameRoute(r, p.old) {
			return nil, fmt.Errorf("die Route %s würde beim Anwenden geändert", p.old.Hostname)
		}
	}
	return cs, nil
}

// adoption returns the decision the routes of the project form, checked,
// for a stack without a saved domain ("" domain when there is none).
func (h *handlers) adoption(ctx context.Context, dc *domainContext) routeAdoption {
	if dc.saved != nil || len(dc.project) == 0 {
		return routeAdoption{}
	}
	ad := adoptRoutes(dc)
	if ad.err != "" {
		return ad
	}
	check := *dc
	check.useProjectRoutes()
	if _, err := h.checkAdoption(ctx, &check, ad); err != nil {
		ad.err = err.Error()
	}
	return ad
}

// prepareAdoption works out the decision the existing routes form for a
// stack without a saved domain. When domain is that one (or empty), the
// adopted decision stands in for the saved one and the routes of the
// project count as the stack's, so proposal and apply reuse them.
func (h *handlers) prepareAdoption(ctx context.Context, dc *domainContext, domain string) routeAdoption {
	ad := h.adoption(ctx, dc)
	if ad.domain != "" && ad.err == "" && (domain == "" || domain == ad.domain) {
		dc.adopted, dc.adoptDomain = ad.choices, ad.domain
		dc.useProjectRoutes()
	}
	return ad
}

// setAdoption adds the existing routes and the adoption to a proposal.
func (h *handlers) setAdoption(ctx context.Context, out *api.StackDomainProposal, dc *domainContext, ad routeAdoption, refresh bool) {
	if len(dc.project) == 0 {
		return
	}
	out.ExistingRoutes = ptr(h.existingRoutes(ctx, dc, refresh))
	if ad.domain != "" {
		out.AdoptDomain = ptr(ad.domain)
	}
	if ad.err != "" {
		out.AdoptError = ptr(ad.err)
	}
}

// existingRoutes lists the routes of the project for the Domains tab.
func (h *handlers) existingRoutes(ctx context.Context, dc *domainContext, refresh bool) []api.StackDomainExistingRoute {
	out := []api.StackDomainExistingRoute{}
	now := time.Now()
	for _, r := range dc.project {
		o := toRoute(r).Options
		e := api.StackDomainExistingRoute{Id: r.ID, Kind: api.StackDomainExistingRouteKind(r.Kind), Hostname: r.Hostname,
			PathPrefix: nonEmpty(r.PathPrefix), EntryPort: ptrIf(r.EntryPort), Service: r.TargetService, Port: r.TargetPort,
			Source: r.Source, Enabled: r.Enabled, Aliases: append([]string{}, o.Aliases...)}
		if len(o.Aliases) > 0 {
			e.RedirectAliases = ptr(o.RedirectAliases)
		}
		cert := routeCertificate(r, dc.certs, now)
		e.Certificate = &cert
		dns := h.dnsStatus(ctx, r.Hostname, dc.targets, refresh)
		e.Dns = &dns
		out = append(out, e)
	}
	return out
}

func (h *handlers) AdoptStackDomainRoutes(ctx context.Context, req api.AdoptStackDomainRoutesRequestObject) (api.AdoptStackDomainRoutesResponseObject, error) {
	s, env, err := h.domainStack(ctx, auth.PermStackWrite, auth.PermProxyManage, req.StackId)
	if err != nil {
		return nil, err
	}
	if !domainsSupported(env) {
		return nil, errStatus(http.StatusConflict, "unsupported", "Domains pro Projekt gibt es für Compose-Stacks auf Docker und Podman")
	}
	dc, err := h.loadDomainContext(ctx, s, env)
	if err != nil {
		return nil, err
	}
	if dc.saved != nil {
		return nil, errStatus(http.StatusConflict, "conflict", "Der Stack hat schon eine Domain ("+dc.saved.Domain+")")
	}
	ad := adoptRoutes(dc)
	if ad.err != "" {
		return nil, errStatus(http.StatusConflict, "not_adoptable", ad.err)
	}
	dc.useProjectRoutes()
	cs, err := h.checkAdoption(ctx, dc, ad)
	if err != nil {
		return nil, errStatus(http.StatusConflict, "not_adoptable", err.Error())
	}
	// The routes become routes of the stack; nothing else of them changes.
	adopted := 0
	for _, r := range dc.project {
		if r.Source == "stack" {
			continue
		}
		r.Source, r.UpdatedAt = "stack", time.Now().UTC()
		if err := h.opts.Store.UpdateProxyRoute(ctx, r); err != nil {
			return nil, routeConflict(err)
		}
		adopted++
	}
	// Every host port stays: taking over changes nothing in compose.yaml.
	keep := make([]string, 0, len(dc.services))
	for _, svc := range dc.services {
		keep = append(keep, svc.Name)
	}
	choices, _ := json.Marshal(toSavedChoices(cs))
	keepJSON, _ := json.Marshal(keep)
	now := time.Now().UTC()
	if err := h.opts.Store.PutStackDomain(ctx, store.StackDomain{StackID: s.ID, Domain: ad.domain, Choices: string(choices),
		KeepPorts: string(keepJSON), ServicesHash: servicesHash(dc.services), AppliedAt: &now, AppliedBy: actorName(ctx)}); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "stack.domain.adopt", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: map[string]any{"domain": ad.domain, "routes": len(dc.project),
			"sourceChanged": adopted}})
	if adopted > 0 {
		h.kickRoutes(env.ID)
	}
	dc, err = h.loadDomainContext(ctx, s, env)
	if err != nil {
		return nil, err
	}
	out, _, err := h.buildProposal(ctx, dc, domainInput{domain: ad.domain, clientIP: clientAddr(ctx)})
	if err != nil {
		return nil, err
	}
	out.ExistingRoutes = ptr(h.existingRoutes(ctx, dc, false))
	return api.AdoptStackDomainRoutes200JSONResponse(out), nil
}
