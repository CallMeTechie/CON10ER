package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/cftunnel"
	"github.com/callmetechie/con10er/internal/proxy"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// Tunnel (M29): a managed Cloudflare Tunnel per host, for hosts without a
// public IPv4. cloudflared forwards to the tunnel entry point of the host's
// proxy; see package cftunnel. The proxy loop applies the tunnel right after
// the proxy (applyTunnel).

const eventTunnelFailed = "tunnel.failed"

// tunnelRuntime is what the last Cloudflare API sync found out (API mode).
type tunnelRuntime struct {
	syncHash string
	problems map[string]string // hostname → problem
	synced   []string          // hostnames in the ingress
}

func (h *handlers) tunnelImage() string {
	if h.opts.Proxy.TunnelImage != "" {
		return h.opts.Proxy.TunnelImage
	}
	return cftunnel.DefaultImage
}

func (h *handlers) cloudflareAPI(token string) cftunnel.API {
	return cftunnel.API{Token: token, BaseURL: h.opts.Proxy.CloudflareAPI}
}

func (s *proxyState) tunnelRT(envID string) *tunnelRuntime {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tunnels == nil {
		s.tunnels = map[string]*tunnelRuntime{}
	}
	r, ok := s.tunnels[envID]
	if !ok {
		r = &tunnelRuntime{problems: map[string]string{}}
		s.tunnels[envID] = r
	}
	return r
}

// tunnelsOn returns the hosts whose tunnel is switched on.
func (h *handlers) tunnelsOn(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	list, err := h.opts.Store.ListProxyTunnels(ctx)
	if err != nil {
		return out
	}
	for _, t := range list {
		if t.Enabled {
			out[t.EnvironmentID] = true
		}
	}
	return out
}

// tunnelHostnames returns the hostnames of the enabled HTTP routes of a host
// (what goes through the tunnel).
func tunnelHostnames(routes []store.ProxyRoute) []string {
	var out []string
	for _, r := range routes {
		if r.Enabled && r.Kind == proxy.KindHTTP && !slices.Contains(out, r.Hostname) {
			out = append(out, r.Hostname)
		}
	}
	sort.Strings(out)
	return out
}

// tunnelNameRE limits the names CON10ER gives tunnels at Cloudflare.
var tunnelNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

func defaultTunnelName(env store.Environment) string {
	name := strings.ToLower(env.Name)
	name = regexp.MustCompile(`[^a-z0-9._-]+`).ReplaceAllString(name, "-")
	name = strings.Trim(name, "-.")
	if name == "" {
		name = env.ID
	}
	return truncate("con10er-"+name, 63)
}

// tunnelSecret opens a sealed token.
func (h *handlers) tunnelSecret(t store.ProxyTunnel, sealed []byte, kind string) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	if h.opts.Secrets == nil {
		return "", errors.New("kein Schlüssel für Secrets konfiguriert")
	}
	plain, err := h.opts.Secrets.Open(sealed, "proxy-tunnel:"+kind+":"+t.EnvironmentID)
	if err != nil {
		return "", errors.New("das gespeicherte Token lässt sich nicht entschlüsseln (Server-Schlüssel geändert?)")
	}
	return string(plain), nil
}

func (h *handlers) sealTunnelSecret(envID, kind, plain string) []byte {
	if plain == "" {
		return nil
	}
	return h.opts.Secrets.Seal([]byte(plain), "proxy-tunnel:"+kind+":"+envID)
}

