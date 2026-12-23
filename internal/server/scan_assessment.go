package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/scanassess"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/scanpolicy"
	"github.com/callmetechie/con10er/internal/store"
)

// "Einordnung" of scan results: what a result means, whether something is to
// be done and what. The rules of internal/scanassess answer every request;
// the language model of the tenant is asked once per scan, language and state of
// the exceptions, when somebody who may use the assistant opens the result, and its answer is
// stored. Lists, exports, tools and GET never ask it.

const (
	// settingAIAssessment turns the automatic assessment off ("false",
	// tenant setting; missing = on).
	settingAIAssessment = "scan.ai_assessment"

	assessTimeout   = 90 * time.Second
	assessStale     = 3 * time.Minute // a claim older than this was lost
	assessCooldown  = time.Minute     // between two answers for the same scan
	assessMaxTokens = 4000
	assessFindings  = 500 // findings read for the summary, most severe first

	assessDockerTTL     = 20 * time.Second
	assessDockerTimeout = 3 * time.Second
)

var errAssessUnavailable = errStatus(http.StatusConflict, "assessment_unavailable", "Für dieses Ergebnis gibt es keine KI-Einordnung")

// ---- facts ----

// assessHosts remembers the containers of hosts for a moment: scan lists
// refresh every few seconds.
type assessHosts struct {
	mu sync.Mutex
	m  map[string]*assessHost
}

type assessHost struct {
	mu    sync.Mutex
	at    time.Time
	items []container.Summary
	ok    bool
}

// hostContainers lists the containers of a host; false: not known now.
func (h *handlers) hostContainers(ctx context.Context, e store.Environment) ([]container.Summary, bool) {
	if h.opts.Docker == nil || isSlot(e) {
		return nil, false
	}
	c := &h.assess
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]*assessHost{}
	}
	x := c.m[e.ID]
	if x == nil {
		x = &assessHost{}
		c.m[e.ID] = x
	}
	c.mu.Unlock()
	x.mu.Lock()
	defer x.mu.Unlock()
	if time.Since(x.at) < assessDockerTTL {
		return x.items, x.ok
	}
	x.items, x.ok = nil, false
	if dc, err := h.opts.Docker.Get(e.ID); err == nil {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), assessDockerTimeout)
		defer cancel()
		if res, err := dc.ContainerList(dctx, client.ContainerListOptions{All: true}); err == nil {
			x.items, x.ok = res.Items, true
		}
	}
	x.at = time.Now()
	return x.items, x.ok
}

// imageHostFacts is what the assessment knows about a host.
type imageHostFacts struct {
	containers []container.Summary
	known      bool
	routes     []store.ProxyRoute
	routesOK   bool
	updates    []store.ImageUpdateCheck
	latest     map[string]store.ScanRun // by image name
}

func (h *handlers) imageHostFacts(ctx context.Context, e store.Environment) imageHostFacts {
	var f imageHostFacts
	f.containers, f.known = h.hostContainers(ctx, e)
	var err error
	if f.routes, err = h.opts.Store.ListProxyRoutes(ctx, e.ID); err == nil {
		f.routesOK = true
	}
	f.updates, _ = h.opts.Store.ListImageUpdateChecks(ctx, e.ID)
	f.latest = map[string]store.ScanRun{}
	if list, err := h.opts.Store.LatestScans(ctx, e.ID); err == nil {
		for _, r := range list {
			f.latest[r.ImageRef] = r
		}
	}
	return f
}

// reachable reports whether a running container can be reached from outside,
// as far as Docker and the routes of CON10ER tell.
func (f imageHostFacts) reachable(c container.Summary) bool {
	if c.HostConfig.NetworkMode == "host" {
		return true
	}
	for _, p := range c.Ports {
		if p.PublicPort != 0 && !innerAddr(p.IP) {
			return true
		}
	}
	project, service := c.Labels[docker.ComposeProjectLabel], c.Labels[composeServiceLabel]
	if project != "" && slices.ContainsFunc(f.routes, func(r store.ProxyRoute) bool {
		return r.Enabled && r.TargetKind == routes.TargetService && r.TargetProject == project && r.TargetService == service
	}) {
		return true
	}
	for k := range c.Labels {
		// Other reverse proxies that are set up with labels.
		if strings.HasPrefix(k, "traefik.http.routers.") || strings.HasPrefix(k, "traefik.tcp.routers.") || k == "caddy" {
			return true
		}
	}
	return false
}

// innerAddr reports whether a port bound to a is only reachable on the host
// or in a private network.
func innerAddr(a netip.Addr) bool {
	return a.IsValid() && (a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast())
}

var reDate = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)

