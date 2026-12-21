package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/notify"
	"github.com/callmetechie/con10er/internal/store"
)

// Editions and licence (M34): the licence comes from ACTIV.8 and is checked
// by internal/license. Limits only refuse new things above a limit and lock
// Pro functions; containers keep running and nothing is deleted.

// LicenseOptions configures the licence check.
type LicenseOptions struct {
	// BaseURL of ACTIV.8 (default https://activ8.dev, CON10ER_LICENSE_URL).
	BaseURL string
	// ShopURL is the shop for buying and managing licences (default
	// https://con10er.com, CON10ER_SHOP_URL). CON10ER only links there; it
	// knows no shop or payment secret and never calls the admin API of ACTIV.8.
	ShopURL string
	// HTTP replaces the client for ACTIV.8 (tests).
	HTTP *http.Client
	// Limits replaces the licence (tests, development); nil uses the
	// licence of this installation.
	Limits license.LicenseLimits
	// NoLoop disables the background check (tests).
	NoLoop bool
	// Tick is how often the background loop looks for due checks
	// (default one minute).
	Tick time.Duration
}

// defaultShopURL is the shop of CON10ER.
const defaultShopURL = "https://con10er.com"

func init() {
	notificationEvents = append(notificationEvents,
		eventInfo{license.EventExpiring, "Die Lizenz von CON10ER läuft in 14 bzw. 3 Tagen ab", sevInfo},
		eventInfo{license.EventGrace, "Die Lizenz ist nicht mehr bestätigt; die Pro-Funktionen laufen noch in der Kulanzzeit (14 Tage)", sevWarning},
		eventInfo{license.EventExpired, "Die Kulanzzeit ist vorbei: Pro-Funktionen gesperrt, CON10ER läuft als Community weiter", sevError},
		eventInfo{license.EventInvalid, "ACTIV.8 meldet die Lizenz als ungültig: Pro-Funktionen gesperrt", sevError},
	)
}

func (h *handlers) startLicense() {
	o := h.opts.License
	cfg := license.Config{BaseURL: o.BaseURL, HTTP: o.HTTP, InstallationID: h.installationID, DeviceName: h.deviceName(),
		JWKSCachePath: h.dataPath("license-jwks.json"), Logger: h.log, Override: o.Limits,
		Notify: func(ctx context.Context, e license.Event) {
			h.notify(ctx, "", message{event: e.Name, severity: notify.Severity(e.Severity), title: e.Title, body: e.Body,
				link: "/settings/server/license"})
		}}
	if h.opts.Store != nil {
		cfg.Store = h.opts.Store
	}
	if h.opts.Secrets != nil {
		cfg.Sealer = h.opts.Secrets
	}
	if h.opts.Store == nil {
		cfg.InstallationID = nil
	}
	h.lic = license.New(cfg)
	if h.opts.Store == nil || o.NoLoop || o.Limits != nil {
		return
	}
	ctx := withActor(h.bg, actor{Type: "system", Name: "license"})
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		h.lic.Run(ctx, o.Tick)
	}()
}