// applyTunnel brings the cloudflared container of a host in line with the
// database. It runs after applyProxy (the proxy must be on the shared
// network with its tunnel entry point).
func (h *handlers) applyTunnel(ctx context.Context, envID string) error {
	l := h.proxy.lock("tunnel:" + envID)
	l.Lock()
	defer l.Unlock()
	t, err := h.opts.Store.GetProxyTunnel(ctx, envID)
	if err != nil {
		return err
	}
	env, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return err
	}
	if !t.Enabled {
		c, err := h.opts.Docker.Get(envID)
		if err != nil {
			return h.tunnelFailed(ctx, env, t, "Umgebung ist nicht verbunden", "")
		}
		eng := cftunnel.Engine{C: c}
		if err := eng.Remove(ctx); err != nil {
			return h.tunnelFailed(ctx, env, t, tunnelDockerMessage(err), "")
		}
		_ = eng.RemoveNetwork(ctx) // still in use when the proxy has not left it yet
		return h.opts.Store.SetProxyTunnelState(ctx, envID, "stopped", "", "")
	}
	ph, err := h.opts.Store.GetProxyHost(ctx, envID)
	if err != nil || !ph.Enabled {
		return h.tunnelFailed(ctx, env, t, "Der Tunnel leitet an den Proxy weiter; schalte den Proxy auf diesem Host ein", "")
	}
	token, err := h.tunnelSecret(t, t.Token, "token")
	if err != nil {
		return h.tunnelFailed(ctx, env, t, err.Error(), "")
	}
	if t.Mode == cftunnel.ModeAPI {
		if token, err = h.syncTunnelAPI(ctx, env, &t, token); err != nil {
			return h.tunnelFailed(ctx, env, t, err.Error(), "")
		}
	}
	if token == "" {
		return h.tunnelFailed(ctx, env, t, "Es ist kein Tunnel-Token gespeichert", "")
	}
	c, err := h.opts.Docker.Get(envID)
	if err != nil {
		return h.tunnelFailed(ctx, env, t, "Umgebung ist nicht verbunden", "")
	}
	eng := cftunnel.Engine{C: c}
	if err := (proxy.Engine{C: c}).EnsureImage(ctx, h.tunnelImage(), h.pullAuthFor(ctx, envID, h.tunnelImage())); err != nil {
		return h.tunnelFailed(ctx, env, t, tunnelDockerMessage(err), "")
	}
	if err := eng.EnsureNetwork(ctx, proxySwarm(env)); err != nil {
		return h.tunnelFailed(ctx, env, t, tunnelDockerMessage(err), "")
	}
	sp := cftunnel.Spec{Image: h.tunnelImage(), Token: token, TunnelID: t.TunnelID, Version: version.Version, Swarm: proxySwarm(env)}
	st, err := eng.Apply(ctx, sp)
	if err != nil {
		return h.tunnelFailed(ctx, env, t, tunnelDockerMessage(err), "")
	}
	if st.State != "running" && st.State != "restarting" {
		return h.tunnelFailed(ctx, env, t, "Der Tunnel-Container läuft nicht ("+st.State+")", st.Hash)
	}
	return h.opts.Store.SetProxyTunnelState(ctx, envID, "running", "", st.Hash)
}

// syncTunnelAPI creates or updates the tunnel and its DNS records at
// Cloudflare (API mode) when the hostnames changed, and returns the tunnel
// token.
func (h *handlers) syncTunnelAPI(ctx context.Context, env store.Environment, t *store.ProxyTunnel, token string) (string, error) {
	apiToken, err := h.tunnelSecret(*t, t.APIToken, "api")
	if err != nil {
		return "", err
	}
	if apiToken == "" {
		return "", errors.New("es ist kein Cloudflare-API-Token gespeichert")
	}
	routes, err := h.opts.Store.ListProxyRoutes(ctx, env.ID)
	if err != nil {
		return "", err
	}
	hosts := tunnelHostnames(routes)
	sum := sha256.Sum256([]byte(fmt.Sprint(hosts, t.AccountID, t.TunnelName, t.TunnelID, len(t.DNSRecords), token != "")))
	hash := hex.EncodeToString(sum[:8])
	rt := h.proxy.tunnelRT(env.ID)
	h.proxy.mu.Lock()
	same := rt.syncHash == hash
	h.proxy.mu.Unlock()
	if same && token != "" {
		return token, nil
	}
	records := make([]cftunnel.DNSRecord, 0, len(t.DNSRecords))
	for _, r := range t.DNSRecords {
		records = append(records, cftunnel.DNSRecord(r))
	}
	sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := h.cloudflareAPI(apiToken).Sync(sctx, cftunnel.SyncInput{AccountID: t.AccountID, TunnelID: t.TunnelID,
		TunnelName: t.TunnelName, Hostnames: hosts, Service: cftunnel.OriginService(), Records: records})
	if err != nil {
		return "", err
	}
	stored := make([]store.TunnelDNSRecord, 0, len(res.Records))
	for _, r := range res.Records {
		stored = append(stored, store.TunnelDNSRecord(r))
	}
	if err := h.opts.Store.SetProxyTunnelRemote(ctx, env.ID, res.TunnelID, h.sealTunnelSecret(env.ID, "token", res.Token), stored); err != nil {
		return "", err
	}
	if res.AccountID != t.AccountID {
		// Remember the account found through the token.
		t.AccountID = res.AccountID
		cur, err := h.opts.Store.GetProxyTunnel(ctx, env.ID)
		if err == nil {
			cur.AccountID = res.AccountID
			_ = h.opts.Store.PutProxyTunnel(ctx, cur)
		}
	}
	t.TunnelID, t.DNSRecords = res.TunnelID, stored
	if res.Created {
		h.audit(ctx, auditEntry{Action: "proxy.tunnel.created_remote", ResourceType: "proxy-tunnel", ResourceID: env.ID,
			ResourceName: env.Name, EnvironmentID: env.ID, Outcome: outcomeSuccess,
			Details: map[string]any{"tunnelId": res.TunnelID, "tunnelName": t.TunnelName}})
	}
	// The hash after the sync (tunnel ID and records may have changed).
	sum = sha256.Sum256([]byte(fmt.Sprint(hosts, res.AccountID, t.TunnelName, res.TunnelID, len(stored), true)))
	h.proxy.mu.Lock()
	rt.syncHash, rt.problems, rt.synced = hex.EncodeToString(sum[:8]), res.Problems, hosts
	h.proxy.mu.Unlock()
	return res.Token, nil
}