func daysBetween(from, to time.Time) int { return max(int(to.Sub(from)/(24*time.Hour)), 0) }

func assessCounts(c scan.Counts) scanassess.Counts {
	return scanassess.Counts{Critical: c.Critical, High: c.High, Medium: c.Medium, Low: c.Low + c.Negligible + c.Unknown}
}

// imageFacts are the facts of a vulnerability scan; the ID of a newer scan
// of the same image comes with them.
func imageFacts(r store.ScanRun, hf imageHostFacts, now time.Time) (scanassess.Facts, string) {
	var sum scan.Summary
	_ = json.Unmarshal([]byte(r.Summary), &sum)
	f := scanassess.Facts{Scope: scanassess.Image, Found: assessCounts(sum.BySeverity), Fixable: assessCounts(sum.FixableSeverity),
		Usage: scanassess.UsageUnknown, Exposure: scanassess.ExposureUnknown, Update: scanassess.UpdateUnknown,
		ScanAgeDays: daysBetween(r.StartedAt, now), DBAgeDays: -1}
	if d, err := time.Parse(time.DateOnly, reDate.FindString(r.DBVersion)); err == nil {
		f.DBAgeDays = daysBetween(d, r.StartedAt)
	}
	if hf.known {
		var exact, other []container.Summary
		used := false
		for _, c := range hf.containers {
			same := r.ImageID != "" && c.ImageID == r.ImageID
			if !same && !sameImage(c.Image, r.ImageRef) {
				continue
			}
			used = true
			switch {
			case c.State != container.StateRunning && c.State != container.StatePaused && c.State != container.StateRestarting:
			case same || r.ImageID == "" || c.ImageID == "":
				exact = append(exact, c)
			default:
				other = append(other, c)
			}
		}
		running := exact
		if len(exact) == 0 {
			running, f.Changed = other, len(other) > 0
		}
		switch {
		case len(running) > 0:
			f.Usage, f.Exposure = scanassess.Running, scanassess.Internal
			if slices.ContainsFunc(running, hf.reachable) {
				f.Exposure = scanassess.Public
			} else if !hf.routesOK {
				f.Exposure = scanassess.ExposureUnknown
			}
		case used:
			f.Usage = scanassess.Stopped
		default:
			f.Usage = scanassess.Unused
		}
	}
	for _, u := range hf.updates {
		if r.ImageID == "" || u.ImageID != r.ImageID || !sameImage(u.ImageRef, r.ImageRef) {
			continue
		}
		switch u.Status {
		case "update-available":
			f.Update = scanassess.UpdateAvailable
		case "up-to-date":
			f.Update = scanassess.NoUpdate
		}
	}
	newer := ""
	if l, ok := hf.latest[r.ImageRef]; ok && l.ID != r.ID && l.StartedAt.After(r.StartedAt) {
		f.NewerScan, newer = true, l.ID
	}
	return f, newer
}

// excluded are the findings that active exceptions take out of an assessment.
type excluded struct {
	found, fixable scanassess.Counts
	until          time.Time // when the first one counts again
	keys           []string
}

func (x *excluded) add(key, severity string, fixable bool, until time.Time) {
	x.found.Add(severity)
	if fixable {
		x.fixable.Add(severity)
	}
	if len(x.keys) == 0 || until.Before(x.until) {
		x.until = until
	}
	x.keys = append(x.keys, key)
}

// state names the set of excluded findings ("" = none). Answers of the model
// are stored for one state.
func (x *excluded) state() string {
	if len(x.keys) == 0 {
		return ""
	}
	keys := slices.Sorted(slices.Values(x.keys))
	sum := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:16])
}

func (x *excluded) apply(f *scanassess.Facts) {
	f.Found, f.Fixable = f.Found.Minus(x.found), f.Fixable.Minus(x.fixable)
	f.Excepted, f.ExceptedUntil = len(x.keys), x.until
}

func vulnKey(v store.Vulnerability) string {
	return strings.Join([]string{strings.ToLower(v.VulnID), v.PkgName, v.InstalledVersion}, "\x00")
}

// usedAs are the names under which containers of the host use the image of r.
// A deploy check looks for exceptions of exactly these names, so a finding is
// only excluded if every one of them has an exception.
func (f imageHostFacts) usedAs(r store.ScanRun) []string {
	var out []string
	for _, c := range f.containers {
		if (r.ImageID != "" && c.ImageID == r.ImageID || sameImage(c.Image, r.ImageRef)) && c.Image != "" &&
			!strings.HasPrefix(c.Image, "sha256:") && !slices.Contains(out, c.Image) {
			out = append(out, c.Image)
		}
	}
	if len(out) == 0 {
		return []string{r.ImageRef}
	}
	return out
}

