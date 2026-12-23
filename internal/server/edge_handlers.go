package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// REST handlers of the entrance and of CON10ER Edge (M30).

func toAPIEdgeSettings(s edgeSettings) api.EdgeSettings {
	return api.EdgeSettings{HstsMaxAge: s.HSTSMaxAge, AcmeEmail: s.ACMEEmail, AcmeStaging: s.ACMEStaging, RateLimit: s.RateLimit,
		AccessLog: s.AccessLog, AccessLogDays: s.AccessLogDays, SessionHours: s.SessionHours, ManagementNames: ptr(append([]string{}, s.ManagementNames...))}
}

// edgeStatus describes what Edge serves now. The names of CON10ER and hints
// about the installation are for platform administrators.
func (h *handlers) edgeStatus(ctx context.Context, p *principal) api.EdgeStatus {
	out := api.EdgeStatus{Listeners: []api.EdgeListener{}, Problems: []api.EdgeProblem{}}
	if h.edge == nil || h.edge.srv == nil {
		return out
	}
	st := h.edge.srv.Status()
	out.Running, out.Routes = st.Running, st.Routes
	out.HttpPort, out.HttpsPort = h.edge.srv.Ports()
	dir, _ := h.acmeDirectory(h.loadEdgeSettings(ctx))
	out.AcmeDirectory = ptr(dir)
	names := map[string]string{}
	if ts, err := h.opts.Store.ListTenants(store.Unscoped(ctx)); err == nil {
		for _, t := range ts {
			names[t.ID] = t.Name
		}
	}
	for _, l := range st.Listeners {
		el := api.EdgeListener{Addr: l.Addr, Kind: api.EdgeListenerKind(l.Kind), Error: nonEmpty(l.Error)}
		if l.Group != edge.ServerGroup {
			el.TenantId, el.TenantName = ptr(l.Group), nonEmpty(names[l.Group])
		}
		out.Listeners = append(out.Listeners, el)
	}
	h.edge.mu.Lock()
	problems := h.edge.problems
	h.edge.mu.Unlock()
	if len(problems) > 0 {
		rows, _ := h.opts.Store.ListProxyRoutes(ctx, "")
		for _, r := range rows {
			if p, ok := problems[r.ID]; ok {
				out.Problems = append(out.Problems, api.EdgeProblem{RouteId: r.ID, Hostname: routeName(r), Message: p})
			}
		}
	}
	if h.edge.certs != nil {
		for _, c := range h.edge.certs.Status() {
			out.Certificates++
			if c.Status == edge.CertValid {
				out.CertificatesValid++
			}
		}
	}
	if p.Grants.PlatformAdmin() {
		if n, err := h.edgeNames(store.Unscoped(ctx), h.loadEdgeSettings(store.Unscoped(ctx))); err == nil {
			out.Management = &api.EdgeManagement{Names: append([]string{}, n.Hosts...), Restricted: n.Restrict}
		}
		out.SharedAddress = h.ipv6Hint()
	}
	if v4, v6, ok := h.edgeTargets(ctx, ""); ok {
		out.ServerAddress = nonEmpty(v4)
		if v4 == "" {
			out.ServerAddress = nonEmpty(v6)
		}
	}
	if c, ok := h.activeCloud(ctx); ok {
		rows, _ := h.opts.Store.ListProxyRoutes(ctx, "")
		customerEdgeStatus(&out, c.TenantID, rows, h.edgeCertStates())
	}
	return out
}

// customerEdgeStatus leaves in the state of Edge what a customer of CON10ER
// Cloud may know: nothing of the other customers and of the operator, the
// numbers count only the customer's own addresses.
func customerEdgeStatus(out *api.EdgeStatus, tenantID string, own []store.ProxyRoute, certs map[string]edge.CertStatus) {
	out.Listeners = slices.DeleteFunc(out.Listeners, func(l api.EdgeListener) bool { return deref(l.TenantId) != tenantID })
	out.AcmeDirectory = nil
	out.Routes, out.Certificates, out.CertificatesValid = 0, 0, 0
	seen := map[string]bool{}
	for _, r := range own {
		if !r.Enabled {
			continue
		}
		out.Routes++
		c, ok := certs[r.Hostname]
		if !ok || seen[r.Hostname] {
			continue
		}
		seen[r.Hostname] = true
		out.Certificates++
		if c.Status == edge.CertValid {
			out.CertificatesValid++
		}
	}
}

