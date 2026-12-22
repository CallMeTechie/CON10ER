package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/extscan"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// External scan (scanner module "external"): the public face of the
// tenant's domains – TLS, certificate, a few TCP ports, security headers,
// redirect and banner – graded A+ to F by package extscan. A self-hosted
// installation cannot see itself from outside, so by default the check
// runs at the vendor's scanning service (remote, authenticated with the
// licence key like the support API); the operator can switch to local
// (from this server, not from outside) for air-gapped or test setups.
//
// Only domains CON10ER manages (proxy hosts, stack domains) or domains
// confirmed by the TXT record _con10er-verify.<domain> may be checked –
// both runners, no foreign targets. One domain check is one scan of the
// quota; every domain passes the Metering Gate on its own.

// ExternalScanOptions configures the external scan.
type ExternalScanOptions struct {
	// Endpoint of the scanning service (CON10ER_EXTERNAL_SCAN_URL,
	// default extscan.DefaultEndpoint).
	Endpoint string
	// HTTP replaces the client of the remote runner (tests).
	HTTP *http.Client
	// Checker replaces the checker of the local runner (tests).
	Checker *extscan.Checker
	// Resolver replaces the TXT lookup of the DNS proof (tests).
	Resolver extscan.TXTResolver
	// Tick is how often the weekly checks are looked for (default 1 h).
	Tick time.Duration
	// NoLoop disables the weekly checks in the background (tests).
	NoLoop bool
}

// Settings and events of the external scan.
const (
	settingExtRunner   = "scanmods.external.runner"
	settingExtToken    = "scanmods.external.verify_token" //nolint:gosec // G101: name of a setting
	settingExtLocation = "scanmods.external.location"

	eventExternalCertificate = "scan.external.certificate"
	eventExternalGrade       = "scan.external.grade"

	externalWeekly = 7 * 24 * time.Hour
)

// Run states of the external scan.
const (
	extRunning   = "running"
	extSucceeded = "succeeded"
	extFailed    = "failed"
)

// extState keeps the domains being checked now (guarded by handlers.extMu).
type extState struct {
	running map[string]bool // tenant + "/" + domain
}

func (h *handlers) extOpts() ExternalScanOptions {
	o := h.opts.ExternalScan
	if o.Endpoint == "" {
		o.Endpoint = extscan.DefaultEndpoint
	}
	if o.Tick <= 0 {
		o.Tick = time.Hour
	}
	return o
}

func (h *handlers) extRunnerMode(ctx context.Context) string {
	if v, err := h.opts.Store.GetSetting(store.Unscoped(ctx), settingExtRunner); err == nil && v == extscan.ModeLocal {
		return extscan.ModeLocal
	}
	return extscan.ModeRemote
}

var extTokenMu sync.Mutex

// extVerifyToken is the token of this installation in the TXT records.
func (h *handlers) extVerifyToken(ctx context.Context) (string, error) {
	extTokenMu.Lock()
	defer extTokenMu.Unlock()
	uctx := store.Unscoped(ctx)
	if v, err := h.opts.Store.GetSetting(uctx, settingExtToken); err == nil && v != "" {
		return v, nil
	}
	tok := extscan.NewToken()
	return tok, h.opts.Store.SetSetting(uctx, settingExtToken, tok)
}

// managedDomains returns the domains CON10ER manages for a tenant and what makes them managed.
func (h *handlers) managedDomains(ctx context.Context, tenant string) map[string]string {
	uctx := store.Unscoped(ctx)
	out := map[string]string{}
	envTenant := map[string]string{}
	if envs, err := h.opts.Store.ListEnvironments(uctx); err == nil {
		for _, e := range envs {
			envTenant[e.ID] = e.TenantID
		}
	}
	norm := func(t string) string {
		if t == "" {
			return store.DefaultTenantID
		}
		return t
	}
	if routes, err := h.opts.Store.ListProxyRoutes(uctx, ""); err == nil {
		for _, r := range routes {
			t := r.TenantID
			if t == "" {
				t = envTenant[r.EnvironmentID]
			}
			if norm(t) != tenant {
				continue
			}
			if d, err := extscan.NormalizeDomain(r.Hostname); err == nil {
				out[d] = "Proxy-Host"
			}
		}
	}
	if sds, err := h.opts.Store.ListStackDomains(uctx); err == nil {
		for _, sd := range sds {
			s, err := h.opts.Store.GetStack(uctx, sd.StackID)
			if err != nil || norm(envTenant[s.EnvironmentID]) != tenant {
				continue
			}
			if d, err := extscan.NormalizeDomain(sd.Domain); err == nil {
				if _, ok := out[d]; !ok {
					out[d] = "Stack " + s.Name
				}
			}
		}
	}
	return out
}

