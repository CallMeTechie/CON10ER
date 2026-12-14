package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/proxy"
	"github.com/callmetechie/con10er/internal/store"
)

// The built-in proxy (M25) and its certificates (M27): REST handlers. The
// background work (applying, reading certificates) is in proxy_runtime.go.

var errRouteNotFound = errStatus(http.StatusNotFound, "not_found", "Route nicht gefunden")

// proxyEnvironments returns the hosts that can run the proxy and that the
// caller may see with perm.
func (h *handlers) proxyEnvironments(ctx context.Context, p *principal, perm string) ([]store.Environment, error) {
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	out := envs[:0]
	for _, e := range envs {
		if proxyCapable(e) && p.Grants.HasEnv(perm, e.ID) {
			out = append(out, e)
		}
	}
	return out, nil
}

// proxyEnv returns a host that can run the proxy, checking perm.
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
	if !proxyCapable(env) {
		return env, errStatus(http.StatusConflict, "unsupported", "Den eingebauten Proxy gibt es für Docker, Podman und Swarm; in Kubernetes übernimmt das ein Ingress")
	}
	return env, nil
}

func proxyChallenge(resolver string) *string {
	switch {
	case resolver == proxy.ResolverHTTP:
		return ptr(proxy.ChallengeHTTP01)
	case strings.HasPrefix(resolver, "le-dns-"):
		return ptr(proxy.ChallengeDNS01)
	}
	return nil
}

// certStatus computes the state of a stored certificate.
func certStatus(c store.ProxyCertificate, now time.Time) string {
	switch {
	case c.NotAfter == nil && c.LastError != "":
		return "failed"
	case c.NotAfter == nil:
		return "pending"
	case !c.NotAfter.After(now):
		return "failed"
	case c.NotAfter.Sub(now) < proxyExpiringThreshold:
		return "expiring"
	}
	return "valid"
}

// routeCertificate finds the certificate that serves a route.
func routeCertificate(r store.ProxyRoute, certs []store.ProxyCertificate, now time.Time) api.ProxyRouteCertificate {
	if r.TLSMode == proxy.TLSNone {
		return api.ProxyRouteCertificate{Status: "none"}
	}
	name := r.Hostname
	if r.CertDomain != "" {
		name = r.CertDomain
	}
	var best *store.ProxyCertificate
	for i, c := range certs {
		if c.EnvironmentID != r.EnvironmentID {
			continue
		}
		if c.Name == name {
			best = &certs[i]
			break
		}
		covers := proxy.CertCovers(c.Name, r.Hostname) || slices.ContainsFunc(c.SANs, func(s string) bool { return proxy.CertCovers(s, r.Hostname) })
		if covers && c.NotAfter != nil && (best == nil || best.NotAfter == nil || c.NotAfter.After(*best.NotAfter)) {
			best = &certs[i]
		}
	}
	if best == nil {
		return api.ProxyRouteCertificate{Status: "pending", Name: ptr(name)}
	}
	out := api.ProxyRouteCertificate{Status: api.ProxyRouteCertificateStatus(certStatus(*best, now)), Name: ptr(best.Name),
		NotAfter: best.NotAfter}
	if ch := proxyChallenge(best.Resolver); ch != nil {
		out.Challenge = (*api.ProxyRouteCertificateChallenge)(ch)
	}
	if best.LastError != "" {
		out.Error = ptr(best.LastError)
	}
	return out
}

func (h *handlers) toAPIRoute(r store.ProxyRoute, envName string, certs []store.ProxyCertificate, settings proxySettings,
	providers []proxy.DNSProvider, tunnels map[string]bool) api.ProxyRoute {
	pr := h.toProxyRoute(r)
	users := []string{}
	for _, l := range pr.BasicAuth {
		u, _, _ := strings.Cut(l, ":")
		users = append(users, u)
	}
	out := api.ProxyRoute{Id: r.ID, EnvironmentId: r.EnvironmentID, EnvironmentName: envName, Kind: api.ProxyRouteKind(r.Kind),
		Hostname: r.Hostname, PathPrefix: r.PathPrefix, Tls: api.ProxyRouteTls(r.TLSMode), Enabled: r.Enabled,
		IpAllow: pr.Options.IPAllow, BasicAuthUsers: users, Source: r.Source, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		Target:        api.ProxyRouteTarget{Kind: api.ProxyRouteTargetKind(r.TargetKind)},
		RedirectHttps: pr.Options.RedirectHTTPS, Hsts: pr.Options.HSTS, SecurityHeaders: pr.Options.SecurityHeaders,
		MaxUploadMb: pr.Options.MaxUploadMB, Certificate: routeCertificate(r, certs, time.Now())}
	if out.IpAllow == nil {
		out.IpAllow = []string{}
	}
	if tunnels[r.EnvironmentID] && proxy.EdgeTLS(pr, settings.ACME, providers) {
		// Behind the tunnel the proxy asks for no certificate (HTTP-01 cannot
		// pass it); visitors get Cloudflare's.
		out.Certificate = api.ProxyRouteCertificate{Status: api.ProxyRouteCertificateStatusEdge}
	}
	if r.Kind == proxy.KindTCP {
		out.EntryPort = ptr(r.EntryPort)
	}
	if r.TargetKind == proxy.TargetService {
		out.Target.Project, out.Target.Service, out.Target.Port = ptr(r.TargetProject), ptr(r.TargetService), ptr(r.TargetPort)
	}
	if r.CertDomain != "" {
		out.CertDomain = ptr(r.CertDomain)
	}
	if pr.Options.BackendHTTPS {
		out.BackendHttps = ptr(true)
	}
	if r.Note != "" {
		out.Note = ptr(r.Note)
	}
	if r.CreatedBy != "" {
		out.CreatedBy = ptr(r.CreatedBy)
	}
	problems, reachable := h.proxy.snapshot(r.EnvironmentID)
	if p := problems[r.ID]; p != "" {
		out.Problem = ptr(p)
	} else if _, p := proxy.ResolverFor(pr, settings.ACME, providers); p != "" {
		out.Problem = ptr(p)
	}
	if v, ok := reachable[r.ID]; ok {
		out.Reachable = ptr(v)
	}
	return out
}

