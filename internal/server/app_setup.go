package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/appcatalog"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// First setup of apps (0.11.0): an app that lets its first visitor create
// the administrator starts with every web address behind the route login.
// The state lives with the installation (app_installs.setup_state). While it
// is pending, everything that writes a route of the stack keeps the login on
// (domainContext.protect, guardSetup); only finishStackSetup takes it away.

var errSetupPending = errStatus(http.StatusConflict, "app_setup_pending",
	"Die App ist noch nicht eingerichtet. Ihre Adresse bleibt so lange hinter der CON10ER-Anmeldung. Richte dein Konto ein und öffne sie dann auf der Seite des Stacks.")

// propose is the proposal for the services of the stack. An app that its
// owner keeps behind the login proposes it for a new domain too.
func (dc *domainContext) propose(clientIP string) []domains.Choice {
	cs := domains.Propose(dc.services, domains.Options{ClientIP: clientIP})
	if dc.setup == store.AppSetupKept {
		for i := range cs {
			cs[i].RouteLogin = true
		}
	}
	return cs
}

// protect puts the login before every address while the setup is pending.
func (dc *domainContext) protect(cs []domains.Choice) {
	if dc.setup != store.AppSetupPending {
		return
	}
	for i := range cs {
		cs[i].RouteLogin = cs[i].Mode != domains.ModeInternal && cs[i].Mode != domains.ModeTCP
	}
}

// guardSetup keeps a route to an app that waits for its first setup behind
// the login. asked is what the request says about the login.
func (h *handlers) guardSetup(ctx context.Context, r *store.ProxyRoute, asked *bool) error {
	if r.TargetKind != routes.TargetService || r.Kind == routes.KindHTTP && r.RouteLogin {
		return nil
	}
	ctx = store.Unscoped(ctx)
	list, err := h.opts.Store.ListStacks(ctx, r.EnvironmentID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(s store.Stack) bool { return s.Name == r.TargetProject })
	if i < 0 {
		return nil
	}
	inst, err := h.opts.Store.GetAppInstall(ctx, list[i].ID)
	if isStoreNotFound(err) || err == nil && inst.Setup != store.AppSetupPending {
		return nil
	}
	if err != nil {
		return err
	}
	if r.Kind != routes.KindHTTP {
		// A TCP route has no login: not to the web interface.
		_, t, err := h.findApp(ctx, inst.SourceID, inst.AppID)
		if err == nil && !slices.ContainsFunc(t.Domain.Routes, func(d appcatalog.DomainRoute) bool {
			return d.Service == r.TargetService && d.Port == r.TargetPort
		}) {
			return nil
		}
		return errSetupPending
	}
	if asked != nil {
		return errSetupPending
	}
	r.RouteLogin = true
	return nil
}

// setSetup writes the state with the login of all routes of the stack.
func (h *handlers) setSetup(ctx context.Context, s store.Stack, state string, login bool) error {
	rows, err := h.opts.Store.ListProxyRoutes(ctx, s.EnvironmentID)
	if err != nil {
		return err
	}
	var ids []string
	for _, r := range projectRoutes(rows, s.Name) {
		if r.Kind == routes.KindHTTP && r.RouteLogin != login {
			ids = append(ids, r.ID)
		}
	}
	var choices *string
	sd, err := h.opts.Store.GetStackDomain(ctx, s.ID)
	if err != nil && !isStoreNotFound(err) {
		return err
	}
	if err == nil {
		var saved []savedChoice
		if json.Unmarshal([]byte(sd.Choices), &saved) == nil {
			for i, c := range saved {
				if c.Mode != api.StackDomainChoiceMode(domains.ModeInternal) && c.Mode != api.StackDomainChoiceMode(domains.ModeTCP) {
					saved[i].RouteLogin = ptr(login)
				}
			}
			raw, _ := json.Marshal(saved)
			choices = ptr(string(raw))
		}
	}
	if err := h.opts.Store.SetAppSetup(ctx, s.ID, state, login, ids, choices, time.Now().UTC()); err != nil {
		return err
	}
	h.kickRoutes(s.EnvironmentID)
	return nil
}

// protectApp puts an app that waits for its first setup behind the login.
func (h *handlers) protectApp(ctx context.Context, s store.Stack) error {
	return h.setSetup(ctx, s, store.AppSetupPending, true)
}

