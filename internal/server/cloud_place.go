package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// cloudTarget is the environment ID customers name for "CON10ER Cloud": the
// server picks the host.
const cloudTarget = "cloud"

var errCloudFull = errStatus(http.StatusServiceUnavailable, "cloud_full",
	"Gerade ist in der CON10ER Cloud kein Platz frei. Wir kümmern uns darum, bitte versuche es später noch einmal.")

// targetEnv is the environment a new stack is for. For cloudTarget it is a
// stand-in without a host until placeStack picked one.
func (h *handlers) targetEnv(ctx context.Context, perm, envID string) (store.Environment, error) {
	if envID != cloudTarget || !h.opts.Cloud.Enabled {
		if _, err := requireEnv(ctx, perm, envID); err != nil {
			return store.Environment{}, err
		}
		e, err := h.opts.Store.GetEnvironment(ctx, envID)
		return e, envNotFound(err)
	}
	p, err := require(ctx, "")
	if err != nil {
		return store.Environment{}, err
	}
	c, ok := h.activeCloud(ctx)
	if !ok {
		return store.Environment{}, errNotCloud
	}
	if !p.Grants.Has(perm) || p.Grants.Limited() {
		// A role for single hosts does not reach a host nobody knows yet.
		return store.Environment{}, errForbidden
	}
	return store.Environment{ID: cloudTarget, Name: store.CloudSlotName, Kind: store.EnvironmentCloud, Runtime: "docker", Connection: "cloud",
		TenantID: c.TenantID}, nil
}

// createStack stores a new stack. For cloudTarget it takes a place on a cloud
// host first and returns its environment.
func (h *handlers) createStack(ctx context.Context, s *store.Stack, e store.Environment) (store.Environment, error) {
	if isSlot(e) {
		defer h.cloudHoldLimits(ctx, e.TenantID)()
		// One name per customer: the stacks of all places are one list.
		slots, err := h.cloudSlotsOf(ctx, e.TenantID)
		if err != nil {
			return e, err
		}
		for _, sl := range slots {
			list, err := h.opts.Store.ListStacks(store.Unscoped(ctx), sl.EnvID)
			if err != nil {
				return e, err
			}
			if slices.ContainsFunc(list, func(x store.Stack) bool { return x.Name == s.Name }) {
				return e, errStackExists(e)
			}
		}
	}
	for try := 0; ; try++ {
		env, err := h.createStackOnce(ctx, s, e)
		if errors.Is(err, store.ErrCloudFull) && e.ID == cloudTarget && try < 5 {
			continue // somebody was faster: the next host
		}
		if err != nil {
			return env, h.stackRoomError(ctx, env, err)
		}
		return env, nil
	}
}

func (h *handlers) createStackOnce(ctx context.Context, s *store.Stack, e store.Environment) (store.Environment, error) {
	env := e
	if e.ID == cloudTarget {
		var err error
		if env, err = h.placeStack(ctx, e.TenantID); err != nil {
			return e, err
		}
	}
	s.EnvironmentID = env.ID
	if isSlot(env) {
		done, err := h.takeName(ctx, env.ID, s.Name)
		if err != nil {
			return env, err
		}
		defer done()
	}
	return env, h.opts.Store.CreateStack(ctx, *s)
}

func errStackExists(e store.Environment) error {
	if isSlot(e) {
		return errStatus(http.StatusConflict, "conflict", "Du hast schon einen Stack mit diesem Namen in der CON10ER Cloud")
	}
	return errStatus(http.StatusConflict, "conflict", "Ein Stack mit diesem Namen existiert bereits auf diesem Host")
}

// stackRoomError turns why a stack could not be stored into an answer.
func (h *handlers) stackRoomError(ctx context.Context, e store.Environment, err error) error {
	var le *store.StackLimitError
	switch {
	case errors.As(err, &le):
		return errPlanLimit(le.Tenant, "stacks", le.Tenant.LimitStacks, le.Used)
	case errors.Is(err, store.ErrCloudFull):
		h.tellCloudFull(ctx)
		return errCloudFull
	case errors.Is(err, store.ErrConflict):
		return errStackExists(e)
	}
	return err
}

// checkStackPlan refuses n more stacks above the plan of a tenant, before
// anything else is done; the store checks again under a lock.
func (h *handlers) checkStackPlan(ctx context.Context, tenantID string, n int) error {
	c, ok := h.cloudOf(ctx, tenantID)
	if !ok || c.LimitStacks < 0 || n <= 0 {
		return nil
	}
	u, err := h.opts.Store.CloudUsageOf(store.Unscoped(ctx), tenantID)
	if err != nil {
		return err
	}
	if u.Stacks+n > c.LimitStacks {
		return errPlanLimit(c, "stacks", c.LimitStacks, u.Stacks)
	}
	return nil
}

