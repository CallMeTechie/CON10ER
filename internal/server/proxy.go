package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// Routes (M25/M26), their certificates (M27) and the defaults: REST
// handlers. The routes are applied as managed routes in GateControl
// (gateway_runtime.go); without GateControl they are only stored.

var errRouteNotFound = errStatus(http.StatusNotFound, "not_found", "Route nicht gefunden")

// routeCertificate finds the certificate of a route in the cache.
func routeCertificate(r store.ProxyRoute, certs []store.ProxyCertificate, now time.Time) api.ProxyRouteCertificate {
	if r.TLSMode == routes.TLSNone {
		return api.ProxyRouteCertificate{Status: "none"}
	}
	return certificateFor(r.Hostname, certs, now)
}

// certificateFor finds the certificate of a hostname in the cache: its own
// or a wildcard certificate of CON10ER Edge (M36) that covers it.
func certificateFor(name string, certs []store.ProxyCertificate, now time.Time) api.ProxyRouteCertificate {
	conv := func(c store.ProxyCertificate) api.ProxyRouteCertificate {
		out := api.ProxyRouteCertificate{Status: api.ProxyRouteCertificateStatus(certStatus(c, now)), Name: ptr(c.Name),
			NotAfter: c.NotAfter, Issuer: nonEmpty(c.Issuer), LastAttempt: c.LastAttempt}
		if c.LastError != "" {
			out.Error = ptr(c.LastError)
		}
		return out
	}
	for _, c := range certs {
		if c.Name == name {
			return conv(c)
		}
	}
	for _, c := range certs {
		if d, ok := strings.CutPrefix(c.Name, "*."); ok && edge.Covers(d, name) && c.Status != "pending" {
			return conv(c)
		}
	}
	return api.ProxyRouteCertificate{Status: "pending", Name: ptr(name)}
}

// withEdgeState adds what only the running CON10ER Edge knows to a
// certificate: the next attempt, a rate limit and the raw error.
func withEdgeState(c api.ProxyRouteCertificate, live map[string]edge.CertStatus) api.ProxyRouteCertificate {
	if c.Name == nil {
		return c
	}
	st, ok := live[*c.Name]
	if !ok {
		return c
	}
	c.NextAttempt = st.NextAttempt
	if st.RateLimited {
		c.RateLimited = ptr(true)
	}
	if st.Detail != "" && st.Error != "" {
		c.Detail = ptr(st.Detail)
	}
	return c
}

// edgeCertStates are the states of the certificates of CON10ER Edge by name
// (nil when Edge is not the entrance).
func (h *handlers) edgeCertStates() map[string]edge.CertStatus {
	if h.edge == nil || h.edge.certs == nil || h.lastIngress() != IngressEdge {
		return nil
	}
	out := map[string]edge.CertStatus{}
	for _, st := range h.edge.certs.Status() {
		out[st.Name] = st
	}
	return out
}

func toAPIRouteSync(s store.RouteSync) api.ProxyRouteSync {
	status := s.Status
	if status == "" {
		status = "pending"
	}
	return api.ProxyRouteSync{Status: api.ProxyRouteSyncStatus(status), Code: nonEmpty(s.Code), Message: nonEmpty(s.Message),
		UiUrl: nonEmpty(s.UIURL), SyncedAt: s.SyncedAt}
}

func toAPIProtection(raw string) *api.ProxyRouteProtection {
	var p gatecontrol.Protection
	if raw == "" || raw == "{}" || json.Unmarshal([]byte(raw), &p) != nil {
		return nil
	}
	return &api.ProxyRouteProtection{RouteAuth: p.RouteAuth, Waf: p.WAF, IpFilter: p.IPFilter, RateLimit: p.RateLimit, BotBlocker: p.BotBlocker}
}

