package license

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// Plugin is an add-on product of con10er in ACTIV.8 (kind plugin). A
// scanner module is enabled when the licence of CON10ER carries its flag
// (plan feature, e.g. the operator plan) or when a valid plugin licence
// for it is present; the plugin's scan quota is its feature "quota".
type Plugin struct {
	Slug   string // product slug in ACTIV.8
	Prefix string // key prefix
	Flag   string // feature of the main licence the plugin enables
	Quota  string // quota feature of the main licence it adds to
}

// Plugins of con10er (scanner modules, 0.9.0).
var Plugins = []Plugin{
	{Slug: "con10er-scan-secrets", Prefix: "CNSS", Flag: ScanSecrets, Quota: ScanSecretsQuota},
	{Slug: "con10er-scan-config", Prefix: "CNSC", Flag: ScanConfig, Quota: ScanConfigQuota},
	{Slug: "con10er-scan-host", Prefix: "CNSH", Flag: ScanHostCIS, Quota: ScanHostCISQuota},
	{Slug: "con10er-scan-sbom", Prefix: "CNSB", Flag: ScanSBOM, Quota: ScanSBOMQuota},
	{Slug: "con10er-scan-k8s", Prefix: "CNSK", Flag: ScanK8s, Quota: ScanK8sQuota},
	{Slug: "con10er-scan-external", Prefix: "CNSE", Flag: ScanExternal, Quota: ScanExternalQuota},
}

// PluginQuotaFeature is the number feature of every scanner plugin.
const PluginQuotaFeature = "quota"

// Sources of a plugin in the answer of ACTIV.8.
const (
	PluginSourcePlan     = "plan"     // granted by a feature of the plan (granted_by_feature)
	PluginSourceLifetime = "lifetime" // included in a lifetime licence
	PluginSourceLicense  = "license"  // own key in plugin_keys
)

// pluginKeysKey keeps the add-on keys, sealed, as a JSON list.
const (
	pluginKeysKey = "license.plugin_keys"
	pluginKeysAAD = "license-plugin-keys"
)

// PluginBySlug returns the plugin with slug.
func PluginBySlug(slug string) (Plugin, bool) {
	for _, p := range Plugins {
		if p.Slug == slug {
			return p, true
		}
	}
	return Plugin{}, false
}

// PluginByFlag returns the plugin that enables flag.
func PluginByFlag(flag string) (Plugin, bool) {
	for _, p := range Plugins {
		if p.Flag == flag {
			return p, true
		}
	}
	return Plugin{}, false
}

// pluginOfKey returns the plugin a key belongs to (by its prefix).
func pluginOfKey(key string) (Plugin, bool) {
	for _, p := range Plugins {
		if strings.HasPrefix(key, p.Prefix+"-") {
			return p, true
		}
	}
	return Plugin{}, false
}

// NormalizePluginKey trims and upper-cases an add-on key and checks its
// form (CNSS-, CNSC-, CNSH-, CNSB-, CNSK- or CNSE-, letters, digits and dashes).
func NormalizePluginKey(key string) (string, Plugin, bool) {
	k := strings.ToUpper(strings.TrimSpace(key))
	p, ok := pluginOfKey(k)
	if !ok || len(k) < 9 || len(k) > 64 {
		return k, Plugin{}, false
	}
	for _, r := range k {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' {
			return k, Plugin{}, false
		}
	}
	return k, p, true
}

// PluginKeyID is the stable ID of a stored add-on key (never the key).
func PluginKeyID(key string) string {
	sum := sha256.Sum256([]byte("con10er-plugin-key:" + key))
	return hex.EncodeToString(sum[:6])
}

// sameKey reports whether masked (as ACTIV.8 masks it) shows key: the
// first and the last group must match.
func sameKey(key, masked string) bool {
	if masked == "" {
		return false
	}
	k, m := strings.Split(key, "-"), strings.Split(strings.ToUpper(masked), "-")
	return len(k) > 1 && len(m) > 1 && k[0] == m[0] && k[len(k)-1] == m[len(m)-1]
}