func toAPIExternalRun(r store.ExternalRun) api.ExternalRun {
	out := api.ExternalRun{Id: r.ID, Domain: r.Domain, Status: api.ExternalRunStatus(r.Status), Mode: api.ExternalRunMode(r.Mode),
		Location: nonEmpty(r.Location), Source: api.ExternalRunSource(r.Source), Total: r.Total, DaysLeft: r.DaysLeft, Error: nonEmpty(r.Error),
		StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, CreatedBy: nonEmpty(r.CreatedBy),
		Counts: api.ModuleCounts{Critical: r.Critical, High: r.High, Medium: r.Medium, Low: r.Low}}
	if r.Grade != "" {
		out.Grade = ptr(api.ExternalRunGrade(r.Grade))
	}
	var rep extscan.Report
	if json.Unmarshal([]byte(r.Report), &rep) == nil {
		out.Counts.Info = extscan.Count(rep.Findings).Info
	}
	return out
}

// externalDomains lists the domains of a tenant with their newest check.
func (h *handlers) externalDomains(ctx context.Context, tenant string) ([]api.ExternalDomain, error) {
	uctx := store.Unscoped(ctx)
	managed := h.managedDomains(ctx, tenant)
	rows, err := h.opts.Store.ListExternalDomains(uctx, tenant)
	if err != nil {
		return nil, err
	}
	latest, err := h.opts.Store.LatestExternalRuns(uctx, tenant)
	if err != nil {
		return nil, err
	}
	byName := map[string]*api.ExternalDomain{}
	for d, by := range managed {
		byName[d] = &api.ExternalDomain{Domain: d, Origin: "managed", ManagedBy: ptr(by)}
	}
	for _, x := range rows {
		o := byName[x.Domain]
		if o == nil {
			o = &api.ExternalDomain{Domain: x.Domain, Origin: "pending"}
			if x.VerifiedAt != nil {
				o.Origin = "verified"
			}
			byName[x.Domain] = o
		}
		o.Weekly = x.Weekly
		o.VerifiedAt = x.VerifiedAt
		if x.VerifiedName != "" {
			o.VerifiedName = ptr(x.VerifiedName)
		}
	}
	running, err := h.opts.Store.ListExternalRuns(uctx, store.ExternalRunFilter{TenantID: tenant, Status: extRunning, Limit: 1000})
	if err != nil {
		return nil, err
	}
	out := make([]api.ExternalDomain, 0, len(byName))
	for d, o := range byName {
		if o.Origin != "managed" {
			o.VerifyRecord = ptr(extscan.VerifyPrefix + d)
		}
		if r, ok := latest[d]; ok {
			ar := toAPIExternalRun(r)
			o.Last = &ar
			if prev, err := h.opts.Store.ListExternalRuns(uctx, store.ExternalRunFilter{TenantID: tenant, Domain: d, Status: extSucceeded,
				Limit: 2}); err == nil && len(prev) == 2 && prev[0].ID == r.ID && prev[1].Grade != "" {
				o.PreviousGrade = ptr(prev[1].Grade)
			}
		}
		o.Running = slices.ContainsFunc(running, func(r store.ExternalRun) bool { return r.Domain == d })
		out = append(out, *o)
	}
	slices.SortFunc(out, func(a, b api.ExternalDomain) int { return strings.Compare(a.Domain, b.Domain) })
	return out, nil
}

// extPrincipal checks that the caller may read (or run) external scans:
// the scan permission on any host of the tenant.
func extPrincipal(ctx context.Context, perm string) (*principal, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(perm) {
		return nil, errForbidden
	}
	return p, nil
}