// tunnelDockerMessage shortens Docker errors; a host whose agent is away
// gets a plain message instead of a failed request URL.
func tunnelDockerMessage(err error) string {
	msg := cleanDockerMessage(err)
	if strings.Contains(msg, "agent is not connected") {
		return "Der Agent des Hosts ist nicht verbunden; der Tunnel startet, sobald er wieder da ist"
	}
	return msg
}

// tunnelFailed records an error and notifies when it is new.
func (h *handlers) tunnelFailed(ctx context.Context, env store.Environment, t store.ProxyTunnel, msg, hash string) error {
	if err := h.opts.Store.SetProxyTunnelState(ctx, env.ID, "error", msg, hash); err != nil {
		return err
	}
	if t.State != "error" || t.Message != msg {
		h.notify(ctx, env.ID, message{event: eventTunnelFailed, severity: sevError,
			title: "Tunnel auf " + env.Name + " fehlgeschlagen", body: msg, link: "/domains/proxy"})
	}
	return errors.New(msg)
}

// tunnelStatus describes the tunnel of one host, with live state from
// Docker and the cloudflared output.
func (h *handlers) tunnelStatus(ctx context.Context, env store.Environment, t *store.ProxyTunnel, routes []store.ProxyRoute,
	ph *store.ProxyHost) api.ProxyTunnel {
	out := api.ProxyTunnel{EnvironmentId: env.ID, EnvironmentName: env.Name, State: api.ProxyTunnelStateOff,
		Origin: cftunnel.OriginService(), Connections: []api.ProxyTunnelConnection{}, Hostnames: []api.ProxyTunnelHostname{}}
	if ph != nil {
		state := ph.State
		if !ph.Enabled {
			state = "stopped"
		}
		out.ProxyState = ptr(state)
	}
	var rep cftunnel.Report
	if t != nil {
		out.Configured, out.Enabled, out.Mode = true, t.Enabled, ptr(api.ProxyTunnelMode(t.Mode))
		out.TunnelId, out.TunnelName, out.AccountId = nonEmpty(t.TunnelID), nonEmpty(t.TunnelName), nonEmpty(t.AccountID)
		out.Message, out.AppliedAt, out.CreatedBy = nonEmpty(t.Message), t.AppliedAt, nonEmpty(t.CreatedBy)
		out.State = api.ProxyTunnelState(t.State)
		if t.Mode == cftunnel.ModeAPI {
			out.DnsRecords = ptr(len(t.DNSRecords))
		}
		if t.TunnelID != "" {
			out.CnameTarget = ptr(cftunnel.RouteTarget(t.TunnelID))
		}
		switch {
		case !t.Enabled:
			out.State = api.ProxyTunnelStateStopped
		case t.State == "error":
		default:
			rep = h.tunnelLive(ctx, env, &out)
		}
	}
	h.tunnelHostnameStatus(env.ID, t, routes, rep, &out)
	return out
}