// pluginState is one plugin of the last successful validation.
type pluginState struct {
	Slug      string `json:"slug"`
	Source    string `json:"source"`
	KeyMasked string `json:"keyMasked,omitempty"`
	Valid     bool   `json:"valid"`
	Error     string `json:"error,omitempty"`
	Token     string `json:"token,omitempty"`
}

// PluginStatus describes an add-on of this installation.
type PluginStatus struct {
	Slug string
	// Flag is the feature of the main licence the plugin enables.
	Flag   string
	Source string
	// KeyID and KeyMasked are set for own keys (source license).
	KeyID     string
	KeyMasked string
	// Valid: ACTIV.8 confirmed it and its token verified; Active: it
	// counts now (valid, main licence usable, not lapsed).
	Valid  bool
	Active bool
	// Error is the code of ACTIV.8 (expired, revoked, …), token_invalid,
	// or not_checked for a stored key no validation answered yet.
	Error        string
	Quota        int
	ValidUntil   time.Time
	TokenExpires time.Time
}

// verifyPluginsLocked verifies the stored plugin tokens.
func (m *Manager) verifyPluginsLocked(ctx context.Context, fp string) {
	m.pluginClaims = map[int]*Claims{}
	for i, p := range m.st.Plugins {
		if p.Token == "" || !p.Valid {
			continue
		}
		c, err := m.ver.VerifyPlugin(ctx, p.Token, fp, p.Slug)
		if authentic(err) {
			m.pluginClaims[i] = c
		} else {
			m.cfg.Logger.Warn("stored plugin token not verified", "plugin", p.Slug, "error", err)
		}
	}
}

// pluginStates verifies the plugins of a validation; an entry whose token
// does not verify counts as invalid (token_invalid).
func (m *Manager) pluginStates(ctx context.Context, fp string, res []PluginResult) ([]pluginState, map[int]*Claims) {
	out := make([]pluginState, 0, len(res))
	claims := map[int]*Claims{}
	for _, r := range res {
		if _, known := PluginBySlug(r.Slug); !known {
			continue
		}
		st := pluginState{Slug: r.Slug, Source: r.Source, KeyMasked: r.KeyMasked, Valid: r.Valid, Error: r.Error}
		if r.Valid {
			c, err := m.ver.VerifyPlugin(ctx, r.Token, fp, r.Slug)
			if err != nil {
				st.Valid, st.Error = false, "token_invalid"
				m.cfg.Logger.Warn("plugin token not verified", "plugin", r.Slug, "error", err)
			} else {
				st.Token = r.Token
				claims[len(out)] = c
			}
		}
		out = append(out, st)
	}
	return out, claims
}

// pluginQuota is the quota of a plugin token: its feature "quota", -1 when
// the plugin has none (an add-on without limit).
func pluginQuota(c *Claims) int {
	if _, ok := c.Features[PluginQuotaFeature]; !ok {
		return Unlimited
	}
	return c.Value(PluginQuotaFeature)
}

// addQuota adds a quota to another (-1 wins).
func addQuota(a, b int) int {
	if a == Unlimited || b == Unlimited {
		return Unlimited
	}
	return a + b
}

// pluginLapsed reports whether a plugin token no longer counts: its licence
// ended or it was not confirmed, each longer ago than the grace period
// (the same rule as for the licence of CON10ER).
func (m *Manager) pluginLapsed(c *Claims, now time.Time) bool {
	end, exp := c.LicenceEnd(), c.Expires()
	over := !end.IsZero() && !end.After(now)
	if !over && exp.After(now) {
		return false
	}
	confirmed := m.st.LastCheckOK
	if confirmed.IsZero() {
		confirmed = exp
	}
	if over && end.Before(confirmed) {
		confirmed = end
	}
	return !now.Before(confirmed.Add(GracePeriod))
}

