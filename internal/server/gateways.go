package server

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/store"
)

// The gateway of every host (M29): REST handlers. A gateway is a small
// GateControl container on the host that reaches the services in their
// project networks by Docker DNS, without host ports.

// proxyEnvironments returns the hosts that can have a gateway and that the
// caller may see with perm.
func (h *handlers) proxyEnvironments(ctx context.Context, p *principal, perm string) ([]store.Environment, error) {
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	out := envs[:0]
	for _, e := range envs {
		if gatewayCapable(e) && p.Grants.HasEnv(perm, e.ID) {
			out = append(out, e)
		}
	}
	return out, nil
}

// proxyEnv returns a host, checking perm.
func (h *handlers) proxyEnv(ctx context.Context, perm, envID string) (store.Environment, error) {
	if _, err := requireEnv(ctx, perm, envID); err != nil {
		return store.Environment{}, err
	}
	env, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		if isStoreNotFound(err) {
			return env, errStatus(http.StatusNotFound, "not_found", "Umgebung nicht gefunden")
		}
		return env, err
	}
	if !gatewayCapable(env) {
		return env, errStatus(http.StatusConflict, "unsupported", "Routen gibt es für Docker-, Podman-, Swarm- und Kubernetes-Hosts")
	}
	return env, nil
}

// toAPIGateway describes the gateway of a host (g nil: none set up).
func (h *handlers) toAPIGateway(env store.Environment, g *store.GatewayHost, routeCount int) api.Gateway {
	out := api.Gateway{EnvironmentId: env.ID, EnvironmentName: env.Name, Runtime: env.Runtime, Kind: nonEmpty(env.Kind),
		State: api.GatewayState("none"), Routes: routeCount, Networks: []string{}, TargetVersion: nonEmpty(imageVersion(h.gatewayImage()))}
	if out.Runtime == "" {
		out.Runtime = "docker"
	}
	ok, why := gatewaySupported(env)
	out.Supported = ok
	if !ok {
		out.UnsupportedReason, out.State = ptr(why), api.GatewayState("unsupported")
	}
	if g == nil {
		return out
	}
	out.Configured, out.Mode, out.State = true, ptr(api.GatewayMode(g.Mode)), api.GatewayState(g.State)
	out.Message, out.AppliedAt, out.LastSeen = nonEmpty(g.Message), g.AppliedAt, g.LastSeen
	out.Version = nonEmpty(g.Version)
	if g.GCGatewayID != 0 {
		out.GcGatewayId = ptr(g.GCGatewayID)
	}
	if g.Mode == gatecontrol.ModeDirect {
		out.EndpointHost, out.EndpointPort = nonEmpty(g.EndpointHost), ptr(g.EndpointPort)
	}
	if out.Version != nil && out.TargetVersion != nil && *out.Version != *out.TargetVersion {
		out.Updating = ptr(true)
	}
	rt := h.gc.snapshot(env.ID)
	if rt.container != "" {
		out.Container = ptr(rt.container)
	}
	if r := rt.report; r != nil {
		if r.Networks != nil {
			out.Networks = r.Networks
		}
		out.LocalAddress, out.TunnelIp = r.LocalAddress, r.TunnelIP
		if r.RequestsPerMinute != nil {
			out.RequestsPerMinute = ptr(float32(*r.RequestsPerMinute))
		}
	}
	return out
}

func routeCounts(rows []store.ProxyRoute) map[string]int {
	out := map[string]int{}
	for _, r := range rows {
		out[r.EnvironmentID]++
	}
	return out
}

func (h *handlers) ListGateways(ctx context.Context, _ api.ListGatewaysRequestObject) (api.ListGatewaysResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.proxyEnvironments(ctx, p, auth.PermProxyRead)
	if err != nil {
		return nil, err
	}
	gws, err := h.opts.Store.ListGatewayHosts(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return nil, err
	}
	counts := routeCounts(rows)
	out := make(api.ListGateways200JSONResponse, 0, len(envs))
	for _, e := range envs {
		var g *store.GatewayHost
		if i := slices.IndexFunc(gws, func(x store.GatewayHost) bool { return x.EnvironmentID == e.ID }); i >= 0 {
			g = &gws[i]
		}
		out = append(out, h.toAPIGateway(e, g, counts[e.ID]))
	}
	return out, nil
}