// deviceName is shown in the customer's device list at ACTIV.8.
func (h *handlers) deviceName() string {
	if u, err := url.Parse(h.opts.PublicURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	if n, err := os.Hostname(); err == nil {
		return n
	}
	return "con10er"
}

// licenseLimits returns what the edition of this installation allows
// (shared with tenants and four-eyes approvals).
func (h *handlers) licenseLimits() license.LicenseLimits {
	if h.lic == nil {
		return license.Community()
	}
	return h.lic
}

// errLicense is the answer when the edition does not include a function.
func errLicense(feature string) error {
	return errStatus(http.StatusForbidden, "license_required", licenseFeatureName(feature)+
		" gehört zu den Pro-Funktionen. Ohne gültige Lizenz bleibt Bestehendes sichtbar und erhalten, lässt sich aber nicht ändern "+
		"oder neu einrichten. Lizenz: Einstellungen › Lizenz.")
}

func licenseFeatureName(key string) string {
	switch key {
	case license.SSO:
		return "Die Anmeldung über OIDC und LDAP"
	case license.FourEyes:
		return "Vier-Augen-Freigaben"
	case license.MonitoringAlerts:
		return "Die Eskalation von Alarmregeln (mit Ruhezeiten)"
	case featureAuditExport:
		return "Der Export des Audit-Logs"
	case license.AppCatalogGit:
		return "App-Kataloge aus Git"
	case license.WildcardCerts:
		return "Wildcard-Zertifikate"
	case license.CustomBranding:
		return "Eigenes Branding"
	case license.TenantIPs:
		return "Eine eigene IP pro Mandant"
	default:
		return "Diese Funktion"
	}
}

// requireFeature refuses a request when the edition lacks feature.
func (h *handlers) requireFeature(feature string) error {
	if h.licenseLimits().Has(feature) {
		return nil
	}
	return errLicense(feature)
}

// checkHostLimit refuses a new host above max_hosts; existing hosts stay
// usable whatever the limit.
func (h *handlers) checkHostLimit(ctx context.Context) error {
	limits := h.licenseLimits()
	n := limits.Limit(license.MaxHosts)
	if n == license.Unlimited {
		return nil
	}
	envs, err := h.opts.Store.ListEnvironments(store.Unscoped(ctx)) // hosts of every tenant count
	if err != nil {
		return err
	}
	if len(envs) < n {
		return nil
	}
	edition := "Community"
	if h.lic != nil && h.opts.License.Limits == nil {
		edition = license.EditionName(h.lic.Edition())
	}
	h.audit(ctx, auditEntry{Action: "environment.create", ResourceType: "environment", Outcome: outcomeDenied,
		Details: map[string]any{"reason": "license_limit", "maxHosts": n, "hosts": len(envs), "edition": edition}})
	return errStatus(http.StatusForbidden, "license_limit", fmt.Sprintf(
		"Deine Edition %s erlaubt %d Hosts, du verwaltest schon %d. Die bestehenden Hosts bleiben nutzbar. "+
			"Für weitere Hosts brauchst du eine passende Lizenz (Einstellungen › Lizenz).", edition, n, len(envs)))
}

// shopOffers are the plans the licence page links to, in the plan slugs and
// intervals of the shop's /kaufen URL. The internal operator plan is never
// offered.
var shopOffers = []struct{ plan, interval string }{
	{"pro", "month"}, {"pro", "year"}, {"pro", "lifetime"}, {"provider", "year"}, {"provider-unlimited", "year"},
}

// shopLinks returns the shop base, the customer area and the upgrade links,
// each with the return link to the licence page (?license=return).
func (h *handlers) shopLinks() (base, account string, offers []api.LicenseOffer) {
	base = strings.TrimRight(h.opts.License.ShopURL, "/")
	if base == "" {
		base = defaultShopURL
	}
	ret := strings.TrimRight(h.opts.PublicURL, "/") + "/settings/server/license?license=return"
	link := func(path string, q url.Values) string {
		if h.opts.PublicURL != "" {
			q.Set("return", ret)
		}
		return base + path + "?" + q.Encode()
	}
	account = link("/konto", url.Values{})
	offers = []api.LicenseOffer{}
	for _, o := range shopOffers {
		offers = append(offers, api.LicenseOffer{Plan: api.LicenseOfferPlan(o.plan), Interval: api.LicenseOfferInterval(o.interval),
			Url: link("/kaufen", url.Values{"plan": {o.plan}, "interval": {o.interval}})})
	}
	return base, account, offers
}

func optTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

func (h *handlers) licenseStatus(ctx context.Context) (api.LicenseStatus, error) {
	s := h.lic.Status(ctx)
	fp, err := h.installationID(ctx)
	if err != nil {
		return api.LicenseStatus{}, err
	}
	shop, account, offers := h.shopLinks()
	out := api.LicenseStatus{
		State: api.LicenseStatusState(s.State), Edition: api.LicenseEdition(s.Edition), LicensedEdition: api.LicenseEdition(s.LicensedEdition),
		HasKey: s.HasKey, Offline: s.Offline, InstallationId: fp, GraceDays: int(license.GracePeriod / (24 * time.Hour)),
		CheckIntervalHours: int(license.CheckInterval / time.Hour), Features: []api.LicenseFeature{},
		ShopUrl: shop, CustomerUrl: account, Offers: offers, ActivatedAt: optTime(s.ActivatedAt),
		Keys:       api.LicenseKeys{Source: api.LicenseKeysSource(s.Keys.Source), KeyIds: s.Keys.Kids, UpdatedAt: optTime(s.Keys.UpdatedAt)},
		ValidUntil: optTime(s.ValidUntil), TokenExpiresAt: optTime(s.TokenExpires), LastCheckAt: optTime(s.LastCheckAt),
		LastCheckOk: optTime(s.LastCheckOK), GraceUntil: optTime(s.GraceUntil),
		MaxActivations: s.MaxActivations, ActiveActivations: s.ActiveActivations,
	}
	if out.Keys.KeyIds == nil {
		out.Keys.KeyIds = []string{}
	}
	if s.HasKey && !s.Offline {
		out.NextCheckAt = optTime(s.NextCheckAt)
	}
	if e := s.EOL; e != nil {
		out.Eol = &api.LicenseEOL{Message: api.AppText{De: e.Message["de"], En: e.Message["en"]}, Source: api.LicenseEOLSource(e.Source),
			At: optTime(e.At), Lifetime: e.Lifetime}
	}
	str := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	out.Plan, out.PlanType, out.KeyMasked, out.LastError, out.Message = str(s.Plan), str(s.PlanType), str(s.KeyMasked), str(s.LastError), str(s.Message)
	if s.Reason != "" {
		out.Reason = ptr(api.LicenseStatusReason(s.Reason))
	}
	envs, err := h.opts.Store.ListEnvironments(store.Unscoped(ctx))
	if err != nil {
		return out, err
	}
	tenants, err := h.opts.Store.ListTenants(store.Unscoped(ctx))
	if err != nil {
		return out, err
	}
	for _, k := range license.Keys {
		f := api.LicenseFeature{Key: api.LicenseFeatureKey(k), Numeric: license.IsNumeric(k), Value: s.Values[k], Licensed: s.Values[k]}
		if s.Licensed != nil {
			f.Licensed = s.Licensed[k]
		}
		switch k {
		case license.MaxHosts:
			f.Used = ptr(len(envs))
		case license.MaxTenants:
			// Every tenant counts, the default tenant included (M35).
			f.Used = ptr(len(tenants))
		}
		out.Features = append(out.Features, f)
	}
	return out, nil
}

func (h *handlers) GetLicense(ctx context.Context, _ api.GetLicenseRequestObject) (api.GetLicenseResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	out, err := h.licenseStatus(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetLicense200JSONResponse(out), nil
}

func (h *handlers) GetLicenseSummary(ctx context.Context, _ api.GetLicenseSummaryRequestObject) (api.GetLicenseSummaryResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s := h.lic.Status(ctx)
	out := api.LicenseSummary{Edition: api.LicenseEdition(s.Edition), LicensedEdition: ptr(api.LicenseEdition(s.LicensedEdition)),
		State: api.LicenseSummaryState(s.State), GraceUntil: optTime(s.GraceUntil), Values: map[string]int{}}
	if s.Reason != "" {
		out.Reason = ptr(api.LicenseSummaryReason(s.Reason))
	}
	if s.EOL != nil {
		out.Eol = &api.AppText{De: s.EOL.Message["de"], En: s.EOL.Message["en"]}
	}
	limits := h.licenseLimits()
	for _, k := range license.Keys {
		out.Values[k] = limits.Limit(k)
		if !license.IsNumeric(k) {
			out.Values[k] = 0
			if limits.Has(k) {
				out.Values[k] = 1
			}
		}
	}
	return api.GetLicenseSummary200JSONResponse(out), nil
}

func licenseAuditDetails(s api.LicenseStatus) map[string]any {
	d := map[string]any{"edition": s.Edition, "state": s.State, "offline": s.Offline}
	if s.Plan != nil {
		d["plan"] = *s.Plan
	}
	if s.KeyMasked != nil {
		d["key"] = *s.KeyMasked
	}
	return d
}

// licenseActivationError maps a refused key or file to an API error.
func licenseActivationError(err error) error {
	var ae *license.ActivationError
	if !errors.As(err, &ae) {
		return err
	}
	switch ae.Code {
	case "unavailable":
		return errStatus(http.StatusBadGateway, "unavailable", ae.Message)
	case "key_format", "file_invalid":
		return errStatus(http.StatusBadRequest, ae.Code, ae.Message)
	default:
		return errStatus(http.StatusConflict, ae.Code, ae.Message)
	}
}

func (h *handlers) SetLicenseKey(ctx context.Context, req api.SetLicenseKeyRequestObject) (api.SetLicenseKeyResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	key, _ := license.NormalizeKey(req.Body.Key)
	if _, err := h.lic.Activate(ctx, key); err != nil {
		h.audit(ctx, auditEntry{Action: "license.activate", ResourceType: "license", ResourceName: license.MaskKey(key),
			Outcome: outcomeFailure, Details: map[string]any{"error": err.Error()}})
		return nil, licenseActivationError(err)
	}
	out, err := h.licenseStatus(ctx)
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "license.activate", ResourceType: "license", ResourceName: license.MaskKey(key),
		Outcome: outcomeSuccess, Details: licenseAuditDetails(out)})
	return api.SetLicenseKey200JSONResponse(out), nil
}