// pluginsLocked describes the add-ons and returns the effective values with
// them: an active plugin with an own key or from a lifetime licence turns
// its module on and adds its quota. Plugins granted by the plan add
// nothing: the plan's own flag and quota already count.
func (m *Manager) pluginsLocked(base map[string]int, mainUsable bool) ([]PluginStatus, map[string]int) {
	now := m.now()
	keys := m.pluginKeys
	values := base
	copied := false
	var out []PluginStatus
	matched := map[string]bool{}
	for i, p := range m.st.Plugins {
		pl, _ := PluginBySlug(p.Slug)
		ps := PluginStatus{Slug: p.Slug, Flag: pl.Flag, Source: p.Source, KeyMasked: p.KeyMasked, Valid: p.Valid, Error: p.Error}
		if p.Source == PluginSourceLicense {
			for _, k := range keys {
				if !matched[k] && sameKey(k, p.KeyMasked) {
					ps.KeyID, matched[k] = PluginKeyID(k), true
					break
				}
			}
		}
		if c := m.pluginClaims[i]; c != nil {
			ps.Quota, ps.ValidUntil, ps.TokenExpires = pluginQuota(c), c.LicenceEnd(), c.Expires()
			ps.Active = p.Valid && mainUsable && !m.pluginLapsed(c, now)
		} else {
			ps.Valid = false
			if ps.Error == "" {
				ps.Error = "token_invalid"
			}
		}
		if ps.Active && p.Source != PluginSourcePlan {
			if !copied {
				values = make(map[string]int, len(base))
				for k, v := range base {
					values[k] = v
				}
				copied = true
			}
			q := ps.Quota
			if values[pl.Flag] != 0 {
				q = addQuota(values[pl.Quota], q)
			}
			values[pl.Flag], values[pl.Quota] = 1, q
		}
		out = append(out, ps)
	}
	for _, k := range keys {
		if matched[k] {
			continue
		}
		pl, _ := pluginOfKey(k)
		out = append(out, PluginStatus{Slug: pl.Slug, Flag: pl.Flag, Source: PluginSourceLicense, KeyID: PluginKeyID(k),
			KeyMasked: MaskKey(k), Error: "not_checked"})
	}
	return out, values
}

// pluginKeysLocked returns the stored add-on keys (read once by Load).
func (m *Manager) pluginKeysLocked(_ context.Context) ([]string, error) {
	return slices.Clone(m.pluginKeys), m.pluginKeysErr
}

// readPluginKeysLocked reads the stored add-on keys.
func (m *Manager) readPluginKeysLocked(ctx context.Context) ([]string, error) {
	if m.cfg.Store == nil || m.cfg.Sealer == nil {
		return nil, nil
	}
	raw, ok, err := m.cfg.Store.LookupSetting(ctx, pluginKeysKey)
	if err != nil || !ok || raw == "" {
		return nil, err
	}
	sealed, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	b, err := m.cfg.Sealer.Open(sealed, pluginKeysAAD)
	if err != nil {
		return nil, err
	}
	var keys []string
	if err := json.Unmarshal(b, &keys); err != nil {
		return nil, err
	}
	return keys, nil
}

func (m *Manager) storePluginKeysLocked(ctx context.Context, keys []string) error {
	if m.cfg.Store == nil || m.cfg.Sealer == nil {
		return errors.New("die Add-on-Schlüssel können nicht verschlüsselt gespeichert werden")
	}
	if len(keys) == 0 {
		if err := m.cfg.Store.DeleteSetting(ctx, pluginKeysKey); err != nil {
			return err
		}
		m.pluginKeys = nil
		return nil
	}
	b, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	if err := m.cfg.Store.SetSetting(ctx, pluginKeysKey, base64.StdEncoding.EncodeToString(m.cfg.Sealer.Seal(b, pluginKeysAAD))); err != nil {
		return err
	}
	m.pluginKeys = slices.Clone(keys)
	return nil
}

