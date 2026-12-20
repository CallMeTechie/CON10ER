package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/store"
)

// Scanner modules (0.9.0): the licence of the installation enables the
// modules and holds their scan quota; the operator offers them to tenants
// (free, flat rate, per scan, no access); tenants book them. Every counted
// scan is recorded in scan_module_usage: the quota of the licence counts
// all tenants together, the bill of a tenant its own per-scan scans plus
// the flat rates. CON10ER collects no money; the operator exports the
// month.

// Server settings of the modules.
const (
	settingModEmptyQuota = "scanmods.empty_quota"
	settingModTemplate   = "scanmods.template"
	settingModQuotaSince = "scanmods.quota_since"
	settingModNotified   = "scanmods.quota_notified"
)

// Notification events of the modules.
const (
	eventScanModuleQuota     = "scan.module.quota"
	eventScanModuleUnchecked = "scan.module.unchecked"
)

// moduleGateMu serialises the quota decision and the usage record.
var moduleGateMu sync.Mutex

var errModuleUnknown = errStatus(http.StatusNotFound, "not_found", "Unbekanntes Scanner-Modul")

func paidModule(m string) (string, error) {
	if !scanmods.IsPaid(m) {
		return "", errModuleUnknown
	}
	return m, nil
}

// moduleLicence is the state of a module in the licence.
type moduleLicence struct {
	licensed bool
	source   string // licence, addon, both, none
	quota    int
	used     int
	overdraf int
	since    time.Time
}

func (h *handlers) quotaSince(ctx context.Context, module string, quota int, now time.Time) time.Time {
	uctx := store.Unscoped(ctx)
	m := map[string]string{}
	if v, err := h.opts.Store.GetSetting(uctx, settingModQuotaSince); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &m)
	}
	if quota < 0 {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, m[module]); err == nil {
		return scanmods.QuotaSince(t, now)
	}
	m[module] = now.UTC().Format(time.RFC3339)
	b, _ := json.Marshal(m)
	_ = h.opts.Store.SetSetting(uctx, settingModQuotaSince, string(b))
	return now
}

// moduleLicenceState reads flag and quota of a module and counts its usage.
func (h *handlers) moduleLicenceState(ctx context.Context, module string, now time.Time) (moduleLicence, error) {
	l := h.licenseLimits()
	out := moduleLicence{licensed: l.Has(scanmods.LicenceFlag(module)), quota: l.Limit(scanmods.QuotaKey(module)), source: "none"}
	if !out.licensed {
		return out, nil
	}
	out.source = h.moduleSource(ctx, module)
	out.since = h.quotaSince(ctx, module, out.quota, now)
	if out.quota == -1 {
		out.since = scanmods.MonthStart(now)
	}
	uctx := store.Unscoped(ctx)
	var err error
	if out.used, err = h.opts.Store.CountModuleUsage(uctx, store.ModuleUsageFilter{Module: module, Since: out.since, CountedOnly: true}); err != nil {
		return out, err
	}
	out.overdraf, err = h.opts.Store.CountModuleUsage(uctx, store.ModuleUsageFilter{Module: module, Since: out.since, CountedOnly: true,
		OverdraftOnly: true})
	return out, err
}

func (l moduleLicence) toAPI(module string) api.ScanModuleLicence {
	src := l.source
	if src == "" {
		src = "none"
	}
	out := api.ScanModuleLicence{Module: api.ScanModuleKey(module), Licensed: l.licensed, Kind: "none", Quota: l.quota, Used: l.used,
		Remaining: -1, OverdraftUsed: l.overdraf, Source: ptr(api.ScanModuleLicenceSource(src))}
	if !l.licensed {
		out.Quota, out.Remaining = 0, 0
		return out
	}
	if !l.since.IsZero() {
		out.Since = ptr(l.since)
	}
	if l.quota == -1 {
		out.Kind = "flat"
		return out
	}
	out.Kind = "packs"
	out.Remaining = max(l.quota-l.used, 0)
	out.Level = scanmods.QuotaLevel(l.quota, l.used)
	return out
}

func (h *handlers) emptyQuotaSetting(ctx context.Context) string {
	if v, err := h.opts.Store.GetSetting(store.Unscoped(ctx), settingModEmptyQuota); err == nil && v == scanmods.EmptyUnchecked {
		return v
	}
	return scanmods.EmptyOverdraft
}