func (h *handlers) toAPIRoute(r store.ProxyRoute, env store.Environment, certs []store.ProxyCertificate, refs map[string]api.GatewayRef) api.ProxyRoute {
	pr := toRoute(r)
	out := api.ProxyRoute{Id: r.ID, EnvironmentId: r.EnvironmentID, EnvironmentName: env.Name, Kind: api.ProxyRouteKind(r.Kind),
		Hostname: r.Hostname, PathPrefix: r.PathPrefix, StripPrefix: r.StripPrefix, Tls: api.ProxyRouteTls(r.TLSMode), Enabled: r.Enabled,
		IpAllow: pr.Options.IPAllow, RouteLogin: r.RouteLogin, Source: r.Source, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		Target:        api.ProxyRouteTarget{Kind: api.ProxyRouteTargetKind(r.TargetKind)},
		RedirectHttps: pr.Options.RedirectHTTPS, Hsts: pr.Options.HSTS, MaxUploadMb: pr.Options.MaxUploadMB, Waf: pr.Options.WAF,
		Certificate: routeCertificate(r, certs, time.Now()), Sync: toAPIRouteSync(r.Sync), Protection: toAPIProtection(r.Sync.Protection)}
	live := h.edgeCertStates()
	out.Certificate = withEdgeState(out.Certificate, live)
	if out.IpAllow == nil {
		out.IpAllow = []string{}
	}
	gw := gatewayRefFor(refs, env)
	if env.Kind != store.EnvironmentCloud {
		out.Gateway = &gw // CON10ER Cloud has none, its addresses are always on CON10ER Edge
	}
	if r.Kind == routes.KindTCP {
		out.EntryPort = ptr(r.EntryPort)
	}
	if r.TargetKind == routes.TargetService {
		out.Target.Project, out.Target.Service, out.Target.Port = ptr(r.TargetProject), ptr(r.TargetService), ptr(r.TargetPort)
	}
	if pr.Options.BackendHTTPS {
		out.BackendHttps = ptr(true)
	}
	if len(pr.Options.Aliases) > 0 {
		out.Aliases, out.RedirectAliases = ptr(append([]string{}, pr.Options.Aliases...)), ptr(pr.Options.RedirectAliases)
		if r.TLSMode != routes.TLSNone && r.Kind == routes.KindHTTP && r.PathPrefix == "" {
			list := make([]api.ProxyRouteCertificate, 0, len(pr.Options.Aliases))
			for _, a := range pr.Options.Aliases {
				list = append(list, withEdgeState(certificateFor(a, certs, time.Now()), live))
			}
			out.AliasCertificates = &list
		}
	}
	if r.Note != "" {
		out.Note = ptr(r.Note)
	}
	if r.CreatedBy != "" {
		out.CreatedBy = ptr(r.CreatedBy)
	}
	if r.LoginMethod != "" {
		out.LoginMethod = ptr(api.ProxyRouteLoginMethod(r.LoginMethod))
	}
	out.LoginGroups, out.LoginMfa, out.RateLimit, out.TenantId = ptr(append([]string{}, r.LoginGroups...)), ptr(r.LoginMFA), ptr(r.RateLimit), nonEmpty(r.TenantID)
	problem, reachable := h.gc.routeState(r.ID)
	switch {
	case problem != "":
		out.Problem = ptr(problem)
	case !gw.Configured && h.lastIngress() != IngressEdge:
		out.Problem = ptr("Der Host hat kein Gateway: die Route ist nur gespeichert")
	case len(pr.Options.Aliases) > 0 && h.lastIngress() != IngressEdge:
		out.Problem = ptr("Zusatznamen bedient nur CON10ER Edge: mit GateControl antwortet nur der Hostname")
	}
	out.Reachable = reachable
	return out
}