func (h *handlers) GetExternalScan(ctx context.Context, _ api.GetExternalScanRequestObject) (api.GetExternalScanResponseObject, error) {
	p, err := extPrincipal(ctx, auth.PermScanRead)
	if err != nil {
		return nil, err
	}
	tenant := settingsTenant(ctx)
	ds, err := h.externalDomains(ctx, tenant)
	if err != nil {
		return nil, err
	}
	tok, err := h.extVerifyToken(ctx)
	if err != nil {
		return nil, err
	}
	run := p.Grants.HasAnyEnv(auth.PermScanRun)
	out := api.ExternalScanStatus{Domains: ds, VerifyToken: tok, Runner: api.ExternalScanStatusRunner(h.extRunnerMode(ctx)), CanManage: run,
		CanRun: run}
	if loc, err := h.opts.Store.GetSetting(store.Unscoped(ctx), settingExtLocation); err == nil && loc != "" {
		out.Location = ptr(loc)
	}
	return api.GetExternalScan200JSONResponse(out), nil
}

// externalDomainOf returns a domain of the tenant in the API form.
func (h *handlers) externalDomainOf(ctx context.Context, tenant, domain string) (api.ExternalDomain, error) {
	ds, err := h.externalDomains(ctx, tenant)
	if err != nil {
		return api.ExternalDomain{}, err
	}
	for _, d := range ds {
		if d.Domain == domain {
			return d, nil
		}
	}
	return api.ExternalDomain{}, errStatus(http.StatusNotFound, "not_found", "Domain nicht gefunden")
}

func (h *handlers) txtResolver() extscan.TXTResolver {
	if r := h.extOpts().Resolver; r != nil {
		return r
	}
	return nil
}

// verifyExternalTXT looks up the TXT record and stores the proof.
func (h *handlers) verifyExternalTXT(ctx context.Context, x *store.ExternalDomain) (bool, error) {
	tok, err := h.extVerifyToken(ctx)
	if err != nil {
		return false, err
	}
	vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ok, at := extscan.Verified(vctx, h.txtResolver(), x.Domain, tok)
	if !ok {
		return false, nil
	}
	now := time.Now().UTC()
	x.VerifiedAt, x.VerifiedName = &now, at
	return true, h.opts.Store.SaveExternalDomain(store.Unscoped(ctx), *x)
}

func (h *handlers) AddExternalDomain(ctx context.Context, req api.AddExternalDomainRequestObject) (api.AddExternalDomainResponseObject, error) {
	p, err := extPrincipal(ctx, auth.PermScanRun)
	if err != nil {
		return nil, err
	}
	d, err := extscan.NormalizeDomain(req.Body.Domain)
	if err != nil {
		return nil, badRequest("Keine gültige Domain (z. B. status.example.de)")
	}
	tenant := settingsTenant(ctx)
	uctx := store.Unscoped(ctx)
	_, err = h.opts.Store.GetExternalDomain(uctx, tenant, d)
	switch {
	case err == nil:
		return nil, errStatus(http.StatusConflict, "exists", "Die Domain steht schon in der Liste")
	case !isStoreNotFound(err):
		return nil, err
	}
	x := store.ExternalDomain{TenantID: tenant, Domain: d, Weekly: deref(req.Body.Weekly), CreatedAt: time.Now().UTC(), CreatedBy: p.User.Username}
	if err := h.opts.Store.SaveExternalDomain(uctx, x); err != nil {
		return nil, err
	}
	_, managed := h.managedDomains(ctx, tenant)[d]
	verified := false
	if !managed {
		if verified, err = h.verifyExternalTXT(ctx, &x); err != nil {
			return nil, err
		}
	}
	h.audit(ctx, auditEntry{Action: "scan.external.domain.add", ResourceType: "domain", ResourceID: d, ResourceName: d, Outcome: outcomeSuccess,
		TenantID: tenant, Details: map[string]any{"managed": managed, "verified": verified, "weekly": x.Weekly}})
	out, err := h.externalDomainOf(ctx, tenant, d)
	if err != nil {
		return nil, err
	}
	return api.AddExternalDomain200JSONResponse(out), nil
}