// moduleOffer returns the offer of a module for a tenant (nil: none).
func (h *handlers) moduleOffer(ctx context.Context, tenant, module string) (*store.ModuleOffer, error) {
	o, err := h.opts.Store.GetModuleOffer(store.Unscoped(ctx), tenant, module)
	if isStoreNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// tenantMonth sums what a tenant's per-scan usage of a module costs in the month of now.
func (h *handlers) tenantMonth(ctx context.Context, tenant, module string, now time.Time) (scans, billable, assistant, cents int, err error) {
	list, err := h.opts.Store.ListModuleUsage(store.Unscoped(ctx), store.ModuleUsageFilter{TenantID: tenant, Module: module,
		Since: scanmods.MonthStart(now), Until: scanmods.NextMonth(now)})
	if err != nil {
		return 0, 0, 0, 0, err
	}
	for _, u := range list {
		scans++
		if u.Source == scanmods.SourceAssistant {
			assistant++
		}
		if u.Billable {
			billable++
			cents += u.PriceCents
		}
	}
	return scans, billable, assistant, cents, nil
}

// moduleScanCtx describes one scan for the gate.
type moduleScanCtx struct {
	tenant, module, source string
	envID, targetID        string
	targetName             string
	freeRecheck            bool
}

// gateModule decides about a scan without recording it.
func (h *handlers) gateModule(ctx context.Context, s moduleScanCtx, now time.Time) (scanmods.Decision, error) {
	lic, err := h.moduleLicenceState(ctx, s.module, now)
	if err != nil {
		return scanmods.Decision{}, err
	}
	in := scanmods.GateInput{Module: s.module, Source: s.source, Licensed: lic.licensed, Quota: lic.quota, Used: lic.used,
		EmptyQuota: h.emptyQuotaSetting(ctx), OwnTenant: s.tenant == store.DefaultTenantID, FreeRecheck: s.freeRecheck, Now: now}
	if !in.OwnTenant {
		if in.Offer, err = h.moduleOffer(ctx, s.tenant, s.module); err != nil {
			return scanmods.Decision{}, err
		}
		if in.Offer != nil && in.Offer.Mode == store.ModuleModePerScan {
			if _, _, _, in.MonthBilledCents, err = h.tenantMonth(ctx, s.tenant, s.module, now); err != nil {
				return scanmods.Decision{}, err
			}
		}
	}
	return scanmods.Gate(in), nil
}

// admitModuleScan decides about a scan and records it when it runs. The
// returned usage ID links the record to its run.
func (h *handlers) admitModuleScan(ctx context.Context, s moduleScanCtx, by string) (scanmods.Decision, string, error) {
	moduleGateMu.Lock()
	defer moduleGateMu.Unlock()
	now := time.Now().UTC()
	d, err := h.gateModule(ctx, s, now)
	if err != nil || !d.Allowed {
		if err == nil && d.Unchecked {
			h.notifyUnchecked(ctx, s, d)
		}
		return d, "", err
	}
	u := store.ModuleUsage{ID: uuid.NewString(), TenantID: s.tenant, Module: s.module, EnvironmentID: s.envID, TargetID: s.targetID,
		TargetName: s.targetName, Source: s.source, Billable: d.Billable, Overdraft: d.Overdraft, FreeReason: d.FreeReason,
		PriceCents: d.PriceCents, CreatedAt: now, CreatedBy: by}
	if err := h.opts.Store.AddModuleUsage(store.Unscoped(ctx), u); err != nil {
		return d, "", err
	}
	if d.Counted {
		h.checkQuotaLevel(ctx, s.module, now)
	}
	return d, u.ID, nil
}

// checkQuotaLevel notifies once when 80 % and 100 % of a quota are used.
func (h *handlers) checkQuotaLevel(ctx context.Context, module string, now time.Time) {
	lic, err := h.moduleLicenceState(ctx, module, now)
	if err != nil || lic.quota <= 0 {
		return
	}
	level := scanmods.QuotaLevel(lic.quota, lic.used)
	if level == 0 {
		return
	}
	uctx := store.Unscoped(ctx)
	marks := map[string]string{}
	if v, err := h.opts.Store.GetSetting(uctx, settingModNotified); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &marks)
	}
	marker := fmt.Sprintf("%d:%d:%s", level, lic.quota, lic.since.Format("2006-01-02"))
	if marks[module] == marker {
		return
	}
	marks[module] = marker
	b, _ := json.Marshal(marks)
	_ = h.opts.Store.SetSetting(uctx, settingModNotified, string(b))
	name := scanmods.Name(module)
	m := message{event: eventScanModuleQuota, severity: sevWarning, link: "/settings/server/scan-modules",
		title: fmt.Sprintf("%s: %d %% des Kontingents verbraucht", name, level),
		body:  fmt.Sprintf("%d von %d Scans der Lizenz sind verbraucht. Neue Scan-Pakete gibt es im CON10ER-Shop.", lic.used, lic.quota)}
	if level == 100 {
		m.severity = sevError
		m.title = name + ": Kontingent aufgebraucht"
		if h.emptyQuotaSetting(ctx) == scanmods.EmptyOverdraft {
			m.body += fmt.Sprintf(" Prüfungen beim Deploy laufen bis %d Scans weiter (+%d %%), danach ohne Prüfung.",
				scanmods.OverdraftLimit(lic.quota), scanmods.OverdraftPercent)
		} else {
			m.body += " Deploys laufen jetzt ohne diese Prüfung."
		}
	}
	h.notify(store.Unscoped(ctx), "", m)
}