// excludedVulns applies the rule of the deploy check to all findings of r.
func (h *handlers) excludedVulns(ctx context.Context, r store.ScanRun, hf imageHostFacts, exceptions []store.ScanException, now time.Time) (excluded, error) {
	var x excluded
	names := hf.usedAs(r)
	var ids []string
	for _, e := range exceptions {
		if scanpolicy.Active(e, now) && scanpolicy.ImageMatches(e.Image, names[0]) && !slices.Contains(ids, e.VulnID) {
			ids = append(ids, e.VulnID)
		}
	}
	list, err := h.opts.Store.VulnerabilitiesByID(ctx, r.ID, ids)
	if err != nil {
		return x, err
	}
	for _, v := range list {
		f := scanpolicy.Finding{VulnID: v.VulnID, Severity: v.Severity, PkgName: v.PkgName, InstalledVersion: v.InstalledVersion, FixedVersion: v.FixedVersion}
		var until time.Time
		all := true
		for i, name := range names {
			u, ok := scanpolicy.Excepted(exceptions, f, name, now)
			if all = ok; !ok {
				break
			}
			if i == 0 || u.Before(until) {
				until = u
			}
		}
		if all {
			x.add(vulnKey(v), v.Severity, v.FixedVersion != "", until)
		}
	}
	return x, nil
}

// assessSubject is a scan result to assess.
type assessSubject struct {
	target   store.AssessmentTarget
	env      store.Environment
	name     string
	finished bool
	facts    scanassess.Facts
	newer    string
	// findings loads what the model is told; never values, places or names
	// of hosts and objects.
	findings func(ctx context.Context) ([]scanassess.Finding, error)
}

func (h *handlers) scanSubject(ctx context.Context, r store.ScanRun) (assessSubject, error) {
	e, err := h.opts.Store.GetEnvironment(ctx, r.EnvironmentID)
	if err != nil {
		return assessSubject{}, err
	}
	s := assessSubject{target: store.AssessmentTarget{ScanRunID: r.ID}, env: e, name: r.ImageRef, finished: r.Status == store.ScanSucceeded}
	var x excluded
	if s.finished {
		now := time.Now()
		hf := h.imageHostFacts(ctx, e)
		exceptions, err := h.opts.Store.ListScanExceptions(ctx)
		if err != nil {
			return s, err
		}
		if x, err = h.excludedVulns(ctx, r, hf, exceptions, now); err != nil {
			return s, err
		}
		s.facts, s.newer = imageFacts(r, hf, now)
		x.apply(&s.facts)
		s.target.Exceptions = x.state()
	}
	s.findings = func(ctx context.Context) ([]scanassess.Finding, error) {
		list, _, err := h.opts.Store.ListVulnerabilities(ctx, r.ID, store.FindingFilter{Limit: assessFindings + len(x.keys)})
		out := make([]scanassess.Finding, 0, len(list))
		for _, v := range list {
			if slices.Contains(x.keys, vulnKey(v)) {
				continue
			}
			out = append(out, scanassess.Finding{ID: v.VulnID, Package: v.PkgName, Severity: v.Severity, Fixable: v.FixedVersion != "", Title: v.Title})
		}
		return out, err
	}
	return s, nil
}

// assessScopes are the scanner modules with an assessment: a run is one
// result with one page. Secrets, configuration and SBOM show many runs at
// once, the external scan has its own grade.
var assessScopes = map[string]scanassess.Scope{scanmods.Host: scanassess.Host, scanmods.Kubernetes: scanassess.Kubernetes}