// PluginErrorText explains an error code of a plugin entry.
func PluginErrorText(code string) string {
	switch code {
	case "not_found":
		return "ACTIV.8 kennt diesen Add-on-Schlüssel nicht"
	case "wrong_product":
		return "Der Schlüssel gehört zu einem anderen Produkt"
	case "covered_by_plan":
		return "Das Modul ist schon in deiner CON10ER-Lizenz enthalten – der Schlüssel wird nicht gebraucht"
	case "covered_by_lifetime":
		return "Das Modul ist schon in deiner Lifetime-Lizenz enthalten – der Schlüssel wird nicht gebraucht"
	case "product_inactive":
		return "Das Add-on wird derzeit nicht angeboten"
	case "expired":
		return "Der Add-on-Schlüssel ist abgelaufen"
	case "suspended", "revoked", "refunded", "disputed":
		return "Der Add-on-Schlüssel ist gesperrt (" + code + ")"
	case "activation_limit":
		return "Der Add-on-Schlüssel ist schon auf einer anderen Installation aktiv – gib ihn dort oder im Kundenkonto frei"
	case "token_invalid":
		return "Das Token des Add-ons ließ sich nicht prüfen"
	case "":
		return "ACTIV.8 hat den Add-on-Schlüssel nicht bestätigt"
	default:
		return "ACTIV.8 lehnt den Add-on-Schlüssel ab (" + code + ")"
	}
}