func (h *handlers) notifyUnchecked(ctx context.Context, s moduleScanCtx, d scanmods.Decision) {
	h.notify(ctx, s.envID, message{event: eventScanModuleUnchecked, severity: sevWarning, link: "/scans",
		title: scanmods.Name(s.module) + ": " + s.targetName + " nicht geprüft", body: d.Message})
}

// moduleSource is the source of a scan started in ctx.
func moduleSource(ctx context.Context) string {
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return scanmods.SourceAssistant
	}
	return scanmods.SourceManual
}

// shopModulesURL is the module page of the shop for the licence.
func (h *handlers) shopModulesURL() string {
	base := strings.TrimRight(h.opts.License.ShopURL, "/")
	if base == "" {
		base = defaultShopURL
	}
	q := url.Values{"tab": {"module"}}
	if h.opts.PublicURL != "" {
		q.Set("return", strings.TrimRight(h.opts.PublicURL, "/")+"/settings/server/scan-modules")
	}
	return base + "/de/konto?" + q.Encode()
}

// moduleInfo describes a module for a tenant.
func (h *handlers) moduleInfo(ctx context.Context, tenant, module string, now time.Time) (api.ScanModuleInfo, error) {
	out := api.ScanModuleInfo{Key: api.ScanModuleKey(module), Name: scanmods.Name(module), Month: api.ScanModuleMonth{},
		Access: api.ScanModuleAccess{Mode: "none"}, Licence: api.ScanModuleLicence{Module: api.ScanModuleKey(module), Kind: "none"}}
	switch {
	case module == scanmods.Images:
		out.Included, out.Licensed, out.Usable = true, true, true
		out.Access.Mode = "included"
		out.Licence.Kind, out.Licence.Quota, out.Licence.Remaining = "flat", -1, -1
		return out, nil
	case !scanmods.IsPaid(module):
		out.Soon = true
		return out, nil
	}
	lic, err := h.moduleLicenceState(ctx, module, now)
	if err != nil {
		return out, err
	}
	out.Licensed, out.Licence = lic.licensed, lic.toAPI(module)
	own := tenant == store.DefaultTenantID
	if own {
		out.Access = api.ScanModuleAccess{Mode: "free", Booked: true, AlwaysFree: ptr(true)}
	} else {
		o, err := h.moduleOffer(ctx, tenant, module)
		if err != nil {
			return out, err
		}
		if o != nil {
			out.Access = api.ScanModuleAccess{Mode: api.ScanModuleMode(o.Mode), PriceCents: o.PriceCents, Booked: scanmods.Booked(o, now),
				BookedAt: o.BookedAt, BookedBy: nonEmpty(o.BookedBy), CancelAt: o.CancelAt, MonthlyCapCents: o.MonthlyCapCents}
		}
	}
	scans, billable, assistant, cents, err := h.tenantMonth(ctx, tenant, module, now)
	if err != nil {
		return out, err
	}
	out.Month = api.ScanModuleMonth{Scans: scans, BillableScans: billable, AssistantScans: ptr(assistant), AmountCents: cents}
	if !own && out.Access.Mode == store.ModuleModeFlat && out.Access.Booked {
		out.Month.AmountCents += out.Access.PriceCents
	}
	d, err := h.gateModule(ctx, moduleScanCtx{tenant: tenant, module: module, source: scanmods.SourceManual}, now)
	if err != nil {
		return out, err
	}
	out.Usable = d.Allowed
	if !d.Allowed {
		out.Reason, out.Message = ptr(api.ScanModuleInfoReason(d.Reason)), nonEmpty(d.Message)
	}
	if module == scanmods.External {
		if runs, err := h.opts.Store.ListExternalRuns(store.Unscoped(ctx), store.ExternalRunFilter{TenantID: tenant, Limit: 1}); err == nil &&
			len(runs) > 0 {
			out.LastRunAt = ptr(runs[0].StartedAt)
		}
	} else if runs, _, err := h.opts.Store.ListModuleRuns(store.Unscoped(ctx), store.ModuleRunFilter{Module: module, Limit: 1,
		EnvironmentIDs: h.tenantEnvIDs(ctx, tenant)}); err == nil && len(runs) > 0 {
		out.LastRunAt = ptr(runs[0].StartedAt)
	}
	return out, nil
}