func (h *handlers) VerifyExternalDomain(ctx context.Context, req api.VerifyExternalDomainRequestObject) (api.VerifyExternalDomainResponseObject, error) {
	if _, err := extPrincipal(ctx, auth.PermScanRun); err != nil {
		return nil, err
	}
	tenant := settingsTenant(ctx)
	x, err := h.opts.Store.GetExternalDomain(store.Unscoped(ctx), tenant, strings.ToLower(req.Domain))
	if isStoreNotFound(err) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Domain nicht gefunden")
	}
	if err != nil {
		return nil, err
	}
	ok, err := h.verifyExternalTXT(ctx, &x)
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.external.domain.verify", ResourceType: "domain", ResourceID: x.Domain, ResourceName: x.Domain,
		Outcome: map[bool]string{true: outcomeSuccess, false: "failure"}[ok], TenantID: tenant, Details: map[string]any{"verifiedName": x.VerifiedName}})
	if !ok {
		tok, _ := h.extVerifyToken(ctx)
		return nil, errStatus(http.StatusConflict, "not_verified", fmt.Sprintf("Kein TXT-Eintrag %s%s mit „%s“ gefunden. DNS-Änderungen brauchen "+
			"manchmal einige Minuten.", extscan.VerifyPrefix, x.Domain, extscan.VerifyValue(tok)))
	}
	out, err := h.externalDomainOf(ctx, tenant, x.Domain)
	if err != nil {
		return nil, err
	}
	return api.VerifyExternalDomain200JSONResponse(out), nil
}

func (h *handlers) UpdateExternalDomain(ctx context.Context, req api.UpdateExternalDomainRequestObject) (api.UpdateExternalDomainResponseObject, error) {
	p, err := extPrincipal(ctx, auth.PermScanRun)
	if err != nil {
		return nil, err
	}
	tenant := settingsTenant(ctx)
	d := strings.ToLower(req.Domain)
	uctx := store.Unscoped(ctx)
	x, err := h.opts.Store.GetExternalDomain(uctx, tenant, d)
	if isStoreNotFound(err) {
		// Managed domains get a row with their settings.
		if _, ok := h.managedDomains(ctx, tenant)[d]; !ok {
			return nil, errStatus(http.StatusNotFound, "not_found", "Domain nicht gefunden")
		}
		x, err = store.ExternalDomain{TenantID: tenant, Domain: d, CreatedAt: time.Now().UTC(), CreatedBy: p.User.Username}, nil
	}
	if err != nil {
		return nil, err
	}
	before := x.Weekly
	x.Weekly = req.Body.Weekly
	if err := h.opts.Store.SaveExternalDomain(uctx, x); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.external.domain.update", ResourceType: "domain", ResourceID: d, ResourceName: d, Outcome: outcomeSuccess,
		TenantID: tenant, Details: map[string]any{"weekly": x.Weekly, "previous": before}})
	out, err := h.externalDomainOf(ctx, tenant, d)
	if err != nil {
		return nil, err
	}
	return api.UpdateExternalDomain200JSONResponse(out), nil
}

func (h *handlers) DeleteExternalDomain(ctx context.Context, req api.DeleteExternalDomainRequestObject) (api.DeleteExternalDomainResponseObject, error) {
	if _, err := extPrincipal(ctx, auth.PermScanRun); err != nil {
		return nil, err
	}
	tenant := settingsTenant(ctx)
	d := strings.ToLower(req.Domain)
	if err := h.opts.Store.DeleteExternalDomain(store.Unscoped(ctx), tenant, d); err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Domain nicht gefunden")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.external.domain.delete", ResourceType: "domain", ResourceID: d, ResourceName: d, Outcome: outcomeSuccess,
		TenantID: tenant})
	return api.DeleteExternalDomain204Response{}, nil
}

// extAllowed reports whether a domain of a tenant may be checked: managed
// by CON10ER or verified by its TXT record.
func (h *handlers) extAllowed(ctx context.Context, tenant, domain string, managed map[string]string) bool {
	if _, ok := managed[domain]; ok {
		return true
	}
	x, err := h.opts.Store.GetExternalDomain(store.Unscoped(ctx), tenant, domain)
	return err == nil && x.VerifiedAt != nil
}

