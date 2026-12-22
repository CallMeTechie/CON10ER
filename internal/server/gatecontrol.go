package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// The connection to GateControl (M25): REST handlers. GateControl is
// optional; one connection per installation. The background work is in
// gateway_runtime.go, the gateways per host in gateways.go.

func toAPILicense(l gatecontrol.License) *api.GateControlLicense {
	u := func(x gatecontrol.Usage) api.GateControlUsage {
		return api.GateControlUsage{Used: x.Used, Limit: x.Limit}
	}
	return &api.GateControlLicense{Plan: l.Plan, ApiTokens: l.APITokens, HttpRoutes: u(l.HTTPRoutes), L4Routes: u(l.L4Routes),
		GatewayPeers: u(l.GatewayPeers), GatewayTcpRouting: l.GatewayTCPRouting, RouteAuth: l.RouteAuth, Waf: l.WAF}
}

// installationName is the name of this installation in GateControl: the
// host name of the public URL.
func (h *handlers) installationName() string {
	if u, err := url.Parse(h.opts.PublicURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	if n := hostName(); n != "" {
		return n
	}
	return "con10er"
}

func (h *handlers) gcConnectionResponse(ctx context.Context) (api.GateControlConnection, error) {
	id, err := h.installationID(ctx)
	if err != nil {
		return api.GateControlConnection{}, err
	}
	out := api.GateControlConnection{Status: api.GateControlConnectionStatus("disconnected"), InstallationId: id, Capabilities: []string{},
		GatewayImage: ptr(h.gatewayImage()), GatewayVersion: nonEmpty(imageVersion(h.gatewayImage()))}
	c, ok, err := h.loadGCConnection(ctx)
	if err != nil || !ok {
		return out, err
	}
	out.Connected, out.Status = true, api.GateControlConnectionStatus("connected")
	out.Url, out.TokenSet, out.InstallationName = ptr(c.URL), ptr(true), nonEmpty(c.Name)
	out.ConnectedAt, out.ConnectedBy, out.CheckedAt = &c.ConnectedAt, nonEmpty(c.ConnectedBy), c.CheckedAt
	if c.Error != "" {
		out.Status, out.Error, out.ErrorCode = api.GateControlConnectionStatus("error"), ptr(c.Error), nonEmpty(c.ErrorCode)
	}
	if i := c.Info; i != nil {
		out.GatecontrolVersion, out.ApiLevel, out.ApiLevelMin = nonEmpty(i.GateControlVersion), ptr(i.APILevel), ptr(i.APILevelMin)
		out.PublicIpv4, out.PublicIpv6, out.UiUrl = nonEmpty(i.PublicIPv4), nonEmpty(i.PublicIPv6), nonEmpty(i.UIURL)
		out.License = toAPILicense(i.License)
		out.Acme = &struct {
			Email   string `json:"email"`
			Staging bool   `json:"staging"`
		}{Email: i.ACME.Email, Staging: i.ACME.Staging}
		if i.Capabilities != nil {
			out.Capabilities = i.Capabilities
		}
		out.Extended = ptr(i.HasCapability(gatecontrol.CapV02))
		if t := i.Token; t != nil && *out.Extended {
			out.Token = &struct {
				CreatedAt  *time.Time `json:"createdAt,omitempty"`
				CreatedBy  *string    `json:"createdBy,omitempty"`
				LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
				Scope      string     `json:"scope"`
			}{CreatedAt: t.CreatedAt, CreatedBy: nonEmpty(t.CreatedBy), LastUsedAt: t.LastUsedAt, Scope: t.Scope}
		}
	}
	if s := c.LastSync; s != nil {
		at := s.At
		out.LastSync = &api.GateControlSyncState{At: &at, Routes: s.Routes, Changed: s.Changed, Conflicts: s.Conflicts, Errors: s.Errors,
			Error: nonEmpty(s.Error)}
	}
	return out, nil
}

func (h *handlers) GetGateControl(ctx context.Context, req api.GetGateControlRequestObject) (api.GetGateControlResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(auth.PermProxyRead) {
		return nil, errForbidden
	}
	if deref(req.Params.Refresh) {
		if _, ok, _ := h.loadGCConnection(ctx); ok {
			_, _ = h.refreshGCInfo(ctx)
		}
	}
	out, err := h.gcConnectionResponse(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetGateControl200JSONResponse(out), nil
}

func (h *handlers) ConnectGateControl(ctx context.Context, req api.ConnectGateControlRequestObject) (api.ConnectGateControlResponseObject, error) {
	// The GateControl connection and route defaults are instance-wide (M35).
	if _, err := require(ctx, auth.PermProxyManage); err != nil {
		return nil, err
	}
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	if h.opts.Secrets == nil {
		return nil, errStatus(http.StatusServiceUnavailable, "no_secret_key", "Kein Schlüssel für Secrets konfiguriert")
	}
	b := req.Body
	u, err := gatecontrol.NormalizeURL(b.Url)
	if err != nil {
		return nil, badRequest(err.Error())
	}
	token := strings.TrimSpace(deref(b.Token))
	if token == "" || len(token) > 512 || strings.ContainsAny(token, " \t\r\n") {
		return nil, badRequest("Integrations-Token fehlt (gc_… aus GateControl, Scope integration)")
	}
	name := strings.TrimSpace(deref(b.Name))
	if name == "" {
		name = h.installationName()
	}
	h.gc.connMu.Lock()
	defer h.gc.connMu.Unlock()
	if cur, ok, err := h.loadGCConnection(ctx); err != nil {
		return nil, err
	} else if ok && cur.URL != u {
		return nil, errStatus(http.StatusConflict, "gatecontrol_connected",
			"CON10ER ist schon mit "+cur.URL+" verbunden; eine Installation hat genau eine GateControl-Verbindung. Erst trennen.")
	}
	cl, err := h.newGCClient(ctx, u, token)
	if err != nil {
		return nil, err
	}
	entry := auditEntry{Action: "gatecontrol.connect", ResourceType: "gatecontrol", ResourceID: cl.InstallationID, ResourceName: u,
		Outcome: outcomeSuccess, Details: map[string]any{"url": u, "name": name}}
	failed := func(err error) (api.ConnectGateControlResponseObject, error) {
		entry.Outcome, entry.Details["error"] = outcomeFailure, err.Error()
		h.audit(ctx, entry)
		return nil, gcHTTPError(err)
	}
	info, err := cl.Info(ctx)
	if err != nil {
		return failed(err)
	}
	if err := info.CheckLevel(); err != nil {
		entry.Outcome, entry.Details["error"] = outcomeFailure, err.Error()
		h.audit(ctx, entry)
		return nil, errStatus(http.StatusConflict, "gatecontrol_api_level", err.Error())
	}
	if err := cl.Register(ctx, name, version.Version); err != nil {
		return failed(err)
	}
	if info, err = cl.Info(ctx); err != nil {
		return failed(err)
	}
	now := time.Now().UTC()
	conn := gcConnection{URL: u, Token: h.opts.Secrets.Seal([]byte(token), gcTokenAAD), Name: name, ConnectedAt: now,
		ConnectedBy: actorName(ctx), Info: &info, CheckedAt: &now}
	if err := h.saveGCConnection(ctx, conn); err != nil {
		return nil, err
	}
	entry.Details["gatecontrolVersion"], entry.Details["apiLevel"] = info.GateControlVersion, info.APILevel
	h.audit(ctx, entry)
	h.kickGateways(true)
	h.kickDNS() // records point to GateControl now
	out, err := h.gcConnectionResponse(ctx)
	if err != nil {
		return nil, err
	}
	return api.ConnectGateControl200JSONResponse(out), nil
}

func (h *handlers) DisconnectGateControl(ctx context.Context, req api.DisconnectGateControlRequestObject) (api.DisconnectGateControlResponseObject, error) {
	// The GateControl connection and route defaults are instance-wide (M35).
	if _, err := require(ctx, auth.PermProxyManage); err != nil {
		return nil, err
	}
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	cleanup := req.Params.Cleanup == nil || *req.Params.Cleanup
	cl, conn, err := h.gcClient(ctx)
	if err != nil && !errors.Is(err, errGCNotConnected) {
		cl = nil // token unreadable: nothing can be cleaned up in GateControl
	}
	details := map[string]any{"url": conn.URL, "cleanup": cleanup}
	var problems []string
	if cleanup {
		h.gc.syncMu.Lock()
		if cl != nil {
			if _, err := cl.PutRoutes(ctx, nil); err != nil {
				problems = append(problems, "Routen: "+err.Error())
			}
		}
		gws, _ := h.opts.Store.ListGatewayHosts(ctx)
		for _, g := range gws {
			l := h.gc.lock(g.EnvironmentID)
			l.Lock()
			if cl != nil && g.GCGatewayID != 0 {
				if err := cl.DeleteGateway(ctx, g.GCGatewayID); err != nil && !gatecontrol.IsCode(err, gatecontrol.CodeNotFound) {
					problems = append(problems, g.EnvironmentID+": "+err.Error())
				}
			}
			if dc, err := h.opts.Docker.Get(g.EnvironmentID); err == nil {
				eng := gatecontrol.Engine{C: dc}
				if err := eng.Remove(ctx, true); err != nil {
					problems = append(problems, g.EnvironmentID+": "+cleanDockerMessage(err))
				}
				eng.RemoveLocalNetwork(ctx)
			}
			_ = h.opts.Store.DeleteGatewayHost(ctx, g.EnvironmentID)
			l.Unlock()
		}
		h.gc.syncMu.Unlock()
	} else {
		// The gateways stay in GateControl; their pairing is forgotten here.
		gws, _ := h.opts.Store.ListGatewayHosts(ctx)
		for _, g := range gws {
			_ = h.opts.Store.SetGatewayPairing(ctx, g.EnvironmentID, 0, nil)
			_ = h.opts.Store.SetGatewayState(ctx, g.EnvironmentID, "pending", "")
		}
	}
	h.gc.connMu.Lock()
	err = h.opts.Store.DeleteSetting(ctx, settingGCConnection)
	h.gc.connMu.Unlock()
	if err != nil && !isStoreNotFound(err) {
		return nil, err
	}
	if len(problems) > 0 {
		details["problems"] = problems
	}
	h.audit(ctx, auditEntry{Action: "gatecontrol.disconnect", ResourceType: "gatecontrol", ResourceName: conn.URL, Outcome: outcomeSuccess,
		Details: details})
	h.kickRoutes("")
	out, err := h.gcConnectionResponse(ctx)
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		out.Error = ptr("Beim Aufräumen: " + strings.Join(problems, "; "))
	}
	return api.DisconnectGateControl200JSONResponse(out), nil
}

func (h *handlers) TestGateControl(ctx context.Context, req api.TestGateControlRequestObject) (api.TestGateControlResponseObject, error) {
	// The GateControl connection and route defaults are instance-wide (M35).
	if _, err := require(ctx, auth.PermProxyManage); err != nil {
		return nil, err
	}
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	var cl *gatecontrol.Client
	if b := req.Body; b != nil && (deref(b.Url) != "" || deref(b.Token) != "") {
		u, err := gatecontrol.NormalizeURL(deref(b.Url))
		if err != nil {
			return nil, badRequest(err.Error())
		}
		if cl, err = h.newGCClient(ctx, u, strings.TrimSpace(deref(b.Token))); err != nil {
			return nil, err
		}
	} else {
		var err error
		if cl, _, err = h.gcClient(ctx); err != nil {
			return nil, err
		}
	}
	start := time.Now()
	info, err := cl.Info(ctx)
	out := api.GateControlTestResult{LatencyMs: int(time.Since(start).Milliseconds())}
	if err == nil {
		err = info.CheckLevel()
	}
	if err != nil {
		out.Error, out.ErrorCode = ptr(err.Error()), ptr(gcErrorCode(err))
		if info.APILevel > 0 {
			out.ApiLevel, out.GatecontrolVersion = ptr(info.APILevel), nonEmpty(info.GateControlVersion)
		}
		return api.TestGateControl200JSONResponse(out), nil
	}
	out.Ok = true
	out.GatecontrolVersion, out.ApiLevel = nonEmpty(info.GateControlVersion), ptr(info.APILevel)
	out.PublicIpv4, out.PublicIpv6, out.License = nonEmpty(info.PublicIPv4), nonEmpty(info.PublicIPv6), toAPILicense(info.License)
	out.Bound = ptr(info.InstallationID != nil)
	out.InstallationMatches = ptr(info.InstallationID != nil && *info.InstallationID == cl.InstallationID)
	return api.TestGateControl200JSONResponse(out), nil
}

func (h *handlers) SyncGateControl(ctx context.Context, req api.SyncGateControlRequestObject) (api.SyncGateControlResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if _, ok, err := h.loadGCConnection(ctx); err != nil {
		return nil, err
	} else if !ok {
		return nil, errGCNotConnected
	}
	only := ""
	if req.Body != nil && req.Body.EnvironmentId != nil {
		only = *req.Body.EnvironmentId
		if _, err := requireEnv(ctx, auth.PermProxyManage, only); err != nil {
			return nil, err
		}
	} else if !p.Grants.HasAnyEnv(auth.PermProxyManage) {
		return nil, errForbidden
	}
	gws, err := h.opts.Store.ListGatewayHosts(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, g := range gws {
		if (only == "" || g.EnvironmentID == only) && p.Grants.HasEnv(auth.PermProxyManage, g.EnvironmentID) {
			ids = append(ids, g.EnvironmentID)
		}
	}
	h.audit(ctx, auditEntry{Action: "gatecontrol.sync", ResourceType: "gatecontrol", Outcome: outcomeSuccess,
		Details: map[string]any{"environments": ids}})
	h.gc.wg.Add(1)
	go func() {
		defer h.gc.wg.Done()
		bctx, cancel := context.WithTimeout(h.bg, 5*time.Minute)
		defer cancel()
		if _, err := h.refreshGCInfo(bctx); err != nil {
			h.log.Debug("gatecontrol info failed", "error", err)
		}
		for _, id := range ids {
			_ = h.applyGateway(bctx, id)
		}
		if err := h.syncRoutes(bctx, true); err != nil {
			h.log.Debug("route sync failed", "error", err)
		}
		_ = h.readGateways(bctx)
		_ = h.syncCertificates(bctx)
	}()
	return api.SyncGateControl202JSONResponse{Gateways: len(ids)}, nil
}

func (h *handlers) ListGateControlConflicts(ctx context.Context, _ api.ListGateControlConflictsRequestObject) (api.ListGateControlConflictsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.routableEnvironments(ctx, p, auth.PermProxyRead)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, e := range envs {
		names[e.ID] = e.Name
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return nil, err
	}
	out := api.ListGateControlConflicts200JSONResponse{}
	for _, r := range rows {
		name, ok := names[r.EnvironmentID]
		if !ok || r.Sync.Status != gatecontrol.StatusConflict && r.Sync.Status != gatecontrol.StatusError {
			continue
		}
		out = append(out, toAPIConflict(r, name))
	}
	return out, nil
}

func toAPIConflict(r store.ProxyRoute, envName string) api.GateControlConflict {
	c := api.GateControlConflict{RouteId: ptr(r.ID), Hostname: r.Hostname, Kind: api.GateControlConflictKind(r.Kind),
		EnvironmentId: ptr(r.EnvironmentID), EnvironmentName: nonEmpty(envName), Status: api.GateControlConflictStatus(r.Sync.Status),
		Code: r.Sync.Code, Message: r.Sync.Message, UiUrl: nonEmpty(r.Sync.UIURL)}
	if r.Kind == routes.KindTCP {
		c.EntryPort = ptr(r.EntryPort)
	}
	return c
}

func (h *handlers) GetGateControlAccessLog(ctx context.Context, req api.GetGateControlAccessLogRequestObject) (api.GetGateControlAccessLogResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.routableEnvironments(ctx, p, auth.PermProxyRead)
	if err != nil {
		return nil, err
	}
	onlyEnv := deref(req.Params.EnvironmentId)
	if onlyEnv != "" {
		if _, err := requireEnv(ctx, auth.PermProxyRead, onlyEnv); err != nil {
			return nil, err
		}
	}
	names := map[string]string{}
	for _, e := range envs {
		names[e.ID] = e.Name
	}
	limit := 50
	if req.Params.Limit != nil {
		limit = min(max(*req.Params.Limit, 1), 1000)
	}
	if h.ingressMode(store.Unscoped(ctx)) == IngressEdge {
		// CON10ER Edge keeps its own access log; the views stay the same.
		since := time.Time{}
		if req.Params.Since != nil {
			since = *req.Params.Since
		}
		out, err := h.edgeAccessLog(ctx, p, limit, since, "", "", onlyEnv, deref(req.Params.Project))
		if err != nil {
			return nil, err
		}
		return api.GetGateControlAccessLog200JSONResponse(out), nil
	}
	out := api.GetGateControlAccessLog200JSONResponse{Entries: []api.ProxyAccessEntry{}}
	cl, _, err := h.gcClient(ctx)
	if err != nil {
		out.Error = ptr(errMessage(err))
		return out, nil
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return nil, err
	}
	gws, _ := h.opts.Store.ListGatewayHosts(ctx)
	offline := map[int]bool{}
	for _, g := range gws {
		if g.State == "offline" {
			offline[g.GCGatewayID] = true
		}
	}
	// Routes by hostname: the one without path first, then longest path.
	byHost := map[string][]store.ProxyRoute{}
	for _, r := range rows {
		if r.Kind == routes.KindHTTP {
			byHost[r.Hostname] = append(byHost[r.Hostname], r)
		}
	}
	for host := range byHost {
		sort.Slice(byHost[host], func(i, j int) bool { return len(byHost[host][i].PathPrefix) > len(byHost[host][j].PathPrefix) })
	}
	since := time.Time{}
	if req.Params.Since != nil {
		since = *req.Params.Since
	}
	entries, err := cl.AccessLog(ctx, since, 1000)
	if err != nil {
		out.Error = ptr(err.Error())
		return out, nil
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].TS.After(entries[j].TS) })
	project := deref(req.Params.Project)
	cut := time.Now().Add(-time.Minute)
	rpm := 0
	for _, e := range entries {
		var r *store.ProxyRoute
		for i, c := range byHost[e.Domain] {
			if c.PathPrefix == "" || e.Path == c.PathPrefix || strings.HasPrefix(e.Path, c.PathPrefix+"/") {
				r = &byHost[e.Domain][i]
				break
			}
		}
		if r == nil {
			continue // a domain of no route visible here
		}
		envName, ok := names[r.EnvironmentID]
		if !ok || onlyEnv != "" && r.EnvironmentID != onlyEnv || project != "" && r.TargetProject != project {
			continue
		}
		if e.TS.After(cut) {
			rpm++
		}
		if len(out.Entries) >= limit {
			continue
		}
		a := api.ProxyAccessEntry{Time: e.TS, Status: e.Status, Host: e.Domain, Method: e.Method, Path: e.Path, DurationMs: e.DurationMS,
			ClientIp: nonEmpty(e.ClientIP), RouteId: ptr(r.ID), Project: nonEmpty(r.TargetProject), EnvironmentId: ptr(r.EnvironmentID),
			EnvironmentName: ptr(envName)}
		if r.TargetKind == routes.TargetUI {
			a.Target = ptr("CON10ER")
		} else {
			a.Target = ptr(r.TargetService + ":" + itoa(r.TargetPort))
		}
		switch {
		case e.Status == http.StatusUnauthorized && r.RouteLogin:
			a.Note = ptr("auth")
		case e.Status == http.StatusForbidden && strings.Contains(r.Options, "ipAllow"):
			a.Note = ptr("ip_denied")
		case (e.Status == http.StatusBadGateway || e.Status == http.StatusServiceUnavailable || e.Status == http.StatusGatewayTimeout) &&
			offline[e.GatewayID]:
			a.Note = ptr("offline")
		}
		out.Entries = append(out.Entries, a)
	}
	out.RequestsPerMinute = ptr(rpm)
	return out, nil
}