func (h *handlers) moduleSubject(ctx context.Context, r store.ModuleRun) (assessSubject, error) {
	scope, ok := assessScopes[r.Module]
	if !ok {
		return assessSubject{}, badRequest("Eine Einordnung gibt es für Images, die Host-Prüfung und die Kubernetes-Prüfung")
	}
	e, err := h.opts.Store.GetEnvironment(ctx, r.EnvironmentID)
	if err != nil {
		return assessSubject{}, err
	}
	s := assessSubject{target: store.AssessmentTarget{ModuleRunID: r.ID}, env: e, name: r.TargetName, finished: r.Status == store.ScanSucceeded,
		facts: scanassess.Facts{Scope: scope, ScanAgeDays: daysBetween(r.StartedAt, time.Now()), DBAgeDays: -1}}
	if !s.finished {
		return s, nil
	}
	list, _, err := h.opts.Store.ListModuleFindings(ctx, []string{r.ID}, store.ModuleFindingFilter{Limit: maxExportFindings})
	if err != nil {
		return s, err
	}
	a := h.newModuleAnnotator(ctx)
	var (
		open []scanassess.Finding
		x    excluded
	)
	for _, f := range list {
		if f.Result != "" && f.Result != scanmods.ResultFail && f.Result != scanmods.ResultWarn {
			continue
		}
		switch f.Severity {
		case scanmods.SevCritical, scanmods.SevHigh, scanmods.SevMedium, scanmods.SevLow:
		default:
			continue
		}
		s.facts.Found.Add(f.Severity)
		if list := a.covering(moduleFindingOf(f), r); len(list) > 0 {
			until := slices.MaxFunc(list, func(a, b store.ScanException) int { return a.ExpiresAt.Compare(b.ExpiresAt) }).ExpiresAt
			x.add(strings.Join([]string{f.RuleID, f.Service, f.Location, f.Title}, "\x00"), f.Severity, false, until)
			continue
		}
		title := f.Title // the host check has fixed titles
		if r.Module == scanmods.Kubernetes {
			// Titles of cluster findings name objects: only the rule's own title.
			rule, _ := scanmods.K8sRuleByID(f.RuleID)
			title = rule.Title
		}
		open = append(open, scanassess.Finding{ID: f.RuleID, Severity: f.Severity, Title: title})
	}
	x.apply(&s.facts)
	s.target.Exceptions = x.state()
	s.findings = func(context.Context) ([]scanassess.Finding, error) { return open, nil }
	return s, nil
}

// ---- who may ask the model ----

type assessAccess struct {
	conn      providerConn
	reason    string // why the model cannot be asked ("" = it can)
	mayAsk    bool
	auto      bool
	configure bool
}

func (h *handlers) aiAssessmentOn(ctx context.Context) bool {
	v, ok, err := h.tenantSetting(ctx, settingAIAssessment)
	if err != nil || !ok {
		return err == nil
	}
	on, _ := strconv.ParseBool(v)
	return on
}

// assessAccess decides with the provider and the limits of the tenant the
// host belongs to. Only a signed-in person with assistant:use may ask, not a
// token and nobody in a borrowed view; by itself it only starts for members
// of that tenant, so that visitors do not use up its budget unnoticed.
func (h *handlers) assessAccess(ctx context.Context, e store.Environment) assessAccess {
	tenant := envTenant(e)
	tctx := store.WithTenant(ctx, tenant)
	var a assessAccess
	if p, ok := principalFrom(ctx); ok && p.Token == nil && p.View == nil {
		a.mayAsk = p.Grants.Has(auth.PermAssistantUse)
		a.auto = a.mayAsk && p.User.TenantID == tenant && h.aiAssessmentOn(tctx)
		a.configure = p.Grants.Has(auth.PermAssistantManage)
	}
	if !h.assistantEnabled(tctx) {
		a.reason = string(api.ScanAssessmentAiReasonDisabled)
		return a
	}
	var err error
	if a.conn, err = h.resolveProvider(tctx); err != nil {
		h.log.WarnContext(ctx, "assessment: provider", "error", err)
	}
	cfg, cerr := h.assistantConfig(tctx)
	switch {
	case a.conn.Paused:
		a.reason = string(api.ScanAssessmentAiReasonPaused)
	case err != nil || !a.conn.configured():
		a.reason = string(api.ScanAssessmentAiReasonNotConfigured)
	case cerr != nil || len(cfg.Environments) > 0 && !slices.Contains(cfg.Environments, e.ID):
		a.reason = string(api.ScanAssessmentAiReasonHostExcluded)
	}
	return a
}

// ---- answers ----

func assessLang[T ~string](l *T) string {
	if l != nil && string(*l) == "en" {
		return "en"
	}
	return "de"
}

// storedAnswer is the model's answer in row if it still fits f.
func storedAnswer(row store.ScanAssessment, f scanassess.Facts) (scanassess.Assessment, bool) {
	var (
		a    scanassess.Assessment
		snap scanassess.Snapshot
	)
	if row.Status != store.AssessmentDone || json.Unmarshal([]byte(row.Answer), &a) != nil || json.Unmarshal([]byte(row.Facts), &snap) != nil ||
		a.Verdict.Rank() < 0 || scanassess.RuleID(f) == scanassess.RuleOld {
		return a, false
	}
	return a, snap.Holds(f, a.Verdict)
}