func (h *handlers) StartExternalScan(ctx context.Context, req api.StartExternalScanRequestObject) (api.StartExternalScanResponseObject, error) {
	p, err := extPrincipal(ctx, auth.PermScanRun)
	if err != nil {
		return nil, err
	}
	if len(req.Body.Domains) == 0 || len(req.Body.Domains) > extscan.MaxDomains {
		return nil, badRequest(fmt.Sprintf("domains: 1 bis %d Domains", extscan.MaxDomains))
	}
	runs, err := h.startExternalScans(ctx, settingsTenant(ctx), req.Body.Domains, moduleSource(ctx), p.User.Username, req.Body.AcceptPriceCents)
	if err != nil {
		return nil, err
	}
	out := api.StartExternalScan202JSONResponse{}
	for _, r := range runs {
		out = append(out, toAPIExternalRun(r))
	}
	return out, nil
}

// startExternalScans admits every domain at the gate, creates its run and
// checks them in the background.
func (h *handlers) startExternalScans(ctx context.Context, tenant string, domains []string, source, by string, acceptPrice *int,
) ([]store.ExternalRun, error) {
	uctx := store.Unscoped(ctx)
	managed := h.managedDomains(ctx, tenant)
	var list []string
	for _, raw := range domains {
		d, err := extscan.NormalizeDomain(raw)
		if err != nil {
			return nil, badRequest("Keine gültige Domain: " + raw)
		}
		if !h.extAllowed(ctx, tenant, d, managed) {
			return nil, errStatus(http.StatusConflict, "not_verified",
				d+" wird von CON10ER nicht verwaltet und ist nicht per DNS bestätigt – fremde Ziele werden nicht geprüft")
		}
		if !slices.Contains(list, d) {
			list = append(list, d)
		}
	}
	now := time.Now().UTC()
	d, err := h.gateModule(ctx, moduleScanCtx{tenant: tenant, module: scanmods.External, source: source}, now)
	if err != nil {
		return nil, err
	}
	if !d.Allowed {
		return nil, errModuleLocked(d)
	}
	if acceptPrice != nil && *acceptPrice != d.PriceCents {
		return nil, errStatus(http.StatusConflict, "price_changed",
			fmt.Sprintf("Der Preis hat sich geändert: %s statt %s", euro(d.PriceCents), euro(*acceptPrice)))
	}
	mode := h.extRunnerMode(ctx)
	h.extMu.Lock()
	if h.ext.running == nil {
		h.ext.running = map[string]bool{}
	}
	var runs []store.ExternalRun
	usage := map[string]string{}
	var refused []string
	for _, dn := range list {
		key := tenant + "/" + dn
		if h.ext.running[key] {
			refused = append(refused, dn+": läuft schon")
			continue
		}
		dec, usageID, err := h.admitModuleScan(ctx, moduleScanCtx{tenant: tenant, module: scanmods.External, source: source, targetID: dn,
			targetName: dn}, by)
		if err != nil {
			h.extMu.Unlock()
			return nil, err
		}
		if !dec.Allowed {
			refused = append(refused, dn+": "+dec.Message)
			continue
		}
		r := store.ExternalRun{ID: uuid.NewString(), TenantID: tenant, Domain: dn, Status: extRunning, Mode: mode, Source: source,
			StartedAt: time.Now().UTC(), CreatedBy: by}
		if err := h.opts.Store.CreateExternalRun(uctx, r); err != nil {
			h.extMu.Unlock()
			return nil, err
		}
		h.ext.running[key] = true
		usage[r.ID] = usageID
		runs = append(runs, r)
	}
	h.extMu.Unlock()
	if len(runs) == 0 {
		return nil, errStatus(http.StatusConflict, "not_started", strings.Join(refused, "; "))
	}
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		h.runExternal(withActor(h.bg, actor{Type: "system", Name: "external-scan"}), tenant, runs, usage)
	}()
	return runs, nil
}