// proxyHostStatus describes the proxy of one host.
func (h *handlers) proxyHostStatus(ctx context.Context, env store.Environment, host *store.ProxyHost, routes []store.ProxyRoute,
	certs []store.ProxyCertificate, serverTLS bool) api.ProxyHost {
	out := api.ProxyHost{EnvironmentId: env.ID, EnvironmentName: env.Name, Runtime: env.Runtime, State: api.ProxyHostStateOff,
		HttpPort: 80, HttpsPort: 443, TcpPorts: []int{}, Swarm: proxySwarm(env)}
	if out.Runtime == "" {
		out.Runtime = "docker"
	}
	for _, r := range routes {
		if r.EnvironmentID != env.ID || !r.Enabled {
			continue
		}
		if r.Kind == proxy.KindTCP {
			out.RoutesTcp++
			if !slices.Contains(out.TcpPorts, r.EntryPort) {
				out.TcpPorts = append(out.TcpPorts, r.EntryPort)
			}
		} else {
			out.RoutesHttp++
		}
		if r.TargetKind == proxy.TargetUI && !out.ServesUi {
			out.ServesUi, out.UiHostname = true, ptr(r.Hostname)
		}
	}
	slices.Sort(out.TcpPorts)
	now := time.Now()
	var wild []string
	for _, c := range certs {
		if c.EnvironmentID != env.ID {
			continue
		}
		out.Certificates.Total++
		switch certStatus(c, now) {
		case "valid":
			out.Certificates.Valid++
		case "expiring":
			out.Certificates.Expiring++
		case "failed":
			out.Certificates.Failed++
		default:
			out.Certificates.Pending++
		}
		if strings.HasPrefix(c.Name, "*.") {
			wild = append(wild, c.Name)
		}
	}
	if len(wild) > 0 {
		out.Certificates.Wildcards = &wild
	}
	if out.ServesUi && serverTLS && env.Kind == store.EnvironmentLocal {
		out.ServerTlsActive = ptr(true)
	}
	if host == nil {
		return out
	}
	out.Configured, out.Enabled, out.HttpPort, out.HttpsPort = true, host.Enabled, host.HTTPPort, host.HTTPSPort
	out.State, out.AppliedAt = api.ProxyHostState(host.State), host.AppliedAt
	if host.Message != "" {
		out.Message = ptr(host.Message)
	}
	if !host.Enabled {
		out.State = api.ProxyHostStateStopped
		return out
	}
	c, err := h.opts.Docker.Get(env.ID)
	if err != nil {
		out.State = api.ProxyHostStateUnreachable
		return out
	}
	ictx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	eng := proxy.Engine{C: c}
	st, err := eng.Inspect(ictx, proxySwarm(env))
	if err != nil {
		out.State = api.ProxyHostStateUnreachable
		return out
	}
	if st.Image != "" {
		out.Image = ptr(st.Image)
		if v := proxyVersionOf(st.Image); v != "" {
			out.ProxyVersion = ptr(v)
		}
	}
	if st.Version != "" {
		out.Version = ptr(st.Version)
	}
	if host.State == "running" && st.State != "running" {
		out.State = api.ProxyHostStateStopped
		if st.State == "missing" {
			out.State = api.ProxyHostStatePending
		}
	}
	if st.State == "running" && st.ContainerID != "" {
		if logs, err := eng.Logs(ictx, st.ContainerID, time.Now().Add(-time.Minute), 0); err == nil {
			entries, _, _ := proxy.ParseLogs(bytes.NewReader(logs))
			n := 0
			cut := time.Now().Add(-time.Minute)
			for _, e := range entries {
				if e.Time.After(cut) {
					n++
				}
			}
			out.RequestsPerMinute = ptr(n)
		}
	}
	return out
}