// tunnelLive reads the container state and output.
func (h *handlers) tunnelLive(ctx context.Context, env store.Environment, out *api.ProxyTunnel) cftunnel.Report {
	c, err := h.opts.Docker.Get(env.ID)
	if err != nil {
		out.State = api.ProxyTunnelStateUnreachable
		return cftunnel.Report{}
	}
	ictx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	eng := cftunnel.Engine{C: c}
	st, err := eng.Inspect(ictx)
	if err != nil {
		out.State = api.ProxyTunnelStateUnreachable
		return cftunnel.Report{}
	}
	if st.State == "missing" {
		out.State = api.ProxyTunnelStatePending
		return cftunnel.Report{}
	}
	out.Image, out.Restarts = nonEmpty(st.Image), ptr(st.RestartCount)
	var rep cftunnel.Report
	// The output of the current run (a restarting container: of the last
	// runs, so that the reason stays visible).
	since := st.StartedAt.Add(-time.Second)
	if st.State != "running" || st.RestartCount > 0 {
		since = time.Time{}
	}
	if logs, err := eng.Logs(ictx, st.ContainerID, since, 2000); err == nil {
		rep = cftunnel.ParseLogs(bytes.NewReader(logs))
	}
	if st.State == "running" && st.RestartCount > 0 && len(rep.Connections) == 0 {
		// A crash loop: the connections of earlier runs do not count.
		rep.Connections = nil
	}
	for _, c := range rep.Connections {
		ac := api.ProxyTunnelConnection{Index: c.Index, Location: c.Location, Ip: nonEmpty(c.IP), Protocol: nonEmpty(c.Protocol)}
		if !c.Since.IsZero() {
			ac.Since = ptr(c.Since)
		}
		out.Connections = append(out.Connections, ac)
	}
	if locs := rep.Locations(); len(locs) > 0 {
		out.Locations = &locs
	}
	out.ConfigKnown = rep.HasConfig
	if rep.LastError != "" {
		out.LastError = ptr(truncate(rep.LastError, 500))
	}
	switch {
	case st.State == "running" && len(rep.Connections) > 0:
		out.State = api.ProxyTunnelStateConnected
	case st.RestartCount > 0 && rep.LastError != "":
		// cloudflared exits and Docker restarts it: it will not connect by itself.
		out.State = api.ProxyTunnelStateError
		if out.Message == nil {
			out.Message = out.LastError
		}
	case st.State == "running" || st.State == "restarting" && rep.LastError == "":
		out.State = api.ProxyTunnelStateConnecting
	default:
		out.State = api.ProxyTunnelStateError
		if out.Message == nil {
			out.Message = out.LastError
		}
	}
	if rep.TunnelID != "" && out.TunnelId == nil {
		out.TunnelId = ptr(rep.TunnelID)
		out.CnameTarget = ptr(cftunnel.RouteTarget(rep.TunnelID))
	}
	return rep
}

// tunnelHostnameStatus lists the hostnames of the host's routes and how
// they reach the proxy through the tunnel.
func (h *handlers) tunnelHostnameStatus(envID string, t *store.ProxyTunnel, routes []store.ProxyRoute, rep cftunnel.Report,
	out *api.ProxyTunnel) {
	var problems map[string]string
	var synced []string
	if t != nil && t.Mode == cftunnel.ModeAPI {
		rt := h.proxy.tunnelRT(envID)
		h.proxy.mu.Lock()
		problems, synced = rt.problems, rt.synced
		h.proxy.mu.Unlock()
	}
	origin := cftunnel.OriginService()
	seen := map[string]bool{}
	for _, r := range routes {
		if r.EnvironmentID != envID || !r.Enabled || seen[r.Hostname+"|"+r.Kind] {
			continue
		}
		seen[r.Hostname+"|"+r.Kind] = true
		hn := api.ProxyTunnelHostname{Hostname: r.Hostname, RouteId: ptr(r.ID), Project: nonEmpty(r.TargetProject)}
		switch {
		case r.Kind == proxy.KindTCP:
			hn.Status = "tcp"
		case t == nil:
			hn.Status = "missing"
		case rep.HasConfig:
			if in := rep.Routed(r.Hostname); in == nil {
				hn.Status = "missing"
			} else {
				hn.Service = ptr(in.Service)
				hn.Status = "routed"
				if strings.TrimSuffix(in.Service, "/") != origin {
					hn.Status = "elsewhere"
				}
			}
		case synced != nil:
			hn.Status = "missing"
			if slices.Contains(synced, r.Hostname) {
				hn.Status, hn.Service = "routed", ptr(origin)
			}
		default:
			hn.Status = "unknown"
		}
		if p := problems[r.Hostname]; p != "" {
			hn.Problem = ptr(p)
		}
		out.Hostnames = append(out.Hostnames, hn)
	}
	for _, in := range rep.Ingress {
		covers := slices.ContainsFunc(routes, func(r store.ProxyRoute) bool {
			return r.EnvironmentID == envID && r.Enabled && cftunnel.Covers(in.Hostname, r.Hostname)
		})
		if !covers {
			out.Hostnames = append(out.Hostnames, api.ProxyTunnelHostname{Hostname: in.Hostname, Status: "extra", Service: ptr(in.Service)})
		}
	}
	sort.SliceStable(out.Hostnames, func(i, j int) bool { return out.Hostnames[i].Hostname < out.Hostnames[j].Hostname })
}

