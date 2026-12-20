package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// moduleTemplate is the offer new tenants get (setting scanmods.template).
type moduleTemplate struct {
	Enabled bool `json:"enabled"`
	Offers  []struct {
		Module     string `json:"module"`
		Mode       string `json:"mode"`
		PriceCents int    `json:"priceCents"`
	} `json:"offers"`
}

func (h *handlers) moduleTemplate(ctx context.Context) moduleTemplate {
	var t moduleTemplate
	if v, err := h.opts.Store.GetSetting(store.Unscoped(ctx), settingModTemplate); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &t)
	}
	return t
}

// applyModuleTemplate gives a new tenant the offers of the template (not booked).
func (h *handlers) applyModuleTemplate(ctx context.Context, tenantID string) {
	t := h.moduleTemplate(ctx)
	if !t.Enabled || tenantID == store.DefaultTenantID {
		return
	}
	now := time.Now().UTC()
	for _, o := range t.Offers {
		if !scanmods.IsPaid(o.Module) || o.Mode == store.ModuleModeNone || !h.licenseLimits().Has(scanmods.LicenceFlag(o.Module)) {
			continue
		}
		_ = h.opts.Store.SaveModuleOffer(store.Unscoped(ctx), store.ModuleOffer{TenantID: tenantID, Module: o.Module, Mode: o.Mode,
			PriceCents: o.PriceCents, UpdatedBy: actorName(ctx), UpdatedAt: now})
	}
}

func parseMonth(m *string, now time.Time) (time.Time, error) {
	if m == nil || *m == "" {
		return scanmods.MonthStart(now), nil
	}
	t, err := time.Parse("2006-01", *m)
	if err != nil {
		return time.Time{}, badRequest("month: JJJJ-MM")
	}
	return t.UTC(), nil
}

// billing computes the bill of a month per tenant and module.
func (h *handlers) billing(ctx context.Context, month time.Time) (api.ScanModuleBilling, error) {
	uctx := store.Unscoped(ctx)
	out := api.ScanModuleBilling{Month: month.Format("2006-01"), GeneratedAt: time.Now().UTC(), Currency: "EUR", Rows: []api.ScanModuleBillingRow{}}
	tenants, err := h.opts.Store.ListTenants(uctx)
	if err != nil {
		return out, err
	}
	offers, err := h.opts.Store.ListModuleOffers(uctx, "")
	if err != nil {
		return out, err
	}
	usage, err := h.opts.Store.ListModuleUsage(uctx, store.ModuleUsageFilter{Since: month, Until: scanmods.NextMonth(month)})
	if err != nil {
		return out, err
	}
	for _, t := range tenants {
		for _, m := range scanmods.Paid {
			row := api.ScanModuleBillingRow{TenantId: t.ID, TenantName: t.Name, Module: api.ScanModuleKey(m), Mode: "none"}
			if t.ID == store.DefaultTenantID {
				row.Mode, row.Booked = "always", true
			}
			i := slices.IndexFunc(offers, func(o store.ModuleOffer) bool { return o.TenantID == t.ID && o.Module == m })
			if i >= 0 && t.ID != store.DefaultTenantID {
				o := offers[i]
				row.Mode, row.PriceCents, row.Booked, row.BookedAt, row.CancelAt = o.Mode, o.PriceCents, o.Booked, o.BookedAt, o.CancelAt
				if scanmods.FlatDue(o, month) {
					row.FlatCents = o.PriceCents
				}
			}
			assistant := 0
			for _, u := range usage {
				if u.TenantID != t.ID || u.Module != m {
					continue
				}
				row.Scans++
				if u.Source == scanmods.SourceAssistant {
					assistant++
				}
				switch {
				case u.FreeReason != "":
					row.FreeScans++
				case u.Billable:
					row.BillableScans++
					row.ScanCents += u.PriceCents
				}
				if u.Overdraft {
					row.OverdraftScans++
					out.OverdraftScans++
				}
			}
			row.AssistantScans = ptr(assistant)
			row.TotalCents = row.FlatCents + row.ScanCents
			if row.Scans == 0 && row.TotalCents == 0 && (row.Mode == "none" || !row.Booked) {
				continue
			}
			out.TotalCents += row.TotalCents
			out.Rows = append(out.Rows, row)
		}
	}
	return out, nil
}