// proxyVersionOf returns the version of a Traefik image reference.
func proxyVersionOf(image string) string {
	ref, _, _ := strings.Cut(image, "@")
	i := strings.LastIndexByte(ref, ':')
	if i < 0 || strings.Contains(ref[i:], "/") {
		return ""
	}
	return strings.TrimPrefix(ref[i+1:], "v")
}

func (h *handlers) ListProxyHosts(ctx context.Context, _ api.ListProxyHostsRequestObject) (api.ListProxyHostsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.proxyEnvironments(ctx, p, auth.PermProxyRead)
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
	certs, err := h.opts.Store.ListProxyCertificates(ctx, "")
	if err != nil {
		return nil, err
	}
	serverTLS := h.serverTLSActive(ctx)
	out := make(api.ListProxyHosts200JSONResponse, len(envs))
	var wg sync.WaitGroup
	for i, e := range envs {
		var host *store.ProxyHost
		if j := slices.IndexFunc(hosts, func(x store.ProxyHost) bool { return x.EnvironmentID == e.ID }); j >= 0 {
			host = &hosts[j]
		}
		wg.Go(func() {
			out[i] = h.proxyHostStatus(ctx, e, host, routes, certs, serverTLS)
			out[i].Addresses = h.proxyHostAddresses(ctx, e)
		})
	}
	wg.Wait()
	return out, nil
}

func (h *handlers) ConfigureProxy(ctx context.Context, req api.ConfigureProxyRequestObject) (api.ConfigureProxyResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	host := store.ProxyHost{EnvironmentID: env.ID, Enabled: b.Enabled, HTTPPort: 80, HTTPSPort: 443}
	if cur, err := h.opts.Store.GetProxyHost(ctx, env.ID); err == nil {
		host.HTTPPort, host.HTTPSPort = cur.HTTPPort, cur.HTTPSPort
	}
	if b.HttpPort != nil {
		host.HTTPPort = *b.HttpPort
	}
	if b.HttpsPort != nil {
		host.HTTPSPort = *b.HttpsPort
	}
	if host.HTTPPort < 1 || host.HTTPPort > 65535 || host.HTTPSPort < 1 || host.HTTPSPort > 65535 || host.HTTPPort == host.HTTPSPort {
		return nil, badRequest("HTTP- und HTTPS-Port müssen verschiedene Ports zwischen 1 und 65535 sein")
	}
	routes, err := h.opts.Store.ListProxyRoutes(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range routes {
		if r.Kind == proxy.KindTCP && (r.EntryPort == host.HTTPPort || r.EntryPort == host.HTTPSPort) {
			return nil, badRequest("Der Port wird schon von der TCP-Route " + r.Hostname + " benutzt")
		}
	}
	if err := h.opts.Store.PutProxyHost(ctx, host); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "proxy.configure", ResourceType: "proxy", ResourceID: env.ID, ResourceName: env.Name,
		EnvironmentID: env.ID, Outcome: outcomeSuccess,
		Details: map[string]any{"enabled": host.Enabled, "httpPort": host.HTTPPort, "httpsPort": host.HTTPSPort}})
	h.kickProxy(env.ID)
	stored, err := h.opts.Store.GetProxyHost(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	certs, _ := h.opts.Store.ListProxyCertificates(ctx, env.ID)
	st := h.proxyHostStatus(ctx, env, &stored, routes, certs, h.serverTLSActive(ctx))
	st.State = api.ProxyHostStatePending
	return api.ConfigureProxy200JSONResponse(st), nil
}

func (h *handlers) RemoveProxy(ctx context.Context, req api.RemoveProxyRequestObject) (api.RemoveProxyResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	l := h.proxy.lock(env.ID)
	l.Lock()
	defer l.Unlock()
	removeData := deref(req.Params.RemoveData)
	entry := auditEntry{Action: "proxy.remove", ResourceType: "proxy", ResourceID: env.ID, ResourceName: env.Name, EnvironmentID: env.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"removeData": removeData}}
	if c, err := h.opts.Docker.Get(env.ID); err == nil {
		if err := (proxy.Engine{C: c}).Remove(ctx, proxySwarm(env), removeData); err != nil {
			entry.Outcome, entry.Details["error"] = outcomeFailure, cleanDockerMessage(err)
			h.audit(ctx, entry)
			return nil, dockerError(err)
		}
	} else if removeData {
		return nil, errStatus(http.StatusServiceUnavailable, "environment_unavailable", "Umgebung ist nicht verbunden")
	}
	if err := h.opts.Store.DeleteProxyHost(ctx, env.ID); err != nil && !isStoreNotFound(err) {
		return nil, err
	}
	h.audit(ctx, entry)
	return api.RemoveProxy204Response{}, nil
}