func (h *handlers) ListProxyRoutes(ctx context.Context, req api.ListProxyRoutesRequestObject) (api.ListProxyRoutesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.routableEnvironments(ctx, p, auth.PermProxyRead)
	if err != nil {
		return nil, err
	}
	byID := map[string]store.Environment{}
	for _, e := range envs {
		byID[e.ID] = e
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, deref(req.Params.EnvironmentId))
	if err != nil {
		return nil, err
	}
	certs, err := h.opts.Store.ListProxyCertificates(ctx)
	if err != nil {
		return nil, err
	}
	refs := h.gatewayRefs(ctx)
	out := api.ListProxyRoutes200JSONResponse{}
	project := deref(req.Params.Project)
	for _, r := range rows {
		env, ok := byID[r.EnvironmentID]
		if !ok || project != "" && r.TargetProject != project {
			continue
		}
		out = append(out, h.toAPIRoute(r, env, certs, refs))
	}
	stacks := h.routeStacks(ctx)
	for i := range out {
		if out[i].Source == "stack" && out[i].Target.Project != nil {
			if id, ok := stacks[out[i].EnvironmentId+"/"+*out[i].Target.Project]; ok {
				out[i].StackId = ptr(id)
			}
		}
	}
	if deref(req.Params.Dns) {
		h.routesDNS(ctx, out)
	}
	return out, nil
}