func (h *handlers) scanModuleAdmin(ctx context.Context, month time.Time) (api.ScanModuleAdmin, error) {
	uctx := store.Unscoped(ctx)
	now := time.Now().UTC()
	out := api.ScanModuleAdmin{Licence: []api.ScanModuleLicence{}, Tenants: []api.ScanModuleTenantRow{}, Month: month.Format("2006-01"),
		ShopUrl: h.shopModulesURL(), EmptyQuota: api.ScanModuleAdminEmptyQuota(h.emptyQuotaSetting(ctx))}
	out.ExternalRunner = ptr(api.ScanModuleAdminExternalRunner(h.extRunnerMode(ctx)))
	out.ExternalEndpoint = ptr(h.extOpts().Endpoint)
	out.Addons, out.AddonKeysAvailable = h.scanModuleAddons(ctx)
	for _, m := range scanmods.Paid {
		l, err := h.moduleLicenceState(ctx, m, now)
		if err != nil {
			return out, err
		}
		out.Licence = append(out.Licence, l.toAPI(m))
	}
	t := h.moduleTemplate(ctx)
	out.Template.Enabled = t.Enabled
	out.Template.Offers = []struct {
		Mode       api.ScanModuleTemplateOffersMode `json:"mode"`
		Module     api.ScanModuleKey                `json:"module"`
		PriceCents int                              `json:"priceCents"`
	}{}
	for _, o := range t.Offers {
		out.Template.Offers = append(out.Template.Offers, struct {
			Mode       api.ScanModuleTemplateOffersMode `json:"mode"`
			Module     api.ScanModuleKey                `json:"module"`
			PriceCents int                              `json:"priceCents"`
		}{api.ScanModuleTemplateOffersMode(o.Mode), api.ScanModuleKey(o.Module), o.PriceCents})
	}
	bill, err := h.billing(ctx, month)
	if err != nil {
		return out, err
	}
	out.TotalCents = bill.TotalCents
	tenants, err := h.opts.Store.ListTenants(uctx)
	if err != nil {
		return out, err
	}
	offers, err := h.opts.Store.ListModuleOffers(uctx, "")
	if err != nil {
		return out, err
	}
	names := map[string]string{}
	for _, t := range tenants {
		names[t.ID] = t.Name
	}
	// The own tenant first, then providers with their sub-tenants.
	slices.SortStableFunc(tenants, func(a, b store.Tenant) int {
		rank := func(t store.Tenant) int {
			if t.ID == store.DefaultTenantID {
				return 0
			}
			return 1
		}
		return rank(a) - rank(b)
	})
	for _, t := range tenants {
		row := api.ScanModuleTenantRow{TenantId: t.ID, Name: t.Name, Kind: "tenant", Offers: []api.ScanModuleOffer{}}
		switch {
		case t.ID == store.DefaultTenantID:
			row.Kind = "own"
		case t.Provider:
			row.Kind = "provider"
		case t.ParentID != "":
			row.Kind, row.ParentName = "sub", nonEmpty(names[t.ParentID])
		}
		for _, m := range scanmods.Paid {
			o := api.ScanModuleOffer{Module: api.ScanModuleKey(m), Mode: "none"}
			if t.ID == store.DefaultTenantID {
				o.Mode, o.Booked = "always", true
			} else if i := slices.IndexFunc(offers, func(x store.ModuleOffer) bool { return x.TenantID == t.ID && x.Module == m }); i >= 0 {
				x := offers[i]
				o.Mode, o.PriceCents, o.Booked, o.BookedAt, o.CancelAt = api.ScanModuleOfferMode(x.Mode), x.PriceCents, scanmods.Booked(&x, now),
					x.BookedAt, x.CancelAt
				o.MonthlyCapCents = x.MonthlyCapCents
			}
			for _, b := range bill.Rows {
				if b.TenantId == t.ID && string(b.Module) == m {
					o.MonthScans, o.MonthAmountCents = b.Scans, b.TotalCents
				}
			}
			row.MonthAmountCents += o.MonthAmountCents
			row.Offers = append(row.Offers, o)
		}
		out.Tenants = append(out.Tenants, row)
	}
	return out, nil
}

func requireOperator(ctx context.Context) (*principal, error) {
	p, err := require(ctx, auth.PermTenantManage)
	if err != nil {
		return nil, err
	}
	if !p.Grants.PlatformAdmin() {
		return nil, errForbidden
	}
	return p, nil
}