// gatewayDetail is a gateway with its pairing steps, the connection test
// and the firewall rules of mode direct.
func (h *handlers) gatewayDetail(ctx context.Context, env store.Environment) (api.GatewayDetail, error) {
	rows, err := h.opts.Store.ListProxyRoutes(ctx, env.ID)
	if err != nil {
		return api.GatewayDetail{}, err
	}
	var g *store.GatewayHost
	if cur, err := h.opts.Store.GetGatewayHost(ctx, env.ID); err == nil {
		g = &cur
	} else if !isStoreNotFound(err) {
		return api.GatewayDetail{}, err
	}
	out := api.GatewayDetail{Gateway: h.toAPIGateway(env, g, len(rows)), Steps: []api.GatewayStep{}, Checks: []api.GatewayCheck{},
		Firewall: []string{}}
	if g == nil {
		return out, nil
	}
	conn, connected, _ := h.loadGCConnection(ctx)
	gcV4, gcV6 := "", ""
	if connected && conn.Info != nil {
		gcV4, gcV6 = conn.Info.PublicIPv4, conn.Info.PublicIPv6
		if conn.Info.UIURL != "" && g.GCGatewayID != 0 {
			out.GatecontrolUiUrl = ptr(strings.TrimRight(conn.Info.UIURL, "/") + "/gateways/" + strconv.Itoa(g.GCGatewayID))
		}
	}
	rt := h.gc.snapshot(env.ID)
	// A fresh report of GateControl for the steps and the test.
	if cl, _, err := h.gcClient(ctx); err == nil && g.GCGatewayID != 0 {
		ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if list, err := cl.Gateways(ictx); err == nil {
			if i := slices.IndexFunc(list, func(x gatecontrol.Gateway) bool { return x.ID == g.GCGatewayID }); i >= 0 {
				rt.report = &list[i]
				out.Gateway.LastSeen, out.Gateway.Version = list[i].LastSeen, nonEmpty(list[i].Version)
				out.Gateway.LocalAddress, out.Gateway.TunnelIp = list[i].LocalAddress, list[i].TunnelIP
				// The stored state follows the report only on the next tick of
				// the background sync (up to a minute): derive it from this
				// fresh report the same way, so state and checks agree.
				if s := string(out.Gateway.State); s == "running" || s == "offline" || s == "pairing" {
					next := "pairing"
					if list[i].Paired {
						next = "offline"
						if list[i].Alive {
							next = "running"
						}
					}
					if next != s {
						if err := h.gatewayState(ctx, env, *g, next, ""); err == nil {
							out.Gateway.State = api.GatewayState(next)
						}
					}
				}
				if list[i].Networks != nil {
					out.Gateway.Networks = list[i].Networks
				}
				if r := list[i].RequestsPerMinute; r != nil {
					out.Gateway.RequestsPerMinute = ptr(float32(*r))
				}
			}
		}
		cancel()
	}
	out.Steps = gatewaySteps(*g, rt)
	gcURL := conn.URL
	if conn.Info != nil && conn.Info.ServerURL != "" {
		gcURL = conn.Info.ServerURL
	}
	out.Checks = gatewayChecks(*g, rt, gcURL, connected && conn.Info != nil && conn.Info.HasCapability(gatecontrol.CapV02))
	if !rt.checkedAt.IsZero() {
		out.CheckedAt = ptr(rt.checkedAt)
	}
	if g.Mode == gatecontrol.ModeDirect {
		port := strconv.Itoa(g.EndpointPort)
		for _, ip := range []string{gcV4, gcV6} {
			if ip != "" {
				out.Firewall = append(out.Firewall, "ufw allow from "+ip+" to any port "+port+" proto tcp")
			}
		}
	}
	return out, nil
}