// externalRunner returns the runner of the operator's choice.
func (h *handlers) externalRunner(ctx context.Context, tenant, mode string) (extscan.ScanRunner, error) {
	o := h.extOpts()
	if mode == extscan.ModeLocal {
		if o.Checker == nil {
			// Domains of tenants must not lead into the network of the server.
			d := &netguard.Dialer{Policy: netguard.Policy{AllowPrivate: tenant == store.DefaultTenantID}}
			return extscan.Local{Checker: &extscan.Checker{Dial: d.DialContext}}, nil
		}
		return extscan.Local{Checker: o.Checker}, nil
	}
	l, err := h.vendorLicense(ctx)
	if err != nil {
		return nil, err
	}
	if l.Key == "" {
		return nil, errors.New("der Prüfdienst braucht einen Lizenzschlüssel dieser Installation (oder „von diesem Server aus“ in Einstellungen › Server › Scanner-Module)")
	}
	return extscan.Remote{Endpoint: o.Endpoint, LicenceKey: l.Key, Installation: l.Installation, Version: version.Version, HTTP: o.HTTP}, nil
}

// runExternal checks the domains of runs (one request) and stores the reports.
func (h *handlers) runExternal(ctx context.Context, tenant string, runs []store.ExternalRun, usage map[string]string) {
	uctx := store.Unscoped(ctx)
	defer func() {
		h.extMu.Lock()
		for _, r := range runs {
			delete(h.ext.running, tenant+"/"+r.Domain)
		}
		h.extMu.Unlock()
	}()
	domains := make([]string, 0, len(runs))
	for _, r := range runs {
		domains = append(domains, r.Domain)
	}
	tok, _ := h.extVerifyToken(ctx)
	var res extscan.Response
	runner, err := h.externalRunner(ctx, tenant, runs[0].Mode)
	if err == nil {
		sctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		res, err = runner.Scan(sctx, extscan.Request{Domains: domains, Ports: extscan.DefaultPorts, VerifyToken: tok})
		cancel()
	}
	if res.Scanner.Location != "" && res.Scanner.Mode == extscan.ModeRemote {
		_ = h.opts.Store.SetSetting(uctx, settingExtLocation, res.Scanner.Location)
	}
	byDomain := map[string]extscan.Report{}
	for _, rep := range res.Results {
		byDomain[strings.ToLower(rep.Domain)] = rep
	}
	for _, r := range runs {
		prev, _ := h.opts.Store.LatestExternalRuns(uctx, tenant)
		before, hadBefore := prev[r.Domain]
		now := time.Now().UTC()
		r.FinishedAt, r.Location = &now, res.Scanner.Location
		rep, ok := byDomain[r.Domain]
		switch {
		case err != nil:
			r.Status, r.Error = extFailed, truncate(err.Error(), 2000)
		case !ok:
			r.Status, r.Error = extFailed, "Der Prüfdienst hat für diese Domain nichts geliefert"
		case rep.Error != "":
			r.Status, r.Error = extFailed, rep.Error
			b, _ := json.Marshal(rep)
			r.Report = string(b)
		default:
			c := extscan.Count(rep.Findings)
			r.Status, r.Grade = extSucceeded, rep.Grade
			r.Critical, r.High, r.Medium, r.Low = c.Critical, c.High, c.Medium, c.Low
			r.Total = c.Critical + c.High + c.Medium + c.Low
			if rep.Certificate != nil {
				r.DaysLeft = ptr(rep.Certificate.DaysLeft)
				if rep.Certificate.Expired && *r.DaysLeft >= 0 {
					r.DaysLeft = ptr(-1)
				}
			}
			b, _ := json.Marshal(rep)
			r.Report = string(b)
		}
		if ferr := h.opts.Store.FinishExternalRun(context.WithoutCancel(uctx), r); ferr != nil {
			h.log.ErrorContext(ctx, "finish external run", "error", ferr)
			continue
		}
		if id := usage[r.ID]; id != "" {
			_ = h.opts.Store.SetModuleUsageRun(uctx, id, r.ID)
		}
		if r.Status == extSucceeded {
			var b *store.ExternalRun
			if hadBefore {
				b = &before
			}
			h.notifyExternal(ctx, tenant, r, b)
		}
	}
}

