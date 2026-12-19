package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/store"
)

// Provider (0.6.0): a tenant can be a provider with sub-tenants. The
// operator marks it (Provider edition) and sets its quota; the provider's
// administrators create sub-tenants, distribute the quota among them and
// switch between their provider and its sub-tenants, nowhere else.

// providerEdition reports whether the licence includes providers.
func (h *handlers) providerEdition() bool {
	if h.lic == nil {
		return false
	}
	switch h.lic.Edition() {
	case license.EditionProvider, license.EditionOperator:
		return true
	}
	return false
}

var errProviderEdition = errStatus(http.StatusForbidden, "license_required",
	"Provider mit Unter-Mandanten gehören zur Provider-Edition. Lizenz: Einstellungen › Server › Lizenz.")

// requireProvider returns the principal and the provider tenant it administers.
func (h *handlers) requireProvider(ctx context.Context) (*principal, store.Tenant, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, store.Tenant{}, err
	}
	if p.Grants.MFASetupRequired {
		return nil, store.Tenant{}, errMFASetupRequired
	}
	var id string
	if p.View != nil {
		// A provider view acts as the provider's administrators.
		if p.View.S.Kind == store.ViewAsProvider {
			id = p.View.S.TenantID
		}
	} else if id, err = h.opts.Auth.ProviderOf(ctx, p.User); err != nil {
		return nil, store.Tenant{}, err
	}
	if id == "" {
		return nil, store.Tenant{}, errStatus(http.StatusForbidden, "forbidden", "Nur für Administratoren eines Providers")
	}
	t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), id)
	if err != nil {
		return nil, store.Tenant{}, tenantNotFound(err)
	}
	return p, t, nil
}

// subTenants returns the sub-tenants of a provider.
func (h *handlers) subTenants(ctx context.Context, provider string) ([]store.Tenant, error) {
	ts, err := h.opts.Store.ListTenants(store.Unscoped(ctx))
	if err != nil {
		return nil, err
	}
	var out []store.Tenant
	for _, t := range ts {
		if t.ParentID == provider {
			out = append(out, t)
		}
	}
	return out, nil
}

// providerUsage sums what a provider and its sub-tenants use, and what the
// sub-tenants were given.
func providerUsage(prov store.Tenant, subs []store.Tenant, usage map[string]store.TenantUsage) (used, given api.ProviderQuota) {
	used.Tenants = len(subs)
	used.Hosts, used.StorageBytes = usage[prov.ID].Hosts, usage[prov.ID].StorageBytes
	for _, s := range subs {
		used.Hosts += usage[s.ID].Hosts
		used.StorageBytes += usage[s.ID].StorageBytes
		given.Hosts += s.QuotaHosts
		given.StorageBytes += s.QuotaStorage
	}
	return used, given
}

func (h *handlers) GetProviderOverview(ctx context.Context, _ api.GetProviderOverviewRequestObject) (api.GetProviderOverviewResponseObject, error) {
	_, prov, err := h.requireProvider(ctx)
	if err != nil {
		return nil, err
	}
	v, err := h.loadTenantView(ctx)
	if err != nil {
		return nil, err
	}
	subs, err := h.subTenants(ctx, prov.ID)
	if err != nil {
		return nil, err
	}
	used, _ := providerUsage(prov, subs, v.usage)
	out := api.ProviderOverview{Provider: v.toAPI(prov), SubTenants: make([]api.Tenant, 0, len(subs)), Usage: used,
		Quota:    api.ProviderQuota{Tenants: prov.QuotaTenants, Hosts: prov.QuotaHosts, StorageBytes: prov.QuotaStorage},
		Branding: ptr(h.license().Has(license.CustomBranding))}
	for _, s := range subs {
		out.SubTenants = append(out.SubTenants, v.toAPI(s))
	}
	return api.GetProviderOverview200JSONResponse(out), nil
}