// routeFromInput validates the input and fills r (an existing route when updating).
func (h *handlers) routeFromInput(ctx context.Context, in api.ProxyRouteInput, env store.Environment, r *store.ProxyRoute) error {
	r.EnvironmentID = env.ID
	r.Kind = string(in.Kind)
	if isSlot(env) {
		switch {
		case r.Kind != routes.KindHTTP:
			// Entry ports exist once for all customers.
			return errNotInCloud("Eigene TCP-Ports")
		case string(in.Target.Kind) != routes.TargetService:
			return badRequest("Ziel einer Domain in der CON10ER Cloud ist ein Dienst eines Stacks")
		}
	}
	r.Hostname = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.Hostname), "."))
	r.PathPrefix = strings.TrimRight(strings.TrimSpace(deref(in.PathPrefix)), "/")
	r.EntryPort = deref(in.EntryPort)
	r.TargetKind = string(in.Target.Kind)
	r.TargetProject, r.TargetService, r.TargetPort = strings.TrimSpace(deref(in.Target.Project)), strings.TrimSpace(deref(in.Target.Service)), deref(in.Target.Port)
	r.TLSMode = routes.TLSAuto
	if r.Kind == routes.KindTCP {
		r.TLSMode = routes.TLSNone
	}
	if in.Tls != nil {
		r.TLSMode = string(*in.Tls)
	}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	if in.RouteLogin != nil {
		r.RouteLogin = *in.RouteLogin
	}
	if in.StripPrefix != nil {
		r.StripPrefix = *in.StripPrefix
	}
	if in.LoginMethod != nil {
		r.LoginMethod = string(*in.LoginMethod)
	}
	if in.LoginGroups != nil {
		r.LoginGroups = nil
		for _, g := range *in.LoginGroups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(r.LoginGroups, g) {
				r.LoginGroups = append(r.LoginGroups, g)
			}
		}
	}
	if in.LoginMfa != nil {
		r.LoginMFA = *in.LoginMfa
	}
	if in.RateLimit != nil {
		if *in.RateLimit < -1 || *in.RateLimit > 100000 {
			return badRequest("Rate-Limit: -1 (keins), 0 (Standard) oder bis 100000 Anfragen pro Minute")
		}
		r.RateLimit = *in.RateLimit
	}
	switch r.LoginMethod {
	case "", "con10er", "users":
	default:
		return badRequest("Login-Methode muss con10er oder users sein")
	}
	if r.Kind != routes.KindHTTP {
		r.LoginMethod, r.LoginGroups, r.LoginMFA = "", nil, false
	}
	if err := h.guardSetup(ctx, r, in.RouteLogin); err != nil {
		return err
	}
	for _, g := range r.LoginGroups {
		// Only groups of the host's tenant may open its routes.
		grp, err := h.opts.Store.GetGroup(store.Unscoped(ctx), g)
		tenant := env.TenantID
		if tenant == "" {
			tenant = store.DefaultTenantID
		}
		if err != nil || grp.TenantID != tenant {
			return badRequest("Gruppe " + g + " gibt es im Mandanten des Hosts nicht")
		}
	}
	if r.PathPrefix == "" || r.Kind != routes.KindHTTP {
		r.StripPrefix = false
	}
	if in.Note != nil {
		r.Note = truncate(strings.TrimSpace(*in.Note), 500)
	}
	if in.Source != nil {
		switch *in.Source {
		case "manual", "stack":
			r.Source = *in.Source
		default:
			return badRequest("Quelle muss manual oder stack sein")
		}
	}
	opts := routes.Options{RedirectHTTPS: in.RedirectHttps, HSTS: in.Hsts, MaxUploadMB: in.MaxUploadMb, BackendHTTPS: deref(in.BackendHttps),
		WAF: in.Waf}
	for _, c := range deref(in.IpAllow) {
		if c = strings.TrimSpace(c); c != "" {
			opts.IPAllow = append(opts.IPAllow, c)
		}
	}
	for _, a := range deref(in.Aliases) {
		if a = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(a), ".")); a != "" && !slices.Contains(opts.Aliases, a) {
			opts.Aliases = append(opts.Aliases, a)
		}
	}
	opts.RedirectAliases = deref(in.RedirectAliases) && len(opts.Aliases) > 0
	raw, _ := json.Marshal(opts)
	r.Options = string(raw)
	mode := h.ingressMode(store.Unscoped(ctx))
	if err := toRoute(*r).ValidateWith(h.reservedEntryPorts(mode)); err != nil {
		return badRequest(err.Error())
	}
	if err := h.checkEntryPort(ctx, *r, env, mode); err != nil {
		return err
	}
	if err := h.checkRouteOwner(ctx, env.TenantID, r.ID, append([]string{r.Hostname}, opts.Aliases...)); err != nil {
		return err
	}
	if r.TargetKind == routes.TargetUI && env.Kind != store.EnvironmentLocal && h.opts.Gateway.UIUpstream == "" && mode != IngressEdge {
		return badRequest("Die CON10ER-Oberfläche kann nur das Gateway auf dem Host von CON10ER selbst erreichen (oder CON10ER_PROXY_UI_UPSTREAM setzen)")
	}
	if r.Kind == routes.KindHTTP {
		// An alias is a hostname of its own: no other route may use it.
		others, err := h.opts.Store.ListProxyRoutes(store.Unscoped(ctx), "")
		if err != nil {
			return err
		}
		for _, o := range others {
			if o.ID == r.ID || o.Kind != routes.KindHTTP {
				continue
			}
			taken := slices.Contains(opts.Aliases, o.Hostname) || slices.Contains(toRoute(o).Options.Aliases, r.Hostname)
			for _, a := range toRoute(o).Options.Aliases {
				taken = taken || slices.Contains(opts.Aliases, a)
			}
			if taken {
				return errStatus(http.StatusConflict, "conflict", "Ein Zusatzname von "+r.Hostname+" ist schon Hostname oder Zusatzname der Route "+o.Hostname)
			}
		}
	}
	if r.PathPrefix != "" {
		// The route without path of the hostname must be on the same host.
		others, err := h.opts.Store.ListProxyRoutes(ctx, "")
		if err != nil {
			return err
		}
		for _, o := range others {
			if o.ID != r.ID && o.Kind == routes.KindHTTP && o.Hostname == r.Hostname && o.EnvironmentID != r.EnvironmentID {
				return errStatus(http.StatusConflict, "conflict", "Routen für "+r.Hostname+" liegen auf einem anderen Host; Pfade eines Hostnamens gehen über dasselbe Gateway")
			}
		}
	}
	return nil
}

func routeConflict(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return errStatus(http.StatusConflict, "conflict", "Diesen Hostnamen (mit Pfad) oder TCP-Port gibt es schon")
	}
	return err
}

func (h *handlers) routeResponse(ctx context.Context, r store.ProxyRoute, env store.Environment) (api.ProxyRoute, error) {
	certs, err := h.opts.Store.ListProxyCertificates(ctx)
	if err != nil {
		return api.ProxyRoute{}, err
	}
	if cur, err := h.opts.Store.GetProxyRoute(ctx, r.ID); err == nil {
		r.Sync = cur.Sync
	}
	return h.toAPIRoute(r, env, certs, h.gatewayRefs(ctx)), nil
}