// setupAgain protects an app that is about to lose its data: it asks for
// its first account again. Nothing happens for other stacks.
func (h *handlers) setupAgain(ctx context.Context, s store.Stack) error {
	inst, err := h.opts.Store.GetAppInstall(ctx, s.ID)
	if isStoreNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !setupNeeded(inst) || inst.Setup == store.AppSetupPending {
		return nil
	}
	if err := h.protectApp(ctx, s); err != nil {
		return err
	}
	h.audit(ctx, auditEntry{Action: "app.setup.protect", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"app": inst.AppID}})
	return nil
}

func setupNeeded(inst store.AppInstall) bool {
	var values map[string]string
	_ = json.Unmarshal([]byte(inst.Params), &values)
	_, ok := appcatalog.SetupNeeded(inst.AppID, values)
	return ok
}

// fbProtectApps runs after an import, before its stacks start: an app that
// came without its data starts with its first setup, and one whose setup was
// pending keeps the login whatever the file says about its routes.
func (h *handlers) fbProtectApps(ctx context.Context, imp *fbImport, res *fbApplyResult, dataOK bool) {
	for _, id := range res.stacks {
		s, err := h.opts.Store.GetStack(ctx, id)
		if err != nil {
			continue
		}
		inst, err := h.opts.Store.GetAppInstall(ctx, id)
		if err != nil || !setupNeeded(inst) {
			continue
		}
		if inst.Setup != store.AppSetupPending && dataOK {
			cs, cerr := h.projectContainers(ctx, s.EnvironmentID, s.Name)
			if len(h.stackVolumes(ctx, s.EnvironmentID, s.Name)) > 0 || cerr == nil && len(cs) > 0 {
				continue // its data is there
			}
		}
		if err := h.protectApp(ctx, s); err != nil {
			imp.logf("warn    stack %s  Schutz bis zur Ersteinrichtung: %s", s.Name, errMessage(err))
			continue
		}
		imp.logf("ok      stack %s  Adresse geschützt bis zur Ersteinrichtung", s.Name)
	}
}

// setupApps names the app of every stack whose setup is pending.
func (h *handlers) setupApps(ctx context.Context) map[string]string {
	list, err := h.opts.Store.ListAppInstalls(ctx)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, i := range list {
		if i.Setup == store.AppSetupPending {
			out[i.StackID] = h.appName(ctx, i)
		}
	}
	return out
}

func (h *handlers) appName(ctx context.Context, i store.AppInstall) string {
	if _, t, err := h.findApp(ctx, i.SourceID, i.AppID); err == nil {
		return t.Name
	}
	return i.AppID
}

// ---- address of a stack ----

// entryReady remembers for a short time which routes answered, so that
// several open pages do not each ask the app.
type entryReady struct {
	mu    sync.Mutex
	until map[string]time.Time
}

const entryReadyFor = 30 * time.Second

func (e *entryReady) known(id string, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return now.Before(e.until[id])
}

func (e *entryReady) set(id string, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.until == nil || len(e.until) > 10000 {
		e.until = map[string]time.Time{}
	}
	e.until[id] = now.Add(entryReadyFor)
}

// entryRoute is the route people open: the one of the domain of the stack.
func entryRoute(rs []store.ProxyRoute, saved string) (store.ProxyRoute, bool) {
	var web []store.ProxyRoute
	for _, r := range rs {
		if r.Kind == routes.KindHTTP && r.Enabled {
			web = append(web, r)
		}
	}
	if len(web) == 0 {
		return store.ProxyRoute{}, false
	}
	name := saved
	if !slices.ContainsFunc(web, func(r store.ProxyRoute) bool { return r.Hostname == name && r.PathPrefix == "" }) {
		name = routeDomain(web)
	}
	for _, r := range web {
		if r.Hostname == name && r.PathPrefix == "" {
			return r, true
		}
	}
	return web[0], true
}

func (h *handlers) GetStackEntry(ctx context.Context, req api.GetStackEntryRequestObject) (api.GetStackEntryResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, e, err := h.loadStack(ctx, auth.PermStackRead, req.StackId)
	if err != nil {
		return nil, err
	}
	out, err := h.stackEntry(ctx, s, e)
	if err != nil {
		return nil, err
	}
	return api.GetStackEntry200JSONResponse(out), nil
}