func step(id, state, detail string) api.GatewayStep {
	return api.GatewayStep{Id: api.GatewayStepId(id), State: api.GatewayStepState(state), Detail: nonEmpty(detail)}
}

// gatewaySteps derives the pairing steps from what is stored and reported.
func gatewaySteps(g store.GatewayHost, rt gatewayRuntime) []api.GatewayStep {
	done := func(ok bool) string {
		if ok {
			return "done"
		}
		return "pending"
	}
	rep := rt.report
	alive := rep != nil && rep.Alive
	steps := []api.GatewayStep{
		step("created", done(g.GCGatewayID != 0), "Modus "+g.Mode),
		step("code", done(len(g.EnvSecret) > 0), "einmal verwendbar"),
		step("container", done(rt.container == "running"), rt.container),
	}
	if g.Mode == gatecontrol.ModeDirect {
		steps = append(steps, step("port", done(rt.container == "running"), ":"+strconv.Itoa(g.EndpointPort)))
		cert := "pending"
		switch {
		case alive:
			cert = "done"
		case rt.container == "running":
			cert = "running"
		}
		steps = append(steps, step("certificate", cert, ""))
	} else {
		steps = append(steps, step("port", "skipped", ""), step("certificate", "skipped", ""))
	}
	nw := "pending"
	if rt.container == "running" {
		nw = "done"
		if rep != nil && len(rep.Networks) > 0 {
			for _, n := range rt.networks {
				if !slices.Contains(rep.Networks, n) {
					nw = "running"
				}
			}
		}
	}
	steps = append(steps, step("networks", nw, strings.Join(rt.networks, ", ")))
	if g.State == "error" {
		for i := range steps {
			if steps[i].State != "done" && steps[i].State != "skipped" {
				steps[i].State, steps[i].Detail = "failed", nonEmpty(g.Message)
				break
			}
		}
	} else {
		for i := range steps {
			if steps[i].State == "pending" {
				steps[i].State = "running"
				break
			}
		}
	}
	return steps
}

func check(id, state, detail string, values ...string) api.GatewayCheck {
	c := api.GatewayCheck{Id: api.GatewayCheckId(id), State: api.GatewayCheckState(state), Detail: nonEmpty(detail)}
	if len(values) > 0 {
		c.Values = &values
	}
	return c
}

// schemeName names the protocol of a URL as the gateway speaks it to
// GateControl (HTTPS for https://, HTTP for http:// in tests on loopback).
func schemeName(u string) string {
	if strings.HasPrefix(strings.ToLower(u), "http://") {
		return "HTTP"
	}
	return "HTTPS"
}