// checkSubQuota refuses quotas of a sub-tenant that do not fit into what the
// provider has left (0 for a sub-tenant means "as much as the provider has").
func checkSubQuota(prov store.Tenant, subs []store.Tenant, self string, hosts int, storage int64) error {
	var givenHosts int
	var givenStorage int64
	for _, s := range subs {
		if s.ID == self {
			continue
		}
		givenHosts += s.QuotaHosts
		givenStorage += s.QuotaStorage
	}
	if prov.QuotaHosts > 0 {
		if hosts == 0 {
			return errQuota(fmt.Sprintf("%s hat ein Host-Kontingent von %d: gib dem Unter-Mandanten eine Zahl ab 1.", prov.Name, prov.QuotaHosts))
		}
		if givenHosts+hosts > prov.QuotaHosts {
			return errQuota(fmt.Sprintf("Das Host-Kontingent von %s reicht nicht: %d von %d Hosts sind schon verteilt.",
				prov.Name, givenHosts, prov.QuotaHosts))
		}
	}
	if prov.QuotaStorage > 0 {
		if storage == 0 {
			return errQuota(fmt.Sprintf("%s hat ein Speicher-Kontingent: gib dem Unter-Mandanten eine Größe.", prov.Name))
		}
		if givenStorage+storage > prov.QuotaStorage {
			return errQuota(fmt.Sprintf("Das Speicher-Kontingent von %s reicht nicht.", prov.Name))
		}
	}
	return nil
}

// createSubTenant creates a sub-tenant of prov (licence, provider quota).
func (h *handlers) createSubTenant(ctx context.Context, p *principal, prov store.Tenant, b api.TenantInput) (store.Tenant, error) {
	if !prov.Provider {
		return store.Tenant{}, badRequest("Dieser Mandant ist kein Provider")
	}
	if !h.providerEdition() {
		return store.Tenant{}, errProviderEdition
	}
	name, err := validName(b.Name, "Name")
	if err != nil {
		return store.Tenant{}, err
	}
	slug := tenantSlug(name)
	if b.Slug != nil && strings.TrimSpace(*b.Slug) != "" {
		slug = strings.TrimSpace(*b.Slug)
	}
	if !slugRE.MatchString(slug) {
		return store.Tenant{}, badRequest("Kennung: 1–48 Zeichen, Kleinbuchstaben, Ziffern und Bindestrich")
	}
	hosts, stacks, storage, err := quotaFromAPI(b.Quota)
	if err != nil {
		return store.Tenant{}, err
	}
	uctx := store.Unscoped(ctx)
	ts, err := h.opts.Store.ListTenants(uctx)
	if err != nil {
		return store.Tenant{}, err
	}
	if limit := h.license().Limit(licMaxTenants); limit >= 0 && len(ts) >= limit {
		return store.Tenant{}, errStatus(http.StatusConflict, "tenant_limit",
			fmt.Sprintf("Die Lizenz erlaubt %d Mandanten; alle sind angelegt.", limit))
	}
	subs, err := h.subTenants(ctx, prov.ID)
	if err != nil {
		return store.Tenant{}, err
	}
	if prov.QuotaTenants > 0 && len(subs) >= prov.QuotaTenants {
		return store.Tenant{}, errQuota(fmt.Sprintf("Das Kontingent von %s erlaubt %d Unter-Mandanten; alle sind angelegt.",
			prov.Name, prov.QuotaTenants))
	}
	if err := checkSubQuota(prov, subs, "", hosts, storage); err != nil {
		return store.Tenant{}, err
	}
	now := time.Now().UTC()
	by := actorName(ctx)
	t := store.Tenant{ID: uuid.NewString(), Name: name, Slug: slug, QuotaHosts: hosts, QuotaStacks: stacks, QuotaStorage: storage,
		Status: store.TenantActive, ContactEmail: strings.TrimSpace(deref(b.ContactEmail)), CreatedBy: by, CreatedAt: now,
		UpdatedBy: by, UpdatedAt: now, ParentID: prov.ID}
	if len(t.ContactEmail) > 254 {
		return store.Tenant{}, badRequest("E-Mail-Adresse zu lang")
	}
	if err := h.opts.Store.CreateTenant(uctx, t); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return store.Tenant{}, errStatus(http.StatusConflict, "conflict", "Ein Mandant mit dieser Kennung existiert bereits")
		}
		return store.Tenant{}, err
	}
	h.applyShareDefaults(ctx, t.ID)
	h.applyModuleTemplate(ctx, t.ID)
	details := map[string]any{"slug": t.Slug, "provider": prov.Name, "providerId": prov.ID,
		"quota": map[string]any{"hosts": hosts, "stacks": stacks, "storageBytes": storage}}
	h.audit(ctx, auditEntry{Action: "tenant.create", ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name, Outcome: outcomeSuccess,
		TenantID: t.ID, Details: details})
	if p.Grants.Tenant() != prov.ID {
		// In the provider's own audit log as well.
		h.audit(ctx, auditEntry{Action: "tenant.create", ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name,
			Outcome: outcomeSuccess, TenantID: prov.ID, Details: details})
	}
	return t, nil
}