func routeAuditDetails(r store.ProxyRoute) map[string]any {
	return map[string]any{"kind": r.Kind, "hostname": r.Hostname, "pathPrefix": r.PathPrefix, "entryPort": r.EntryPort,
		"target": r.TargetKind, "project": r.TargetProject, "service": r.TargetService, "port": r.TargetPort, "tls": r.TLSMode,
		"options": json.RawMessage(r.Options), "routeLogin": r.RouteLogin, "stripPrefix": r.StripPrefix, "enabled": r.Enabled}
}

func (h *handlers) CreateProxyRoute(ctx context.Context, req api.CreateProxyRouteRequestObject) (api.CreateProxyRouteResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.Body.EnvironmentId)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	r := store.ProxyRoute{ID: uuid.NewString(), Enabled: true, Source: "manual", CreatedBy: actorName(ctx), CreatedAt: now, UpdatedAt: now}
	if err := h.routeFromInput(ctx, *req.Body, env, &r); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateProxyRoute(ctx, r); err != nil {
		return nil, routeConflict(err)
	}
	h.audit(ctx, auditEntry{Action: "proxy.route.create", ResourceType: "proxy-route", ResourceID: r.ID, ResourceName: r.Hostname,
		EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: routeAuditDetails(r)})
	h.kickRoutes(env.ID)
	out, err := h.routeResponse(ctx, r, env)
	if err != nil {
		return nil, err
	}
	return api.CreateProxyRoute201JSONResponse(out), nil
}

func (h *handlers) GetProxyRoute(ctx context.Context, req api.GetProxyRouteRequestObject) (api.GetProxyRouteResponseObject, error) {
	r, err := h.opts.Store.GetProxyRoute(ctx, req.RouteId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errRouteNotFound
		}
		return nil, err
	}
	env, err := h.proxyEnv(ctx, auth.PermProxyRead, r.EnvironmentID)
	if err != nil {
		if errors.Is(err, errForbidden) {
			return nil, errRouteNotFound
		}
		return nil, err
	}
	out, err := h.routeResponse(ctx, r, env)
	if err != nil {
		return nil, err
	}
	return api.GetProxyRoute200JSONResponse(out), nil
}

func (h *handlers) UpdateProxyRoute(ctx context.Context, req api.UpdateProxyRouteRequestObject) (api.UpdateProxyRouteResponseObject, error) {
	r, err := h.opts.Store.GetProxyRoute(ctx, req.RouteId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errRouteNotFound
		}
		return nil, err
	}
	oldEnv := r.EnvironmentID
	if _, err := h.proxyEnv(ctx, auth.PermProxyManage, oldEnv); err != nil {
		return nil, err
	}
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.Body.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := h.routeFromInput(ctx, *req.Body, env, &r); err != nil {
		return nil, err
	}
	r.UpdatedAt = time.Now().UTC()
	if err := h.opts.Store.UpdateProxyRoute(ctx, r); err != nil {
		return nil, routeConflict(err)
	}
	h.audit(ctx, auditEntry{Action: "proxy.route.update", ResourceType: "proxy-route", ResourceID: r.ID, ResourceName: r.Hostname,
		EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: routeAuditDetails(r)})
	// Aliases of a stack's route belong to the stack's domain decision.
	if err := h.syncStackAliases(ctx, r); err != nil {
		h.log.Warn("route aliases not written back to the stack's domain", "route", r.ID, "error", err)
	}
	h.kickRoutes(env.ID)
	out, err := h.routeResponse(ctx, r, env)
	if err != nil {
		return nil, err
	}
	return api.UpdateProxyRoute200JSONResponse(out), nil
}

func (h *handlers) DeleteProxyRoute(ctx context.Context, req api.DeleteProxyRouteRequestObject) (api.DeleteProxyRouteResponseObject, error) {
	r, err := h.opts.Store.GetProxyRoute(ctx, req.RouteId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errRouteNotFound
		}
		return nil, err
	}
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, r.EnvironmentID)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteProxyRoute(ctx, r.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "proxy.route.delete", ResourceType: "proxy-route", ResourceID: r.ID, ResourceName: r.Hostname,
		EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: routeAuditDetails(r)})
	h.kickRoutes("")
	return api.DeleteProxyRoute204Response{}, nil
}