// AddPluginKey validates the licence with an additional add-on key and
// stores it when ACTIV.8 confirms it for this installation. It needs an
// online licence key of CON10ER: plugin keys are only sent along with it.
func (m *Manager) AddPluginKey(ctx context.Context, key string) (Status, error) {
	k, pl, ok := NormalizePluginKey(key)
	if !ok {
		return Status{}, &ActivationError{Code: "key_format", Message: "Der Schlüssel ist kein Add-on-Schlüssel eines Scanner-Moduls (CNSS-, CNSC-, CNSH-, CNSB-, CNSK- oder CNSE-…)"}
	}
	m.mu.Lock()
	if err := m.loadLocked(ctx); err != nil {
		m.mu.Unlock()
		return Status{}, err
	}
	main, kerr := m.keyLocked(ctx)
	offline := m.st.Offline
	keys, perr := m.pluginKeysLocked(ctx)
	m.mu.Unlock()
	switch {
	case offline:
		return Status{}, &ActivationError{Code: "offline", Message: "Mit einer Offline-Lizenz lassen sich Add-on-Schlüssel nicht prüfen – trag den Lizenzschlüssel online ein"}
	case kerr != nil || main == "":
		return Status{}, &ActivationError{Code: "no_licence", Message: "Add-on-Schlüssel gelten zusammen mit einem Lizenzschlüssel von CON10ER – trag zuerst ihn ein (Einstellungen › Lizenz)"}
	case perr != nil:
		return Status{}, perr
	case slices.Contains(keys, k):
		return Status{}, &ActivationError{Code: "duplicate", Message: "Dieser Add-on-Schlüssel ist schon eingetragen"}
	}
	fp, err := m.Fingerprint(ctx)
	if err != nil {
		return Status{}, err
	}
	all := append(slices.Clone(keys), k)
	res, err := m.client.Validate(ctx, main, fp, m.device(), all)
	if err != nil {
		var inv *ErrInvalid
		if errors.As(err, &inv) {
			return Status{}, &ActivationError{Code: "license_invalid", Message: "ACTIV.8 bestätigt die Lizenz von CON10ER nicht – prüf sie unter Einstellungen › Lizenz"}
		}
		return Status{}, &ActivationError{Code: "unavailable", Message: "ACTIV.8 ist nicht erreichbar (" + err.Error() + ")"}
	}
	c, err := m.ver.Verify(ctx, res.Token, fp)
	if err != nil {
		return Status{}, &ActivationError{Code: "token_invalid", Message: "Das Lizenz-Token von ACTIV.8 ließ sich nicht prüfen: " + err.Error()}
	}
	states, claims := m.pluginStates(ctx, fp, res.Plugins)
	confirmed, code := false, "not_found"
	for _, s := range states {
		if s.Slug == pl.Slug && s.Source == PluginSourceLicense && sameKey(k, s.KeyMasked) {
			confirmed, code = s.Valid, s.Error
			break
		}
	}
	if !confirmed {
		return Status{}, &ActivationError{Code: "addon_invalid", Message: PluginErrorText(code)}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.storePluginKeysLocked(ctx, all); err != nil {
		return Status{}, err
	}
	now := m.now()
	info := res.License
	m.st.Token, m.st.Info, m.st.LastCheckAt, m.st.LastCheckOK, m.st.LastError = res.Token, &info, now, now, ""
	m.st.Invalid, m.st.InvalidMessage, m.st.InvalidAt = false, "", time.Time{}
	m.st.Plugins, m.claims, m.pluginClaims = states, c, claims
	m.st.NextCheckAt = m.nextCheck(now, c)
	if err := m.saveLocked(ctx); err != nil {
		return Status{}, err
	}
	return m.statusLocked(), nil
}

// RemovePluginKey releases an add-on key at ACTIV.8 and deletes it. A
// failed release is returned as warning; the key is removed anyway.
func (m *Manager) RemovePluginKey(ctx context.Context, id string) (removed, warning string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return "", "", err
	}
	keys, err := m.pluginKeysLocked(ctx)
	if err != nil {
		return "", "", err
	}
	i := slices.IndexFunc(keys, func(k string) bool { return PluginKeyID(k) == id })
	if i < 0 {
		return "", "", ErrPluginKeyNotFound
	}
	k := keys[i]
	if fp, ferr := m.Fingerprint(ctx); ferr == nil {
		if derr := m.client.Deactivate(ctx, k, fp); derr != nil {
			warning = "Der Add-on-Schlüssel ließ sich bei ACTIV.8 nicht freigeben (" + derr.Error() +
				"). Gib ihn im Kundenkonto frei, bevor du ihn woanders einträgst."
		}
	}
	if err := m.storePluginKeysLocked(ctx, slices.Delete(keys, i, i+1)); err != nil {
		return "", warning, err
	}
	// Drop its entry until the next check answers without it.
	var states []pluginState
	claims := map[int]*Claims{}
	for j, p := range m.st.Plugins {
		if p.Source == PluginSourceLicense && sameKey(k, p.KeyMasked) {
			continue
		}
		if c := m.pluginClaims[j]; c != nil {
			claims[len(states)] = c
		}
		states = append(states, p)
	}
	m.st.Plugins, m.pluginClaims = states, claims
	if err := m.saveLocked(ctx); err != nil {
		return "", warning, err
	}
	return MaskKey(k), warning, nil
}

// ErrPluginKeyNotFound means that no stored add-on key has this ID.
var ErrPluginKeyNotFound = errors.New("Add-on-Schlüssel nicht gefunden")

// releasePluginKeysLocked releases and deletes all add-on keys (when the
// licence is removed).
func (m *Manager) releasePluginKeysLocked(ctx context.Context, fp string) (warning string) {
	keys, err := m.pluginKeysLocked(ctx)
	if err != nil || len(keys) == 0 {
		return ""
	}
	failed := 0
	for _, k := range keys {
		if fp == "" || m.client.Deactivate(ctx, k, fp) != nil {
			failed++
		}
	}
	if err := m.storePluginKeysLocked(ctx, nil); err != nil {
		m.cfg.Logger.Warn("deleting add-on keys failed", "error", err)
	}
	if failed > 0 {
		return "Add-on-Schlüssel ließen sich bei ACTIV.8 nicht freigeben; gib sie im Kundenkonto frei."
	}
	return ""
}