// gatewayChecks is the connection test of a gateway: the heartbeat and the
// networks as GateControl reports them, and from contract V0.2 on the
// test of the other direction (POST check: management call, probe through
// the HTTP proxy, port of mode direct). Without V0.2 those stay unknown.
func gatewayChecks(g store.GatewayHost, rt gatewayRuntime, gcURL string, v02 bool) []api.GatewayCheck {
	rep := rt.report
	var out []api.GatewayCheck
	switch {
	case rep == nil || !rep.Paired:
		out = append(out, check("gateway_to_gc", "unknown", "noch nicht gekoppelt"))
	case rep.Alive:
		d := schemeName(gcURL) + " an " + gcURL
		if rep.LastSeen != nil {
			d += ", Herzschlag vor " + strconv.Itoa(int(time.Since(*rep.LastSeen).Seconds())) + " s"
		}
		out = append(out, check("gateway_to_gc", "ok", d, gcURL))
	default:
		out = append(out, check("gateway_to_gc", "failed", "kein Herzschlag"))
	}
	c := rt.check
	result := func(id string, ok bool, errText *string, detail string) api.GatewayCheck {
		if ok {
			return check(id, "ok", detail)
		}
		d := deref(errText)
		if d == "" {
			d = rt.checkErr
		}
		return check(id, "failed", d)
	}
	notTested := func(id string) api.GatewayCheck {
		if !v02 {
			return check(id, "unknown", "GateControl prüft das erst ab Vertrag V0.2 (con10er-v0.2)")
		}
		return check(id, "unknown", "noch nicht geprüft: Verbindungstest starten")
	}
	if c != nil && v02 {
		x := result("gc_to_gateway", c.GCToGateway.OK, c.GCToGateway.Error, "über "+g.Mode)
		if c.GCToGateway.OK {
			x.LatencyMs = ptr(c.GCToGateway.LatencyMS)
		}
		out = append(out, x)
	} else {
		out = append(out, notTested("gc_to_gateway"))
	}
	switch {
	case rep == nil || len(rep.Networks) == 0:
		out = append(out, check("networks", "unknown", "", rt.networks...))
	default:
		var missing []string
		for _, n := range rt.networks {
			if !slices.Contains(rep.Networks, n) {
				missing = append(missing, n)
			}
		}
		if len(missing) > 0 {
			out = append(out, check("networks", "failed", "fehlen: "+strings.Join(missing, ", "), rt.networks...))
		} else {
			out = append(out, check("networks", "ok", "", rt.networks...))
		}
	}
	if c != nil && v02 {
		x := result("probe", c.Probe.OK, c.Probe.Error, "")
		if c.Probe.Status != 0 {
			x.Values = &[]string{strconv.Itoa(c.Probe.Status)}
		}
		out = append(out, x)
	} else {
		out = append(out, notTested("probe"))
	}
	switch {
	case g.Mode != gatecontrol.ModeDirect:
		out = append(out, check("port_outside", "skipped", ""))
	case c != nil && v02 && c.PortReachable != nil:
		out = append(out, result("port_outside", c.PortReachable.OK, c.PortReachable.Error, "TLS-Handshake von GateControl aus"))
	default:
		out = append(out, notTested("port_outside"))
	}
	return out
}

// CheckGateway lets GateControl test the way to the gateway of a host.
func (h *handlers) CheckGateway(ctx context.Context, req api.CheckGatewayRequestObject) (api.CheckGatewayResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	g, err := h.opts.Store.GetGatewayHost(ctx, env.ID)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Der Host hat kein Gateway")
		}
		return nil, err
	}
	cl, conn, err := h.gcClient(ctx)
	if err != nil {
		return nil, err
	}
	if conn.Info != nil && conn.Info.HasCapability(gatecontrol.CapV02) && g.GCGatewayID != 0 {
		res, err := cl.CheckGateway(ctx, g.GCGatewayID)
		rt := h.gc.runtime(env.ID)
		h.gc.mu.Lock()
		rt.check, rt.checkErr, rt.checkedAt = &res, "", time.Now().UTC()
		if err != nil {
			rt.checkErr = errMessage(err)
			if !gatecontrol.IsCode(err, gatecontrol.CodeGatewayOffline) {
				rt.check = nil
			}
		}
		h.gc.mu.Unlock()
		if err != nil && !gatecontrol.IsCode(err, gatecontrol.CodeGatewayOffline) {
			return nil, gcHTTPError(err)
		}
	}
	out, err := h.gatewayDetail(ctx, env)
	if err != nil {
		return nil, err
	}
	return api.CheckGateway200JSONResponse(out), nil
}

func (h *handlers) GetGateway(ctx context.Context, req api.GetGatewayRequestObject) (api.GetGatewayResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	out, err := h.gatewayDetail(ctx, env)
	if err != nil {
		return nil, err
	}
	return api.GetGateway200JSONResponse(out), nil
}

// hostAddresses derives the public addresses of a host (for the mode
// proposal and the endpoint of mode direct).
func (h *handlers) hostPublicAddresses(ctx context.Context, env store.Environment) (v4, v6 string) {
	t := h.guessAddresses(ctx, env)
	return t.IPv4, t.IPv6
}

