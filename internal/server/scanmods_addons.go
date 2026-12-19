package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/scanmods"
)

// Scanner add-ons (0.9.0): a module is enabled by a feature of the licence
// of CON10ER (scan_<x>, e.g. the operator plan) or by a separately bought
// plugin licence of ACTIV.8 (con10er-scan-…, own key CNSS/CNSC/CNSH/CNSB).
// The licence manager merges both into the values the Metering Gate reads;
// this file shows where a module comes from and takes add-on keys.

// moduleOfFlag returns the module a licence flag enables.
func moduleOfFlag(flag string) string {
	for _, m := range scanmods.Paid {
		if scanmods.LicenceFlag(m) == flag {
			return m
		}
	}
	return ""
}

// moduleSource says where a licensed module comes from: licence (feature of
// the licence of CON10ER), addon (add-on key or lifetime add-on) or both.
func (h *handlers) moduleSource(ctx context.Context, module string) string {
	if h.lic == nil {
		return "licence"
	}
	flag := scanmods.LicenceFlag(module)
	s := h.lic.Status(ctx)
	main := (s.State == license.StateValid || s.State == license.StateGrace) && s.Licensed[flag] != 0
	addon := false
	for _, p := range s.Plugins {
		if p.Flag == flag && p.Active && p.Source != license.PluginSourcePlan {
			addon = true
		}
	}
	switch {
	case main && addon:
		return "both"
	case addon:
		return "addon"
	default:
		// Also limits set for tests and development.
		return "licence"
	}
}

// scanModuleAddons lists the add-ons and whether add-on keys can be entered.
func (h *handlers) scanModuleAddons(ctx context.Context) ([]api.ScanModuleAddon, bool) {
	out := []api.ScanModuleAddon{}
	if h.lic == nil {
		return out, false
	}
	s := h.lic.Status(ctx)
	for _, p := range s.Plugins {
		m := moduleOfFlag(p.Flag)
		if m == "" {
			continue
		}
		a := api.ScanModuleAddon{Module: api.ScanModuleKey(m), Slug: p.Slug, Source: api.ScanModuleAddonSource(p.Source), Valid: p.Valid,
			Active: p.Active, Quota: p.Quota, ValidUntil: optTime(p.ValidUntil)}
		if p.KeyID != "" {
			a.KeyId = ptr(p.KeyID)
		}
		if p.KeyMasked != "" {
			a.KeyMasked = ptr(p.KeyMasked)
		}
		if p.Error != "" {
			a.Error = ptr(p.Error)
			a.ErrorText = ptr(addonErrorText(p.Error))
		}
		out = append(out, a)
	}
	return out, s.HasKey && !s.Offline
}

func addonErrorText(code string) string {
	switch code {
	case "not_checked":
		return "Noch nicht bei ACTIV.8 geprüft – „Jetzt prüfen“ unter Einstellungen › Lizenz"
	default:
		return license.PluginErrorText(code)
	}
}

// requireLicenceOperator: add-on keys are licence settings of the platform.
func requireLicenceOperator(ctx context.Context) error {
	if _, err := requireOperator(ctx); err != nil {
		return err
	}
	_, err := require(ctx, auth.PermSettingsManage)
	return err
}

func (h *handlers) AddScanModuleAddonKey(ctx context.Context, req api.AddScanModuleAddonKeyRequestObject) (api.AddScanModuleAddonKeyResponseObject, error) {
	if err := requireLicenceOperator(ctx); err != nil {
		return nil, err
	}
	if h.lic == nil {
		return nil, errStatus(http.StatusConflict, "no_licence", "Diese Installation hat keine Lizenzverwaltung")
	}
	key, pl, _ := license.NormalizePluginKey(req.Body.Key)
	details := map[string]any{"plugin": pl.Slug}
	if _, err := h.lic.AddPluginKey(ctx, key); err != nil {
		details["error"] = err.Error()
		h.audit(ctx, auditEntry{Action: "license.addon.add", ResourceType: "license", ResourceName: license.MaskKey(key),
			Outcome: outcomeFailure, Details: details})
		return nil, licenseActivationError(err)
	}
	h.audit(ctx, auditEntry{Action: "license.addon.add", ResourceType: "license", ResourceName: license.MaskKey(key),
		Outcome: outcomeSuccess, Details: details})
	out, err := h.scanModuleAdmin(ctx, scanmods.MonthStart(time.Now()))
	if err != nil {
		return nil, err
	}
	return api.AddScanModuleAddonKey200JSONResponse(out), nil
}

func (h *handlers) RemoveScanModuleAddonKey(ctx context.Context, req api.RemoveScanModuleAddonKeyRequestObject) (api.RemoveScanModuleAddonKeyResponseObject, error) {
	if err := requireLicenceOperator(ctx); err != nil {
		return nil, err
	}
	if h.lic == nil {
		return nil, errNotFound
	}
	masked, warning, err := h.lic.RemovePluginKey(ctx, req.KeyId)
	if errors.Is(err, license.ErrPluginKeyNotFound) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	details := map[string]any{}
	if warning != "" {
		details["warning"] = warning
	}
	h.audit(ctx, auditEntry{Action: "license.addon.remove", ResourceType: "license", ResourceName: masked, Outcome: outcomeSuccess,
		Details: details})
	out, err := h.scanModuleAdmin(ctx, scanmods.MonthStart(time.Now()))
	if err != nil {
		return nil, err
	}
	if warning != "" {
		out.Warning = ptr(warning)
	}
	return api.RemoveScanModuleAddonKey200JSONResponse(out), nil
}