// placeStack finds a cloud host for a new stack of a tenant.
func (h *handlers) placeStack(ctx context.Context, tenantID string) (store.Environment, error) {
	if err := h.checkStackPlan(ctx, tenantID, 1); err != nil {
		return store.Environment{}, err
	}
	return h.placeStacks(ctx, tenantID, 1)
}

func (h *handlers) placeStacks(ctx context.Context, tenantID string, n int) (store.Environment, error) {
	uctx := store.Unscoped(ctx)
	online, err := h.onlineCloudHosts(uctx)
	if err != nil {
		return store.Environment{}, err
	}
	s, err := h.opts.Store.PlaceCloudStack(uctx, tenantID, online, n, time.Now())
	if err != nil {
		return store.Environment{}, h.stackRoomError(ctx, store.Environment{Kind: store.EnvironmentCloud}, err)
	}
	if err := h.openSlot(s); err != nil {
		return store.Environment{}, err
	}
	if p, ok := principalFrom(ctx); ok && !p.Grants.Join(s.EnvID) {
		return store.Environment{}, errForbidden
	}
	return h.opts.Store.GetEnvironment(uctx, s.EnvID)
}

func (h *handlers) onlineCloudHosts(ctx context.Context) ([]string, error) {
	hosts, err := h.opts.Store.ListCloudHosts(ctx)
	if err != nil {
		return nil, err
	}
	online := []string{}
	for _, c := range hosts {
		if h.cloudHostOnline(c.EnvID) {
			online = append(online, c.EnvID)
		}
	}
	return online, nil
}

// cloudRoom reports whether a new stack would find a place.
func (h *handlers) cloudRoom(ctx context.Context) (bool, error) {
	hosts, err := h.opts.Store.ListCloudHosts(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(hosts, func(c store.CloudHost) bool {
		return !c.Drain && c.Stacks < c.MaxStacks && h.cloudHostOnline(c.EnvID)
	}), nil
}

func (h *handlers) cloudSlotsOf(ctx context.Context, tenantID string) ([]store.CloudSlot, error) {
	if !h.opts.Cloud.Enabled || tenantID == "" {
		return nil, nil
	}
	return h.opts.Store.ListCloudSlots(store.Unscoped(ctx), tenantID)
}

// tellCloudFull tells the operators, at most once in 6 hours.
func (h *handlers) tellCloudFull(ctx context.Context) {
	h.tellOperators(ctx, "cloud_full", "Kein Platz in der CON10ER Cloud",
		"Ein Kunde konnte keinen Stack anlegen: Alle Hosts sind voll, werden geleert oder sind nicht erreichbar.")
}

const operatorNoticeEvery = 6 * time.Hour

// tellOperators puts a notice in the inbox of the platform administrators
// and sends it to the notification channels of the operator. key repeats at
// most every operatorNoticeEvery.
func (h *handlers) tellOperators(ctx context.Context, key, title, body string) {
	st := &h.cloud.slots
	st.mu.Lock()
	if time.Since(st.told[key]) < operatorNoticeEvery {
		st.mu.Unlock()
		return
	}
	if st.told == nil {
		st.told = map[string]time.Time{}
	}
	st.told[key] = time.Now()
	st.mu.Unlock()
	h.log.WarnContext(ctx, "CON10ER Cloud", "notice", title, "details", body)
	octx := store.WithTenant(context.WithoutCancel(ctx), store.DefaultTenantID)
	event, _, _ := strings.Cut(key, ":")
	admins, err := h.platformAdminUsers(octx)
	if err != nil {
		h.log.WarnContext(ctx, "cloud notice", "error", err)
	}
	for _, u := range admins {
		h.notice(octx, u, store.DefaultTenantID, noticeCloud, key, map[string]any{"event": event, "title": title, "message": body})
	}
	h.notify(octx, "", message{event: "cloud." + event, severity: "warning", title: title, body: body, link: "/cloud"})
}

// ---- addresses below the app domain ----

var addressLabelRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

var errDomainReserved = errStatus(http.StatusConflict, "domain_reserved", "Diese Domain gehört schon zu einem anderen Arbeitsbereich")

// cloudAddress is the address of a label for a tenant, "" when it is invalid.
func cloudAddress(c store.CloudTenant, appDomain, label string) string {
	full := label + "-" + c.Slug
	if appDomain == "" || !addressLabelRE.MatchString(label) || len(full) > 63 || strings.HasPrefix(full, "xn--") {
		return ""
	}
	return full + "." + appDomain
}

// ownsAppAddress reports whether name below the app domain is one of the
// tenant: "<label>-<short name>". "a-b-c" could be of "c" or of "b-c": the
// longest short name wins.
func (h *handlers) ownsAppAddress(ctx context.Context, c store.CloudTenant, name string) (bool, error) {
	if strings.Contains(name, ".") {
		return false, nil
	}
	for i := 0; i < len(name); i++ {
		if name[i] != '-' || i == 0 {
			continue
		}
		slug := name[i+1:]
		if slug == c.Slug {
			return true, nil
		}
		if _, err := h.opts.Store.GetCloudTenantBySlug(store.Unscoped(ctx), slug); err == nil {
			return false, nil
		} else if !isStoreNotFound(err) {
			return false, err
		}
	}
	return false, nil
}

// checkRouteOwner keeps customers from taking a hostname that belongs to
// another tenant, to the operator, or is meant for another customer.
func (h *handlers) checkRouteOwner(ctx context.Context, tenantID, routeID string, names []string) error {
	if !h.opts.Cloud.Enabled {
		return nil
	}
	if tenantID == "" {
		tenantID = store.DefaultTenantID
	}
	uctx := store.Unscoped(ctx)
	rows, err := h.opts.Store.ListProxyRoutes(uctx, "")
	if err != nil {
		return err
	}
	tenants, err := h.opts.Store.EnvironmentTenants(uctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.ID == routeID || tenants[r.EnvironmentID] == tenantID {
			continue
		}
		if slices.Contains(names, r.Hostname) || slices.ContainsFunc(toRoute(r).Options.Aliases, func(a string) bool { return slices.Contains(names, a) }) {
			return errDomainReserved
		}
	}
	if !h.guardedTenant(ctx, tenantID) {
		return nil
	}
	c, err := h.opts.Store.GetCloudTenant(uctx, tenantID)
	if err != nil {
		return err
	}
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return err
	}
	server := ""
	if u, err := url.Parse(h.opts.PublicURL); err == nil {
		server = strings.ToLower(u.Hostname())
	}
	for _, n := range names {
		if server != "" && n == server {
			return errDomainReserved
		}
		if d := set.AppDomain; d != "" && (n == d || strings.HasSuffix(n, "."+d)) {
			own, err := h.ownsAppAddress(ctx, c, strings.TrimSuffix(n, "."+d))
			if err != nil {
				return err
			}
			if !own {
				return errDomainReserved
			}
		}
	}
	return nil
}