func (h *handlers) tunnelResponse(ctx context.Context, env store.Environment) (api.ProxyTunnel, error) {
	var t *store.ProxyTunnel
	if x, err := h.opts.Store.GetProxyTunnel(ctx, env.ID); err == nil {
		t = &x
	} else if !isStoreNotFound(err) {
		return api.ProxyTunnel{}, err
	}
	var ph *store.ProxyHost
	if x, err := h.opts.Store.GetProxyHost(ctx, env.ID); err == nil {
		ph = &x
	}
	routes, err := h.opts.Store.ListProxyRoutes(ctx, env.ID)
	if err != nil {
		return api.ProxyTunnel{}, err
	}
	return h.tunnelStatus(ctx, env, t, routes, ph), nil
}

// removeStrayTunnel removes the cloudflared container and the shared network
// of a host without tunnel record (e.g. removed while the agent was away).
func (h *handlers) removeStrayTunnel(ctx context.Context, envID string) {
	c, err := h.opts.Docker.Get(envID)
	if err != nil {
		return
	}
	eng := cftunnel.Engine{C: c}
	_ = eng.Remove(ctx)
	_ = eng.RemoveNetwork(ctx)
}

// kickTunnel applies proxy and tunnel of a host in the background.
func (h *handlers) kickTunnel(envID string) { h.kickProxy(envID) }

func (h *handlers) ListProxyTunnels(ctx context.Context, _ api.ListProxyTunnelsRequestObject) (api.ListProxyTunnelsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.proxyEnvironments(ctx, p, auth.PermProxyRead)
	if err != nil {
		return nil, err
	}
	tunnels, err := h.opts.Store.ListProxyTunnels(ctx)
	if err != nil {
		return nil, err
	}
	hosts, err := h.opts.Store.ListProxyHosts(ctx)
	if err != nil {
		return nil, err
	}
	routes, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make(api.ListProxyTunnels200JSONResponse, len(envs))
	var wg sync.WaitGroup
	for i, e := range envs {
		var t *store.ProxyTunnel
		if j := slices.IndexFunc(tunnels, func(x store.ProxyTunnel) bool { return x.EnvironmentID == e.ID }); j >= 0 {
			t = &tunnels[j]
		}
		var ph *store.ProxyHost
		if j := slices.IndexFunc(hosts, func(x store.ProxyHost) bool { return x.EnvironmentID == e.ID }); j >= 0 {
			ph = &hosts[j]
		}
		wg.Go(func() { out[i] = h.tunnelStatus(ctx, e, t, routes, ph) })
	}
	wg.Wait()
	return out, nil
}

func (h *handlers) GetProxyTunnel(ctx context.Context, req api.GetProxyTunnelRequestObject) (api.GetProxyTunnelResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	out, err := h.tunnelResponse(ctx, env)
	if err != nil {
		return nil, err
	}
	return api.GetProxyTunnel200JSONResponse(out), nil
}