// assessment answers for s. It never asks the model.
func (h *handlers) assessment(ctx context.Context, s assessSubject, lang string) (api.ScanAssessment, error) {
	if !s.finished {
		return api.ScanAssessment{}, errAssessUnavailable
	}
	row, err := h.opts.Store.GetScanAssessment(ctx, s.target, lang)
	if err != nil && !isStoreNotFound(err) {
		return api.ScanAssessment{}, err
	}
	found := err == nil
	f, rules := s.facts, scanassess.Rules(s.facts, lang)
	acc := h.assessAccess(ctx, s.env)
	out := api.ScanAssessment{Rule: scanassess.RuleID(f), Source: api.ScanAssessmentSourceRule, CanConfigure: acc.configure,
		NewerScanId: nonEmpty(s.newer), Facts: api.AssessmentFacts{ScanAgeDays: f.ScanAgeDays}}
	if f.Scope == scanassess.Image {
		out.Facts.Usage, out.Facts.Exposure = ptr(api.AssessmentFactsUsage(f.Usage)), ptr(api.AssessmentFactsExposure(f.Exposure))
		out.Facts.Update, out.Facts.OtherImage = ptr(api.AssessmentFactsUpdate(f.Update)), ptr(f.Changed)
	}
	if f.DBAgeDays >= 0 {
		out.Facts.DatabaseAgeDays = ptr(f.DBAgeDays)
	}
	if f.Excepted > 0 {
		out.Facts.Excepted, out.Facts.ExceptedUntil = ptr(f.Excepted), ptr(f.ExceptedUntil)
	}
	out.AiState = api.ScanAssessmentAiStateMissing
	if found {
		switch row.Status {
		case store.AssessmentRunning:
			if time.Since(row.StartedAt) < assessStale {
				out.AiState = api.ScanAssessmentAiStateRunning
			} else {
				found = false
			}
		case store.AssessmentFailed:
			out.AiState = api.ScanAssessmentAiStateFailed
		default:
			out.AiState = api.ScanAssessmentAiStateOutdated
		}
	}
	show := rules
	if a, ok := storedAnswer(row, f); ok {
		show = a
		out.AiState, out.Source, out.CreatedAt = api.ScanAssessmentAiStateReady, api.ScanAssessmentSourceAi, row.FinishedAt
		out.Uncertainty = nonEmpty(a.Uncertainty)
	}
	out.Verdict, out.Headline = api.AssessmentVerdict(show.Verdict), api.AssessmentHeadline(scanassess.HeadlineOf(f, show.Verdict))
	out.Why, out.Steps = show.Why, show.Steps
	if acc.reason != "" {
		out.AiReason = ptr(api.ScanAssessmentAiReason(acc.reason))
		if out.AiState != api.ScanAssessmentAiStateReady && out.AiState != api.ScanAssessmentAiStateRunning {
			out.AiState = api.ScanAssessmentAiStateUnavailable
		}
	}
	old := out.Rule == scanassess.RuleOld
	out.CanStart = acc.mayAsk && acc.reason == "" && !old && out.AiState != api.ScanAssessmentAiStateRunning
	// Without findings the rules say it all: no request by itself.
	out.AutoStart = out.CanStart && acc.auto && !found && f.Found.Total() > 0
	return out, nil
}

// briefs are the short results for a list of scans.
func (h *handlers) assessmentBriefs(ctx context.Context, runs []store.ScanRun, lang string) map[string]api.AssessmentBrief {
	out := map[string]api.AssessmentBrief{}
	var ids, envs []string
	for _, r := range runs {
		if r.Status == store.ScanSucceeded {
			ids = append(ids, r.ID)
			if !slices.Contains(envs, r.EnvironmentID) {
				envs = append(envs, r.EnvironmentID)
			}
		}
	}
	if len(ids) == 0 {
		return out
	}
	rows, err := h.opts.Store.ScanAssessmentsDone(ctx, ids, lang)
	if err != nil {
		h.log.WarnContext(ctx, "stored assessments", "error", err)
	}
	exceptions, err := h.opts.Store.ListScanExceptions(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "assessments: exceptions", "error", err)
		return out
	}
	// Hosts that do not answer cost their timeout once, not one after the other.
	facts := make([]imageHostFacts, len(envs))
	var wg sync.WaitGroup
	for i, id := range envs {
		wg.Go(func() {
			if e, err := h.opts.Store.GetEnvironment(ctx, id); err == nil {
				facts[i] = h.imageHostFacts(ctx, e)
			}
		})
	}
	wg.Wait()
	now := time.Now()
	for _, r := range runs {
		if r.Status != store.ScanSucceeded {
			continue
		}
		hf := facts[slices.Index(envs, r.EnvironmentID)]
		x, err := h.excludedVulns(ctx, r, hf, exceptions, now)
		if err != nil {
			h.log.WarnContext(ctx, "assessments: exceptions", "scan", r.ID, "error", err)
			continue
		}
		f, _ := imageFacts(r, hf, now)
		x.apply(&f)
		v, src := scanassess.Floor(f), api.AssessmentBriefSourceRule
		if a, ok := storedAnswer(rows[store.AssessmentTarget{ScanRunID: r.ID, Exceptions: x.state()}], f); ok {
			v, src = a.Verdict, api.AssessmentBriefSourceAi
		}
		out[r.ID] = api.AssessmentBrief{Verdict: api.AssessmentVerdict(v), Headline: api.AssessmentHeadline(scanassess.HeadlineOf(f, v)), Source: src}
	}
	return out
}