// certificateHosts maps hostnames to the host of their route (HTTP routes
// the caller may see).
func (h *handlers) certificateHosts(ctx context.Context, perm string) (map[string]store.Environment, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.routableEnvironments(ctx, p, perm)
	if err != nil {
		return nil, err
	}
	byID := map[string]store.Environment{}
	for _, e := range envs {
		byID[e.ID] = e
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return nil, err
	}
	out := map[string]store.Environment{}
	for _, r := range rows {
		if e, ok := byID[r.EnvironmentID]; ok && r.TLSMode != routes.TLSNone {
			out[r.Hostname] = e
		}
	}
	return out, nil
}

func (h *handlers) ListProxyCertificates(ctx context.Context, _ api.ListProxyCertificatesRequestObject) (api.ListProxyCertificatesResponseObject, error) {
	hosts, err := h.certificateHosts(ctx, auth.PermProxyRead)
	if err != nil {
		return nil, err
	}
	rows, err := h.opts.Store.ListProxyCertificates(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := api.ListProxyCertificates200JSONResponse{}
	for _, c := range rows {
		env, ok := hosts[c.Name]
		if !ok {
			continue
		}
		upd := c.UpdatedAt
		out = append(out, api.ProxyCertificate{Name: c.Name, EnvironmentId: ptr(env.ID), EnvironmentName: ptr(env.Name),
			Status: api.ProxyCertificateStatus(certStatus(c, now)), Issuer: nonEmpty(c.Issuer), NotAfter: c.NotAfter,
			Error: nonEmpty(c.LastError), LastAttempt: c.LastAttempt, UpdatedAt: &upd})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (h *handlers) RetryProxyCertificate(ctx context.Context, req api.RetryProxyCertificateRequestObject) (api.RetryProxyCertificateResponseObject, error) {
	name := strings.ToLower(strings.TrimSpace(req.Name))
	if p, err := require(ctx, ""); err != nil {
		return nil, err
	} else if !p.Grants.HasAnyEnv(auth.PermProxyManage) {
		return nil, errForbidden
	}
	hosts, err := h.certificateHosts(ctx, auth.PermProxyManage)
	if err != nil {
		return nil, err
	}
	env, ok := hosts[name]
	if !ok {
		return nil, errStatus(http.StatusNotFound, "not_found", "Keine Route mit diesem Hostnamen, die du ändern darfst")
	}
	if h.ingressMode(store.Unscoped(ctx)) == IngressEdge && h.edge != nil && h.edge.certs != nil {
		if until, limited := h.edge.certs.RateLimitedUntil(name); limited {
			return nil, errStatus(http.StatusConflict, "rate_limited", "Die Zertifizierungsstelle hat ihr Limit für "+name+
				" erreicht; CON10ER Edge versucht es ab "+until.In(time.Local).Format("02.01.2006 15:04 MST")+" selbst wieder. "+
				"Das gültige Zertifikat wird bis dahin weiter verwendet.")
		}
		h.edge.certs.Retry(name)
		h.audit(ctx, auditEntry{Action: "proxy.certificate.retry", ResourceType: "proxy-certificate", ResourceID: name, ResourceName: name,
			EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: map[string]any{"ingress": IngressEdge}})
		return api.RetryProxyCertificate202Response{}, nil
	}
	cl, _, err := h.gcClient(ctx)
	if err != nil {
		return nil, err
	}
	entry := auditEntry{Action: "proxy.certificate.retry", ResourceType: "proxy-certificate", ResourceID: name, ResourceName: name,
		EnvironmentID: env.ID, Outcome: outcomeSuccess}
	if err := cl.RetryCertificate(ctx, name); err != nil {
		entry.Outcome, entry.Details = outcomeFailure, map[string]any{"error": err.Error()}
		h.audit(ctx, entry)
		return nil, gcHTTPError(err)
	}
	h.audit(ctx, entry)
	return api.RetryProxyCertificate202Response{}, nil
}

func itoa(n int) string { return strconv.Itoa(n) }

func (h *handlers) proxySettingsResponse(ctx context.Context, s proxySettings) (api.ProxySettings, error) {
	out := api.ProxySettings{Defaults: api.ProxyDefaults{RedirectHttps: s.Defaults.RedirectHTTPS, Hsts: s.Defaults.HSTS,
		MaxUploadMb: s.Defaults.MaxUploadMB, Waf: ptr(s.Defaults.WAF)}, RenewDays: proxyRenewDays}
	if c, ok, _ := h.loadGCConnection(ctx); ok && c.Info != nil {
		out.WafLicensed, out.WafSupported = ptr(c.Info.License.WAF), ptr(c.Info.HasCapability(gatecontrol.CapV02))
		out.Acme = &struct {
			Email   string `json:"email"`
			Staging bool   `json:"staging"`
		}{Email: c.Info.ACME.Email, Staging: c.Info.ACME.Staging}
	}
	certs, err := h.opts.Store.ListProxyCertificates(ctx)
	if err != nil {
		return out, err
	}
	// Customers and other tenants count only the certificates of their own addresses.
	var own map[string]store.Environment
	if p, ok := principalFrom(ctx); ok && !p.Grants.PlatformAdmin() {
		if own, err = h.certificateHosts(ctx, auth.PermProxyRead); err != nil {
			return out, err
		}
	}
	now := time.Now()
	problems := 0
	for _, c := range certs {
		if _, ok := own[c.Name]; own != nil && !ok {
			continue
		}
		switch certStatus(c, now) {
		case "failed":
			problems++
		case "valid", "expiring":
			out.Certificates++
			next := c.NotAfter.Add(-proxyExpiringThreshold)
			if out.NextRenewal == nil || next.Before(*out.NextRenewal) {
				out.NextRenewal = &next
			}
		}
	}
	out.Problems = ptr(problems)
	return out, nil
}

func (h *handlers) GetProxySettings(ctx context.Context, _ api.GetProxySettingsRequestObject) (api.GetProxySettingsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(auth.PermProxyRead) {
		return nil, errForbidden
	}
	s, err := h.loadProxySettings(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.proxySettingsResponse(ctx, s)
	if err != nil {
		return nil, err
	}
	return api.GetProxySettings200JSONResponse(out), nil
}

func (h *handlers) UpdateProxySettings(ctx context.Context, req api.UpdateProxySettingsRequestObject) (api.UpdateProxySettingsResponseObject, error) {
	// The GateControl connection and route defaults are instance-wide (M35).
	if _, err := require(ctx, auth.PermProxyManage); err != nil {
		return nil, err
	}
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	d := req.Body.Defaults
	if d.MaxUploadMb < 0 || d.MaxUploadMb > 1<<20 {
		return nil, badRequest("Max. Upload muss zwischen 0 (unbegrenzt) und 1048576 MB liegen")
	}
	cur, err := h.loadProxySettings(ctx)
	if err != nil {
		return nil, err
	}
	waf := cur.Defaults.WAF
	if d.Waf != nil {
		waf = *d.Waf
	}
	s := proxySettings{Defaults: routes.Defaults{RedirectHTTPS: d.RedirectHttps, HSTS: d.Hsts, MaxUploadMB: d.MaxUploadMb, WAF: waf}}
	raw, _ := json.Marshal(s)
	if err := h.opts.Store.SetSetting(ctx, settingProxy, string(raw)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "proxy.settings.update", ResourceType: "proxy-settings", ResourceID: "proxy",
		Outcome: outcomeSuccess, Details: map[string]any{"defaults": s.Defaults}})
	h.kickRoutes("")
	out, err := h.proxySettingsResponse(ctx, s)
	if err != nil {
		return nil, err
	}
	return api.UpdateProxySettings200JSONResponse(out), nil
}