func (h *handlers) ReloadProxies(ctx context.Context, req api.ReloadProxiesRequestObject) (api.ReloadProxiesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	hosts, err := h.opts.Store.ListProxyHosts(ctx)
	if err != nil {
		return nil, err
	}
	only := ""
	if req.Body != nil && req.Body.EnvironmentId != nil {
		only = *req.Body.EnvironmentId
		if _, err := h.proxyEnv(ctx, auth.PermProxyManage, only); err != nil {
			return nil, err
		}
	}
	n := 0
	var ids []string
	for _, ph := range hosts {
		if only != "" && ph.EnvironmentID != only || !p.Grants.HasEnv(auth.PermProxyManage, ph.EnvironmentID) || !ph.Enabled {
			continue
		}
		// Forget the hash so that the configuration is written again.
		_ = h.opts.Store.SetProxyHostState(ctx, ph.EnvironmentID, "pending", "", "")
		h.kickProxy(ph.EnvironmentID)
		ids = append(ids, ph.EnvironmentID)
		n++
	}
	if n == 0 && only == "" && !p.Grants.HasAnyEnv(auth.PermProxyManage) {
		return nil, errForbidden
	}
	h.audit(ctx, auditEntry{Action: "proxy.reload", ResourceType: "proxy", Outcome: outcomeSuccess,
		Details: map[string]any{"environments": ids}})
	return api.ReloadProxies202JSONResponse{Hosts: n}, nil
}

func (h *handlers) GetProxyAccessLog(ctx context.Context, req api.GetProxyAccessLogRequestObject) (api.GetProxyAccessLogResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	limit := 50
	if req.Params.Limit != nil {
		limit = min(max(*req.Params.Limit, 1), 500)
	}
	settings, err := h.loadProxySettings(ctx)
	if err != nil {
		return nil, err
	}
	out := api.GetProxyAccessLog200JSONResponse{Entries: []api.ProxyAccessEntry{}}
	eng, id, err := h.proxyContainer(ctx, env)
	if err != nil {
		return out, nil
	}
	since := time.Now().AddDate(0, 0, -settings.Defaults.AccessLogDays)
	logs, err := eng.Logs(ctx, id, since, limit*4+500)
	if err != nil {
		return nil, dockerError(err)
	}
	entries, _, _ := proxy.ParseLogs(bytes.NewReader(logs))
	routes, _ := h.opts.Store.ListProxyRoutes(ctx, env.ID)
	byID := map[string]store.ProxyRoute{}
	for _, r := range routes {
		byID[r.ID] = r
	}
	project := deref(req.Params.Project)
	cut := time.Now().Add(-time.Minute)
	rpm := 0
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Time.After(cut) {
			rpm++
		}
		r, ok := byID[e.RouteID]
		if project != "" && (!ok || r.TargetProject != project) {
			continue
		}
		if len(out.Entries) >= limit {
			continue
		}
		a := api.ProxyAccessEntry{Time: e.Time, Status: e.Status, Host: e.Host, Method: e.Method, Path: e.Path,
			DurationMs: int(e.DurationMS), Scheme: nonEmpty(e.Scheme), RouteId: nonEmpty(e.RouteID), ClientIp: nonEmpty(e.ClientIP)}
		if ok {
			a.Project = nonEmpty(r.TargetProject)
			if r.TargetKind == proxy.TargetUI {
				a.Target = ptr("CON10ER")
			} else {
				a.Target = ptr(r.TargetService + ":" + itoa(r.TargetPort))
			}
		}
		switch {
		case e.Status >= 300 && e.Status < 400 && e.Upstream == "" && e.Scheme == "http":
			a.Note, a.Target = ptr("redirect"), nil
		case e.Status == http.StatusForbidden && e.Upstream == "" && ok && strings.Contains(r.Options, "ipAllow"):
			a.Note = ptr("ip_denied")
		case e.Status == http.StatusUnauthorized && e.Upstream == "":
			a.Note = ptr("auth")
		}
		out.Entries = append(out.Entries, a)
	}
	out.RequestsPerMinute = ptr(rpm)
	return out, nil
}

func itoa(n int) string { return strconv.Itoa(n) }