func (h *handlers) CreateSubTenant(ctx context.Context, req api.CreateSubTenantRequestObject) (api.CreateSubTenantResponseObject, error) {
	p, prov, err := h.requireProvider(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.createSubTenant(ctx, p, prov, *req.Body)
	if err != nil {
		return nil, err
	}
	v, err := h.loadTenantView(ctx)
	if err != nil {
		return nil, err
	}
	return api.CreateSubTenant201JSONResponse(v.toAPI(t)), nil
}

// ownSubTenant returns a sub-tenant of prov or not found.
func (h *handlers) ownSubTenant(ctx context.Context, prov store.Tenant, id string) (store.Tenant, error) {
	t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), id)
	if err != nil || t.ParentID != prov.ID {
		return store.Tenant{}, errTenantNotFound
	}
	return t, nil
}

func (h *handlers) UpdateSubTenant(ctx context.Context, req api.UpdateSubTenantRequestObject) (api.UpdateSubTenantResponseObject, error) {
	_, prov, err := h.requireProvider(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.ownSubTenant(ctx, prov, req.TenantId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if b.Provider != nil && *b.Provider {
		return nil, errStatus(http.StatusForbidden, "forbidden", "Unter-Mandanten können keine Provider sein")
	}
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
		if st != t.Status {
			changes["status"] = map[string]any{"from": t.Status, "to": st}
			t.Status = st
		}
	}
	if b.Quota != nil {
		hosts, stacks, storage, err := quotaFromAPI(b.Quota)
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
		changes["quota"] = map[string]any{"from": map[string]any{"hosts": t.QuotaHosts, "stacks": t.QuotaStacks, "storageBytes": t.QuotaStorage},
			"to": map[string]any{"hosts": hosts, "stacks": stacks, "storageBytes": storage}}
		t.QuotaHosts, t.QuotaStacks, t.QuotaStorage = hosts, stacks, storage
	}
	t.UpdatedBy, t.UpdatedAt = actorName(ctx), time.Now().UTC()
	if err := h.opts.Store.UpdateTenant(store.Unscoped(ctx), t); err != nil {
		return nil, tenantNotFound(err)
	}
	action := "tenant.update"
	if s, ok := changes["status"]; ok && s.(map[string]any)["to"] == store.TenantSuspended {
		action = "tenant.suspend"
	}
	changes["provider"] = prov.Name
	h.audit(ctx, auditEntry{Action: action, ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name, Outcome: outcomeSuccess,
		TenantID: t.ID, Details: changes})
	v, err := h.loadTenantView(ctx)
	if err != nil {
		return nil, err
	}
	return api.UpdateSubTenant200JSONResponse(v.toAPI(t)), nil
}

func (h *handlers) CreateSubTenantUser(ctx context.Context, req api.CreateSubTenantUserRequestObject) (api.CreateSubTenantUserResponseObject, error) {
	p, prov, err := h.requireProvider(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.ownSubTenant(ctx, prov, req.TenantId)
	if err != nil {
		return nil, err
	}
	// The provider's administrators administer the sub-tenant: create the user there with
	// their permissions in it (never more than an administrator of the sub-tenant).
	sp := *p
	if p.View == nil {
		g, err := h.opts.Auth.GrantsIn(ctx, p.User, nil, t.ID)
		if err != nil {
			return nil, err
		}
		if g.Tenant() != t.ID {
			return nil, errForbidden
		}
		sp.Grants = g
	} else {
		// In a provider view: the view's permissions in that sub-tenant.
		sv := p.View.S
		sv.ActiveTenantID = t.ID
		g, _, err := h.viewGrants(ctx, sv, p.View.Operator)
		if err != nil {
			return nil, errForbidden
		}
		sp.Grants = g
	}
	body := *req.Body
	body.TenantId = nil
	sctx := store.WithTenant(context.WithValue(ctx, ctxPrincipal, &sp), t.ID)
	res, err := h.CreateUser(sctx, api.CreateUserRequestObject{Body: &body})
	if err != nil {
		return nil, err
	}
	return api.CreateSubTenantUser201JSONResponse(res.(api.CreateUser201JSONResponse)), nil
}