// toAPIScans converts scans for lists, with their short results.
func (h *handlers) toAPIScans(ctx context.Context, runs []store.ScanRun, lang string) []api.ScanRun {
	briefs := h.assessmentBriefs(ctx, runs, lang)
	out := make([]api.ScanRun, 0, len(runs))
	for _, r := range runs {
		s := toAPIScan(r)
		if b, ok := briefs[r.ID]; ok {
			s.Assessment = &b
		}
		out = append(out, s)
	}
	return out
}

// scanAssessmentFor is the assessment for exports and tools (nil: none).
func (h *handlers) scanAssessmentFor(ctx context.Context, r store.ScanRun, lang string) *api.ScanAssessment {
	s, err := h.scanSubject(ctx, r)
	if err != nil {
		return nil
	}
	return h.assessmentOrNil(ctx, s, lang)
}

func (h *handlers) moduleAssessmentFor(ctx context.Context, r store.ModuleRun, lang string) *api.ScanAssessment {
	if _, ok := assessScopes[r.Module]; !ok {
		return nil
	}
	s, err := h.moduleSubject(ctx, r)
	if err != nil {
		return nil
	}
	return h.assessmentOrNil(ctx, s, lang)
}

func (h *handlers) assessmentOrNil(ctx context.Context, s assessSubject, lang string) *api.ScanAssessment {
	a, err := h.assessment(ctx, s, lang)
	if err != nil {
		return nil
	}
	return &a
}

// assessmentExport is an assessment without what only the interface needs.
func assessmentExport(a *api.ScanAssessment) *api.AssessmentExport {
	if a == nil {
		return nil
	}
	return &api.AssessmentExport{Verdict: a.Verdict, Headline: a.Headline, Source: api.AssessmentExportSource(a.Source), Why: a.Why, Steps: a.Steps,
		Uncertainty: a.Uncertainty, CreatedAt: a.CreatedAt, NewerScanId: a.NewerScanId, Facts: a.Facts}
}

// assessmentMarkdown is the section "Einordnung" of a Markdown export.
func assessmentMarkdown(a *api.ScanAssessment, lang string) string {
	if a == nil {
		return ""
	}
	return scanassess.Markdown(scanassess.Assessment{Why: a.Why, Steps: a.Steps, Uncertainty: deref(a.Uncertainty)},
		scanassess.Headline(a.Headline), scanassess.Excluded(deref(a.Facts.Excepted), deref(a.Facts.ExceptedUntil), lang), a.CreatedAt, lang)
}

// scanForTool is GetScan with the assessment (tool get_scan).
func (h *handlers) scanForTool(ctx context.Context, req api.GetScanRequestObject) (any, error) {
	res, err := h.GetScan(ctx, req)
	if err != nil {
		return nil, err
	}
	d, ok := res.(api.GetScan200JSONResponse)
	if !ok {
		return res, nil
	}
	r, err := h.loadScan(ctx, auth.PermScanRead, req.ScanId)
	if err != nil {
		return nil, err
	}
	return struct {
		api.ScanDetail
		Assessment *api.AssessmentExport `json:"assessment,omitempty"`
	}{api.ScanDetail(d), assessmentExport(h.scanAssessmentFor(ctx, r, "de"))}, nil
}

// moduleRunForTool is GetModuleRun with the assessment (tool get_module_run).
func (h *handlers) moduleRunForTool(ctx context.Context, req api.GetModuleRunRequestObject) (any, error) {
	res, err := h.GetModuleRun(ctx, req)
	if err != nil {
		return nil, err
	}
	d, ok := res.(api.GetModuleRun200JSONResponse)
	if !ok {
		return res, nil
	}
	r, err := h.loadModuleRun(ctx, auth.PermScanRead, req.RunId)
	if err != nil {
		return nil, err
	}
	return struct {
		api.ModuleRunDetail
		Assessment *api.AssessmentExport `json:"assessment,omitempty"`
	}{api.ModuleRunDetail(d), assessmentExport(h.moduleAssessmentFor(ctx, r, "de"))}, nil
}