func (h *handlers) proxySettingsResponse(ctx context.Context, s proxySettings) (api.ProxySettings, error) {
	out := api.ProxySettings{Defaults: api.ProxyDefaults{RedirectHttps: s.Defaults.RedirectHTTPS, Hsts: s.Defaults.HSTS,
		SecurityHeaders: s.Defaults.SecurityHeaders, MaxUploadMb: s.Defaults.MaxUploadMB, AccessLogDays: s.Defaults.AccessLogDays},
		Acme: api.ProxyAcmeSettings{Email: s.ACME.Email, DefaultChallenge: api.ProxyAcmeSettingsDefaultChallenge(s.ACME.DefaultChallenge),
			Staging: s.ACME.Staging}, Account: "none", RenewDays: proxyRenewDays}
	if h.opts.Proxy.ACMEDirectory != "" {
		out.DirectoryUrl = ptr(h.opts.Proxy.ACMEDirectory)
	}
	if v, ok, _ := h.opts.Store.LookupSetting(ctx, settingACMERegistered); ok {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			out.Account, out.AccountRegisteredAt = "registered", &t
		}
	}
	certs, err := h.opts.Store.ListProxyCertificates(ctx, "")
	if err != nil {
		return out, err
	}
	for _, c := range certs {
		if c.NotAfter == nil {
			continue
		}
		out.Certificates++
		next := c.NotAfter.AddDate(0, 0, -proxyRenewDays)
		if out.NextRenewal == nil || next.Before(*out.NextRenewal) {
			out.NextRenewal = &next
		}
	}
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
	if _, err := require(ctx, auth.PermProxyManage); err != nil {
		return nil, err
	}
	s, err := h.loadProxySettings(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	changes := map[string]any{}
	if d := b.Defaults; d != nil {
		if d.MaxUploadMb < 0 || d.MaxUploadMb > 1<<20 {
			return nil, badRequest("Max. Upload muss zwischen 0 (unbegrenzt) und 1048576 MB liegen")
		}
		if d.AccessLogDays < 1 || d.AccessLogDays > 365 {
			return nil, badRequest("Zugriffslogs: 1 bis 365 Tage")
		}
		s.Defaults = proxy.Defaults{RedirectHTTPS: d.RedirectHttps, HSTS: d.Hsts, SecurityHeaders: d.SecurityHeaders,
			MaxUploadMB: d.MaxUploadMb, AccessLogDays: d.AccessLogDays}
		changes["defaults"] = s.Defaults
	}
	if a := b.Acme; a != nil {
		email := strings.TrimSpace(a.Email)
		if email != "" {
			if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email {
				return nil, badRequest("Ungültige E-Mail-Adresse")
			}
		}
		ch := string(a.DefaultChallenge)
		if ch != proxy.ChallengeHTTP01 && ch != proxy.ChallengeDNS01 {
			return nil, badRequest("Standard-Challenge muss http01 oder dns01 sein")
		}
		s.ACME = proxy.ACME{Email: email, DefaultChallenge: ch, Staging: a.Staging}
		changes["acme"] = map[string]any{"email": email, "defaultChallenge": ch, "staging": a.Staging}
	}
	raw, _ := json.Marshal(s)
	if err := h.opts.Store.SetSetting(ctx, settingProxy, string(raw)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "proxy.settings.update", ResourceType: "proxy-settings", ResourceID: "proxy",
		Outcome: outcomeSuccess, Details: changes})
	h.kickProxies(ctx)
	out, err := h.proxySettingsResponse(ctx, s)
	if err != nil {
		return nil, err
	}
	return api.UpdateProxySettings200JSONResponse(out), nil
}

