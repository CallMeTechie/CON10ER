package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/store"
)

// Licence keys used by tenants and four-eyes approvals; the limits come
// from the licence of the installation (internal/license, h.licenseLimits).
const (
	licMaxTenants = license.MaxTenants
	licTenantIPs  = license.TenantIPs
	licFourEyes   = license.FourEyes
)

func (h *handlers) license() license.LicenseLimits { return h.licenseLimits() }

// requirePlatform returns the principal if it is a platform administrator
// (tenant:manage through a global binding).
func requirePlatform(ctx context.Context) (*principal, error) {
	p, err := require(ctx, auth.PermTenantManage)
	if err != nil {
		return nil, err
	}
	if !p.Grants.PlatformAdmin() {
		return nil, errForbidden
	}
	return p, nil
}

var errTenantNotFound = errStatus(http.StatusNotFound, "not_found", "Mandant nicht gefunden")

func tenantNotFound(err error) error {
	if isStoreNotFound(err) {
		return errTenantNotFound
	}
	return err
}

var slugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// tenantSlug derives a slug from a name: lower case, umlauts spelt out,
// anything else a hyphen.
func tenantSlug(name string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "ae", "Ö", "oe", "Ü", "ue")
	s := strings.ToLower(r.Replace(strings.TrimSpace(name)))
	var b strings.Builder
	dash := false
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
			b.WriteRune(c)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if len(out) > 48 {
		out = strings.TrimRight(out[:48], "-")
	}
	return out
}

func quotaFromAPI(q *api.TenantQuota) (hosts, stacks int, storage int64, err error) {
	if q == nil {
		return 0, 0, 0, nil
	}
	if q.Hosts < 0 || q.Stacks < 0 || q.StorageBytes < 0 || q.Hosts > 100000 || q.Stacks > 1000000 {
		return 0, 0, 0, badRequest("Kontingente: ganze Zahlen ab 0 (0 = unbegrenzt)")
	}
	return q.Hosts, q.Stacks, q.StorageBytes, nil
}

// tenantView collects what the tenant pages show.
type tenantView struct {
	usage   map[string]store.TenantUsage
	admins  map[string][]string
	addrs   map[string][]api.TenantAddress
	tenants map[string]store.Tenant
}

func (h *handlers) loadTenantView(ctx context.Context) (tenantView, error) {
	ctx = store.Unscoped(ctx)
	v := tenantView{admins: map[string][]string{}, addrs: map[string][]api.TenantAddress{}, tenants: map[string]store.Tenant{}}
	var err error
	if v.usage, err = h.opts.Store.TenantUsages(ctx); err != nil {
		return v, err
	}
	ts, err := h.opts.Store.ListTenants(ctx)
	if err != nil {
		return v, err
	}
	for _, t := range ts {
		v.tenants[t.ID] = t
	}
	users, err := h.opts.Store.ListUsers(ctx, store.UserKindUser)
	if err != nil {
		return v, err
	}
	bindings, err := h.opts.Store.ListBindings(ctx, store.BindingFilter{SubjectType: store.SubjectUser, Role: auth.RoleAdministrator})
	if err != nil {
		return v, err
	}
	for _, u := range users {
		if tenantAdmin(u, u.TenantID, bindings) {
			v.admins[u.TenantID] = append(v.admins[u.TenantID], displayName(u))
		}
	}
	addrs, err := h.opts.Store.ListTenantAddresses(ctx, "")
	if err != nil {
		return v, err
	}
	for _, a := range addrs {
		v.addrs[a.TenantID] = append(v.addrs[a.TenantID], toAPIAddress(a, v.tenants[a.TenantID].Name))
	}
	return v, nil
}

func displayName(u store.User) string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.Username
}

// tenantAdmin reports whether u administers tenant: the administrator role
// in its home tenant or through a binding in that tenant.
func tenantAdmin(u store.User, tenant string, bindings []store.RoleBinding) bool {
	if u.TenantID == tenant && u.Role == auth.RoleAdministrator {
		return true
	}
	return slices.ContainsFunc(bindings, func(b store.RoleBinding) bool {
		return b.SubjectType == store.SubjectUser && b.SubjectID == u.ID && b.Role == auth.RoleAdministrator &&
			b.TenantID == tenant && b.EnvironmentID == ""
	})
}

func toAPIAddress(a store.TenantAddress, tenantName string) api.TenantAddress {
	return api.TenantAddress{Id: a.ID, TenantId: a.TenantID, TenantName: tenantName, Ip: a.IP, Family: api.TenantAddressFamily(a.Family),
		Interface: nonEmpty(a.Interface), CheckStatus: api.TenantAddressCheckStatus(a.CheckStatus), VerifiedAt: a.VerifiedAt,
		CheckedAt: a.CheckedAt, CreatedAt: a.CreatedAt}
}

func (v tenantView) toAPI(t store.Tenant) api.Tenant {
	u := v.usage[t.ID]
	admins := v.admins[t.ID]
	if admins == nil {
		admins = []string{}
	}
	addrs := v.addrs[t.ID]
	if addrs == nil {
		addrs = []api.TenantAddress{}
	}
	out := api.Tenant{Id: t.ID, Name: t.Name, Slug: t.Slug, Status: api.TenantStatus(t.Status), ContactEmail: nonEmpty(t.ContactEmail),
		IsDefault: t.ID == store.DefaultTenantID, CreatedAt: t.CreatedAt, CreatedBy: nonEmpty(t.CreatedBy), Admins: admins, Addresses: addrs,
		Quota:    api.TenantQuota{Hosts: t.QuotaHosts, Stacks: t.QuotaStacks, StorageBytes: t.QuotaStorage},
		Usage:    api.TenantUsage{Hosts: u.Hosts, Stacks: u.Stacks, Users: u.Users, Addresses: u.Addresses, StorageBytes: u.StorageBytes},
		ParentId: nonEmpty(t.ParentID)}
	if t.Provider {
		out.Provider = ptr(true)
		out.Quota.Tenants = ptr(t.QuotaTenants)
		n := 0
		for _, x := range v.tenants {
			if x.ParentID == t.ID {
				n++
			}
		}
		out.Usage.Tenants = ptr(n)
	}
	if t.ParentID != "" {
		out.ParentName = ptr(v.tenants[t.ParentID].Name)
	}
	if t.Kind == store.TenantKindCloud {
		out.Kind = ptr(api.TenantKindCloud)
	}
	return out
}