// ingressHosts says per host how the entrance reaches it.
func (h *handlers) ingressHosts(ctx context.Context, p *principal, mode string) []api.IngressHost {
	envs, err := h.proxyEnvironments(ctx, p, auth.PermProxyRead)
	if err != nil {
		return []api.IngressHost{}
	}
	out := make([]api.IngressHost, 0, len(envs))
	for _, e := range envs {
		ih := api.IngressHost{EnvironmentId: e.ID, Name: e.Name, Runtime: e.Runtime, Connection: nonEmpty(e.Kind), TenantId: nonEmpty(e.TenantID)}
		if e.Runtime == "" {
			ih.Runtime = "docker"
		}
		if v := h.agentInfo(e.ID).AgentVersion; v != "" {
			ih.AgentVersion = ptr(v)
		} else if e.AgentVersion != "" {
			ih.AgentVersion = ptr(e.AgentVersion)
		}
		switch mode {
		case IngressEdge:
			st, msg := h.edgeTargetState(e)
			ih.State = api.IngressHostState(st)
			ih.Message = nonEmpty(msg)
		case IngressGateControl:
			ih.State = "gatecontrol"
			if ok, why := gatewaySupported(e); !ok {
				ih.State, ih.Message = "unsupported", ptr(why)
			}
		default:
			ih.State = "none"
		}
		if e.Kind != store.EnvironmentAgent || h.opts.Hub != nil && h.opts.Hub.Online(e.ID) {
			h.platformDetails(ctx, e, &ih, mode)
		}
		out = append(out, ih)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (h *handlers) ingressResponse(ctx context.Context, p *principal) (api.Ingress, error) {
	mode := h.ingressMode(store.Unscoped(ctx))
	s := h.loadEdgeSettings(store.Unscoped(ctx))
	ps, err := h.loadProxySettings(ctx)
	if err != nil {
		return api.Ingress{}, err
	}
	_, connected, _ := h.loadGCConnection(ctx)
	_, fixed := h.acmeDirectory(s)
	out := api.Ingress{Mode: api.IngressMode(mode), Edge: toAPIEdgeSettings(s), Status: h.edgeStatus(ctx, p), GatecontrolConnected: connected,
		Hosts: h.ingressHosts(ctx, p, mode), WafAvailable: mode == IngressGateControl, AcmeDirectoryFixed: ptr(fixed),
		Defaults: api.ProxyDefaults{RedirectHttps: ps.Defaults.RedirectHTTPS, Hsts: ps.Defaults.HSTS, MaxUploadMb: ps.Defaults.MaxUploadMB,
			Waf: ptr(ps.Defaults.WAF)}}
	if !p.Grants.PlatformAdmin() {
		out.Edge.ManagementNames = nil
	}
	if _, ok := h.activeCloud(ctx); ok {
		out.Edge.AcmeEmail = "" // the operator's
	}
	// An example of the way of a request: the first enabled route to a
	// service the caller may see.
	rows, _ := h.opts.Store.ListProxyRoutes(ctx, "")
	envs, _ := h.routableEnvironments(ctx, p, auth.PermProxyRead)
	byID := map[string]store.Environment{}
	for _, e := range envs {
		byID[e.ID] = e
	}
	for _, r := range rows {
		env, ok := byID[r.EnvironmentID]
		if !ok || !r.Enabled || r.TargetKind != routes.TargetService || r.Kind != routes.KindHTTP {
			continue
		}
		v4, v6, _ := h.ingressTargets(ctx, env.TenantID)
		addr := v4
		if addr == "" {
			addr = v6
		}
		tenantAddr := false
		if mode == IngressEdge {
			if as, err := h.opts.Store.ListTenantAddresses(store.Unscoped(ctx), env.TenantID); err == nil && len(as) > 0 {
				tenantAddr = true
			}
		}
		out.Flow = &struct {
			Address       string `json:"address"`
			Host          string `json:"host"`
			Hostname      string `json:"hostname"`
			Target        string `json:"target"`
			TenantAddress *bool  `json:"tenantAddress,omitempty"`
			ViaAgent      *bool  `json:"viaAgent,omitempty"`
		}{Address: addr, Host: env.Name, Hostname: r.Hostname, Target: r.TargetProject + " · " + r.TargetService + ":" + itoa(r.TargetPort),
			TenantAddress: ptr(tenantAddr), ViaAgent: ptr(env.Kind == store.EnvironmentAgent)}
		break
	}
	return out, nil
}

func (h *handlers) GetIngress(ctx context.Context, _ api.GetIngressRequestObject) (api.GetIngressResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(auth.PermProxyRead) {
		return nil, errForbidden
	}
	out, err := h.ingressResponse(ctx, p)
	if err != nil {
		return nil, err
	}
	return api.GetIngress200JSONResponse(out), nil
}

func (h *handlers) UpdateIngress(ctx context.Context, req api.UpdateIngressRequestObject) (api.UpdateIngressResponseObject, error) {
	if _, err := require(ctx, auth.PermProxyManage); err != nil {
		return nil, err
	}
	p, err := requirePlatform(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	mode := string(b.Mode)
	switch mode {
	case IngressGateControl, IngressEdge, IngressNone:
	default:
		return nil, badRequest("Eingang muss gatecontrol, edge oder none sein")
	}
	uctx := store.Unscoped(ctx)
	old := h.ingressMode(uctx)
	details := map[string]any{"mode": mode, "from": old}
	if b.Edge != nil {
		e := b.Edge
		s := edgeSettings{HSTSMaxAge: e.HstsMaxAge, ACMEEmail: strings.TrimSpace(e.AcmeEmail), ACMEStaging: e.AcmeStaging, RateLimit: e.RateLimit,
			AccessLog: e.AccessLog, AccessLogDays: e.AccessLogDays, SessionHours: e.SessionHours}
		switch {
		case s.HSTSMaxAge < 0 || s.HSTSMaxAge > 63072000:
			return nil, badRequest("HSTS max-age muss zwischen 0 und 2 Jahren liegen")
		case s.RateLimit < 0 || s.RateLimit > 100000:
			return nil, badRequest("Rate-Limit muss zwischen 0 und 100000 liegen")
		case s.AccessLogDays < 1 || s.AccessLogDays > 365:
			return nil, badRequest("Zugriffslog: 1 bis 365 Tage")
		case s.SessionHours < 1 || s.SessionHours > 720:
			return nil, badRequest("Sitzung: 1 bis 720 Stunden")
		}
		if s.ACMEEmail != "" {
			if _, err := mail.ParseAddress(s.ACMEEmail); err != nil {
				return nil, badRequest("ACME-Konto: keine gültige E-Mail-Adresse")
			}
		}
		// Left out (older clients): the names stay.
		s.ManagementNames = h.loadEdgeSettings(uctx).ManagementNames
		if e.ManagementNames != nil {
			if s.ManagementNames, err = cleanManagementNames(*e.ManagementNames); err != nil {
				return nil, err
			}
		}
		if err := h.saveEdgeSettings(uctx, s); err != nil {
			return nil, err
		}
		details["edge"] = s
	}
	if b.RedirectHttps != nil || b.Hsts != nil {
		ps, err := h.loadProxySettings(uctx)
		if err != nil {
			return nil, err
		}
		if b.RedirectHttps != nil {
			ps.Defaults.RedirectHTTPS = *b.RedirectHttps
		}
		if b.Hsts != nil {
			ps.Defaults.HSTS = *b.Hsts
		}
		raw, _ := json.Marshal(ps)
		if err := h.opts.Store.SetSetting(uctx, settingProxy, string(raw)); err != nil {
			return nil, err
		}
		details["redirectHttps"], details["hsts"] = ps.Defaults.RedirectHTTPS, ps.Defaults.HSTS
	}
	if err := h.opts.Store.SetSetting(uctx, settingIngress, mode); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "ingress.update", ResourceType: "ingress", ResourceName: mode, Outcome: outcomeSuccess, Details: details})
	if old != mode {
		// The other entrance gives up its routes; the new one takes them.
		if old == IngressGateControl {
			h.releaseGateControlRoutes()
		}
		h.kickGateways(true)
	}
	h.kickEdge()
	h.kickDNS() // records point to the new entrance
	out, err := h.ingressResponse(ctx, p)
	if err != nil {
		return nil, err
	}
	return api.UpdateIngress200JSONResponse(out), nil
}

func (h *handlers) GetEdgeStatus(ctx context.Context, _ api.GetEdgeStatusRequestObject) (api.GetEdgeStatusResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(auth.PermProxyRead) {
		return nil, errForbidden
	}
	return api.GetEdgeStatus200JSONResponse(h.edgeStatus(ctx, p)), nil
}

// edgeAccessLog reads the access log of Edge for the routes the caller may read.
func (h *handlers) edgeAccessLog(ctx context.Context, p *principal, limit int, since time.Time, routeID, host, onlyEnv, project string) (api.ProxyAccessLog, error) {
	out := api.ProxyAccessLog{Entries: []api.ProxyAccessEntry{}}
	envs, err := h.routableEnvironments(ctx, p, auth.PermProxyRead)
	if err != nil {
		return out, err
	}
	names := map[string]string{}
	for _, e := range envs {
		names[e.ID] = e.Name
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return out, err
	}
	byID := map[string]store.ProxyRoute{}
	for _, r := range rows {
		if _, ok := names[r.EnvironmentID]; ok {
			byID[r.ID] = r
		}
	}
	entries, err := h.opts.Store.ListEdgeAccess(ctx, store.EdgeAccessFilter{Since: since, RouteID: routeID, Host: host, Limit: 5000})
	if err != nil {
		return out, err
	}
	cut := time.Now().Add(-time.Minute)
	rpm := 0
	for _, e := range entries {
		r, ok := byID[e.RouteID]
		if !ok {
			continue // a route of a host the caller does not see (or deleted)
		}
		if onlyEnv != "" && r.EnvironmentID != onlyEnv || project != "" && r.TargetProject != project {
			continue
		}
		if e.At.After(cut) {
			rpm++
		}
		if len(out.Entries) >= limit {
			continue
		}
		a := api.ProxyAccessEntry{Time: e.At, Status: e.Status, Host: e.Host, Method: e.Method, Path: e.Path, DurationMs: e.DurationMS,
			ClientIp: nonEmpty(e.ClientIP), RouteId: ptr(r.ID), Project: nonEmpty(r.TargetProject), EnvironmentId: ptr(r.EnvironmentID),
			EnvironmentName: ptr(names[r.EnvironmentID]), Note: nonEmpty(e.Note)}
		if r.TargetKind == routes.TargetUI {
			a.Target = ptr("CON10ER")
		} else {
			a.Target = ptr(r.TargetService + ":" + itoa(r.TargetPort))
		}
		out.Entries = append(out.Entries, a)
	}
	out.RequestsPerMinute = ptr(rpm)
	return out, nil
}

func (h *handlers) GetEdgeAccessLog(ctx context.Context, req api.GetEdgeAccessLogRequestObject) (api.GetEdgeAccessLogResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	limit := 50
	if req.Params.Limit != nil {
		limit = min(max(*req.Params.Limit, 1), 1000)
	}
	since := time.Time{}
	if req.Params.Since != nil {
		since = *req.Params.Since
	}
	out, err := h.edgeAccessLog(ctx, p, limit, since, deref(req.Params.RouteId), strings.ToLower(deref(req.Params.Host)), "", "")
	if err != nil {
		return nil, err
	}
	return api.GetEdgeAccessLog200JSONResponse(out), nil
}

// ---- route users ----

var routeUserRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

var errRouteUserNotFound = errStatus(http.StatusNotFound, "not_found", "Routen-Benutzer nicht gefunden")

func (h *handlers) toAPIRouteUser(u store.RouteUser, byID map[string]store.ProxyRoute) api.RouteUser {
	out := api.RouteUser{Id: u.ID, TenantId: u.TenantID, Username: u.Username, Note: u.Note, Routes: []api.RouteUserRoute{},
		ValidUntil: u.ValidUntil, Disabled: u.Disabled, Active: u.Active(time.Now()), LastUsedAt: u.LastUsedAt, CreatedAt: u.CreatedAt,
		CreatedBy: nonEmpty(u.CreatedBy)}
	for _, id := range u.RouteIDs {
		if r, ok := byID[id]; ok {
			out.Routes = append(out.Routes, api.RouteUserRoute{Id: r.ID, Hostname: r.Hostname, PathPrefix: nonEmpty(r.PathPrefix)})
		}
	}
	return out
}

func (h *handlers) routesByID(ctx context.Context) map[string]store.ProxyRoute {
	rows, _ := h.opts.Store.ListProxyRoutes(ctx, "")
	out := map[string]store.ProxyRoute{}
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
}

// routeUserRoutes checks the routes of a route user: they exist, belong to
// one tenant and the caller may manage their hosts. It returns the tenant.
func (h *handlers) routeUserRoutes(ctx context.Context, ids []string) (string, []string, error) {
	byID := h.routesByID(ctx)
	tenant := ""
	var out []string
	for _, id := range ids {
		r, ok := byID[id]
		if !ok {
			return "", nil, badRequest("Route " + id + " gibt es nicht")
		}
		if _, err := requireEnv(ctx, auth.PermProxyManage, r.EnvironmentID); err != nil {
			return "", nil, err
		}
		if tenant != "" && r.TenantID != tenant {
			return "", nil, badRequest("Ein Routen-Benutzer gehört zu einem Mandanten: alle Routen müssen zum selben Mandanten gehören")
		}
		tenant = r.TenantID
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return tenant, out, nil
}

func (h *handlers) ListRouteUsers(ctx context.Context, _ api.ListRouteUsersRequestObject) (api.ListRouteUsersResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(auth.PermProxyRead) {
		return nil, errForbidden
	}
	list, err := h.opts.Store.ListRouteUsers(ctx)
	if err != nil {
		return nil, err
	}
	byID := h.routesByID(ctx)
	out := api.ListRouteUsers200JSONResponse{}
	for _, u := range list {
		out = append(out, h.toAPIRouteUser(u, byID))
	}
	return out, nil
}

func (h *handlers) CreateRouteUser(ctx context.Context, req api.CreateRouteUserRequestObject) (api.CreateRouteUserResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(auth.PermProxyManage) {
		return nil, errForbidden
	}
	b := req.Body
	name := strings.ToLower(strings.TrimSpace(b.Username))
	if !routeUserRE.MatchString(name) {
		return nil, badRequest("Benutzername: Kleinbuchstaben, Ziffern, Punkt, Binde- und Unterstrich (2–64 Zeichen)")
	}
	if len(b.RouteIds) == 0 {
		return nil, badRequest("Ein Routen-Benutzer braucht mindestens eine Route")
	}
	if err := auth.CheckPasswordPolicy(b.Password); err != nil {
		return nil, badRequest(err.Error())
	}
	tenant, ids, err := h.routeUserRoutes(ctx, b.RouteIds)
	if err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(b.Password, auth.DefaultArgon2)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	u := store.RouteUser{ID: uuid.NewString(), TenantID: tenant, Username: name, Note: truncate(strings.TrimSpace(deref(b.Note)), 200),
		PasswordHash: hash, RouteIDs: ids, ValidUntil: b.ValidUntil, CreatedBy: actorName(ctx), CreatedAt: now, UpdatedAt: now}
	if err := h.opts.Store.CreateRouteUser(ctx, u); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Diesen Routen-Benutzer gibt es schon")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "edge.route_user.create", ResourceType: "route-user", ResourceID: u.ID, ResourceName: u.Username,
		TenantID: tenant, Outcome: outcomeSuccess, Details: map[string]any{"routes": ids, "validUntil": u.ValidUntil}})
	return api.CreateRouteUser201JSONResponse(h.toAPIRouteUser(u, h.routesByID(ctx))), nil
}

