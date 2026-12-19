package license

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	secretsKey = "CNSS-AAAA-BBBB-CCCC-1111"
	secretsKy2 = "CNSS-DDDD-EEEE-FFFF-2222"
	hostKey    = "CNSH-AAAA-BBBB-CCCC-3333"
	sbomKey    = "CNSB-AAAA-BBBB-CCCC-4444"
)

func pluginOf(s Status, slug string) *PluginStatus {
	for i := range s.Plugins {
		if s.Plugins[i].Slug == slug {
			return &s.Plugins[i]
		}
	}
	return nil
}

func TestPluginKeysEnableModules(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.f.set(func() {
		r.f.pluginKeys = map[string]fakePlugin{
			secretsKey: {slug: "con10er-scan-secrets", quota: 500.0},
			secretsKy2: {slug: "con10er-scan-secrets", quota: 500.0},
			hostKey:    {slug: "con10er-scan-host", quota: -1.0},
			sbomKey:    {slug: "con10er-scan-sbom", err: "expired"},
		}
	})
	// Without a licence key of CON10ER, add-on keys cannot be checked.
	var ae *ActivationError
	if _, err := r.m.AddPluginKey(ctx, secretsKey); !errors.As(err, &ae) || ae.Code != "no_licence" {
		t.Fatalf("without licence: %v", err)
	}
	if _, err := r.m.Activate(ctx, testKey); err != nil {
		t.Fatal(err)
	}
	if r.m.Has(ScanSecrets) || r.m.Limit(ScanSecretsQuota) != 0 {
		t.Fatal("module on without add-on")
	}
	if _, err := r.m.AddPluginKey(ctx, "CNTR-AAAA-BBBB-CCCC-DDDD"); !errors.As(err, &ae) || ae.Code != "key_format" {
		t.Fatalf("main key as add-on: %v", err)
	}
	if _, err := r.m.AddPluginKey(ctx, "CNSS-0000-0000-0000-9999"); !errors.As(err, &ae) || ae.Code != "addon_invalid" ||
		!strings.Contains(ae.Message, "kennt") {
		t.Fatalf("unknown add-on: %v", err)
	}
	if _, err := r.m.AddPluginKey(ctx, sbomKey); !errors.As(err, &ae) || ae.Code != "addon_invalid" || !strings.Contains(ae.Message, "abgelaufen") {
		t.Fatalf("expired add-on: %v", err)
	}
	s, err := r.m.AddPluginKey(ctx, strings.ToLower(secretsKey))
	if err != nil {
		t.Fatal(err)
	}
	if !r.m.Has(ScanSecrets) || r.m.Limit(ScanSecretsQuota) != 500 || r.m.Has(ScanHostCIS) || r.m.Has(SSO) != true {
		t.Fatalf("after add-on: %+v", s.Values)
	}
	if s.Licensed[ScanSecrets] != 0 {
		t.Fatal("add-on counted as part of the main licence")
	}
	p := pluginOf(s, "con10er-scan-secrets")
	if p == nil || !p.Active || p.Source != PluginSourceLicense || p.KeyID != PluginKeyID(secretsKey) || p.Quota != 500 || p.Flag != ScanSecrets {
		t.Fatalf("plugin status: %+v", p)
	}
	if raw := r.store.m[pluginKeysKey]; raw == "" || strings.Contains(raw, secretsKey) {
		t.Fatal("add-on key not sealed")
	}
	if _, err := r.m.AddPluginKey(ctx, secretsKey); !errors.As(err, &ae) || ae.Code != "duplicate" {
		t.Fatalf("duplicate: %v", err)
	}
	// A second pack adds to the quota, a flat rate makes it unlimited.
	if _, err := r.m.AddPluginKey(ctx, secretsKy2); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.AddPluginKey(ctx, hostKey); err != nil {
		t.Fatal(err)
	}
	if r.m.Limit(ScanSecretsQuota) != 1000 || !r.m.Has(ScanHostCIS) || r.m.Limit(ScanHostCISQuota) != Unlimited {
		t.Fatalf("two packs and a flat: %d %d", r.m.Limit(ScanSecretsQuota), r.m.Limit(ScanHostCISQuota))
	}

	// The regular check sends the stored add-on keys along.
	r.clk.Add(25 * time.Hour)
	if _, err := r.m.Check(ctx); err != nil {
		t.Fatal(err)
	}
	sent := r.f.sentPluginKeys
	if len(sent) != 3 || !slices.Contains(sent, secretsKey) || !slices.Contains(sent, hostKey) {
		t.Fatalf("plugin_keys sent: %v", sent)
	}

	// Restart: keys and tokens come back from the store.
	r.m = r.manager()
	if r.m.Limit(ScanSecretsQuota) != 1000 || !r.m.Has(ScanHostCIS) {
		t.Fatal("add-ons not restored")
	}

	// ACTIV.8 revokes the host add-on: the next check turns it off.
	r.f.set(func() { r.f.pluginKeys[hostKey] = fakePlugin{slug: "con10er-scan-host", err: "revoked"} })
	r.clk.Add(25 * time.Hour)
	s, err = r.m.Check(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r.m.Has(ScanHostCIS) {
		t.Fatal("revoked add-on still on")
	}
	if p := pluginOf(s, "con10er-scan-host"); p == nil || p.Active || p.Error != "revoked" || p.KeyID != PluginKeyID(hostKey) {
		t.Fatalf("revoked status: %+v", p)
	}

	// Removing a key releases it at ACTIV.8.
	masked, warning, err := r.m.RemovePluginKey(ctx, PluginKeyID(secretsKy2))
	if err != nil || warning != "" || masked != MaskKey(secretsKy2) {
		t.Fatalf("remove: %q %q %v", masked, warning, err)
	}
	if n := len(r.f.deactivated); n == 0 || r.f.deact(n-1) != secretsKy2 {
		t.Fatal("add-on key not released")
	}
	if r.m.Limit(ScanSecretsQuota) != 500 {
		t.Fatalf("quota after removal: %d", r.m.Limit(ScanSecretsQuota))
	}
	if _, _, err := r.m.RemovePluginKey(ctx, "nope"); !errors.Is(err, ErrPluginKeyNotFound) {
		t.Fatalf("unknown id: %v", err)
	}

	// The licence of CON10ER is refused: the add-ons go off with it.
	r.f.set(func() { r.f.status = 403 })
	r.clk.Add(25 * time.Hour)
	if _, err := r.m.Check(ctx); err == nil {
		t.Fatal("no error")
	}
	if r.m.Has(ScanSecrets) {
		t.Fatal("add-on on with an invalid licence")
	}
	r.f.set(func() { r.f.status = 200 })

	// Removing the licence releases the add-on keys too.
	if _, err := r.m.Remove(ctx); err != nil {
		t.Fatal(err)
	}
	if r.store.m[pluginKeysKey] != "" || r.m.Has(ScanSecrets) {
		t.Fatal("add-on keys kept after removing the licence")
	}
	if !slices.Contains(r.f.deactivated, secretsKey) || !slices.Contains(r.f.deactivated, hostKey) {
		t.Fatalf("released: %v", r.f.deactivated)
	}
}

func TestPluginFromPlanAndMainFlags(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	// The operator plan carries the flags itself; ACTIV.8 lists the
	// plugins it grants (granted_by_feature) without adding to the quota.
	r.f.set(func() {
		r.f.plan = "con10er-operator"
		r.f.features = map[string]any{"scan_secrets": true, "scan_secrets_quota": 200.0, "scan_config": true, "scan_config_quota": -1.0}
		r.f.planPlugins = []string{"con10er-scan-secrets", "con10er-scan-config"}
		r.f.pluginKeys = map[string]fakePlugin{secretsKey: {slug: "con10er-scan-secrets", quota: 500.0}}
	})
	s, err := r.m.Activate(ctx, testKey)
	if err != nil {
		t.Fatal(err)
	}
	if !r.m.Has(ScanSecrets) || r.m.Limit(ScanSecretsQuota) != 200 || r.m.Limit(ScanConfigQuota) != Unlimited {
		t.Fatalf("plan values: %+v", s.Values)
	}
	if p := pluginOf(s, "con10er-scan-config"); p == nil || p.Source != PluginSourcePlan || !p.Active || p.KeyID != "" {
		t.Fatalf("plan plugin: %+v", p)
	}
	// An extra pack on top of the plan's quota adds to it.
	if _, err := r.m.AddPluginKey(ctx, secretsKey); err != nil {
		t.Fatal(err)
	}
	if r.m.Limit(ScanSecretsQuota) != 700 {
		t.Fatalf("plan + pack: %d", r.m.Limit(ScanSecretsQuota))
	}
}

func TestPluginTokenChecks(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.m.Activate(ctx, testKey); err != nil {
		t.Fatal(err)
	}
	// A plugin token signed with an unknown key is never trusted.
	r.f.set(func() {
		r.f.pluginKeys = map[string]fakePlugin{secretsKey: {slug: "con10er-scan-secrets", quota: 500.0},
			sbomKey: {slug: "con10er-scan-sbom"}}
		r.f.forgePlugin = true
	})
	var ae *ActivationError
	if _, err := r.m.AddPluginKey(ctx, secretsKey); !errors.As(err, &ae) || ae.Code != "addon_invalid" {
		t.Fatalf("forged token: %v", err)
	}
	if r.m.Has(ScanSecrets) {
		t.Fatal("forged add-on enabled")
	}
	r.f.set(func() { r.f.forgePlugin = false })

	// The verifier refuses an app token as plugin token and the reverse.
	fp := testFP
	app := r.f.sign(nil)
	if _, err := r.m.ver.VerifyPlugin(ctx, app, fp, "con10er-scan-secrets"); !errors.Is(err, ErrClaims) {
		t.Fatalf("app token as plugin: %v", err)
	}
	plug := r.f.signPlugin("con10er-scan-secrets", fp, map[string]any{"quota": 1.0}, 0)
	if _, err := r.m.ver.Verify(ctx, plug, fp); !errors.Is(err, ErrClaims) {
		t.Fatalf("plugin token as app: %v", err)
	}
	if _, err := r.m.ver.VerifyPlugin(ctx, plug, fp, "con10er-scan-host"); !errors.Is(err, ErrClaims) {
		t.Fatalf("plugin token for another plugin: %v", err)
	}
	if _, err := r.m.ver.VerifyPlugin(ctx, plug, "other-fp-0123456789", "con10er-scan-secrets"); !errors.Is(err, ErrClaims) {
		t.Fatalf("plugin token of another installation: %v", err)
	}

	// A plugin without a quota feature is unlimited.
	if _, err := r.m.AddPluginKey(ctx, sbomKey); err != nil {
		t.Fatal(err)
	}
	if !r.m.Has(ScanSBOM) || r.m.Limit(ScanSBOMQuota) != Unlimited {
		t.Fatal("sbom add-on without quota feature")
	}

	// ACTIV.8 down: the add-on keeps working until the token expires,
	// then for the grace period after the last successful check.
	r.f.set(func() { r.f.down = true })
	r.clk.Add(7*24*time.Hour + time.Minute)
	if !r.m.Has(ScanSBOM) {
		t.Fatal("add-on off in the grace period")
	}
	r.clk.Add(14 * 24 * time.Hour)
	if r.m.Has(ScanSBOM) {
		t.Fatal("add-on on after the grace period")
	}
}

func TestPluginKeyHelpers(t *testing.T) {
	if k, p, ok := NormalizePluginKey(" cnsc-abcd-efgh-ijkl-mnop "); !ok || k != "CNSC-ABCD-EFGH-IJKL-MNOP" || p.Flag != ScanConfig {
		t.Fatalf("normalize: %q %+v %v", k, p, ok)
	}
	if _, _, ok := NormalizePluginKey("CNSS-ab$d"); ok {
		t.Fatal("bad key accepted")
	}
	if !sameKey(secretsKey, "CNSS-****-****-****-1111") || sameKey(secretsKey, "CNSS-****-2222") {
		t.Fatal("sameKey")
	}
	for _, f := range ScanModuleFlags {
		if p, ok := PluginByFlag(f); !ok || p.Flag != f {
			t.Fatalf("no plugin for %s", f)
		}
	}
	if PluginKeyID(secretsKey) == PluginKeyID(secretsKy2) || len(PluginKeyID(secretsKey)) != 12 {
		t.Fatal("key ids")
	}
}