func (h *handlers) tenantLimits() api.TenantLimits {
	l := h.license()
	return api.TenantLimits{MaxTenants: l.Limit(licMaxTenants), TenantIps: l.Has(licTenantIPs), FourEyes: l.Has(licFourEyes)}
}

// SwitchTenant changes the active tenant of the session.
func (h *handlers) SwitchTenant(ctx context.Context, req api.SwitchTenantRequestObject) (api.SwitchTenantResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	target := strings.TrimSpace(req.Body.TenantId)
	if p.View != nil {
		return h.switchViewTenant(ctx, p, target)
	}
	if !p.Grants.PlatformAdmin() && target != p.User.TenantID && !h.providerMaySwitch(ctx, p.User, target) {
		return nil, errStatus(http.StatusForbidden, "forbidden", "Nur Plattform-Admins wechseln den Mandanten")
	}
	if target != "" {
		if _, err := h.opts.Store.GetTenant(store.Unscoped(ctx), target); err != nil {
			return nil, tenantNotFound(err)
		}
	}
	if err := h.opts.Store.SetSessionTenant(ctx, p.Session.ID, target); err != nil {
		return nil, err
	}
	g, err := h.opts.Auth.GrantsIn(ctx, p.User, nil, target)
	if err != nil {
		return nil, err
	}
	np := *p
	np.Session.TenantID, np.Grants = target, g
	nctx := store.WithTenant(context.WithValue(ctx, ctxPrincipal, &np), g.Tenant())
	h.audit(nctx, auditEntry{Action: "tenant.switch", ResourceType: "tenant", ResourceID: target, Outcome: outcomeSuccess,
		Details: map[string]any{"from": p.Grants.Tenant(), "to": target}})
	me, err := h.GetMe(nctx, api.GetMeRequestObject{})
	if err != nil {
		return nil, err
	}
	return api.SwitchTenant200JSONResponse(me.(api.GetMe200JSONResponse)), nil
}

// meTenant describes the tenant situation of the principal for GET /auth/me.
func (h *handlers) meTenant(ctx context.Context, p *principal) *api.MeTenant {
	if h.opts.Store == nil {
		return nil
	}
	uctx := store.Unscoped(ctx)
	out := &api.MeTenant{ActiveId: p.Grants.Tenant(), HomeId: p.User.TenantID, PlatformAdmin: p.Grants.PlatformAdmin()}
	if out.ActiveId != "" {
		if t, err := h.opts.Store.GetTenant(uctx, out.ActiveId); err == nil {
			out.ActiveName, out.ActiveSlug = t.Name, ptr(t.Slug)
		}
		out.Cloud = h.meCloud(ctx, out.ActiveId)
	}
	if out.PlatformAdmin && h.opts.Cloud.Enabled {
		out.CloudEnabled = ptr(true)
	}
	var active store.Tenant
	if out.ActiveId != "" {
		if t, err := h.opts.Store.GetTenant(uctx, out.ActiveId); err == nil {
			active = t
			out.ActiveProvider = ptr(t.Provider)
			out.ActiveParentId = nonEmpty(t.ParentID)
		}
	}
	ref := func(t store.Tenant) api.TenantRef {
		r := api.TenantRef{Id: t.ID, Name: t.Name, Slug: t.Slug, Status: api.TenantRefStatus(t.Status), ParentId: nonEmpty(t.ParentID)}
		if t.Provider {
			r.Provider = ptr(true)
		}
		return r
	}
	// The provider tree a provider administrator (or a provider view) moves in.
	prov := ""
	switch {
	case p.View != nil && p.View.S.Kind == store.ViewAsProvider:
		prov = p.View.S.TenantID
	case p.View == nil && !out.PlatformAdmin:
		prov, _ = h.opts.Auth.ProviderOf(ctx, p.User)
	}
	ts, err := h.opts.Store.ListTenants(uctx)
	switch {
	case err != nil:
	case out.PlatformAdmin && p.View == nil:
		refs := make([]api.TenantRef, 0, len(ts))
		for _, t := range ts {
			refs = append(refs, ref(t))
		}
		out.Tenants = &refs
	case prov != "":
		out.ProviderId = ptr(prov)
		refs := []api.TenantRef{}
		for _, t := range ts {
			if t.ID == prov {
				refs = append([]api.TenantRef{ref(t)}, refs...)
			} else if t.ParentID == prov {
				refs = append(refs, ref(t))
			}
		}
		out.Tenants = &refs
	case p.View != nil && p.View.S.Kind == store.ViewAsVendor:
		// Fernsupport moves between the granted tenants.
		refs := []api.TenantRef{}
		for _, t := range h.grantTenants(ctx, p.View.S) {
			refs = append(refs, ref(t))
		}
		out.Tenants = &refs
	case p.View != nil && active.ID != "":
		out.Tenants = &[]api.TenantRef{ref(active)}
	}
	return out
}

// providerMaySwitch reports whether u administers the provider target belongs to (or is).
func (h *handlers) providerMaySwitch(ctx context.Context, u store.User, target string) bool {
	prov, err := h.opts.Auth.ProviderOf(ctx, u)
	if err != nil || prov == "" || target == "" {
		return false
	}
	if target == prov {
		return true
	}
	t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), target)
	return err == nil && t.ParentID == prov
}