func (h *handlers) hostnameUsed(ctx context.Context, name string) (bool, error) {
	rows, err := h.opts.Store.ListProxyRoutes(store.Unscoped(ctx), "")
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(rows, func(r store.ProxyRoute) bool {
		return r.Hostname == name || slices.Contains(toRoute(r).Options.Aliases, name)
	}), nil
}

// freeCloudAddress returns the address of the first free label: label,
// label-2, … ("" when none fits).
func (h *handlers) freeCloudAddress(ctx context.Context, c store.CloudTenant, appDomain, label string) (string, string, error) {
	label = strings.Trim(label, "-")
	if room := 63 - len(c.Slug) - 4; len(label) > room {
		label = strings.Trim(label[:max(room, 0)], "-")
	}
	for i := 1; i < 100; i++ {
		l := label
		if i > 1 {
			l = fmt.Sprintf("%s-%d", label, i)
		}
		addr := cloudAddress(c, appDomain, l)
		if addr == "" {
			return "", "", nil
		}
		own, err := h.ownsAppAddress(ctx, c, l+"-"+c.Slug)
		if err != nil {
			return "", "", err
		}
		used, err := h.hostnameUsed(ctx, addr)
		if err != nil {
			return "", "", err
		}
		if own && !used {
			return l, addr, nil
		}
	}
	return "", "", nil
}

func (h *handlers) CloudAddressAvailable(ctx context.Context, req api.CloudAddressAvailableRequestObject) (api.CloudAddressAvailableResponseObject, error) {
	if _, err := requireAccount(ctx); err != nil {
		return nil, err
	}
	c, ok := h.activeCloud(ctx)
	if !ok {
		return nil, errNotCloud
	}
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return nil, err
	}
	no := func(r api.CloudAddressAvailabilityReason) api.CloudAddressAvailable200JSONResponse {
		return api.CloudAddressAvailable200JSONResponse{Reason: &r}
	}
	if set.AppDomain == "" {
		return no(api.CloudAddressAvailabilityReasonNoAppDomain), nil
	}
	label := strings.ToLower(strings.TrimSpace(req.Params.Label))
	addr := cloudAddress(c, set.AppDomain, label)
	if addr == "" {
		return no(api.CloudAddressAvailabilityReasonInvalid), nil
	}
	free, next, err := h.freeCloudAddress(ctx, c, set.AppDomain, label)
	if err != nil {
		return nil, err
	}
	if next == addr {
		return api.CloudAddressAvailable200JSONResponse{Address: addr, Available: true}, nil
	}
	out := no(api.CloudAddressAvailabilityReasonTaken)
	out.Address, out.Suggestion = addr, nonEmpty(free)
	return out, nil
}

