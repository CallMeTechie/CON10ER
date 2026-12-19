package server

import (
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
)

func moduleLic(a api.ScanModuleAdmin, module string) api.ScanModuleLicence {
	for _, l := range a.Licence {
		if string(l.Module) == module {
			return l
		}
	}
	return api.ScanModuleLicence{}
}

// Scanner modules from add-on licences of ACTIV.8 (plugin keys).
func TestScanModuleAddonKeys(t *testing.T) {
	fake, srv := newFakeLicenseServer(t)
	fake.addons = map[string]fakeAddon{
		"CNSS-AAAA-BBBB-CCCC-1111": {slug: "con10er-scan-secrets", quota: 500},
		"CNSB-AAAA-BBBB-CCCC-2222": {slug: "con10er-scan-sbom", quota: -1},
	}
	e := newEnvWith(t, func(o *Options) { o.License = LicenseOptions{BaseURL: srv.URL, NoLoop: true} })
	admin := e.admin()
	viewer := e.userWithRole(admin, "vera", auth.RoleViewer)

	var a api.ScanModuleAdmin
	if code := admin.do("GET", "/scan-modules/admin", nil, &a); code != 200 || a.AddonKeysAvailable || len(a.Addons) != 0 ||
		moduleLic(a, "secrets").Licensed {
		t.Fatalf("community: %d %+v", code, a)
	}
	// Add-on keys need a licence key of CON10ER.
	if st, code := errCode(t, admin, "POST", "/scan-modules/admin/addon-keys", api.LicenseKeyRequest{Key: "CNSS-AAAA-BBBB-CCCC-1111"}); st != 409 ||
		code != "no_licence" {
		t.Fatalf("without licence: %d %s", st, code)
	}
	if code := admin.do("PUT", "/license/key", api.LicenseKeyRequest{Key: "CNTR-AAAA-BBBB-CCCC-DDDD"}, nil); code != 200 {
		t.Fatalf("licence: %d", code)
	}
	if code := admin.do("GET", "/scan-modules/admin", nil, &a); code != 200 || !a.AddonKeysAvailable || moduleLic(a, "secrets").Licensed {
		t.Fatalf("pro without add-on: %d %+v", code, a)
	}
	if st, _ := errCode(t, viewer, "POST", "/scan-modules/admin/addon-keys", api.LicenseKeyRequest{Key: "CNSS-AAAA-BBBB-CCCC-1111"}); st != 403 {
		t.Fatalf("viewer adds key: %d", st)
	}
	if st, code := errCode(t, admin, "POST", "/scan-modules/admin/addon-keys", api.LicenseKeyRequest{Key: "CNTR-AAAA-BBBB-CCCC-DDDD"}); st != 400 ||
		code != "key_format" {
		t.Fatalf("main key as add-on: %d %s", st, code)
	}
	if st, code := errCode(t, admin, "POST", "/scan-modules/admin/addon-keys", api.LicenseKeyRequest{Key: "CNSC-0000-0000-0000-0000"}); st != 409 ||
		code != "addon_invalid" {
		t.Fatalf("unknown add-on: %d %s", st, code)
	}
	if code := admin.do("POST", "/scan-modules/admin/addon-keys", api.LicenseKeyRequest{Key: "cnss-aaaa-bbbb-cccc-1111"}, &a); code != 200 {
		t.Fatalf("add: %d", code)
	}
	l := moduleLic(a, "secrets")
	if !l.Licensed || l.Kind != "packs" || l.Quota != 500 || l.Source == nil || *l.Source != api.ScanModuleLicenceSourceAddon {
		t.Fatalf("secrets from add-on: %+v", l)
	}
	if len(a.Addons) != 1 || !a.Addons[0].Active || a.Addons[0].KeyId == nil || a.Addons[0].Quota != 500 ||
		a.Addons[0].Source != api.ScanModuleAddonSourceLicense {
		t.Fatalf("addons: %+v", a.Addons)
	}
	if code := admin.do("POST", "/scan-modules/admin/addon-keys", api.LicenseKeyRequest{Key: "CNSB-AAAA-BBBB-CCCC-2222"}, &a); code != 200 ||
		moduleLic(a, "sbom").Kind != "flat" || !moduleLic(a, "secrets").Licensed {
		t.Fatalf("sbom flat: %d %+v", code, a.Licence)
	}
	// Tenants can be offered a module that comes from an add-on.
	var sum api.LicenseSummary
	if code := viewer.do("GET", "/license/summary", nil, &sum); code != 200 || sum.Values["scan_secrets"] != 1 || sum.Values["scan_sbom_quota"] != -1 {
		t.Fatalf("summary: %+v", sum.Values)
	}
	id := *a.Addons[0].KeyId
	if code := admin.do("DELETE", "/scan-modules/admin/addon-keys/"+id, nil, &a); code != 200 || moduleLic(a, "secrets").Licensed ||
		len(a.Addons) != 1 {
		t.Fatalf("remove: %d %+v", code, a)
	}
	if st, _ := errCode(t, admin, "DELETE", "/scan-modules/admin/addon-keys/"+id, nil); st != 404 {
		t.Fatalf("remove twice: %d", st)
	}
}