// switchViewTenant moves a provider view between the provider and its sub-tenants.
func (h *handlers) switchViewTenant(ctx context.Context, p *principal, target string) (api.SwitchTenantResponseObject, error) {
	v := p.View.S
	uctx := store.Unscoped(ctx)
	switch {
	case v.Kind == store.ViewAsVendor:
		if !slices.ContainsFunc(h.grantTenants(ctx, v), func(t store.Tenant) bool { return t.ID == target }) {
			return nil, errStatus(http.StatusForbidden, "forbidden", "Nur die freigegebenen Mandanten")
		}
	case v.Kind != store.ViewAsProvider:
		return nil, errStatus(http.StatusForbidden, "view_blocked", "In dieser Ansicht ist der Mandant fest")
	case target != v.TenantID:
		t, err := h.opts.Store.GetTenant(uctx, target)
		if err != nil || t.ParentID != v.TenantID {
			return nil, errStatus(http.StatusForbidden, "forbidden", "Nur der Provider und seine Unter-Mandanten")
		}
	}
	active := target
	if active == v.TenantID {
		active = ""
	}
	nv := v
	nv.ActiveTenantID = active
	g, vu, err := h.viewGrants(ctx, nv, p.View.Operator)
	if err != nil {
		return nil, errForbidden
	}
	if err := h.opts.Store.SetViewActiveTenant(uctx, v.ID, active); err != nil {
		return nil, err
	}
	np := &principal{User: vu, Session: p.Session, Grants: g, View: &viewCtx{S: nv, Operator: p.View.Operator}}
	nctx := store.WithTenant(context.WithValue(ctx, ctxPrincipal, np), g.Tenant())
	h.audit(nctx, auditEntry{Action: "tenant.switch", ResourceType: "tenant", ResourceID: target, Outcome: outcomeSuccess,
		Details: map[string]any{"from": v.WorkTenant(), "to": target}})
	me, err := h.GetMe(nctx, api.GetMeRequestObject{})
	if err != nil {
		return nil, err
	}
	return api.SwitchTenant200JSONResponse(me.(api.GetMe200JSONResponse)), nil
}

func (h *handlers) ListTenants(ctx context.Context, _ api.ListTenantsRequestObject) (api.ListTenantsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	v, err := h.loadTenantView(ctx)
	if err != nil {
		return nil, err
	}
	ts, err := h.opts.Store.ListTenants(store.Unscoped(ctx))
	if err != nil {
		return nil, err
	}
	out := api.TenantList{Tenants: []api.Tenant{}, Limits: h.tenantLimits()}
	for _, t := range ts {
		// Everybody else sees only the own tenant.
		if !p.Grants.PlatformAdmin() && t.ID != p.Grants.Tenant() {
			continue
		}
		out.Tenants = append(out.Tenants, v.toAPI(t))
	}
	return api.ListTenants200JSONResponse(out), nil
}

func (h *handlers) CreateTenant(ctx context.Context, req api.CreateTenantRequestObject) (api.CreateTenantResponseObject, error) {
	p, err := requirePlatform(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if parent := strings.TrimSpace(deref(b.ParentId)); parent != "" {
		// A sub-tenant of a provider, created by the operator.
		prov, err := h.opts.Store.GetTenant(store.Unscoped(ctx), parent)
		if err != nil {
			return nil, tenantNotFound(err)
		}
		if deref(b.Provider) {
			return nil, badRequest("Unter-Mandanten können keine Provider sein")
		}
		t, err := h.createSubTenant(ctx, p, prov, *b)
		if err != nil {
			return nil, err
		}
		v, err := h.loadTenantView(ctx)
		if err != nil {
			return nil, err
		}
		return api.CreateTenant201JSONResponse(v.toAPI(t)), nil
	}
	if deref(b.Provider) && !h.providerEdition() {
		return nil, errProviderEdition
	}
	name, err := validName(b.Name, "Name")
	if err != nil {
		return nil, err
	}
	slug := tenantSlug(name)
	if b.Slug != nil && strings.TrimSpace(*b.Slug) != "" {
		slug = strings.TrimSpace(*b.Slug)
	}
	if !slugRE.MatchString(slug) {
		return nil, badRequest("Kennung: 1–48 Zeichen, Kleinbuchstaben, Ziffern und Bindestrich")
	}
	hosts, stacks, storage, err := quotaFromAPI(b.Quota)
	if err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	ts, err := h.opts.Store.ListTenants(uctx)
	if err != nil {
		return nil, err
	}
	// Every tenant counts against the licence, the default tenant included.
	if limit := h.license().Limit(licMaxTenants); limit >= 0 && len(ts) >= limit {
		h.audit(ctx, auditEntry{Action: "tenant.create", ResourceType: "tenant", ResourceName: name, Outcome: outcomeDenied,
			Details: map[string]any{"reason": "tenant_limit", "limit": limit}})
		return nil, errStatus(http.StatusConflict, "tenant_limit",
			fmt.Sprintf("Deine Lizenz erlaubt %d Mandanten; alle sind angelegt. Für weitere Mandanten die Lizenz erweitern.", limit))
	}
	now := time.Now().UTC()
	t := store.Tenant{ID: uuid.NewString(), Name: name, Slug: slug, QuotaHosts: hosts, QuotaStacks: stacks, QuotaStorage: storage,
		Status: store.TenantActive, ContactEmail: strings.TrimSpace(deref(b.ContactEmail)), CreatedBy: p.User.Username, CreatedAt: now,
		UpdatedBy: p.User.Username, UpdatedAt: now, Provider: deref(b.Provider)}
	if t.Provider && b.Quota != nil {
		t.QuotaTenants = max(0, deref(b.Quota.Tenants))
	}
	if len(t.ContactEmail) > 254 {
		return nil, badRequest("E-Mail-Adresse zu lang")
	}
	if err := h.opts.Store.CreateTenant(uctx, t); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Ein Mandant mit dieser Kennung existiert bereits")
		}
		return nil, err
	}
	h.applyShareDefaults(ctx, t.ID)
	h.applyModuleTemplate(ctx, t.ID)
	h.audit(ctx, auditEntry{Action: "tenant.create", ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name, Outcome: outcomeSuccess,
		TenantID: t.ID, Details: map[string]any{"slug": t.Slug, "provider": t.Provider,
			"quota": map[string]any{"hosts": hosts, "stacks": stacks, "storageBytes": storage, "tenants": t.QuotaTenants}}})
	v, err := h.loadTenantView(ctx)
	if err != nil {
		return nil, err
	}
	return api.CreateTenant201JSONResponse(v.toAPI(t)), nil
}