// autoAddress gives a stack in CON10ER Cloud its address below the app
// domain, when it has a web service and its owner did not choose another.
// It returns the address ("" = none).
func (h *handlers) autoAddress(ctx context.Context, s store.Stack, e store.Environment) (string, error) {
	c, ok := h.cloudOf(ctx, e.TenantID)
	if !ok || !isSlot(e) {
		return "", nil
	}
	set, err := h.cloudSettings(ctx)
	if err != nil || set.AppDomain == "" {
		return "", err
	}
	if no, err := h.opts.Store.CloudNoAddress(ctx, s.ID); err != nil || no {
		return "", err
	}
	dc, err := h.loadDomainContext(ctx, s, e)
	if err != nil || dc.saved != nil || len(dc.project) > 0 || dc.parseErr != "" {
		return "", err
	}
	dc.proposal = domains.Propose(dc.services, domains.Options{})
	if !slices.ContainsFunc(dc.proposal, func(x domains.Choice) bool { return x.Mode == domains.ModeMain && x.Port > 0 }) {
		return "", nil
	}
	_, addr, err := h.freeCloudAddress(ctx, c, set.AppDomain, labelFor(s.Name))
	if err != nil || addr == "" {
		return "", err
	}
	cs := slices.Clone(dc.proposal)
	for i := range cs {
		// Further services would need names below the address, which the
		// certificate of the app domain does not cover.
		if cs[i].Mode != domains.ModeMain {
			cs[i].Mode = domains.ModeInternal
		}
		cs[i].RouteLogin = false
	}
	if _, err := h.applyDomainRoutes(ctx, dc, domainInput{domain: addr}, cs); err != nil {
		return "", err
	}
	h.audit(ctx, auditEntry{Action: "stack.domain.apply", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: e.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"domain": addr, "automatic": true}})
	return addr, nil
}

// validStackDomain checks the domain of a request for a new stack.
func validStackDomain(d string) (string, error) {
	d = normDomain(d)
	if d != "" && (!routes.ValidHostname(d) || strings.HasPrefix(d, "*.")) {
		return "", badRequest("Ungültige Domain: " + d)
	}
	return d, nil
}

// describeCloudPlaces fills the part of the workspace about CON10ER Cloud.
func (h *handlers) describeCloudPlaces(ctx context.Context, c store.CloudTenant, out *api.CloudWorkspace) error {
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return err
	}
	if out.CloudAvailable, err = h.cloudRoom(ctx); err != nil {
		return err
	}
	if set.AppDomain != "" {
		out.AppDomain, out.AddressSuffix = ptr(set.AppDomain), ptr("-"+c.Slug+"."+set.AppDomain)
	}
	if set.BackupRepositoryID != "" {
		out.BackupEnabled, out.BackupKeepDays = true, ptr(set.BackupKeepDays)
	}
	last, err := h.opts.Store.LastCloudBackups(ctx, c.TenantID)
	if err != nil {
		return err
	}
	for _, t := range last {
		if out.LastBackupAt == nil || t.After(*out.LastBackupAt) {
			out.LastBackupAt = ptr(t.UTC())
		}
	}
	notices, err := h.opts.Store.ListCloudNotices(ctx, c.TenantID)
	if err != nil {
		return err
	}
	for _, n := range notices {
		out.Notices = append(out.Notices, api.CloudStackNotice{StackId: n.StackID, StackName: n.StackName, Kind: api.CloudStackNoticeKind(n.Kind),
			Message: cloudNoticeText(n.StackName, n.Kind), Since: n.Since})
	}
	return nil
}