func (h *handlers) GetScanModuleAdmin(ctx context.Context, req api.GetScanModuleAdminRequestObject) (api.GetScanModuleAdminResponseObject, error) {
	if _, err := requireOperator(ctx); err != nil {
		return nil, err
	}
	month, err := parseMonth(req.Params.Month, time.Now())
	if err != nil {
		return nil, err
	}
	out, err := h.scanModuleAdmin(ctx, month)
	if err != nil {
		return nil, err
	}
	return api.GetScanModuleAdmin200JSONResponse(out), nil
}

func (h *handlers) SetScanModuleSettings(ctx context.Context, req api.SetScanModuleSettingsRequestObject) (api.SetScanModuleSettingsResponseObject, error) {
	if _, err := requireOperator(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	details := map[string]any{}
	if req.Body.EmptyQuota != nil {
		v := string(*req.Body.EmptyQuota)
		if v != scanmods.EmptyOverdraft && v != scanmods.EmptyUnchecked {
			return nil, badRequest("emptyQuota: overdraft oder unchecked")
		}
		details["emptyQuota"], details["previousEmptyQuota"] = v, h.emptyQuotaSetting(ctx)
		if err := h.opts.Store.SetSetting(uctx, settingModEmptyQuota, v); err != nil {
			return nil, err
		}
	}
	if req.Body.ExternalRunner != nil {
		if err := h.setExternalRunner(ctx, string(*req.Body.ExternalRunner), details); err != nil {
			return nil, err
		}
	}
	if req.Body.Template != nil {
		var t moduleTemplate
		t.Enabled = req.Body.Template.Enabled
		for _, o := range req.Body.Template.Offers {
			if !scanmods.IsPaid(string(o.Module)) {
				return nil, badRequest("template: unbekanntes Modul " + string(o.Module))
			}
			if o.PriceCents < 0 {
				return nil, badRequest("template: Preis darf nicht negativ sein")
			}
			t.Offers = append(t.Offers, struct {
				Module     string `json:"module"`
				Mode       string `json:"mode"`
				PriceCents int    `json:"priceCents"`
			}{string(o.Module), string(o.Mode), o.PriceCents})
		}
		b, _ := json.Marshal(t)
		if err := h.opts.Store.SetSetting(uctx, settingModTemplate, string(b)); err != nil {
			return nil, err
		}
		details["template"] = t
	}
	h.audit(ctx, auditEntry{Action: "settings.scan_modules.update", ResourceType: "settings", ResourceName: "scan-modules", Outcome: outcomeSuccess,
		Details: details})
	out, err := h.scanModuleAdmin(ctx, scanmods.MonthStart(time.Now()))
	if err != nil {
		return nil, err
	}
	return api.SetScanModuleSettings200JSONResponse(out), nil
}

func (h *handlers) SetScanModuleOffer(ctx context.Context, req api.SetScanModuleOfferRequestObject) (api.SetScanModuleOfferResponseObject, error) {
	p, err := requireOperator(ctx)
	if err != nil {
		return nil, err
	}
	module, err := paidModule(string(req.Module))
	if err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	t, err := h.opts.Store.GetTenant(uctx, req.TenantId)
	if err != nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Mandant nicht gefunden")
	}
	if t.ID == store.DefaultTenantID {
		return nil, errStatus(http.StatusConflict, "own_tenant", "Dein eigener Mandant nutzt die Module der Lizenz immer kostenlos")
	}
	mode := string(req.Body.Mode)
	price := deref(req.Body.PriceCents)
	switch mode {
	case store.ModuleModeNone, store.ModuleModeFree:
		price = 0
	case store.ModuleModeFlat, store.ModuleModePerScan:
		if price < 0 {
			return nil, badRequest("priceCents darf nicht negativ sein")
		}
	default:
		return nil, badRequest("mode: free, flat, per_scan oder none")
	}
	if mode != store.ModuleModeNone && !h.licenseLimits().Has(scanmods.LicenceFlag(module)) {
		return nil, errStatus(http.StatusConflict, "not_licensed", scanmods.Name(module)+" ist nicht in deiner Lizenz – weitergeben kannst du nur, was sie enthält")
	}
	now := time.Now().UTC()
	o := store.ModuleOffer{TenantID: t.ID, Module: module}
	prev, err := h.moduleOffer(ctx, t.ID, module)
	if err != nil {
		return nil, err
	}
	if prev != nil {
		o = *prev
	}
	before := map[string]any{"mode": o.Mode, "priceCents": o.PriceCents, "booked": o.Booked}
	o.Mode, o.PriceCents, o.UpdatedBy, o.UpdatedAt = mode, price, p.User.Username, now
	if mode == store.ModuleModeNone {
		o.Booked, o.CancelAt = false, nil
	}
	if mode != store.ModuleModePerScan {
		o.MonthlyCapCents = 0
	}
	if err := h.opts.Store.SaveModuleOffer(uctx, o); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.module.offer", ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name, TenantID: t.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"module": module, "mode": mode, "priceCents": price, "previous": before}})
	out, err := h.scanModuleAdmin(ctx, scanmods.MonthStart(now))
	if err != nil {
		return nil, err
	}
	return api.SetScanModuleOffer200JSONResponse(out), nil
}