func (h *handlers) ListProxyRoutes(ctx context.Context, req api.ListProxyRoutesRequestObject) (api.ListProxyRoutesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.proxyEnvironments(ctx, p, auth.PermProxyRead)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, e := range envs {
		names[e.ID] = e.Name
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, deref(req.Params.EnvironmentId))
	if err != nil {
		return nil, err
	}
	certs, err := h.opts.Store.ListProxyCertificates(ctx, "")
	if err != nil {
		return nil, err
	}
	settings, err := h.loadProxySettings(ctx)
	if err != nil {
		return nil, err
	}
	providers, _ := h.dnsProviders(ctx)
	tunnels := h.tunnelsOn(ctx)
	out := api.ListProxyRoutes200JSONResponse{}
	project := deref(req.Params.Project)
	for _, r := range rows {
		name, ok := names[r.EnvironmentID]
		if !ok || project != "" && r.TargetProject != project {
			continue
		}
		out = append(out, h.toAPIRoute(r, name, certs, settings, providers, tunnels))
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

// routeFromInput validates the input and fills r (an existing route when
// updating). It returns the route as the proxy sees it.
func (h *handlers) routeFromInput(ctx context.Context, in api.ProxyRouteInput, env store.Environment, r *store.ProxyRoute) error {
	r.EnvironmentID = env.ID
	r.Kind = string(in.Kind)
	r.Hostname = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.Hostname), "."))
	r.PathPrefix = strings.TrimRight(strings.TrimSpace(deref(in.PathPrefix)), "/")
	r.EntryPort = deref(in.EntryPort)
	r.TargetKind = string(in.Target.Kind)
	r.TargetProject, r.TargetService, r.TargetPort = strings.TrimSpace(deref(in.Target.Project)), strings.TrimSpace(deref(in.Target.Service)), deref(in.Target.Port)
	r.TLSMode = proxy.TLSAuto
	if in.Tls != nil {
		r.TLSMode = string(*in.Tls)
	}
	r.CertDomain = strings.ToLower(strings.TrimSpace(deref(in.CertDomain)))
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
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
	opts := proxy.RouteOptions{RedirectHTTPS: in.RedirectHttps, HSTS: in.Hsts, SecurityHeaders: in.SecurityHeaders,
		MaxUploadMB: in.MaxUploadMb, BackendHTTPS: deref(in.BackendHttps)}
	for _, c := range deref(in.IpAllow) {
		if c = strings.TrimSpace(c); c != "" {
			opts.IPAllow = append(opts.IPAllow, c)
		}
	}
	raw, _ := json.Marshal(opts)
	r.Options = string(raw)
	pr := proxy.Route{ID: r.ID, Kind: r.Kind, Hostname: r.Hostname, PathPrefix: r.PathPrefix, EntryPort: r.EntryPort,
		TargetKind: r.TargetKind, Project: r.TargetProject, Service: r.TargetService, Port: r.TargetPort, TLS: r.TLSMode,
		CertDomain: r.CertDomain, Options: opts, Enabled: r.Enabled}
	if in.BasicAuth != nil {
		r.BasicAuth = nil
		var lines []string
		for _, u := range *in.BasicAuth {
			name := strings.TrimSpace(u.Username)
			pw := deref(u.Password)
			if name == "" || strings.ContainsAny(name, ": \t") || len(name) > 64 {
				return badRequest("Basic Auth: Benutzername ohne Doppelpunkt und Leerzeichen, höchstens 64 Zeichen")
			}
			if len(pw) < 8 || len(pw) > 72 {
				return badRequest("Basic Auth: Passwort mit 8 bis 72 Zeichen")
			}
			hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
			if err != nil {
				return err
			}
			lines = append(lines, name+":"+string(hash))
		}
		if len(lines) > 0 {
			if h.opts.Secrets == nil {
				return errStatus(http.StatusServiceUnavailable, "no_secret_key", "Kein Schlüssel für Secrets konfiguriert")
			}
			r.BasicAuth = h.opts.Secrets.Seal([]byte(strings.Join(lines, "\n")), "proxy-route:"+r.ID)
		}
		pr.BasicAuth = lines
	} else {
		pr.BasicAuth = h.toProxyRoute(*r).BasicAuth
	}
	if pr.Kind == proxy.KindTCP && len(pr.BasicAuth) > 0 {
		return badRequest("Basic Auth gibt es nur bei HTTP-Routen")
	}
	if err := pr.Validate(); err != nil {
		return badRequest(err.Error())
	}
	if r.TargetKind == proxy.TargetUI && env.Kind != store.EnvironmentLocal && h.opts.Proxy.UIUpstream == "" {
		return badRequest("Die CON10ER-Oberfläche kann nur der Proxy auf dem Host von CON10ER selbst ausliefern (oder CON10ER_PROXY_UI_UPSTREAM setzen)")
	}
	if r.Kind == proxy.KindTCP {
		host, err := h.opts.Store.GetProxyHost(ctx, env.ID)
		if err == nil && (r.EntryPort == host.HTTPPort || r.EntryPort == host.HTTPSPort) || err != nil && (r.EntryPort == 80 || r.EntryPort == 443) {
			return badRequest("Der Eingangsport ist schon der HTTP- oder HTTPS-Port des Proxys")
		}
		others, err := h.opts.Store.ListProxyRoutes(ctx, env.ID)
		if err != nil {
			return err
		}
		for _, o := range others {
			if o.ID == r.ID || o.Kind != proxy.KindTCP || o.EntryPort != r.EntryPort {
				continue
			}
			if o.TLSMode == proxy.TLSNone || r.TLSMode == proxy.TLSNone {
				return errStatus(http.StatusConflict, "conflict", "Ohne TLS kann ein TCP-Port nur eine Route haben (ohne TLS gibt es keinen Hostnamen zur Unterscheidung)")
			}
		}
	}
	return nil
}

func routeConflict(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return errStatus(http.StatusConflict, "conflict", "Für diesen Hostnamen (und Pfad oder Port) gibt es auf dem Host schon eine Route")
	}
	return err
}

func (h *handlers) routeResponse(ctx context.Context, r store.ProxyRoute, envName string) (api.ProxyRoute, error) {
	certs, err := h.opts.Store.ListProxyCertificates(ctx, r.EnvironmentID)
	if err != nil {
		return api.ProxyRoute{}, err
	}
	settings, err := h.loadProxySettings(ctx)
	if err != nil {
		return api.ProxyRoute{}, err
	}
	providers, _ := h.dnsProviders(ctx)
	return h.toAPIRoute(r, envName, certs, settings, providers, h.tunnelsOn(ctx)), nil
}