func (h *handlers) GetTenant(ctx context.Context, req api.GetTenantRequestObject) (api.GetTenantResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	t, err := h.opts.Store.GetTenant(uctx, req.TenantId)
	if err != nil {
		return nil, tenantNotFound(err)
	}
	v, err := h.loadTenantView(ctx)
	if err != nil {
		return nil, err
	}
	base := v.toAPI(t)
	out := api.TenantDetail{Id: base.Id, Name: base.Name, Slug: base.Slug, Status: api.TenantDetailStatus(base.Status),
		ContactEmail: base.ContactEmail, IsDefault: base.IsDefault, CreatedAt: base.CreatedAt, CreatedBy: base.CreatedBy, Admins: base.Admins,
		Addresses: base.Addresses, Quota: base.Quota, Usage: base.Usage, Provider: base.Provider, ParentId: base.ParentId,
		ParentName: base.ParentName}
	tctx := store.WithTenant(uctx, t.ID)
	if out.Hosts, err = h.tenantHosts(tctx); err != nil {
		return nil, err
	}
	if out.Users, err = h.tenantUsers(tctx, t.ID); err != nil {
		return nil, err
	}
	if out.Zones, err = h.tenantZones(tctx); err != nil {
		return nil, err
	}
	events, err := h.opts.Store.ListAudit(tctx, store.AuditFilter{Limit: 50})
	if err != nil {
		return nil, err
	}
	out.Audit = make([]api.TenantAuditEntry, 0, 5)
	for _, e := range events {
		if e.Action == "tenant.switch" || len(out.Audit) == 5 {
			continue // switching views is no event of the tenant's work
		}
		out.Audit = append(out.Audit, tenantAuditEntry(e))
	}
	return api.GetTenant200JSONResponse(out), nil
}

// tenantHosts lists the hosts of the tenant ctx is scoped to.
func (h *handlers) tenantHosts(ctx context.Context) ([]api.TenantHost, error) {
	envs, err := h.opts.Store.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]api.TenantHost, len(envs))
	done := make(chan struct{})
	for i, e := range envs {
		go func() {
			defer func() { done <- struct{}{} }()
			d := h.describeEnvironment(ctx, e)
			th := api.TenantHost{Id: e.ID, Name: e.Name, TenantId: e.TenantID, AssignedAt: e.AssignedAt, Location: d.Location,
				Status: api.TenantHostStatusUnknown, Runtime: "docker"}
			if d.Runtime != nil {
				th.Runtime = string(*d.Runtime)
			}
			switch d.Status {
			case api.EnvironmentStatusOnline:
				th.Status = api.TenantHostStatusOnline
			case api.EnvironmentStatusOffline:
				th.Status = api.TenantHostStatusOffline
			}
			out[i] = th
		}()
	}
	for range envs {
		<-done
	}
	return out, nil
}

// tenantUsers lists the people and service accounts of a tenant.
func (h *handlers) tenantUsers(ctx context.Context, tenant string) ([]api.TenantUser, error) {
	users, err := h.opts.Store.ListUsers(ctx, "")
	if err != nil {
		return nil, err
	}
	bindings, err := h.opts.Store.ListBindings(store.Unscoped(ctx), store.BindingFilter{SubjectType: store.SubjectUser, Role: auth.RoleAdministrator})
	if err != nil {
		return nil, err
	}
	out := make([]api.TenantUser, 0, len(users))
	for _, u := range users {
		out = append(out, toTenantUser(u, tenantAdmin(u, tenant, bindings)))
	}
	slices.SortStableFunc(out, func(a, b api.TenantUser) int {
		switch {
		case a.Admin && !b.Admin:
			return -1
		case b.Admin && !a.Admin:
			return 1
		}
		return 0
	})
	return out, nil
}

func toTenantUser(u store.User, admin bool) api.TenantUser {
	src := api.AuthSourceLocal
	if u.AuthSource == store.AuthSourceExternal {
		src = api.AuthSourceExternal
	}
	return api.TenantUser{Id: u.ID, Username: u.Username, Email: nonEmpty(u.Email), DisplayName: u.DisplayName, Role: u.Role, Kind: api.UserKind(u.Kind),
		Admin: admin, LastLoginAt: u.LastLoginAt, AuthSource: &src}
}

// tenantZones lists the DNS zones of a tenant with the number of route hostnames below each.
func (h *handlers) tenantZones(ctx context.Context) ([]api.TenantZone, error) {
	zones, err := h.opts.Store.ListDNSZones(ctx)
	if err != nil {
		return nil, err
	}
	routes, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]api.TenantZone, 0, len(zones))
	for _, z := range zones {
		names := map[string]bool{}
		for _, r := range routes {
			if r.Hostname == z.Name || strings.HasSuffix(r.Hostname, "."+z.Name) {
				names[r.Hostname] = true
			}
		}
		out = append(out, api.TenantZone{Id: z.ID, Name: z.Name, Mode: z.Mode, Provider: nonEmpty(z.Provider), Hostnames: len(names)})
	}
	return out, nil
}