func (h *handlers) ConfigureProxyTunnel(ctx context.Context, req api.ConfigureProxyTunnelRequestObject) (api.ConfigureProxyTunnelResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	if h.opts.Secrets == nil {
		return nil, errStatus(http.StatusServiceUnavailable, "no_secret_key", "Kein Schlüssel für Secrets konfiguriert")
	}
	b := req.Body
	t := store.ProxyTunnel{EnvironmentID: env.ID, Enabled: true, Mode: string(b.Mode), CreatedBy: actorName(ctx)}
	cur, err := h.opts.Store.GetProxyTunnel(ctx, env.ID)
	existing := err == nil
	if err != nil && !isStoreNotFound(err) {
		return nil, err
	}
	if existing {
		t.CreatedBy = cur.CreatedBy
	}
	if b.Enabled != nil {
		t.Enabled = *b.Enabled
	}
	details := map[string]any{"mode": t.Mode, "enabled": t.Enabled}
	switch t.Mode {
	case cftunnel.ModeToken:
		raw := strings.TrimSpace(deref(b.Token))
		switch {
		case raw != "":
			tok, err := cftunnel.ParseToken(raw)
			if err != nil {
				return nil, badRequest(err.Error())
			}
			t.Token, t.TunnelID, t.AccountID = h.sealTunnelSecret(env.ID, "token", tok.Raw), tok.TunnelID, tok.AccountTag
			details["tokenChanged"] = true
		case existing && cur.Mode == cftunnel.ModeToken && len(cur.Token) > 0:
			t.Token, t.TunnelID, t.AccountID = cur.Token, cur.TunnelID, cur.AccountID
		default:
			return nil, badRequest("Trage das Tunnel-Token aus dem Cloudflare-Dashboard ein")
		}
		details["tunnelId"] = t.TunnelID
		if existing && cur.Mode == cftunnel.ModeAPI && len(cur.DNSRecords) > 0 {
			// Switching away from API mode keeps the records CON10ER created;
			// they still point to the old tunnel.
			details["leftDnsRecords"] = len(cur.DNSRecords)
		}
	case cftunnel.ModeAPI:
		apiToken := strings.TrimSpace(deref(b.ApiToken))
		switch {
		case apiToken != "":
			if strings.ContainsAny(apiToken, " \t\r\n") || len(apiToken) < 20 || len(apiToken) > 200 {
				return nil, badRequest("Das API-Token sieht nicht wie ein Cloudflare-API-Token aus")
			}
			t.APIToken = h.sealTunnelSecret(env.ID, "api", apiToken)
			details["apiTokenChanged"] = true
		case existing && len(cur.APIToken) > 0:
			t.APIToken = cur.APIToken
		default:
			return nil, badRequest("Trage ein Cloudflare-API-Token ein (Berechtigungen: Cloudflare Tunnel bearbeiten, DNS bearbeiten)")
		}
		t.AccountID = strings.TrimSpace(deref(b.AccountId))
		if t.AccountID != "" && !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(t.AccountID) {
			return nil, badRequest("Die Konto-ID von Cloudflare hat 32 Zeichen (0-9, a-f)")
		}
		t.TunnelName = strings.TrimSpace(deref(b.TunnelName))
		if t.TunnelName == "" {
			t.TunnelName = defaultTunnelName(env)
		}
		if !tunnelNameRE.MatchString(t.TunnelName) {
			return nil, badRequest("Der Tunnelname darf Buchstaben, Ziffern, Punkt, Binde- und Unterstrich enthalten (bis 63 Zeichen)")
		}
		if existing && cur.Mode == cftunnel.ModeAPI {
			// The records CON10ER created stay tracked (a new tunnel takes
			// them over, removed hostnames lose them).
			t.DNSRecords = cur.DNSRecords
		}
		if existing && cur.Mode == cftunnel.ModeAPI && (t.AccountID == "" || t.AccountID == cur.AccountID) && t.TunnelName == cur.TunnelName {
			// Same tunnel: keep what was created.
			t.AccountID, t.TunnelID, t.Token = cur.AccountID, cur.TunnelID, cur.Token
		}
		details["tunnelName"] = t.TunnelName
		if t.AccountID != "" {
			details["accountId"] = t.AccountID
		}
	default:
		return nil, badRequest("mode: token oder api")
	}
	if err := h.opts.Store.PutProxyTunnel(ctx, t); err != nil {
		return nil, err
	}
	// The proxy forwards: a host without proxy gets one (80/443).
	if _, err := h.opts.Store.GetProxyHost(ctx, env.ID); isStoreNotFound(err) {
		if err := h.opts.Store.PutProxyHost(ctx, store.ProxyHost{EnvironmentID: env.ID, Enabled: true, HTTPPort: 80, HTTPSPort: 443}); err != nil {
			return nil, err
		}
		details["proxyCreated"] = true
	}
	h.resetTunnelSync(env.ID)
	h.audit(ctx, auditEntry{Action: "proxy.tunnel.configure", ResourceType: "proxy-tunnel", ResourceID: env.ID, ResourceName: env.Name,
		EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: details})
	h.kickTunnel(env.ID)
	out, err := h.tunnelResponse(ctx, env)
	if err != nil {
		return nil, err
	}
	out.State = api.ProxyTunnelStatePending
	return api.ConfigureProxyTunnel200JSONResponse(out), nil
}