func routeAuditDetails(r store.ProxyRoute) map[string]any {
	return map[string]any{"kind": r.Kind, "hostname": r.Hostname, "pathPrefix": r.PathPrefix, "entryPort": r.EntryPort,
		"target": r.TargetKind, "project": r.TargetProject, "service": r.TargetService, "port": r.TargetPort, "tls": r.TLSMode,
		"certDomain": r.CertDomain, "options": json.RawMessage(r.Options), "basicAuth": len(r.BasicAuth) > 0, "enabled": r.Enabled}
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
	h.ensureProxyHost(ctx, env.ID)
	out, err := h.routeResponse(ctx, r, env.Name)
	if err != nil {
		return nil, err
	}
	return api.CreateProxyRoute201JSONResponse(out), nil
}

// ensureProxyHost applies the proxy of a host after a route change; a host
// without a proxy record gets one (enabled, ports 80 and 443).
func (h *handlers) ensureProxyHost(ctx context.Context, envID string) {
	if _, err := h.opts.Store.GetProxyHost(ctx, envID); isStoreNotFound(err) {
		if err := h.opts.Store.PutProxyHost(ctx, store.ProxyHost{EnvironmentID: envID, Enabled: true, HTTPPort: 80, HTTPSPort: 443}); err != nil {
			return
		}
	}
	h.kickProxy(envID)
	h.kickDNS() // authoritative zones answer for the route's host name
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
	out, err := h.routeResponse(ctx, r, env.Name)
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
	h.ensureProxyHost(ctx, env.ID)
	if oldEnv != env.ID {
		h.kickProxy(oldEnv)
	}
	out, err := h.routeResponse(ctx, r, env.Name)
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
	if _, err := h.opts.Store.GetProxyHost(ctx, env.ID); err == nil {
		h.kickProxy(env.ID)
	}
	h.kickDNS()
	return api.DeleteProxyRoute204Response{}, nil
}