func (h *handlers) UpdateTenant(ctx context.Context, req api.UpdateTenantRequestObject) (api.UpdateTenantResponseObject, error) {
	p, err := requirePlatform(ctx)
	if err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	t, err := h.opts.Store.GetTenant(uctx, req.TenantId)
	if err != nil {
		return nil, tenantNotFound(err)
	}
	b := req.Body
	changes := map[string]any{}
	if b.Name != nil {
		n, err := validName(*b.Name, "Name")
		if err != nil {
			return nil, err
		}
		if n != t.Name {
			changes["name"] = map[string]any{"from": t.Name, "to": n}
			t.Name = n
		}
	}
	if b.ContactEmail != nil {
		e := strings.TrimSpace(*b.ContactEmail)
		if len(e) > 254 {
			return nil, badRequest("E-Mail-Adresse zu lang")
		}
		t.ContactEmail = e
		changes["contactEmail"] = e
	}
	if b.Status != nil {
		st := string(*b.Status)
		if st != store.TenantActive && st != store.TenantSuspended {
			return nil, badRequest("Status: active oder suspended")
		}
		if st == store.TenantSuspended && t.ID == store.DefaultTenantID {
			return nil, errStatus(http.StatusConflict, "default_tenant", "Den Standard-Mandanten kann man nicht sperren")
		}
		if st != t.Status {
			changes["status"] = map[string]any{"from": t.Status, "to": st}
			t.Status = st
		}
	}
	if b.Provider != nil && *b.Provider != t.Provider {
		switch {
		case *b.Provider && !h.providerEdition():
			return nil, errProviderEdition
		case *b.Provider && (t.ParentID != "" || t.ID == store.DefaultTenantID):
			return nil, badRequest("Unter-Mandanten und der Standard-Mandant können keine Provider sein")
		case !*b.Provider:
			subs, err := h.subTenants(ctx, t.ID)
			if err != nil {
				return nil, err
			}
			if len(subs) > 0 {
				return nil, errStatus(http.StatusConflict, "has_sub_tenants", "Der Provider hat noch Unter-Mandanten")
			}
		}
		changes["provider"] = map[string]any{"from": t.Provider, "to": *b.Provider}
		t.Provider = *b.Provider
	}
	if b.Quota != nil {
		hosts, stacks, storage, err := quotaFromAPI(b.Quota)
		if err != nil {
			return nil, err
		}
		if t.ParentID != "" {
			// The provider distributes its quota; the operator may set it as well, within it.
			prov, err := h.opts.Store.GetTenant(uctx, t.ParentID)
			if err != nil {
				return nil, err
			}
			subs, err := h.subTenants(ctx, prov.ID)
			if err != nil {
				return nil, err
			}
			if err := checkSubQuota(prov, subs, t.ID, hosts, storage); err != nil {
				return nil, err
			}
		}
		tenants := t.QuotaTenants
		if b.Quota.Tenants != nil && t.Provider {
			tenants = max(0, *b.Quota.Tenants)
		}
		changes["quota"] = map[string]any{"from": map[string]any{"hosts": t.QuotaHosts, "stacks": t.QuotaStacks, "storageBytes": t.QuotaStorage,
			"tenants": t.QuotaTenants}, "to": map[string]any{"hosts": hosts, "stacks": stacks, "storageBytes": storage, "tenants": tenants}}
		t.QuotaHosts, t.QuotaStacks, t.QuotaStorage, t.QuotaTenants = hosts, stacks, storage, tenants
	}
	t.UpdatedBy, t.UpdatedAt = p.User.Username, time.Now().UTC()
	if err := h.opts.Store.UpdateTenant(uctx, t); err != nil {
		return nil, tenantNotFound(err)
	}
	action := "tenant.update"
	if s, ok := changes["status"]; ok && s.(map[string]any)["to"] == store.TenantSuspended {
		action = "tenant.suspend"
	}
	h.audit(ctx, auditEntry{Action: action, ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name, Outcome: outcomeSuccess,
		TenantID: t.ID, Details: changes})
	v, err := h.loadTenantView(ctx)
	if err != nil {
		return nil, err
	}
	return api.UpdateTenant200JSONResponse(v.toAPI(t)), nil
}

func (h *handlers) DeleteTenant(ctx context.Context, req api.DeleteTenantRequestObject) (api.DeleteTenantResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	t, err := h.opts.Store.GetTenant(uctx, req.TenantId)
	if err != nil {
		return nil, tenantNotFound(err)
	}
	if t.ID == store.DefaultTenantID {
		return nil, errStatus(http.StatusConflict, "default_tenant", "Den Standard-Mandanten kann man nicht löschen")
	}
	if t.Kind == store.TenantKindCloud {
		return nil, errStatus(http.StatusConflict, "cloud_tenant",
			"Cloud-Mandanten löscht der Shop oder der Betreiber unter Einstellungen › Server › Cloud-Kunden")
	}
	switch err := h.opts.Store.DeleteTenant(uctx, t.ID); {
	case errors.Is(err, store.ErrTenantNotEmpty):
		return nil, errStatus(http.StatusConflict, "tenant_not_empty",
			"Der Mandant hat noch Hosts oder Benutzer. Weise die Hosts einem anderen Mandanten zu und entferne die Benutzer zuerst.")
	case err != nil:
		return nil, tenantNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "tenant.delete", ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name, Outcome: outcomeSuccess})
	return api.DeleteTenant204Response{}, nil
}

// errQuota is the answer when an action would exceed a quota of the tenant.
func errQuota(msg string) error {
	return errStatus(http.StatusConflict, "quota_exceeded", msg)
}

