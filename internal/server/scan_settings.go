package server

import (
	"context"
	"net/http"
	"strconv"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/store"
)

// Which scanner a scan uses (0.7.2), from the most specific choice to the
// most general:
//
//  1. the choice of the scan itself (scan dialog, job target, API),
//  2. the scanner of the environment (host settings, environment:manage),
//  3. the scanner of the host's tenant, if the operator allows tenants
//     their own choice (Einstellungen › Mandant › Schwachstellen-Scans),
//  4. the server default (Einstellungen › Server › Schwachstellen-Scans),
//  5. CON10ER_SCANNER, else Grype.
const (
	settingScanDefault        = "scan.default_scanner" // server: grype|trivy
	settingScanTenantOverride = "scan.tenant_override" // server: "true" lets tenants choose
	settingTenantScanner      = "scan.scanner"         // tenant: grype|trivy
)

func validScanner(s string) bool { return s == scan.Grype || s == scan.Trivy }

// envDefaultScanner is the scanner of CON10ER_SCANNER (Grype if unset).
func (h *handlers) envDefaultScanner() string {
	if validScanner(h.opts.DefaultScanner) {
		return h.opts.DefaultScanner
	}
	return scan.Grype
}

// serverScanner is the server default: the stored choice, else CON10ER_SCANNER.
func (h *handlers) serverScanner(ctx context.Context) (string, bool) {
	if h.opts.Store != nil {
		if v, err := h.opts.Store.GetSetting(store.Unscoped(ctx), settingScanDefault); err == nil && validScanner(v) {
			return v, true
		}
	}
	return h.envDefaultScanner(), false
}

// scanTenantOverride reports whether tenants may choose their own scanner.
func (h *handlers) scanTenantOverride(ctx context.Context) bool {
	if h.opts.Store == nil {
		return false
	}
	v, err := h.opts.Store.GetSetting(store.Unscoped(ctx), settingScanTenantOverride)
	return err == nil && v == "true"
}

// tenantScannerChoice is the stored choice of a tenant ("" = none).
func (h *handlers) tenantScannerChoice(ctx context.Context, tenant string) string {
	if h.opts.Store == nil {
		return ""
	}
	if tenant == "" {
		tenant = store.DefaultTenantID
	}
	v, ok, err := h.opts.Store.LookupTenantSetting(store.Unscoped(ctx), tenant, settingTenantScanner)
	if err != nil || !ok || !validScanner(v) {
		return ""
	}
	return v
}

// tenantDefaultScanner is the scanner of a tenant without explicit or
// environment choice: its own choice if allowed, else the server default.
func (h *handlers) tenantDefaultScanner(ctx context.Context, tenant string) string {
	if h.scanTenantOverride(ctx) {
		if v := h.tenantScannerChoice(ctx, tenant); v != "" {
			return v
		}
	}
	s, _ := h.serverScanner(ctx)
	return s
}

// scannerFor picks the scanner of a scan on e (see the order above).
func (h *handlers) scannerFor(ctx context.Context, explicit string, e store.Environment) string {
	for _, s := range []string{explicit, e.Scanner} {
		if validScanner(s) {
			return s
		}
	}
	return h.tenantDefaultScanner(ctx, e.TenantID)
}

func (h *handlers) scanSettings(ctx context.Context) api.ScanSettings {
	def, configured := h.serverScanner(ctx)
	grype, trivy := h.opts.ScanGrypeImage, h.opts.ScanTrivyImage
	if grype == "" {
		grype = scan.DefaultGrypeImage
	}
	if trivy == "" {
		trivy = scan.DefaultTrivyImage
	}
	return api.ScanSettings{DefaultScanner: api.ScannerName(def), Configured: configured, EnvDefault: api.ScannerName(h.envDefaultScanner()),
		TenantOverride: h.scanTenantOverride(ctx), GrypeImage: grype, TrivyImage: trivy}
}

func (h *handlers) GetScanSettings(ctx context.Context, _ api.GetScanSettingsRequestObject) (api.GetScanSettingsResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	return api.GetScanSettings200JSONResponse(h.scanSettings(ctx)), nil
}