// tenantEnvIDs lists the hosts of a tenant.
func (h *handlers) tenantEnvIDs(ctx context.Context, tenant string) []string {
	envs, err := h.opts.Store.ListEnvironments(store.Unscoped(ctx))
	out := []string{}
	if err != nil {
		return out
	}
	for _, e := range envs {
		t := e.TenantID
		if t == "" {
			t = store.DefaultTenantID
		}
		if t == tenant {
			out = append(out, e.ID)
		}
	}
	return out
}

func (h *handlers) scanModuleStatus(ctx context.Context, p *principal) (api.ScanModuleStatus, error) {
	tenant := settingsTenant(ctx)
	now := time.Now().UTC()
	out := api.ScanModuleStatus{Modules: []api.ScanModuleInfo{}, TenantId: tenant, OwnTenant: tenant == store.DefaultTenantID,
		CanBook: p.Grants.Has(auth.PermScanBook) && tenant != store.DefaultTenantID, Operator: p.Grants.PlatformAdmin(),
		ShopUrl: h.shopModulesURL()}
	out.Month.Start = scanmods.MonthStart(now)
	if t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), tenant); err == nil {
		out.TenantName = t.Name
		if t.ParentID != "" {
			if pt, err := h.opts.Store.GetTenant(store.Unscoped(ctx), t.ParentID); err == nil {
				out.BilledBy = ptr(pt.Name)
			}
		}
	}
	for _, m := range scanmods.All {
		info, err := h.moduleInfo(ctx, tenant, m, now)
		if err != nil {
			return out, err
		}
		if scanmods.IsPaid(m) {
			if info.Access.Mode != "none" && info.Licensed {
				out.Month.Offered++
			}
			if info.Access.Booked && info.Licensed {
				out.Month.Booked++
			}
			out.Month.AmountCents += info.Month.AmountCents
			if info.Month.AssistantScans != nil {
				out.Month.AssistantScans += *info.Month.AssistantScans
			}
		}
		out.Modules = append(out.Modules, info)
	}
	// What the assistant's scans cost this month.
	if list, err := h.opts.Store.ListModuleUsage(store.Unscoped(ctx), store.ModuleUsageFilter{TenantID: tenant, Source: scanmods.SourceAssistant,
		Since: scanmods.MonthStart(now), Until: scanmods.NextMonth(now)}); err == nil {
		for _, u := range list {
			if u.Billable {
				out.Month.AssistantAmountCents += u.PriceCents
			}
		}
	}
	return out, nil
}

func (h *handlers) GetScanModules(ctx context.Context, _ api.GetScanModulesRequestObject) (api.GetScanModulesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	out, err := h.scanModuleStatus(ctx, p)
	if err != nil {
		return nil, err
	}
	return api.GetScanModules200JSONResponse(out), nil
}