func (h *handlers) RemoveLicenseKey(ctx context.Context, _ api.RemoveLicenseKeyRequestObject) (api.RemoveLicenseKeyResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	before := h.lic.Status(ctx)
	warning, err := h.lic.Remove(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.licenseStatus(ctx)
	if err != nil {
		return nil, err
	}
	details := map[string]any{"edition": before.LicensedEdition, "key": before.KeyMasked}
	if warning != "" {
		out.Warning = ptr(warning)
		details["warning"] = warning
	}
	h.audit(ctx, auditEntry{Action: "license.remove", ResourceType: "license", ResourceName: before.KeyMasked,
		Outcome: outcomeSuccess, Details: details})
	return api.RemoveLicenseKey200JSONResponse(out), nil
}

func (h *handlers) ImportLicenseFile(ctx context.Context, req api.ImportLicenseFileRequestObject) (api.ImportLicenseFileResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	if _, err := h.lic.ImportFile(ctx, []byte(req.Body.Content)); err != nil {
		h.audit(ctx, auditEntry{Action: "license.import", ResourceType: "license", Outcome: outcomeFailure,
			Details: map[string]any{"error": err.Error()}})
		return nil, licenseActivationError(err)
	}
	out, err := h.licenseStatus(ctx)
	if err != nil {
		return nil, err
	}
	name := ""
	if out.KeyMasked != nil {
		name = *out.KeyMasked
	}
	h.audit(ctx, auditEntry{Action: "license.import", ResourceType: "license", ResourceName: name, Outcome: outcomeSuccess,
		Details: licenseAuditDetails(out)})
	return api.ImportLicenseFile200JSONResponse(out), nil
}

func (h *handlers) CheckLicense(ctx context.Context, req api.CheckLicenseRequestObject) (api.CheckLicenseResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	_, cerr := h.lic.Check(ctx)
	h.lic.Notifications(ctx)
	out, err := h.licenseStatus(ctx)
	if err != nil {
		return nil, err
	}
	details := licenseAuditDetails(out)
	if req.Params.Trigger != nil && *req.Params.Trigger == api.CheckLicenseParamsTriggerReturn {
		details["trigger"] = "shop_return"
	}
	outcome := outcomeSuccess
	if cerr != nil {
		details["error"], outcome = cerr.Error(), outcomeFailure
	}
	h.audit(ctx, auditEntry{Action: "license.check", ResourceType: "license", ResourceName: ptrOr(out.KeyMasked), Outcome: outcome,
		Details: details})
	return api.CheckLicense200JSONResponse(out), nil
}

func ptrOr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// licenseFileAudit is the audit entry of an uploaded file.
func (h *handlers) licenseFileAudit(ctx context.Context, action string, err error, details map[string]any) {
	outcome := outcomeSuccess
	if err != nil {
		outcome = outcomeFailure
		details = map[string]any{"error": err.Error()}
	}
	h.audit(ctx, auditEntry{Action: action, ResourceType: "license", ResourceName: "activ8", Outcome: outcome, Details: details})
}

func (h *handlers) ImportLicenseKeysFile(ctx context.Context, req api.ImportLicenseKeysFileRequestObject) (api.ImportLicenseKeysFileResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	kids, _, err := h.lic.ImportKeys(ctx, []byte(req.Body.Content))
	if err != nil {
		h.licenseFileAudit(ctx, "license.keys_import", err, nil)
		return nil, licenseActivationError(err)
	}
	out, err := h.licenseStatus(ctx)
	if err != nil {
		return nil, err
	}
	h.licenseFileAudit(ctx, "license.keys_import", nil, map[string]any{"keyIds": kids, "state": out.State})
	return api.ImportLicenseKeysFile200JSONResponse(out), nil
}

func (h *handlers) ImportLicenseEolFile(ctx context.Context, req api.ImportLicenseEolFileRequestObject) (api.ImportLicenseEolFileResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	if _, err := h.lic.ImportEOL(ctx, []byte(req.Body.Content)); err != nil {
		h.licenseFileAudit(ctx, "license.eol_import", err, nil)
		return nil, licenseActivationError(err)
	}
	out, err := h.licenseStatus(ctx)
	if err != nil {
		return nil, err
	}
	d := map[string]any{"state": out.State}
	if out.Eol != nil {
		d["lifetime"] = out.Eol.Lifetime
	}
	h.licenseFileAudit(ctx, "license.eol_import", nil, d)
	return api.ImportLicenseEolFile200JSONResponse(out), nil
}