func (h *handlers) AssignTenantHost(ctx context.Context, req api.AssignTenantHostRequestObject) (api.AssignTenantHostResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	t, err := h.opts.Store.GetTenant(uctx, req.TenantId)
	if err != nil {
		return nil, tenantNotFound(err)
	}
	e, err := h.opts.Store.GetEnvironment(uctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	// The engine of the CON10ER server itself (and further sockets on its
	// machine) would give a tenant control over the server: they stay with
	// the default tenant.
	if t.ID != store.DefaultTenantID && (e.Kind == store.EnvironmentLocal || e.Kind == store.EnvironmentSocket) {
		return nil, errStatus(http.StatusConflict, "server_engine",
			"Die Container-Engine des CON10ER-Servers selbst bleibt beim Standard-Mandanten: ein Mandant hätte sonst Zugriff auf den Server.")
	}
	if err := refuseSlot(e); err != nil {
		return nil, err
	}
	if err := h.cloudKeepsHost(uctx, e); err != nil {
		return nil, err
	}
	if h.opts.Cloud.Enabled && e.TenantID != t.ID {
		// Its stacks count in the plan of the customer.
		list, err := h.opts.Store.ListStacks(uctx, e.ID)
		if err != nil {
			return nil, err
		}
		if err := h.checkStackPlan(uctx, t.ID, len(list)); err != nil {
			return nil, err
		}
	}
	from := e.TenantID
	if from != t.ID {
		err := h.checkHostQuota(uctx, t, 1)
		if err == nil {
			err = h.cloudCheckOwnHosts(uctx, t.ID)
		}
		if err != nil {
			h.audit(ctx, auditEntry{Action: "tenant.host.assign", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
				EnvironmentID: e.ID, TenantID: t.ID, Outcome: outcomeDenied, Details: map[string]any{"reason": "quota", "tenant": t.Name}})
			return nil, err
		}
		removed, err := h.opts.Store.AssignEnvironment(uctx, e.ID, t.ID, time.Now().UTC())
		if le := (*store.StackLimitError)(nil); errors.As(err, &le) {
			return nil, errPlanLimit(le.Tenant, "stacks", le.Tenant.LimitStacks, le.Used)
		}
		if errors.Is(err, store.ErrForeignReferences) {
			return nil, errStatus(http.StatusConflict, "foreign_references",
				"Stacks dieses Hosts nutzen Git-Zugangsdaten oder Backup-Richtlinien nutzen Backup-Ziele des bisherigen Mandanten. Ändere diese zuerst.")
		}
		if err != nil {
			return nil, err
		}
		details := map[string]any{"from": from, "to": t.ID, "tenant": t.Name, "removedBindings": removed}
		h.audit(ctx, auditEntry{Action: "tenant.host.assign", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
			EnvironmentID: e.ID, TenantID: t.ID, Outcome: outcomeSuccess, Details: details})
		if from != "" {
			h.audit(ctx, auditEntry{Action: "tenant.host.unassign", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
				TenantID: from, Outcome: outcomeSuccess, Details: details})
		}
	}
	hosts, err := h.tenantHosts(store.WithTenant(uctx, t.ID))
	if err != nil {
		return nil, err
	}
	for _, th := range hosts {
		if th.Id == e.ID {
			return api.AssignTenantHost200JSONResponse(th), nil
		}
	}
	return nil, errNotFound
}

// checkHostQuota refuses n more hosts above the host quota of t and, for a
// sub-tenant, above the quota of its provider (which counts its whole tree).
func (h *handlers) checkHostQuota(ctx context.Context, t store.Tenant, n int) error {
	usage, err := h.opts.Store.TenantUsages(store.Unscoped(ctx))
	if err != nil {
		return err
	}
	if have := usage[t.ID].Hosts; t.QuotaHosts > 0 && have+n > t.QuotaHosts {
		return errQuota(fmt.Sprintf("Das Host-Kontingent von %s ist ausgeschöpft (%d von %d Hosts). Erhöhe zuerst das Kontingent.",
			t.Name, have, t.QuotaHosts))
	}
	prov := t
	if t.ParentID != "" {
		if prov, err = h.opts.Store.GetTenant(store.Unscoped(ctx), t.ParentID); err != nil {
			return nil //nolint:nilerr // no provider row: no provider quota
		}
	}
	if !prov.Provider || prov.QuotaHosts <= 0 {
		return nil
	}
	subs, err := h.subTenants(ctx, prov.ID)
	if err != nil {
		return err
	}
	used, _ := providerUsage(prov, subs, usage)
	if used.Hosts+n > prov.QuotaHosts {
		return errQuota(fmt.Sprintf("Das Host-Kontingent des Providers %s ist ausgeschöpft (%d von %d Hosts).",
			prov.Name, used.Hosts, prov.QuotaHosts))
	}
	return nil
}

// checkStackQuota refuses a new stack on a host above the stack quota of the host's tenant.
func (h *handlers) checkStackQuota(ctx context.Context, envID string) error {
	uctx := store.Unscoped(ctx)
	e, err := h.opts.Store.GetEnvironment(uctx, envID)
	if err != nil {
		return nil // the caller reports unknown hosts
	}
	t, err := h.opts.Store.GetTenant(uctx, e.TenantID)
	if err != nil || t.QuotaStacks <= 0 {
		return nil //nolint:nilerr // no tenant row: no quota
	}
	usage, err := h.opts.Store.TenantUsages(uctx)
	if err != nil {
		return err
	}
	if have := usage[t.ID].Stacks; have >= t.QuotaStacks {
		return errQuota(fmt.Sprintf("Das Stack-Kontingent des Mandanten %s ist ausgeschöpft (%d von %d Stacks). "+
			"Ein Plattform-Admin kann es unter Mandanten erhöhen.", t.Name, have, t.QuotaStacks))
	}
	return nil
}

func (h *handlers) ListTenantUsers(ctx context.Context, req api.ListTenantUsersRequestObject) (api.ListTenantUsersResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), req.TenantId)
	if err != nil {
		return nil, tenantNotFound(err)
	}
	users, err := h.tenantUsers(store.WithTenant(ctx, t.ID), t.ID)
	if err != nil {
		return nil, err
	}
	return api.ListTenantUsers200JSONResponse(users), nil
}