func (h *handlers) SetupGateway(ctx context.Context, req api.SetupGatewayRequestObject) (api.SetupGatewayResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	if ok, why := gatewaySupported(env); !ok {
		return nil, errStatus(http.StatusConflict, "unsupported", why)
	}
	if _, ok, err := h.loadGCConnection(ctx); err != nil {
		return nil, err
	} else if !ok {
		return nil, errGCNotConnected
	}
	b := req.Body
	g := store.GatewayHost{EnvironmentID: env.ID, Mode: string(b.Mode), CreatedBy: actorName(ctx)}
	if !gatecontrol.ValidMode(g.Mode) {
		return nil, badRequest("Modus muss tunnel, direct oder local sein")
	}
	cur, curErr := h.opts.Store.GetGatewayHost(ctx, env.ID)
	if g.Mode == gatecontrol.ModeDirect {
		g.EndpointPort = gatecontrol.DefaultDirectPort
		if curErr == nil && cur.EndpointPort != 0 {
			g.EndpointPort = cur.EndpointPort
		}
		if b.EndpointPort != nil {
			g.EndpointPort = *b.EndpointPort
		}
		if g.EndpointPort < 1 || g.EndpointPort > 65535 || g.EndpointPort == 80 || g.EndpointPort == 443 || g.EndpointPort == 53 {
			return nil, badRequest("mTLS-Port: 1–65535, nicht 53, 80 oder 443")
		}
		g.EndpointHost = strings.TrimSpace(deref(b.EndpointHost))
		if g.EndpointHost == "" && curErr == nil {
			g.EndpointHost = cur.EndpointHost
		}
		if g.EndpointHost == "" {
			g.EndpointHost, _ = h.hostPublicAddresses(ctx, env)
		}
		if g.EndpointHost == "" {
			return nil, badRequest("Für den Modus Direkt fehlt die öffentliche Adresse des Hosts (endpointHost); ohne öffentliche IPv4 passt der Modus Tunnel")
		}
		if !validEndpointHost(g.EndpointHost) {
			return nil, badRequest("endpointHost muss eine öffentliche IP-Adresse oder ein Hostname sein")
		}
	}
	if err := h.opts.Store.PutGatewayHost(ctx, g); err != nil {
		return nil, err
	}
	action := "gateway.setup"
	details := map[string]any{"mode": g.Mode}
	if curErr == nil {
		action = "gateway.update"
		details["oldMode"] = cur.Mode
	}
	if g.Mode == gatecontrol.ModeDirect {
		details["endpoint"] = net.JoinHostPort(g.EndpointHost, strconv.Itoa(g.EndpointPort))
	}
	h.audit(ctx, auditEntry{Action: action, ResourceType: "gateway", ResourceID: env.ID, ResourceName: env.Name, EnvironmentID: env.ID,
		Outcome: outcomeSuccess, Details: details})
	h.kickGateway(env.ID)
	out, err := h.gatewayDetail(ctx, env)
	if err != nil {
		return nil, err
	}
	return api.SetupGateway200JSONResponse(out), nil
}

func validEndpointHost(s string) bool {
	if a, err := netip.ParseAddr(s); err == nil {
		a = a.Unmap()
		return a.IsGlobalUnicast() && !a.IsLoopback()
	}
	return validHostName(s) && strings.Contains(s, ".")
}