func (h *handlers) resetTunnelSync(envID string) {
	rt := h.proxy.tunnelRT(envID)
	h.proxy.mu.Lock()
	rt.syncHash = ""
	h.proxy.mu.Unlock()
}

func (h *handlers) SetProxyTunnelEnabled(ctx context.Context, req api.SetProxyTunnelEnabledRequestObject) (api.SetProxyTunnelEnabledResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	t, err := h.opts.Store.GetProxyTunnel(ctx, env.ID)
	if isStoreNotFound(err) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Auf diesem Host ist kein Tunnel eingerichtet")
	}
	if err != nil {
		return nil, err
	}
	t.Enabled = req.Body.Enabled
	if err := h.opts.Store.PutProxyTunnel(ctx, t); err != nil {
		return nil, err
	}
	h.resetTunnelSync(env.ID)
	h.audit(ctx, auditEntry{Action: "proxy.tunnel.enable", ResourceType: "proxy-tunnel", ResourceID: env.ID, ResourceName: env.Name,
		EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: map[string]any{"enabled": t.Enabled}})
	h.kickTunnel(env.ID)
	out, err := h.tunnelResponse(ctx, env)
	if err != nil {
		return nil, err
	}
	if t.Enabled {
		out.State = api.ProxyTunnelStatePending
	}
	return api.SetProxyTunnelEnabled200JSONResponse(out), nil
}

func (h *handlers) RemoveProxyTunnel(ctx context.Context, req api.RemoveProxyTunnelRequestObject) (api.RemoveProxyTunnelResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	t, err := h.opts.Store.GetProxyTunnel(ctx, env.ID)
	if isStoreNotFound(err) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Auf diesem Host ist kein Tunnel eingerichtet")
	}
	if err != nil {
		return nil, err
	}
	l := h.proxy.lock("tunnel:" + env.ID)
	l.Lock()
	defer l.Unlock()
	cleanup := deref(req.Params.Cleanup)
	entry := auditEntry{Action: "proxy.tunnel.remove", ResourceType: "proxy-tunnel", ResourceID: env.ID, ResourceName: env.Name,
		EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: map[string]any{"mode": t.Mode, "cleanup": cleanup}}
	if c, err := h.opts.Docker.Get(env.ID); err == nil {
		if err := (cftunnel.Engine{C: c}).Remove(ctx); err != nil {
			if !strings.Contains(err.Error(), "agent is not connected") {
				entry.Outcome, entry.Details["error"] = outcomeFailure, tunnelDockerMessage(err)
				h.audit(ctx, entry)
				return nil, dockerError(err)
			}
			// The proxy loop removes the container once the agent is back.
			entry.Details["removeWhenConnected"] = true
		}
	}
	if cleanup && t.Mode == cftunnel.ModeAPI {
		apiToken, err := h.tunnelSecret(t, t.APIToken, "api")
		if err != nil {
			return nil, errStatus(http.StatusConflict, "tunnel_cleanup", err.Error())
		}
		records := make([]cftunnel.DNSRecord, 0, len(t.DNSRecords))
		for _, r := range t.DNSRecords {
			records = append(records, cftunnel.DNSRecord(r))
		}
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		left, err := h.cloudflareAPI(apiToken).Cleanup(cctx, t.AccountID, t.TunnelID, records, true)
		entry.Details["dnsRecordsRemoved"] = len(records) - len(left)
		if err != nil {
			entry.Outcome, entry.Details["error"] = outcomeFailure, err.Error()
			h.audit(ctx, entry)
			return nil, errStatus(http.StatusBadGateway, "cloudflare", "Aufräumen bei Cloudflare fehlgeschlagen: "+err.Error())
		}
	}
	if err := h.opts.Store.DeleteProxyTunnel(ctx, env.ID); err != nil && !isStoreNotFound(err) {
		return nil, err
	}
	h.proxy.mu.Lock()
	delete(h.proxy.tunnels, env.ID)
	h.proxy.mu.Unlock()
	h.audit(ctx, entry)
	// The proxy leaves the tunnel network and drops the tunnel entry point;
	// then the network goes.
	h.kickProxy(env.ID)
	return api.RemoveProxyTunnel204Response{}, nil
}