func (h *handlers) ListConfigRules(ctx context.Context, _ api.ListConfigRulesRequestObject) (api.ListConfigRulesResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	out := api.ListConfigRules200JSONResponse{}
	for _, r := range scanmods.Rules {
		out = append(out, api.ConfigRule{Id: r.ID, Title: r.Title, Severity: api.ModuleSeverity(r.Severity),
			DefaultAction: api.ScanPolicyAction(r.Action), Why: r.Why})
	}
	return out, nil
}

// freeRecheck reports whether a scan of a stack by the assistant is the
// check right after the assistant changed that stack: an earlier scan of
// the assistant of the same module and stack in the last two hours, and a
// deploy of the stack since then.
func (h *handlers) freeRecheck(ctx context.Context, tenant, module, source, stackID string, now time.Time) bool {
	if source != scanmods.SourceAssistant || stackID == "" {
		return false
	}
	list, err := h.opts.Store.ListModuleUsage(store.Unscoped(ctx), store.ModuleUsageFilter{TenantID: tenant, Module: module, TargetID: stackID,
		Source: scanmods.SourceAssistant, Since: now.Add(-2 * time.Hour), CountedOnly: true})
	if err != nil || len(list) == 0 {
		return false
	}
	last := list[len(list)-1]
	s, err := h.opts.Store.GetStack(store.Unscoped(ctx), stackID)
	if err != nil || s.DeployedAt == nil {
		return false
	}
	if !s.DeployedAt.After(last.CreatedAt) {
		return false
	}
	// Only one free re-check per change.
	free, err := h.opts.Store.ListModuleUsage(store.Unscoped(ctx), store.ModuleUsageFilter{TenantID: tenant, Module: module, TargetID: stackID,
		Source: scanmods.SourceAssistant, Since: *s.DeployedAt})
	return err == nil && len(free) == 0
}

func (h *handlers) QuoteScanModule(ctx context.Context, req api.QuoteScanModuleRequestObject) (api.QuoteScanModuleResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	module, err := paidModule(string(req.Module))
	if err != nil {
		return nil, err
	}
	tenant := settingsTenant(ctx)
	if envID := deref(req.Params.EnvironmentId); envID != "" {
		if _, err := requireEnv(ctx, auth.PermScanRead, envID); err != nil {
			return nil, err
		}
		e, err := h.opts.Store.GetEnvironment(ctx, envID)
		if err != nil {
			return nil, envNotFound(err)
		}
		if e.TenantID != "" {
			tenant = e.TenantID
		}
	}
	now := time.Now().UTC()
	source := moduleSource(ctx)
	d, err := h.gateModule(ctx, moduleScanCtx{tenant: tenant, module: module, source: source,
		freeRecheck: h.freeRecheck(ctx, tenant, module, source, deref(req.Params.StackId), now)}, now)
	if err != nil {
		return nil, err
	}
	info, err := h.moduleInfo(ctx, tenant, module, now)
	if err != nil {
		return nil, err
	}
	out := api.ScanModuleQuote{Module: api.ScanModuleKey(module), Allowed: d.Allowed, Billable: d.Billable, PriceCents: d.PriceCents,
		Mode: info.Access.Mode, Free: d.FreeReason != "", Remaining: d.Remaining, MonthScans: info.Month.Scans,
		MonthAmountCents: info.Month.AmountCents}
	if !d.Allowed {
		out.Reason, out.Message = nonEmpty(d.Reason), nonEmpty(d.Message)
	}
	return api.QuoteScanModule200JSONResponse(out), nil
}

// ---- booking (tenant) ----

var errOwnTenantBooking = errStatus(http.StatusConflict, "own_tenant",
	"Der eigene Mandant des Betreibers nutzt die Module der Lizenz ohne Buchung")

func (h *handlers) bookingContext(ctx context.Context, module string) (*principal, string, *store.ModuleOffer, error) {
	p, err := require(ctx, auth.PermScanBook)
	if err != nil {
		return nil, "", nil, err
	}
	if _, err := paidModule(module); err != nil {
		return nil, "", nil, err
	}
	tenant := settingsTenant(ctx)
	if tenant == store.DefaultTenantID {
		return nil, "", nil, errOwnTenantBooking
	}
	o, err := h.moduleOffer(ctx, tenant, module)
	if err != nil {
		return nil, "", nil, err
	}
	return p, tenant, o, nil
}