// notifyExternal sends the certificate warnings (14 days, expired) and
// a worse grade to the existing notifications – once per change.
func (h *handlers) notifyExternal(ctx context.Context, tenant string, r store.ExternalRun, before *store.ExternalRun) {
	ctx = store.WithTenant(ctx, tenant)
	link := "/scans?tab=external&domain=" + r.Domain
	if d := r.DaysLeft; d != nil {
		was := 1 << 30
		if before != nil && before.DaysLeft != nil {
			was = *before.DaysLeft
		}
		switch {
		case *d < 0 && was >= 0:
			h.notify(ctx, "", message{event: eventExternalCertificate, severity: sevError, link: link,
				title: "Zertifikat von " + r.Domain + " ist abgelaufen",
				body:  "Der Externe Scan sieht ein abgelaufenes Zertifikat. Browser zeigen eine Warnung; erneuere das Zertifikat."})
		case *d >= 0 && *d < extscan.ExpiryWarnDays && (was >= extscan.ExpiryWarnDays || was < 0):
			h.notify(ctx, "", message{event: eventExternalCertificate, severity: sevWarning, link: link,
				title: fmt.Sprintf("Zertifikat von %s läuft in %d Tagen ab", r.Domain, *d),
				body:  "Die automatische Erneuerung hat offenbar nicht geklappt. Prüfe die Erneuerung (HTTP-01/DNS-01) des Zertifikats."})
		}
	}
	if before != nil && before.Grade != "" && extscan.GradeRank(r.Grade) > extscan.GradeRank(before.Grade) {
		h.notify(ctx, "", message{event: eventExternalGrade, severity: sevWarning, link: link,
			title: fmt.Sprintf("%s: Note %s statt %s", r.Domain, r.Grade, before.Grade),
			body:  fmt.Sprintf("Der Externe Scan bewertet %s schlechter als bei der letzten Prüfung (%d Befunde).", r.Domain, r.Total)})
	}
}

func (h *handlers) ListExternalRuns(ctx context.Context, req api.ListExternalRunsRequestObject) (api.ListExternalRunsResponseObject, error) {
	if _, err := extPrincipal(ctx, auth.PermScanRead); err != nil {
		return nil, err
	}
	limit, _ := pageParams(req.Params.Limit, nil, 20)
	list, err := h.opts.Store.ListExternalRuns(store.Unscoped(ctx), store.ExternalRunFilter{TenantID: settingsTenant(ctx),
		Domain: strings.ToLower(deref(req.Params.Domain)), Limit: limit})
	if err != nil {
		return nil, err
	}
	out := api.ListExternalRuns200JSONResponse{}
	for _, r := range list {
		out = append(out, toAPIExternalRun(r))
	}
	return out, nil
}

func (h *handlers) GetExternalRun(ctx context.Context, req api.GetExternalRunRequestObject) (api.GetExternalRunResponseObject, error) {
	if _, err := extPrincipal(ctx, auth.PermScanRead); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetExternalRun(store.Unscoped(ctx), req.RunId)
	if err != nil || r.TenantID != settingsTenant(ctx) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Prüfung nicht gefunden")
	}
	ar := toAPIExternalRun(r)
	out := api.ExternalRunDetail{Id: ar.Id, Domain: ar.Domain, Status: api.ExternalRunDetailStatus(ar.Status), Mode: api.ExternalRunDetailMode(ar.Mode),
		Location: ar.Location, Source: api.ExternalRunDetailSource(ar.Source), Counts: ar.Counts, Total: ar.Total, DaysLeft: ar.DaysLeft,
		Error: ar.Error, StartedAt: ar.StartedAt, FinishedAt: ar.FinishedAt, CreatedBy: ar.CreatedBy}
	if ar.Grade != nil {
		out.Grade = ptr(api.ExternalRunDetailGrade(*ar.Grade))
	}
	if r.Report != "" && r.Report != "{}" {
		var rep api.ExternalReport
		if err := json.Unmarshal([]byte(r.Report), &rep); err == nil {
			out.Report = &rep
		}
	}
	return api.GetExternalRun200JSONResponse(out), nil
}