func (h *handlers) stackEntry(ctx context.Context, s store.Stack, e store.Environment) (api.StackEntry, error) {
	out := api.StackEntry{State: api.StackEntryStateNone}
	inst, err := h.opts.Store.GetAppInstall(ctx, s.ID)
	if err != nil && !isStoreNotFound(err) {
		return out, err
	}
	if err == nil {
		out.AppName = ptr(h.appName(ctx, inst))
		if inst.Setup != "" {
			out.Setup = ptr(api.StackEntrySetup(inst.Setup))
		}
		if err := h.entryLogin(ctx, s, inst, &out); err != nil {
			return out, err
		}
		if f, _ := appcatalog.SetupNeeded(inst.AppID, nil); f.User != "" && inst.Setup == store.AppSetupPending {
			out.FirstLogin = &api.StackFirstLogin{User: f.User, Password: f.Password}
		}
	} else if err := h.stackLogin(ctx, s, &out); err != nil {
		return out, err
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, e.ID)
	if err != nil {
		return out, err
	}
	saved := ""
	if sd, err := h.opts.Store.GetStackDomain(ctx, s.ID); err == nil {
		saved = sd.Domain
	} else if !isStoreNotFound(err) {
		return out, err
	}
	r, ok := entryRoute(projectRoutes(rows, s.Name), saved)
	if !ok {
		return out, nil
	}
	scheme := "https"
	if r.TLSMode == routes.TLSNone {
		scheme = "http"
	}
	out.Url, out.Protected = ptr(scheme+"://"+r.Hostname+r.PathPrefix), r.RouteLogin
	out.State, err = h.entryState(ctx, s, e, r)
	return out, err
}

// loginUserParam matches the parameters of a template that name the account
// of its generated password.
var loginUserParam = regexp.MustCompile(`(^|_)(USER|USERNAME|ADMIN)$`)

// shownPasswords are the generated passwords of a template people need.
func shownPasswords(t *appcatalog.Template) []appcatalog.Parameter {
	return slices.DeleteFunc(slices.Clone(t.Parameters), func(p appcatalog.Parameter) bool { return !p.ShowOnce || !p.Secret() })
}

// entryLogin adds the login the app was installed with. Values of secrets
// are only named: a person reveals them one by one (audited).
func (h *handlers) entryLogin(ctx context.Context, s store.Stack, inst store.AppInstall, out *api.StackEntry) error {
	_, t, err := h.findApp(ctx, inst.SourceID, inst.AppID)
	if err != nil {
		return nil //nolint:nilerr // the template left its catalog
	}
	shown := shownPasswords(t)
	if len(shown) == 0 {
		return nil
	}
	have, err := h.opts.Store.ListStackSecrets(ctx, s.ID)
	if err != nil {
		return err
	}
	_, denied := requireEnv(ctx, auth.PermStackSecretsRead, s.EnvironmentID)
	var list []api.StackEntrySecret
	for _, p := range shown {
		i := slices.IndexFunc(have, func(x store.StackSecret) bool { return x.Name == p.Name })
		if i >= 0 {
			list = append(list, api.StackEntrySecret{Name: p.Name, Label: optText(p.Label), CanReveal: denied == nil && have[i].VaultEntryID == ""})
		}
	}
	if len(list) == 0 {
		return nil
	}
	out.Secrets = &list
	var values map[string]string
	_ = json.Unmarshal([]byte(inst.Params), &values)
	for _, p := range t.Parameters {
		if p.Type == appcatalog.TypeString && values[p.Name] != "" && loginUserParam.MatchString(p.Name) {
			out.LoginUser = ptr(values[p.Name])
			break
		}
	}
	return nil
}

// maxEntrySecrets bounds the secrets listed for a stack of one's own.
const maxEntrySecrets = 12

// stackLogin names the secrets of a stack without a template: CON10ER cannot
// know which one is for signing in, so it lists them all.
func (h *handlers) stackLogin(ctx context.Context, s store.Stack, out *api.StackEntry) error {
	have, err := h.opts.Store.ListStackSecrets(ctx, s.ID)
	if err != nil || len(have) == 0 {
		return err
	}
	_, denied := requireEnv(ctx, auth.PermStackSecretsRead, s.EnvironmentID)
	list := make([]api.StackEntrySecret, 0, len(have))
	for _, x := range have[:min(len(have), maxEntrySecrets)] {
		list = append(list, api.StackEntrySecret{Name: x.Name, CanReveal: denied == nil && x.VaultEntryID == ""})
	}
	out.Secrets = &list
	return nil
}