// ---- asking the model ----

// startAssessment lets the model assess s in the background unless somebody
// already did, and returns the state.
func (h *handlers) startAssessment(ctx context.Context, s assessSubject, lang string, refresh bool) (api.ScanAssessment, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return api.ScanAssessment{}, err
	}
	if p.View != nil || !p.Grants.Has(auth.PermAssistantUse) {
		return api.ScanAssessment{}, errForbidden
	}
	if !s.finished || scanassess.RuleID(s.facts) == scanassess.RuleOld {
		return api.ScanAssessment{}, errAssessUnavailable
	}
	acc := h.assessAccess(ctx, s.env)
	switch api.ScanAssessmentAiReason(acc.reason) {
	case "":
	case api.ScanAssessmentAiReasonDisabled:
		return api.ScanAssessment{}, errAssistantDisabled
	case api.ScanAssessmentAiReasonPaused:
		return api.ScanAssessment{}, errAssistantPaused
	case api.ScanAssessmentAiReasonNotConfigured:
		return api.ScanAssessment{}, errAssistantNotConfigured
	default:
		return api.ScanAssessment{}, errAssessUnavailable
	}
	now := time.Now().UTC()
	var again *time.Time
	if refresh {
		again = ptr(now.Add(-assessCooldown))
	}
	row, won, err := h.opts.Store.ClaimScanAssessment(ctx, s.target, lang, p.User.Username, now, now.Add(-assessStale), again)
	if err != nil {
		return api.ScanAssessment{}, err
	}
	if won {
		// The request may end; the answer is for everybody.
		tenant := envTenant(s.env)
		bg := context.WithValue(h.bg, ctxRequest, &reqInfo{meta: reqFrom(ctx).meta})
		bg = context.WithValue(bg, middleware.RequestIDKey, middleware.GetReqID(ctx))
		bg = store.WithTenant(context.WithValue(bg, ctxPrincipal, p), tenant)
		h.loops.Add(1)
		go func() {
			defer h.loops.Done()
			h.askAssessment(bg, s, row, h.backendFor(acc.conn, tenant), refresh)
		}()
	}
	return h.assessment(ctx, s, lang)
}

// askAssessment asks the model for the claim row and stores the outcome.
func (h *handlers) askAssessment(ctx context.Context, s assessSubject, row store.ScanAssessment, b modelBackend, refresh bool) {
	mctx, cancel := context.WithTimeout(ctx, assessTimeout)
	defer cancel()
	a, code, err := h.modelAssessment(mctx, s, row.Lang, b)
	wctx, wcancel := context.WithTimeout(context.WithoutCancel(ctx), storeWriteTimeout)
	defer wcancel()
	if errors.Is(err, errAssistantPaused) {
		// Nothing was asked: the next one may try again.
		if err := h.opts.Store.ReleaseScanAssessment(wctx, row); err != nil {
			h.log.WarnContext(ctx, "assessment: release", "error", err)
		}
		return
	}
	row.Status, row.Error, row.FinishedAt = store.AssessmentDone, code, ptr(time.Now().UTC())
	outcome, details := outcomeSuccess, map[string]any{"lang": row.Lang, "refresh": refresh}
	if err != nil {
		h.log.WarnContext(ctx, "assessment by the AI failed", "scan", s.target.ScanRunID+s.target.ModuleRunID, "reason", code, "error", err)
		row.Status, row.Answer, row.Facts = store.AssessmentFailed, "{}", "{}"
		outcome, details["reason"] = outcomeFailure, code
	} else {
		answer, _ := json.Marshal(a)
		facts, _ := json.Marshal(scanassess.SnapshotOf(s.facts))
		row.Verdict, row.Answer, row.Facts = string(a.Verdict), string(answer), string(facts)
		details["verdict"] = row.Verdict
	}
	if err := h.opts.Store.FinishScanAssessment(wctx, row); err != nil {
		h.log.ErrorContext(ctx, "assessment: store", "error", err)
	}
	e := auditEntry{Action: "scan.assess", ResourceType: "scan", ResourceID: s.target.ScanRunID, ResourceName: s.name, EnvironmentID: s.env.ID,
		Outcome: outcome, Details: details}
	if s.target.ModuleRunID != "" {
		e.ResourceType, e.ResourceID = "scan_module_run", s.target.ModuleRunID
		details["module"] = string(s.facts.Scope)
	}
	h.audit(wctx, e)
}