// routeUserForChange loads a route user the caller may manage.
func (h *handlers) routeUserForChange(ctx context.Context, id string) (store.RouteUser, error) {
	p, err := require(ctx, "")
	if err != nil {
		return store.RouteUser{}, err
	}
	if !p.Grants.HasAnyEnv(auth.PermProxyManage) {
		return store.RouteUser{}, errForbidden
	}
	u, err := h.opts.Store.GetRouteUser(ctx, id)
	if err != nil {
		if isStoreNotFound(err) {
			return u, errRouteUserNotFound
		}
		return u, err
	}
	if _, _, err := h.routeUserRoutes(ctx, u.RouteIDs); err != nil {
		var he *httpError
		if errors.As(err, &he) && he.Status == http.StatusBadRequest {
			return u, nil // routes gone: the user can still be changed
		}
		return u, err
	}
	return u, nil
}

func (h *handlers) UpdateRouteUser(ctx context.Context, req api.UpdateRouteUserRequestObject) (api.UpdateRouteUserResponseObject, error) {
	u, err := h.routeUserForChange(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	details := map[string]any{}
	if b.Note != nil {
		u.Note = truncate(strings.TrimSpace(*b.Note), 200)
	}
	if b.Password != nil {
		if err := auth.CheckPasswordPolicy(*b.Password); err != nil {
			return nil, badRequest(err.Error())
		}
		if u.PasswordHash, err = auth.HashPassword(*b.Password, auth.DefaultArgon2); err != nil {
			return nil, err
		}
		details["password"] = "changed"
	}
	if b.RouteIds != nil {
		if len(*b.RouteIds) == 0 {
			return nil, badRequest("Ein Routen-Benutzer braucht mindestens eine Route")
		}
		tenant, ids, err := h.routeUserRoutes(ctx, *b.RouteIds)
		if err != nil {
			return nil, err
		}
		if tenant != u.TenantID {
			return nil, badRequest("Die Routen gehören zu einem anderen Mandanten")
		}
		u.RouteIDs, details["routes"] = ids, ids
	}
	if deref(b.Unlimited) {
		u.ValidUntil = nil
		details["validUntil"] = nil
	} else if b.ValidUntil != nil {
		u.ValidUntil, details["validUntil"] = b.ValidUntil, *b.ValidUntil
	}
	if b.Disabled != nil {
		u.Disabled, details["disabled"] = *b.Disabled, *b.Disabled
	}
	u.UpdatedAt = time.Now().UTC()
	if err := h.opts.Store.UpdateRouteUser(ctx, u); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "edge.route_user.update", ResourceType: "route-user", ResourceID: u.ID, ResourceName: u.Username,
		TenantID: u.TenantID, Outcome: outcomeSuccess, Details: details})
	return api.UpdateRouteUser200JSONResponse(h.toAPIRouteUser(u, h.routesByID(ctx))), nil
}

func (h *handlers) DeleteRouteUser(ctx context.Context, req api.DeleteRouteUserRequestObject) (api.DeleteRouteUserResponseObject, error) {
	u, err := h.routeUserForChange(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteRouteUser(ctx, u.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "edge.route_user.delete", ResourceType: "route-user", ResourceID: u.ID, ResourceName: u.Username,
		TenantID: u.TenantID, Outcome: outcomeSuccess})
	return api.DeleteRouteUser204Response{}, nil
}