func (h *handlers) ListProxyCertificates(ctx context.Context, _ api.ListProxyCertificatesRequestObject) (api.ListProxyCertificatesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.proxyEnvironments(ctx, p, auth.PermProxyRead)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, e := range envs {
		names[e.ID] = e.Name
	}
	rows, err := h.opts.Store.ListProxyCertificates(ctx, "")
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := api.ListProxyCertificates200JSONResponse{}
	for _, c := range rows {
		name, ok := names[c.EnvironmentID]
		if !ok {
			continue
		}
		a := api.ProxyCertificate{EnvironmentId: c.EnvironmentID, EnvironmentName: name, Name: c.Name, Sans: c.SANs,
			Status: api.ProxyCertificateStatus(certStatus(c, now)), NotBefore: c.NotBefore, NotAfter: c.NotAfter, ErrorAt: c.ErrorAt,
			Issuer: nonEmpty(c.Issuer), Error: nonEmpty(c.LastError)}
		if a.Sans == nil {
			a.Sans = []string{}
		}
		if ch := proxyChallenge(c.Resolver); ch != nil {
			a.Challenge = (*api.ProxyCertificateChallenge)(ch)
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (h *handlers) RenewProxyCertificate(ctx context.Context, req api.RenewProxyCertificateRequestObject) (api.RenewProxyCertificateResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	name := strings.ToLower(req.Name)
	l := h.proxy.lock(env.ID)
	l.Lock()
	defer l.Unlock()
	eng, id, err := h.proxyContainer(ctx, env)
	if err != nil {
		return nil, errStatus(http.StatusConflict, "proxy_not_running", "Der Proxy auf diesem Host läuft nicht")
	}
	providers, err := h.dnsProviders(ctx)
	if err != nil {
		return nil, err
	}
	resolvers := []string{proxy.ResolverHTTP}
	for _, p := range providers {
		resolvers = append(resolvers, p.Resolver())
	}
	removed := false
	for _, res := range resolvers {
		path := proxy.AcmeStorage(res)
		data, err := eng.ReadFile(ctx, id, path)
		if err != nil {
			continue
		}
		next, ok, err := proxy.RemoveCertificate(data, name)
		if err != nil || !ok {
			continue
		}
		if err := eng.WriteFiles(ctx, id, []proxy.File{{Path: strings.TrimPrefix(path, proxy.DataDir+"/"), Data: next, Mode: 0o600}}); err != nil {
			return nil, dockerError(err)
		}
		removed = true
	}
	entry := auditEntry{Action: "proxy.certificate.renew", ResourceType: "proxy-certificate", ResourceID: env.ID + "/" + name,
		ResourceName: name, EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: map[string]any{"removed": removed}}
	if err := eng.Restart(ctx, proxySwarm(env)); err != nil {
		entry.Outcome, entry.Details["error"] = outcomeFailure, cleanDockerMessage(err)
		h.audit(ctx, entry)
		return nil, dockerError(err)
	}
	_ = h.opts.Store.DeleteProxyCertificate(ctx, env.ID, name)
	h.audit(ctx, entry)
	return api.RenewProxyCertificate202Response{}, nil
}

func toAPIDNSProvider(p store.ACMEDNSProvider, vars []string) api.AcmeDnsProvider {
	if vars == nil {
		vars = []string{}
	}
	return api.AcmeDnsProvider{Id: p.ID, Zone: p.Zone, Provider: p.Provider, Variables: vars, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

func (h *handlers) dnsProviderVars(p store.ACMEDNSProvider) []string {
	if h.opts.Secrets == nil {
		return nil
	}
	plain, err := h.opts.Secrets.Open(p.Credentials, "acme-dns:"+p.ID)
	if err != nil {
		return nil
	}
	var m map[string]string
	_ = json.Unmarshal(plain, &m)
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (h *handlers) ListAcmeDNSProviders(ctx context.Context, _ api.ListAcmeDNSProvidersRequestObject) (api.ListAcmeDNSProvidersResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(auth.PermProxyRead) {
		return nil, errForbidden
	}
	rows, err := h.opts.Store.ListACMEDNSProviders(ctx)
	if err != nil {
		return nil, err
	}
	out := api.ListAcmeDNSProviders200JSONResponse{}
	for _, r := range rows {
		out = append(out, toAPIDNSProvider(r, h.dnsProviderVars(r)))
	}
	return out, nil
}

func (h *handlers) PutAcmeDNSProvider(ctx context.Context, req api.PutAcmeDNSProviderRequestObject) (api.PutAcmeDNSProviderResponseObject, error) {
	if _, err := require(ctx, auth.PermProxyManage); err != nil {
		return nil, err
	}
	if h.opts.Secrets == nil {
		return nil, errStatus(http.StatusServiceUnavailable, "no_secret_key", "Kein Schlüssel für Secrets konfiguriert")
	}
	b := req.Body
	zone := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(b.Zone), "."))
	creds := map[string]string{}
	for k, v := range b.Credentials {
		if v = strings.TrimSpace(v); v != "" {
			creds[strings.TrimSpace(k)] = v
		}
	}
	dp := proxy.DNSProvider{Zone: zone, Provider: string(b.Provider), Env: creds}
	if err := proxy.ValidateDNSProvider(dp); err != nil {
		return nil, badRequest(err.Error())
	}
	rows, err := h.opts.Store.ListACMEDNSProviders(ctx)
	if err != nil {
		return nil, err
	}
	rec := store.ACMEDNSProvider{ID: uuid.NewString(), Zone: zone, Provider: dp.Provider, CreatedBy: actorName(ctx)}
	if i := slices.IndexFunc(rows, func(r store.ACMEDNSProvider) bool { return r.Zone == zone }); i >= 0 {
		rec.ID = rows[i].ID
	}
	plain, _ := json.Marshal(creds)
	rec.Credentials = h.opts.Secrets.Seal(plain, "acme-dns:"+rec.ID)
	if err := h.opts.Store.PutACMEDNSProvider(ctx, rec); err != nil {
		return nil, err
	}
	vars := make([]string, 0, len(creds))
	for k := range creds {
		vars = append(vars, k)
	}
	sort.Strings(vars)
	h.audit(ctx, auditEntry{Action: "proxy.dns_provider.put", ResourceType: "acme-dns-provider", ResourceID: rec.ID, ResourceName: zone,
		Outcome: outcomeSuccess, Details: map[string]any{"provider": rec.Provider, "variables": vars}})
	h.kickProxies(ctx)
	rows, err = h.opts.Store.ListACMEDNSProviders(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.ID == rec.ID {
			return api.PutAcmeDNSProvider200JSONResponse(toAPIDNSProvider(r, vars)), nil
		}
	}
	return nil, errStatus(http.StatusInternalServerError, "internal", "DNS-Anbieter nicht gespeichert")
}

func (h *handlers) DeleteAcmeDNSProvider(ctx context.Context, req api.DeleteAcmeDNSProviderRequestObject) (api.DeleteAcmeDNSProviderResponseObject, error) {
	if _, err := require(ctx, auth.PermProxyManage); err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteACMEDNSProvider(ctx, req.ProviderId); err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "DNS-Anbieter nicht gefunden")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "proxy.dns_provider.delete", ResourceType: "acme-dns-provider", ResourceID: req.ProviderId,
		Outcome: outcomeSuccess})
	h.kickProxies(ctx)
	return api.DeleteAcmeDNSProvider204Response{}, nil
}