func (h *handlers) CreateTenantUser(ctx context.Context, req api.CreateTenantUserRequestObject) (api.CreateTenantUserResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), req.TenantId)
	if err != nil {
		return nil, tenantNotFound(err)
	}
	body := *req.Body
	body.TenantId = &t.ID
	res, err := h.CreateUser(ctx, api.CreateUserRequestObject{Body: &body})
	if err != nil {
		return nil, err
	}
	return api.CreateTenantUser201JSONResponse(res.(api.CreateUser201JSONResponse)), nil
}

// InterfaceAddr is an address on an interface of the CON10ER server.
type InterfaceAddr struct {
	IP        netip.Addr
	Prefix    int
	Interface string
}

func systemInterfaceAddrs() ([]InterfaceAddr, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []InterfaceAddr
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || containerInterface(i.Name) {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if !ok {
				continue
			}
			ones, _ := n.Mask.Size()
			out = append(out, InterfaceAddr{IP: ip.Unmap(), Prefix: ones, Interface: i.Name})
		}
	}
	return out, nil
}

// containerInterface reports interfaces of container engines and VPNs on
// the server (bridges, veth pairs, overlays); their addresses are not public.
func containerInterface(name string) bool {
	for _, p := range []string{"docker", "br-", "veth", "cni", "flannel", "cali", "virbr", "podman", "lxc", "vxlan", "weave", "kube-", "wg", "tailscale", "zt"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// serverAddresses returns the global addresses of the server's interfaces.
func (h *handlers) serverAddresses() []InterfaceAddr {
	list := systemInterfaceAddrs
	if h.opts.InterfaceAddrs != nil {
		list = h.opts.InterfaceAddrs
	}
	all, err := list()
	if err != nil {
		h.log.Warn("read interface addresses", "error", err)
		return nil
	}
	return slices.DeleteFunc(all, func(a InterfaceAddr) bool { return !a.IP.IsGlobalUnicast() })
}

func family(ip netip.Addr) string {
	if ip.Is4() {
		return "ipv4"
	}
	return "ipv6"
}

// checkAddresses records for every stored address whether it is on an
// interface of the server.
func (h *handlers) checkAddresses(ctx context.Context) ([]InterfaceAddr, error) {
	server := h.serverAddresses()
	addrs, err := h.opts.Store.ListTenantAddresses(ctx, "")
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for _, a := range addrs {
		ip, _ := netip.ParseAddr(a.IP)
		status, iface := store.AddressMissing, ""
		for _, s := range server {
			if s.IP == ip {
				status, iface = store.AddressOK, s.Interface
				break
			}
		}
		if err := h.opts.Store.SetTenantAddressCheck(ctx, a.ID, status, iface, now); err != nil {
			return nil, err
		}
	}
	return server, nil
}

func (h *handlers) addressList(ctx context.Context, server []InterfaceAddr) (api.TenantAddressList, error) {
	v, err := h.loadTenantView(ctx)
	if err != nil {
		return api.TenantAddressList{}, err
	}
	stored, err := h.opts.Store.ListTenantAddresses(ctx, "")
	if err != nil {
		return api.TenantAddressList{}, err
	}
	out := api.TenantAddressList{Addresses: make([]api.TenantAddress, 0, len(stored)), Server: []api.ServerAddress{}, CheckedAt: time.Now().UTC()}
	byIP := map[string]string{}
	for _, a := range stored {
		out.Addresses = append(out.Addresses, toAPIAddress(a, v.tenants[a.TenantID].Name))
		byIP[a.IP] = a.ID
	}
	seen := map[string]bool{}
	edgeOn := h.ingressMode(ctx) == IngressEdge
	for _, s := range server {
		key := s.Interface + "/" + family(s.IP)
		sa := api.ServerAddress{Ip: s.IP.String(), Family: api.ServerAddressFamily(family(s.IP)), Interface: s.Interface,
			Prefix: ptr(s.Prefix), Primary: !seen[key], AddressId: nonEmpty(byIP[s.IP.String()])}
		seen[key] = true
		switch {
		case !sa.Primary && sa.AddressId == nil:
			sa.EdgePorts = ptr(api.ServerAddressEdgePorts("free"))
		case !edgeOn:
			sa.EdgePorts = ptr(api.ServerAddressEdgePorts("unchecked"))
			sa.EdgePortsError = ptr("CON10ER Edge ist nicht der Eingang")
		default:
			sa.EdgePorts = ptr(api.ServerAddressEdgePorts("unchecked"))
			if c, ok := h.edgePortResult(s.IP); ok {
				sa.EdgePorts = ptr(api.ServerAddressEdgePorts("failed"))
				if c.ok {
					sa.EdgePorts = ptr(api.ServerAddressEdgePorts("ok"))
				}
				sa.EdgePortsError = nonEmpty(c.err)
			}
		}
		out.Server = append(out.Server, sa)
	}
	return out, nil
}

func (h *handlers) ListTenantAddresses(ctx context.Context, _ api.ListTenantAddressesRequestObject) (api.ListTenantAddressesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.PlatformAdmin() {
		// Everyone else reads the own IPs of their tenant (Einstellungen › Mandant › Eigene IP,
		// 0.6.0); only the operator changes them and sees the server's interfaces.
		return h.ownTenantAddresses(ctx, p)
	}
	uctx := store.Unscoped(ctx)
	out, err := h.addressList(uctx, h.serverAddresses())
	if err != nil {
		return nil, err
	}
	return api.ListTenantAddresses200JSONResponse(out), nil
}

// ownTenantAddresses lists the addresses of the principal's tenant, without the server's.
func (h *handlers) ownTenantAddresses(ctx context.Context, p *principal) (api.ListTenantAddressesResponseObject, error) {
	tenant := p.Grants.Tenant()
	if tenant == "" {
		tenant = store.DefaultTenantID
	}
	uctx := store.Unscoped(ctx)
	stored, err := h.opts.Store.ListTenantAddresses(uctx, tenant)
	if err != nil {
		return nil, err
	}
	name := tenant
	if t, err := h.opts.Store.GetTenant(uctx, tenant); err == nil {
		name = t.Name
	}
	out := api.TenantAddressList{Addresses: make([]api.TenantAddress, 0, len(stored)), Server: []api.ServerAddress{}, CheckedAt: time.Now().UTC()}
	for _, a := range stored {
		out.Addresses = append(out.Addresses, toAPIAddress(a, name))
	}
	return api.ListTenantAddresses200JSONResponse(out), nil
}

func (h *handlers) CheckTenantAddresses(ctx context.Context, _ api.CheckTenantAddressesRequestObject) (api.CheckTenantAddressesResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	server, err := h.checkAddresses(uctx)
	if err != nil {
		return nil, err
	}
	if h.ingressMode(uctx) == IngressEdge {
		h.checkEdgePorts(ctx, server)
	}
	out, err := h.addressList(uctx, server)
	if err != nil {
		return nil, err
	}
	return api.CheckTenantAddresses200JSONResponse(out), nil
}

func (h *handlers) CreateTenantAddress(ctx context.Context, req api.CreateTenantAddressRequestObject) (api.CreateTenantAddressResponseObject, error) {
	p, err := requirePlatform(ctx)
	if err != nil {
		return nil, err
	}
	if !h.license().Has(licTenantIPs) {
		return nil, errStatus(http.StatusForbidden, "tenant_ips_not_licensed",
			"Eigene IP-Adressen pro Mandant gehören zur Edition Provider. Ohne sie nutzen alle Mandanten die IP des Servers.")
	}
	uctx := store.Unscoped(ctx)
	t, err := h.opts.Store.GetTenant(uctx, req.Body.TenantId)
	if err != nil {
		return nil, tenantNotFound(err)
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(req.Body.Ip))
	if err != nil || ip.Zone() != "" {
		return nil, badRequest("Keine gültige IP-Adresse")
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() {
		return nil, badRequest("Nur öffentliche (globale) Adressen, keine Loopback-, Link-Local- oder Multicast-Adressen")
	}
	a := store.TenantAddress{ID: uuid.NewString(), TenantID: t.ID, IP: ip.String(), Family: family(ip), CheckStatus: store.AddressUnchecked,
		CreatedBy: p.User.Username, CreatedAt: time.Now().UTC()}
	if err := h.opts.Store.CreateTenantAddress(uctx, a); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Diese Adresse gehört schon einem Mandanten")
		}
		return nil, err
	}
	if _, err := h.checkAddresses(uctx); err != nil {
		return nil, err
	}
	a, err = h.opts.Store.GetTenantAddress(uctx, a.ID)
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "tenant.address.create", ResourceType: "tenant_address", ResourceID: a.ID, ResourceName: a.IP,
		TenantID: t.ID, Outcome: outcomeSuccess, Details: map[string]any{"tenant": t.Name, "check": a.CheckStatus}})
	return api.CreateTenantAddress201JSONResponse(toAPIAddress(a, t.Name)), nil
}