func (h *handlers) entryState(ctx context.Context, s store.Stack, e store.Environment, r store.ProxyRoute) (api.StackEntryState, error) {
	busy := h.ops.get(s.ID) != nil
	cs, err := h.projectContainers(ctx, e.ID, s.Name)
	n := stackCounts(cs)
	switch {
	case err != nil:
		return api.StackEntryStateStarting, nil //nolint:nilerr // the host does not answer right now
	case n.Running == 0 && !busy:
		return api.StackEntryStateStopped, nil
	case n.Running == 0:
		return api.StackEntryStateStarting, nil
	}
	now := time.Now()
	if h.edge == nil || h.ingressMode(store.Unscoped(ctx)) != IngressEdge {
		// Only Edge is part of CON10ER: elsewhere the containers tell.
		if n.Running < n.Total || slices.ContainsFunc(cs, func(c container.Summary) bool { return strings.Contains(c.Status, "(health: starting)") }) {
			return api.StackEntryStateStarting, nil
		}
	} else if !h.entries.known(r.ID, now) {
		t, ok := h.routeTarget(ctx, e, r)
		if !ok || !appAnswers(ctx, r, t.BackendHTTPS, func(ctx context.Context) (net.Conn, error) { return edgeDialer{h}.DialTarget(ctx, t) }) {
			return api.StackEntryStateStarting, nil
		}
		h.entries.set(r.ID, now)
	}
	certs, err := h.opts.Store.ListProxyCertificates(ctx)
	if err != nil {
		return api.StackEntryStateStarting, err
	}
	switch routeCertificate(r, certs, now).Status {
	case "none", "valid", "expiring":
		return api.StackEntryStateReady, nil
	}
	return api.StackEntryStateCertificate, nil
}

// appAnswers asks the app the way Edge does, without the route login before
// it. An app that starts refuses the connection or answers with 5xx.
func appAnswers(ctx context.Context, r store.ProxyRoute, backendHTTPS bool, dial func(context.Context) (net.Conn, error)) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	path := "/"
	if r.PathPrefix != "" && !r.StripPrefix {
		path = r.PathPrefix + "/"
	}
	scheme := "http"
	if backendHTTPS {
		scheme = "https"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+r.Hostname+path, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "CON10ER")
	req.Header.Set("X-Forwarded-Host", r.Hostname)
	if r.TLSMode != routes.TLSNone {
		req.Header.Set("X-Forwarded-Proto", "https")
	}
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // containers have certificates of their own, as in Edge
	res, err := tr.RoundTrip(req)
	if err != nil {
		return false
	}
	_ = res.Body.Close()
	return res.StatusCode < 500
}

// routeTarget is the container behind a route, as in buildEdgeConfig.
func (h *handlers) routeTarget(ctx context.Context, e store.Environment, r store.ProxyRoute) (edge.Target, bool) {
	t := edge.Target{EnvID: e.ID, Project: r.TargetProject, Service: r.TargetService, Network: r.TargetProject + "_default", Port: r.TargetPort,
		BackendHTTPS: toRoute(r).Options.BackendHTTPS}
	state, _ := h.edgeTargetState(e)
	switch state {
	case "edge_direct":
		t.Kind = edge.TargetLocal
	case "edge_agent":
		t.Kind = edge.TargetAgent
	default:
		return t, false
	}
	if ht, err := h.resolveHostTargets(ctx, e, []store.ProxyRoute{r}); err == nil && ht.found[r.ID] {
		if _, nw, ok := strings.Cut(ht.targets[r.ID].Host, "."); ok {
			t.Network = nw
		}
	}
	if s := h.slotOf(e.ID); s != nil {
		// The agent of the real host looks for the real names.
		t.EnvID, t.Project, t.Network = s.HostEnvID, s.Prefix+t.Project, s.Prefix+t.Network
	}
	return t, true
}

func (h *handlers) FinishStackSetup(ctx context.Context, req api.FinishStackSetupRequestObject) (api.FinishStackSetupResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, e, err := h.domainStack(ctx, auth.PermStackRead, auth.PermProxyManage, req.StackId)
	if err != nil {
		return nil, err
	}
	inst, err := h.opts.Store.GetAppInstall(ctx, s.ID)
	if err != nil && !isStoreNotFound(err) {
		return nil, err
	}
	if err != nil || inst.Setup == "" {
		return nil, errStatus(http.StatusConflict, "no_setup", "Bei diesem Stack gibt es keine Ersteinrichtung abzuschließen")
	}
	state, action := store.AppSetupKept, "app.setup.keep"
	if req.Body.Open {
		state, action = store.AppSetupOpen, "app.setup.open"
	}
	if err := h.setSetup(ctx, s, state, !req.Body.Open); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Stack nicht gefunden")
		}
		return nil, err
	}
	out, err := h.stackEntry(ctx, s, e)
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: action, ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: e.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"app": inst.AppID, "url": deref(out.Url)}})
	return api.FinishStackSetup200JSONResponse(out), nil
}