func (h *handlers) RemoveGateway(ctx context.Context, req api.RemoveGatewayRequestObject) (api.RemoveGatewayResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	g, err := h.opts.Store.GetGatewayHost(ctx, env.ID)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Der Host hat kein Gateway")
		}
		return nil, err
	}
	l := h.gc.lock(env.ID)
	l.Lock()
	defer l.Unlock()
	entry := auditEntry{Action: "gateway.remove", ResourceType: "gateway", ResourceID: env.ID, ResourceName: env.Name, EnvironmentID: env.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"mode": g.Mode, "gatecontrolId": g.GCGatewayID}}
	if cl, _, err := h.gcClient(ctx); err == nil && g.GCGatewayID != 0 {
		if err := cl.DeleteGateway(ctx, g.GCGatewayID); err != nil && !gatecontrol.IsCode(err, gatecontrol.CodeNotFound) {
			entry.Outcome, entry.Details["error"] = outcomeFailure, err.Error()
			h.audit(ctx, entry)
			return nil, gcHTTPError(err)
		}
	}
	if dc, err := h.opts.Docker.Get(env.ID); err == nil {
		eng := gatecontrol.Engine{C: dc}
		if err := eng.Remove(ctx, true); err != nil {
			entry.Outcome, entry.Details["error"] = outcomeFailure, cleanDockerMessage(err)
			h.audit(ctx, entry)
			return nil, dockerError(err)
		}
		if g.Mode == gatecontrol.ModeLocal {
			eng.RemoveLocalNetwork(ctx)
		}
	} else {
		entry.Details["container"] = "Umgebung nicht verbunden: Container bleibt bis zum nächsten Kontakt"
	}
	if err := h.opts.Store.DeleteGatewayHost(ctx, env.ID); err != nil && !isStoreNotFound(err) {
		return nil, err
	}
	h.gc.mu.Lock()
	delete(h.gc.hosts, env.ID)
	h.gc.mu.Unlock()
	h.audit(ctx, entry)
	h.kickRoutes("")
	return api.RemoveGateway204Response{}, nil
}

func (h *handlers) SuggestGatewayMode(ctx context.Context, req api.SuggestGatewayModeRequestObject) (api.SuggestGatewayModeResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	v4, v6 := h.hostPublicAddresses(ctx, env)
	gcV4, gcV6, _ := h.gcTargets(ctx)
	s := gatecontrol.SuggestMode(v4, v6, gcV4, gcV6)
	ok, why := gatewaySupported(env)
	out := api.GatewaySuggestion{EnvironmentId: env.ID, EnvironmentName: env.Name, Runtime: env.Runtime, Supported: ok,
		UnsupportedReason: nonEmpty(why), HostIpv4: ptr(v4), HostIpv6: ptr(v6), GatecontrolIpv4: nonEmpty(gcV4),
		GatecontrolIpv6: nonEmpty(gcV6), Mode: api.GatewaySuggestionMode(s.Mode), Reason: api.GatewaySuggestionReason(s.Reason),
		LocalPossible: s.LocalPossible, DefaultPort: gatecontrol.DefaultDirectPort}
	if out.Runtime == "" {
		out.Runtime = "docker"
	}
	var g *store.GatewayHost
	if cur, err := h.opts.Store.GetGatewayHost(ctx, env.ID); err == nil {
		g = &cur
	}
	rows, _ := h.opts.Store.ListProxyRoutes(ctx, env.ID)
	gw := h.toAPIGateway(env, g, len(rows))
	out.Gateway = &gw
	return api.SuggestGatewayMode200JSONResponse(out), nil
}

// gatewayRefs returns the gateway summary per host (for routes and stacks).
func (h *handlers) gatewayRefs(ctx context.Context) map[string]api.GatewayRef {
	out := map[string]api.GatewayRef{}
	gws, err := h.opts.Store.ListGatewayHosts(ctx)
	if err != nil {
		return out
	}
	for _, g := range gws {
		out[g.EnvironmentID] = api.GatewayRef{EnvironmentId: g.EnvironmentID, Configured: true, Mode: ptr(api.GatewayRefMode(g.Mode)),
			State: api.GatewayRefState(g.State)}
	}
	return out
}

func gatewayRefFor(refs map[string]api.GatewayRef, env store.Environment) api.GatewayRef {
	r, ok := refs[env.ID]
	if !ok {
		r = api.GatewayRef{EnvironmentId: env.ID, State: api.GatewayRefState("none")}
		if ok, _ := gatewaySupported(env); !ok {
			r.State = api.GatewayRefState("unsupported")
		}
	}
	r.EnvironmentName = ptr(env.Name)
	return r
}