func (h *handlers) UpdateTenantAddress(ctx context.Context, req api.UpdateTenantAddressRequestObject) (api.UpdateTenantAddressResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	a, err := h.opts.Store.GetTenantAddress(uctx, req.AddressId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Adresse nicht gefunden")
		}
		return nil, err
	}
	t, err := h.opts.Store.GetTenant(uctx, req.Body.TenantId)
	if err != nil {
		return nil, tenantNotFound(err)
	}
	if err := h.opts.Store.UpdateTenantAddress(uctx, a.ID, t.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "tenant.address.assign", ResourceType: "tenant_address", ResourceID: a.ID, ResourceName: a.IP,
		TenantID: t.ID, Outcome: outcomeSuccess, Details: map[string]any{"from": a.TenantID, "to": t.ID, "tenant": t.Name}})
	a.TenantID = t.ID
	return api.UpdateTenantAddress200JSONResponse(toAPIAddress(a, t.Name)), nil
}

func (h *handlers) DeleteTenantAddress(ctx context.Context, req api.DeleteTenantAddressRequestObject) (api.DeleteTenantAddressResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	a, err := h.opts.Store.GetTenantAddress(uctx, req.AddressId)
	if err == nil {
		err = h.opts.Store.DeleteTenantAddress(uctx, a.ID)
	}
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Adresse nicht gefunden")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "tenant.address.delete", ResourceType: "tenant_address", ResourceID: a.ID, ResourceName: a.IP,
		TenantID: a.TenantID, Outcome: outcomeSuccess})
	return api.DeleteTenantAddress204Response{}, nil
}

// tenantAuditEntry is one line of the audit box on the tenant page, with the
// outcome so that refused or failed attempts do not read like done work.
func tenantAuditEntry(e store.AuditEvent) api.TenantAuditEntry {
	e, states := e.Masked()
	var d struct {
		Platform bool   `json:"platform"`
		Reason   string `json:"reason"`
	}
	_ = json.Unmarshal([]byte(e.Details), &d)
	out := api.TenantAuditEntry{At: e.At, ActorName: e.ActorName, ActorType: nonEmpty(e.ActorType), Action: e.Action,
		ResourceName: nonEmpty(e.ResourceName), Platform: ptr(d.Platform), Reason: nonEmpty(d.Reason),
		Personal: ptr(apiDataStates(states))}
	switch e.Outcome {
	case outcomeFailure, outcomeDenied:
		out.Outcome = ptr(api.TenantAuditEntryOutcome(e.Outcome))
	default:
		out.Outcome = ptr(api.TenantAuditEntryOutcomeSuccess)
	}
	return out
}