func (h *handlers) GetScanModuleBilling(ctx context.Context, req api.GetScanModuleBillingRequestObject) (api.GetScanModuleBillingResponseObject, error) {
	if _, err := requireOperator(ctx); err != nil {
		return nil, err
	}
	month, err := parseMonth(req.Params.Month, time.Now())
	if err != nil {
		return nil, err
	}
	out, err := h.billing(ctx, month)
	if err != nil {
		return nil, err
	}
	return api.GetScanModuleBilling200JSONResponse(out), nil
}

func (h *handlers) ExportScanModuleBilling(ctx context.Context, req api.ExportScanModuleBillingRequestObject) (api.ExportScanModuleBillingResponseObject, error) {
	if _, err := requireOperator(ctx); err != nil {
		return nil, err
	}
	month, err := parseMonth(req.Params.Month, time.Now())
	if err != nil {
		return nil, err
	}
	bill, err := h.billing(ctx, month)
	if err != nil {
		return nil, err
	}
	format := "csv"
	if req.Params.Format != nil {
		format = string(*req.Params.Format)
	}
	var body []byte
	switch format {
	case "json":
		doc := map[string]any{"schemaVersion": "con10er.scan-module-billing/v1", "generator": "CON10ER " + version.Version, "billing": bill}
		body, err = json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return nil, err
		}
	default:
		format = "csv"
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		_ = w.Write([]string{"month", "tenant_id", "tenant", "module", "mode", "price_cents", "booked", "booked_at", "cancel_at", "flat_cents",
			"scans", "billable_scans", "free_scans", "assistant_scans", "overdraft_scans", "scan_cents", "total_cents", "currency"})
		for _, r := range bill.Rows {
			ts := func(t *time.Time) string {
				if t == nil {
					return ""
				}
				return t.UTC().Format(time.RFC3339)
			}
			_ = w.Write([]string{bill.Month, r.TenantId, csvSafeCell(r.TenantName), string(r.Module), r.Mode, strconv.Itoa(r.PriceCents),
				strconv.FormatBool(r.Booked), ts(r.BookedAt), ts(r.CancelAt), strconv.Itoa(r.FlatCents), strconv.Itoa(r.Scans),
				strconv.Itoa(r.BillableScans), strconv.Itoa(r.FreeScans), strconv.Itoa(deref(r.AssistantScans)), strconv.Itoa(r.OverdraftScans),
				strconv.Itoa(r.ScanCents), strconv.Itoa(r.TotalCents), bill.Currency})
		}
		w.Flush()
		body = b.Bytes()
	}
	name := "con10er-scanner-module-" + bill.Month + "." + format
	h.audit(ctx, auditEntry{Action: "scan.module.billing.export", ResourceType: "settings", ResourceName: "scan-modules", Outcome: outcomeSuccess,
		Details: map[string]any{"month": bill.Month, "format": format, "rows": len(bill.Rows), "totalCents": bill.TotalCents}})
	return api.ExportScanModuleBilling200ApplicationoctetStreamResponse{Body: bytes.NewReader(body), ContentLength: int64(len(body)),
		Headers: api.ExportScanModuleBilling200ResponseHeaders{ContentDisposition: ptr(attachmentHeader(name))}}, nil
}

func csvSafeCell(s string) string {
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '-' || s[0] == '@') {
		return "'" + s
	}
	return s
}