func (h *handlers) BookScanModule(ctx context.Context, req api.BookScanModuleRequestObject) (api.BookScanModuleResponseObject, error) {
	module := string(req.Module)
	p, tenant, o, err := h.bookingContext(ctx, module)
	if err != nil {
		return nil, err
	}
	if !req.Body.Confirm {
		return nil, badRequest("Bitte bestätige die Buchung zum angezeigten Preis (confirm)")
	}
	if !h.licenseLimits().Has(scanmods.LicenceFlag(module)) || o == nil || o.Mode == store.ModuleModeNone {
		return nil, errStatus(http.StatusConflict, "not_offered", scanmods.Name(module)+" bietet dein Betreiber nicht an")
	}
	now := time.Now().UTC()
	before := *o
	if !scanmods.Booked(o, now) || o.CancelAt != nil {
		if !scanmods.Booked(o, now) {
			o.BookedAt, o.BookedBy = &now, actorName(ctx)
		}
		o.Booked, o.CancelAt = true, nil
	}
	if req.Body.MonthlyCapCents != nil {
		o.MonthlyCapCents = *req.Body.MonthlyCapCents
	}
	o.UpdatedBy, o.UpdatedAt = p.User.Username, now
	if err := h.opts.Store.SaveModuleOffer(store.Unscoped(ctx), *o); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.module.book", ResourceType: "scan_module", ResourceID: module, ResourceName: scanmods.Name(module),
		Outcome: outcomeSuccess, TenantID: tenant, Details: map[string]any{"mode": o.Mode, "priceCents": o.PriceCents,
			"monthlyCapCents": o.MonthlyCapCents, "wasCancelled": before.CancelAt != nil}})
	info, err := h.moduleInfo(ctx, tenant, module, now)
	if err != nil {
		return nil, err
	}
	return api.BookScanModule200JSONResponse(info), nil
}

func (h *handlers) CancelScanModule(ctx context.Context, req api.CancelScanModuleRequestObject) (api.CancelScanModuleResponseObject, error) {
	module := string(req.Module)
	p, tenant, o, err := h.bookingContext(ctx, module)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if o == nil || !scanmods.Booked(o, now) {
		return nil, errStatus(http.StatusConflict, "not_booked", scanmods.Name(module)+" ist nicht gebucht")
	}
	end := scanmods.NextMonth(now)
	o.CancelAt, o.UpdatedBy, o.UpdatedAt = &end, p.User.Username, now
	if err := h.opts.Store.SaveModuleOffer(store.Unscoped(ctx), *o); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.module.cancel", ResourceType: "scan_module", ResourceID: module, ResourceName: scanmods.Name(module),
		Outcome: outcomeSuccess, TenantID: tenant, Details: map[string]any{"endsAt": end.Format(time.RFC3339), "mode": o.Mode}})
	info, err := h.moduleInfo(ctx, tenant, module, now)
	if err != nil {
		return nil, err
	}
	return api.CancelScanModule200JSONResponse(info), nil
}

func (h *handlers) SetScanModuleCap(ctx context.Context, req api.SetScanModuleCapRequestObject) (api.SetScanModuleCapResponseObject, error) {
	module := string(req.Module)
	p, tenant, o, err := h.bookingContext(ctx, module)
	if err != nil {
		return nil, err
	}
	if o == nil || o.Mode != store.ModuleModePerScan {
		return nil, errStatus(http.StatusConflict, "not_per_scan", "Eine Obergrenze gibt es nur für Module, die pro Scan abgerechnet werden")
	}
	before := o.MonthlyCapCents
	now := time.Now().UTC()
	o.MonthlyCapCents, o.UpdatedBy, o.UpdatedAt = req.Body.MonthlyCapCents, p.User.Username, now
	if err := h.opts.Store.SaveModuleOffer(store.Unscoped(ctx), *o); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.module.cap", ResourceType: "scan_module", ResourceID: module, ResourceName: scanmods.Name(module),
		Outcome: outcomeSuccess, TenantID: tenant, Details: map[string]any{"monthlyCapCents": o.MonthlyCapCents, "previous": before}})
	info, err := h.moduleInfo(ctx, tenant, module, now)
	if err != nil {
		return nil, err
	}
	return api.SetScanModuleCap200JSONResponse(info), nil
}