// modelAssessment asks once and checks the answer. The code names the kind
// of failure (provider, answer).
func (h *handlers) modelAssessment(ctx context.Context, s assessSubject, lang string, b modelBackend) (scanassess.Assessment, string, error) {
	list, err := s.findings(ctx)
	if err != nil {
		return scanassess.Assessment{}, "internal", err
	}
	system, message := scanassess.Prompt(s.facts, s.name, list, lang)
	if mb, ok := b.(*meteredBackend); ok {
		if c, ok := mb.inner.(*assistant.Client); ok {
			c.MaxTokens = assessMaxTokens
		}
	}
	res, err := b.Create(ctx, system, []assistant.Message{{Role: "user", Content: assistant.TextBlock(h.redact(store.Unscoped(ctx), message))}}, nil)
	if err != nil {
		return scanassess.Assessment{}, "provider", err
	}
	var text strings.Builder
	for _, bl := range res.Blocks {
		if bl.Type == "text" {
			text.WriteString(bl.Text)
		}
	}
	a, err := scanassess.Parse(text.String(), s.facts)
	if err != nil {
		return a, "answer", err
	}
	return a, "", nil
}

// ---- API ----

func (h *handlers) GetScanAssessment(ctx context.Context, req api.GetScanAssessmentRequestObject) (api.GetScanAssessmentResponseObject, error) {
	r, err := h.loadScan(ctx, auth.PermScanRead, req.ScanId)
	if err != nil {
		return nil, err
	}
	s, err := h.scanSubject(ctx, r)
	if err != nil {
		return nil, err
	}
	a, err := h.assessment(ctx, s, assessLang(req.Params.Lang))
	if err != nil {
		return nil, err
	}
	return api.GetScanAssessment200JSONResponse(a), nil
}

func (h *handlers) StartScanAssessment(ctx context.Context, req api.StartScanAssessmentRequestObject) (api.StartScanAssessmentResponseObject, error) {
	r, err := h.loadScan(ctx, auth.PermScanRead, req.ScanId)
	if err != nil {
		return nil, err
	}
	s, err := h.scanSubject(ctx, r)
	if err != nil {
		return nil, err
	}
	a, err := h.startAssessment(ctx, s, assessLang(&req.Body.Lang), deref(req.Body.Refresh))
	if err != nil {
		return nil, err
	}
	return api.StartScanAssessment202JSONResponse(a), nil
}

func (h *handlers) GetModuleRunAssessment(ctx context.Context, req api.GetModuleRunAssessmentRequestObject) (api.GetModuleRunAssessmentResponseObject, error) {
	r, err := h.loadModuleRun(ctx, auth.PermScanRead, req.RunId)
	if err != nil {
		return nil, err
	}
	s, err := h.moduleSubject(ctx, r)
	if err != nil {
		return nil, err
	}
	a, err := h.assessment(ctx, s, assessLang(req.Params.Lang))
	if err != nil {
		return nil, err
	}
	return api.GetModuleRunAssessment200JSONResponse(a), nil
}

func (h *handlers) StartModuleRunAssessment(ctx context.Context, req api.StartModuleRunAssessmentRequestObject) (api.StartModuleRunAssessmentResponseObject, error) {
	r, err := h.loadModuleRun(ctx, auth.PermScanRead, req.RunId)
	if err != nil {
		return nil, err
	}
	s, err := h.moduleSubject(ctx, r)
	if err != nil {
		return nil, err
	}
	a, err := h.startAssessment(ctx, s, assessLang(&req.Body.Lang), deref(req.Body.Refresh))
	if err != nil {
		return nil, err
	}
	return api.StartModuleRunAssessment202JSONResponse(a), nil
}

func (h *handlers) GetAssessmentSettings(ctx context.Context, _ api.GetAssessmentSettingsRequestObject) (api.GetAssessmentSettingsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	return api.GetAssessmentSettings200JSONResponse{Auto: h.aiAssessmentOn(ctx), CanEdit: p.Grants.Has(auth.PermAssistantManage)}, nil
}

func (h *handlers) SetAssessmentSettings(ctx context.Context, req api.SetAssessmentSettingsRequestObject) (api.SetAssessmentSettingsResponseObject, error) {
	if _, err := require(ctx, auth.PermAssistantManage); err != nil {
		return nil, err
	}
	before := h.aiAssessmentOn(ctx)
	if err := h.setTenantSetting(ctx, settingAIAssessment, strconv.FormatBool(req.Body.Auto)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "tenant.scanning.assessment", ResourceType: "tenant", ResourceID: settingsTenant(ctx), ResourceName: "scanning",
		Outcome: outcomeSuccess, Details: map[string]any{"auto": req.Body.Auto, "previous": before}})
	return api.SetAssessmentSettings200JSONResponse{Auto: req.Body.Auto, CanEdit: true}, nil
}