// externalCard fills the card of the overview from the newest check of
// every domain of the active tenant (needs scan:read on any host).
func (h *handlers) externalCard(ctx context.Context, card *api.ScanModuleCard, add func(string)) ([]api.UrgentFinding, error) {
	urgent := []api.UrgentFinding{}
	if _, err := extPrincipal(ctx, auth.PermScanRead); err != nil {
		return urgent, nil //nolint:nilerr // no right: an empty card
	}
	latest, err := h.opts.Store.LatestExternalRuns(store.Unscoped(ctx), settingsTenant(ctx))
	if err != nil {
		return nil, err
	}
	for _, r := range latest {
		if r.Status != extSucceeded {
			continue
		}
		card.Targets++
		t := r.StartedAt
		if card.LastScanAt == nil || t.After(*card.LastScanAt) {
			card.LastScanAt = &t
		}
		var rep extscan.Report
		_ = json.Unmarshal([]byte(r.Report), &rep)
		for _, f := range rep.Findings {
			if f.Severity == extscan.SevInfo {
				card.Counts.Info++
				continue
			}
			card.Total++
			switch f.Severity {
			case extscan.SevCritical:
				card.Counts.Critical++
			case extscan.SevHigh:
				card.Counts.High++
			case extscan.SevMedium:
				card.Counts.Medium++
			default:
				card.Counts.Low++
			}
			add(f.Severity)
			if scanmods.Rank(f.Severity) >= scanmods.Rank(scanmods.SevHigh) {
				urgent = append(urgent, api.UrgentFinding{Module: api.ScanModuleKey(scanmods.External), Severity: api.ModuleSeverity(f.Severity),
					Title: f.Title, Target: r.Domain, TargetKind: ptr("domain"), Detail: "Note " + r.Grade + " · " + r.Domain, Action: "view",
					RunId: ptr(r.ID)})
			}
		}
	}
	return urgent, nil
}

// ---- weekly checks ----

func (h *handlers) startExternalLoop() {
	if h.opts.Store == nil {
		return
	}
	ctx := withActor(h.bg, actor{Type: "system", Name: "scheduler"})
	_ = h.opts.Store.FailRunningExternalRuns(store.Unscoped(ctx), "Der Server wurde während der Prüfung neu gestartet", time.Now().UTC())
	o := h.extOpts()
	if o.NoLoop {
		return
	}
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		t := time.NewTicker(o.Tick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				h.externalWeeklyTick(ctx, time.Now().UTC())
			}
		}
	}()
}

// externalWeeklyTick checks the domains with a weekly check whose last
// check is a week old.
func (h *handlers) externalWeeklyTick(ctx context.Context, now time.Time) {
	uctx := store.Unscoped(ctx)
	rows, err := h.opts.Store.ListExternalDomains(uctx, "")
	if err != nil {
		return
	}
	due := map[string][]string{}
	latest := map[string]map[string]store.ExternalRun{}
	for _, x := range rows {
		if !x.Weekly {
			continue
		}
		if latest[x.TenantID] == nil {
			latest[x.TenantID], _ = h.opts.Store.LatestExternalRuns(uctx, x.TenantID)
		}
		if r, ok := latest[x.TenantID][x.Domain]; ok && now.Sub(r.StartedAt) < externalWeekly {
			continue
		}
		due[x.TenantID] = append(due[x.TenantID], x.Domain)
	}
	for tenant, ds := range due {
		managed := h.managedDomains(ctx, tenant)
		ds = slices.DeleteFunc(ds, func(d string) bool { return !h.extAllowed(ctx, tenant, d, managed) })
		for len(ds) > 0 {
			n := min(len(ds), extscan.MaxDomains)
			if _, err := h.startExternalScans(ctx, tenant, ds[:n], scanmods.SourceSchedule, "scheduler", nil); err != nil {
				h.log.InfoContext(ctx, "weekly external scan not started", "tenant", tenant, "error", err)
			}
			ds = ds[n:]
		}
	}
}

// ---- operator setting ----

func (h *handlers) setExternalRunner(ctx context.Context, v string, details map[string]any) error {
	if v != extscan.ModeRemote && v != extscan.ModeLocal {
		return badRequest("externalRunner: remote oder local")
	}
	details["externalRunner"], details["previousExternalRunner"] = v, h.extRunnerMode(ctx)
	return h.opts.Store.SetSetting(store.Unscoped(ctx), settingExtRunner, v)
}