func (h *handlers) SetScanSettings(ctx context.Context, req api.SetScanSettingsRequestObject) (api.SetScanSettingsResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	def := string(req.Body.DefaultScanner)
	if def != "" && !validScanner(def) {
		return nil, badRequest("defaultScanner: grype, trivy oder leer")
	}
	before := h.scanSettings(ctx)
	uctx := store.Unscoped(ctx)
	var err error
	if def == "" {
		err = h.opts.Store.DeleteSetting(uctx, settingScanDefault)
	} else {
		err = h.opts.Store.SetSetting(uctx, settingScanDefault, def)
	}
	if err == nil {
		err = h.opts.Store.SetSetting(uctx, settingScanTenantOverride, strconv.FormatBool(req.Body.TenantOverride))
	}
	if err != nil {
		return nil, err
	}
	after := h.scanSettings(ctx)
	h.audit(ctx, auditEntry{Action: "settings.scanning.update", ResourceType: "settings", ResourceName: "scanning", Outcome: outcomeSuccess,
		Details: map[string]any{"defaultScanner": def, "effective": string(after.DefaultScanner), "tenantOverride": after.TenantOverride,
			"previous": map[string]any{"defaultScanner": string(before.DefaultScanner), "configured": before.Configured,
				"tenantOverride": before.TenantOverride}}})
	return api.SetScanSettings200JSONResponse(after), nil
}

// tenantScanSettings describes the scanner of the tenant ctx is scoped to.
func (h *handlers) tenantScanSettings(ctx context.Context, p *principal) api.TenantScanSettings {
	tenant := settingsTenant(ctx)
	server, _ := h.serverScanner(ctx)
	allowed := h.scanTenantOverride(ctx)
	return api.TenantScanSettings{Scanner: api.TenantScanSettingsScanner(h.tenantScannerChoice(ctx, tenant)), Allowed: allowed,
		ServerDefault: api.ScannerName(server), Effective: api.ScannerName(h.tenantDefaultScanner(ctx, tenant)),
		CanEdit: allowed && p.Grants.Has(auth.PermScanRun)}
}

func (h *handlers) GetTenantScanSettings(ctx context.Context, _ api.GetTenantScanSettingsRequestObject) (api.GetTenantScanSettingsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	return api.GetTenantScanSettings200JSONResponse(h.tenantScanSettings(ctx, p)), nil
}

var errScanTenantNotAllowed = errStatus(http.StatusConflict, "not_allowed",
	"Der Betreiber erlaubt Mandanten keine eigene Scanner-Wahl (Einstellungen › Server › Schwachstellen-Scans)")

func (h *handlers) SetTenantScanSettings(ctx context.Context, req api.SetTenantScanSettingsRequestObject) (api.SetTenantScanSettingsResponseObject, error) {
	// Choosing the scanner of the whole tenant needs scan:run for the whole tenant
	// (not only for single hosts): tenant administrators and operators.
	p, err := require(ctx, auth.PermScanRun)
	if err != nil {
		return nil, err
	}
	v := string(req.Body.Scanner)
	if v != "" && !validScanner(v) {
		return nil, badRequest("scanner: grype, trivy oder leer")
	}
	if !h.scanTenantOverride(ctx) {
		return nil, errScanTenantNotAllowed
	}
	tenant := settingsTenant(ctx)
	before := h.tenantScannerChoice(ctx, tenant)
	if err := h.opts.Store.SetTenantSetting(store.Unscoped(ctx), tenant, settingTenantScanner, v); err != nil {
		return nil, err
	}
	out := h.tenantScanSettings(ctx, p)
	h.audit(ctx, auditEntry{Action: "tenant.scanning.update", ResourceType: "tenant", ResourceID: tenant, ResourceName: "scanning",
		Outcome: outcomeSuccess, Details: map[string]any{"scanner": v, "previous": before, "effective": string(out.Effective)}})
	return api.SetTenantScanSettings200JSONResponse(out), nil
}