// stacksBeside returns the stacks a new one shares its names with.
func (h *handlers) stacksBeside(ctx context.Context, e store.Environment) ([]store.Stack, error) {
	if !isSlot(e) {
		return h.opts.Store.ListStacks(ctx, e.ID)
	}
	slots, err := h.cloudSlotsOf(ctx, e.TenantID)
	if err != nil {
		return nil, err
	}
	var out []store.Stack
	for _, s := range slots {
		list, err := h.opts.Store.ListStacks(ctx, s.EnvID)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

// cloudAppAddress is the address a new stack would get.
func (h *handlers) cloudAppAddress(ctx context.Context, e store.Environment, stack string) (string, error) {
	c, ok := h.cloudOf(ctx, e.TenantID)
	if !ok {
		return "", nil
	}
	set, err := h.cloudSettings(ctx)
	if err != nil || set.AppDomain == "" {
		return "", err
	}
	_, addr, err := h.freeCloudAddress(ctx, c, set.AppDomain, labelFor(stack))
	return addr, err
}

// listCloudStacks lists the stacks of all places of the customer as one.
func (h *handlers) listCloudStacks(ctx context.Context) (api.ListStacksResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	c, ok := h.activeCloud(ctx)
	if !ok {
		return nil, errNotCloud
	}
	slots, err := h.cloudSlotsOf(ctx, c.TenantID)
	if err != nil {
		return nil, err
	}
	out := api.ListStacks200JSONResponse{}
	allowed := p.Grants.Has(auth.PermStackRead)
	for _, s := range slots {
		if !p.Grants.AllowsEnv(s.EnvID) || !p.Grants.HasEnv(auth.PermStackRead, s.EnvID) {
			continue
		}
		allowed = true
		res, err := h.ListStacks(ctx, api.ListStacksRequestObject{EnvId: s.EnvID})
		if err != nil {
			return nil, err
		}
		if list, ok := res.(api.ListStacks200JSONResponse); ok {
			out = append(out, list...)
		}
	}
	if !allowed {
		return nil, errForbidden
	}
	slices.SortFunc(out, func(a, b api.StackSummary) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (h *handlers) lastCloudBackups(ctx context.Context, e store.Environment) map[string]time.Time {
	if !isSlot(e) {
		return nil
	}
	out, err := h.opts.Store.LastCloudBackups(store.Unscoped(ctx), e.TenantID)
	if err != nil {
		h.log.WarnContext(ctx, "cloud backups", "error", err)
	}
	return out
}

// invalidCompose is the answer to deploying a file that cannot run: in
// CON10ER Cloud everything at once.
func invalidCompose(e store.Environment, v compose.Validation) error {
	msgs := []string{}
	for _, is := range v.Issues {
		if is.Severity != "warning" {
			msgs = append(msgs, is.Text())
		}
	}
	if isSlot(e) && len(msgs) > 0 {
		return errStatus(http.StatusUnprocessableEntity, "cloud_compose", "So kann der Stack nicht in der CON10ER Cloud laufen:\n"+strings.Join(msgs, "\n"))
	}
	msg := "Die Compose-Datei ist ungültig"
	if len(v.Issues) > 0 {
		msg += ": " + v.Issues[0].Message
	}
	return errStatus(http.StatusUnprocessableEntity, "invalid_compose", msg)
}

// refusedCompose reports whether a project was refused before compose ran.
func refusedCompose(err error) bool {
	var (
		g *compose.GuardError
		b *compose.BlockedError
	)
	return errors.As(err, &g) || errors.As(err, &b)
}

// dropStack takes back a stack that was just created.
func (h *handlers) dropStack(ctx context.Context, s store.Stack) {
	ctx = context.WithoutCancel(ctx)
	if err := h.opts.Store.DeleteStack(ctx, s.ID); err != nil {
		h.log.WarnContext(ctx, "taking back a stack", "stack", s.ID, "error", err)
	}
	if h.slotOf(s.EnvironmentID) != nil {
		h.dropStackRoutes(ctx, s)
	}
}

// dropStackRoutes removes the routes to a deleted stack, so that its
// addresses are free again.
func (h *handlers) dropStackRoutes(ctx context.Context, s store.Stack) {
	rows, err := h.opts.Store.ListProxyRoutes(ctx, s.EnvironmentID)
	if err != nil {
		h.log.WarnContext(ctx, "routes of a deleted stack", "error", err)
		return
	}
	for _, r := range projectRoutes(rows, s.Name) {
		if err := h.opts.Store.DeleteProxyRoute(ctx, r.ID); err != nil && !isStoreNotFound(err) {
			h.log.WarnContext(ctx, "routes of a deleted stack", "error", err)
			continue
		}
		h.audit(ctx, auditEntry{Action: "proxy.route.delete", ResourceType: "proxy-route", ResourceID: r.ID, ResourceName: r.Hostname,
			EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: routeAuditDetails(r)})
	}
	h.kickRoutes(s.EnvironmentID)
}
