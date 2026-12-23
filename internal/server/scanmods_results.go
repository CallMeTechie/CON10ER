package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/scanpolicy"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// moduleEnvs returns the hosts the caller may read results of (one when envID is set).
func (h *handlers) moduleEnvs(ctx context.Context, perm string, envID *string) ([]string, error) {
	if envID != nil && *envID != "" {
		if _, err := requireEnv(ctx, perm, *envID); err != nil {
			return nil, err
		}
		return []string{*envID}, nil
	}
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, e := range envs {
		if p.Grants.AllowsEnv(e.ID) && p.Grants.HasEnv(perm, e.ID) {
			out = append(out, e.ID)
		}
	}
	return out, nil
}

func (h *handlers) envNames(ctx context.Context) map[string]string {
	out := map[string]string{}
	if envs, err := h.opts.Store.ListEnvironments(store.Unscoped(ctx)); err == nil {
		for _, e := range envs {
			out[e.ID] = e.Name
		}
	}
	return out
}

func toAPIModuleRun(r store.ModuleRun, envName string) api.ModuleRun {
	out := api.ModuleRun{Id: r.ID, Module: api.ScanModuleKey(r.Module), EnvironmentId: r.EnvironmentID, EnvironmentName: nonEmpty(envName),
		TargetKind: api.ModuleRunTargetKind(r.TargetKind), TargetId: r.TargetID, TargetName: r.TargetName, Status: api.ModuleRunStatus(r.Status),
		Source: api.ModuleRunSource(r.Source), JobId: nonEmpty(r.JobID), Tool: nonEmpty(r.Tool), ToolVersion: nonEmpty(r.ToolVersion),
		StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Total: r.Total, Error: nonEmpty(r.Error), CreatedBy: nonEmpty(r.CreatedBy),
		Counts: api.ModuleCounts{Critical: r.Critical, High: r.High, Medium: r.Medium, Low: r.Low}}
	var sum struct {
		Counts   scanmods.Counts     `json:"counts"`
		Score    *scanmods.HostScore `json:"score"`
		Packages *int                `json:"packages"`
		Cluster  *clusterInfo        `json:"cluster"`
		Notes    []string            `json:"notes"`
	}
	if json.Unmarshal([]byte(r.Summary), &sum) == nil {
		out.Counts.Info = sum.Counts.Info
		if sum.Score != nil {
			s := *sum.Score
			out.Score = &api.HostScore{Pass: s.Pass, Warn: s.Warn, Fail: s.Fail, Info: s.Info, Na: s.NA, Total: s.Total, Percent: s.Percent,
				DaemonFail: s.DaemonFail}
		}
		out.Packages = sum.Packages
		if c := sum.Cluster; c != nil {
			out.Cluster = &api.KubernetesClusterInfo{Version: nonEmpty(c.Version), Nodes: ptr(c.Nodes), Namespaces: ptr(c.Namespaces),
				Workloads: ptr(c.Workloads), Areas: &c.Areas}
		}
		if len(sum.Notes) > 0 {
			out.Notes = &sum.Notes
		}
	}
	return out
}

// moduleFindingOf converts a stored finding.
func moduleFindingOf(f store.ModuleFinding) scanmods.Finding {
	out := scanmods.Finding{RuleID: f.RuleID, Severity: f.Severity, Title: f.Title, Result: f.Result, Section: f.Section, Service: f.Service,
		Location: f.Location, Line: f.Line, Fingerprint: f.Fingerprint}
	_ = json.Unmarshal([]byte(f.Detail), &out.Detail)
	return out
}

func toAPIModuleFinding(f store.ModuleFinding, r store.ModuleRun) api.ModuleFinding {
	m := moduleFindingOf(f)
	d := m.Detail
	out := api.ModuleFinding{RunId: f.RunID, Seq: f.Seq, Module: api.ScanModuleKey(r.Module), RuleId: f.RuleID, Severity: api.ModuleSeverity(f.Severity),
		Title: f.Title, Section: nonEmpty(f.Section), Service: nonEmpty(f.Service), Location: nonEmpty(f.Location), Fingerprint: f.Fingerprint,
		EnvironmentId: r.EnvironmentID, TargetKind: r.TargetKind, TargetId: r.TargetID, TargetName: r.TargetName,
		Detail: api.ModuleFindingDetail{Why: nonEmpty(d.Why), Fix: nonEmpty(d.Fix), Variable: nonEmpty(d.Variable), Masked: nonEmpty(d.Masked),
			Kind: nonEmpty(d.Kind), Layer: nonEmpty(d.Layer), Value: nonEmpty(d.Value), Automated: d.Automated}}
	if f.Result != "" {
		out.Result = ptr(api.ModuleFindingResult(f.Result))
	}
	if f.Line > 0 {
		out.Line = ptr(f.Line)
	}
	if d.Length > 0 {
		out.Detail.Length = ptr(d.Length)
	}
	if len(d.Before) > 0 {
		out.Detail.Before = ptr(d.Before)
	}
	if len(d.After) > 0 {
		out.Detail.After = ptr(d.After)
	}
	if o := d.Object; o != nil {
		out.Detail.Object = &api.KubernetesObjectRef{Kind: o.Kind, Namespace: nonEmpty(o.Namespace), Name: o.Name}
	}
	if d.Affected > 0 {
		out.Detail.Affected = ptr(d.Affected)
	}
	out.Detail.Manifest, out.Detail.ManifestName, out.Detail.Patch = nonEmpty(d.Manifest), nonEmpty(d.ManifestName), nonEmpty(d.Patch)
	return out
}

// moduleAnnotator adds the policy action and exceptions to findings.
type moduleAnnotator struct {
	policies   []store.ScanPolicy
	exceptions []store.ScanException
	labels     map[string][]string
	now        time.Time
}

func (h *handlers) newModuleAnnotator(ctx context.Context) moduleAnnotator {
	a := moduleAnnotator{now: time.Now(), labels: map[string][]string{}}
	uctx := store.Unscoped(ctx)
	a.policies, _ = h.opts.Store.ListScanPolicies(uctx)
	a.exceptions, _ = h.opts.Store.ListScanExceptions(uctx)
	if m, err := h.hostLabelsOf(uctx); err == nil {
		a.labels = m
	}
	return a
}

// covering returns the active exceptions of a finding.
func (a moduleAnnotator) covering(f scanmods.Finding, r store.ModuleRun) []store.ScanException {
	var out []store.ScanException
	for _, x := range a.exceptions {
		// The target is the stack ID, host ID or image reference.
		if x.Module == r.Module && scanmods.Exempt([]store.ScanException{x}, r.Module, r.TargetID, f, a.now) {
			out = append(out, x)
		}
	}
	return out
}

// annotate sets action, excepted and false alarm of a finding.
func (a moduleAnnotator) annotate(out *api.ModuleFinding, f scanmods.Finding, r store.ModuleRun) {
	module := r.Module
	if list := a.covering(f, r); len(list) > 0 {
		out.Excepted, out.ExceptionId = true, ptr(list[0].ID)
		if list[0].FalsePositive {
			out.FalsePositive = ptr(true)
		}
	}
	if r.TargetKind != scanmods.TargetStack || (module != scanmods.Config && module != scanmods.Secrets) {
		return
	}
	pol, ok := scanpolicy.Select(a.policies, r.TargetID, a.labels[r.EnvironmentID])
	if !ok {
		out.Action = ptr(api.ScanPolicyAction(store.ScanActionShow))
		return
	}
	act := pol.SecretsAction
	if module == scanmods.Config {
		act = scanmods.ConfigAction(pol, f.RuleID)
	} else if f.Location != "compose.yaml" && f.Location != ".env" {
		act = store.ScanActionShow // secrets in images are shown, not gated
	}
	if act == "" {
		act = store.ScanActionWarn
	}
	out.Action = ptr(api.ScanPolicyAction(act))
}

func (h *handlers) ListModuleRuns(ctx context.Context, req api.ListModuleRunsRequestObject) (api.ListModuleRunsResponseObject, error) {
	envs, err := h.moduleEnvs(ctx, auth.PermScanRead, req.Params.EnvironmentId)
	if err != nil {
		return nil, err
	}
	limit, offset := pageParams(req.Params.Limit, req.Params.Offset, 50)
	f := store.ModuleRunFilter{EnvironmentIDs: envs, TargetID: deref(req.Params.TargetId), Limit: limit, Offset: offset}
	if req.Params.Module != nil {
		f.Module = string(*req.Params.Module)
	}
	list, total, err := h.opts.Store.ListModuleRuns(ctx, f)
	if err != nil {
		return nil, err
	}
	names := h.envNames(ctx)
	out := api.ModuleRunPage{Items: make([]api.ModuleRun, 0, len(list)), Total: total}
	for _, r := range list {
		out.Items = append(out.Items, toAPIModuleRun(r, names[r.EnvironmentID]))
	}
	return api.ListModuleRuns200JSONResponse(out), nil
}

var errModuleRunNotFound = errStatus(http.StatusNotFound, "not_found", "Prüfung nicht gefunden")

func (h *handlers) loadModuleRun(ctx context.Context, perm, id string) (store.ModuleRun, error) {
	if _, err := require(ctx, ""); err != nil {
		return store.ModuleRun{}, err
	}
	r, err := h.opts.Store.GetModuleRun(ctx, id)
	if err != nil {
		if isStoreNotFound(err) {
			return r, errModuleRunNotFound
		}
		return r, err
	}
	if _, err := requireEnv(ctx, perm, r.EnvironmentID); err != nil {
		return r, err
	}
	return r, nil
}

func (h *handlers) GetModuleRun(ctx context.Context, req api.GetModuleRunRequestObject) (api.GetModuleRunResponseObject, error) {
	r, err := h.loadModuleRun(ctx, auth.PermScanRead, req.RunId)
	if err != nil {
		return nil, err
	}
	limit, offset := pageParams(req.Params.Limit, req.Params.Offset, 500)
	f := store.ModuleFindingFilter{Search: deref(req.Params.Q), Limit: limit, Offset: offset}
	if req.Params.Severity != nil {
		f.MinSeverityRank = scanmods.Rank(string(*req.Params.Severity))
	}
	list, total, err := h.opts.Store.ListModuleFindings(ctx, []string{r.ID}, f)
	if err != nil {
		return nil, err
	}
	envName := h.envNames(ctx)[r.EnvironmentID]
	a := h.newModuleAnnotator(ctx)
	out := api.ModuleRunDetail{Run: toAPIModuleRun(r, envName), FindingsTotal: total, Findings: make([]api.ModuleFinding, 0, len(list))}
	for _, f := range list {
		af := toAPIModuleFinding(f, r)
		a.annotate(&af, moduleFindingOf(f), r)
		out.Findings = append(out.Findings, af)
	}
	return api.GetModuleRun200JSONResponse(out), nil
}

func (h *handlers) DeleteModuleRun(ctx context.Context, req api.DeleteModuleRunRequestObject) (api.DeleteModuleRunResponseObject, error) {
	r, err := h.loadModuleRun(ctx, auth.PermScanRun, req.RunId)
	if err != nil {
		return nil, err
	}
	if r.Status == store.ScanRunning {
		return nil, errStatus(http.StatusConflict, "busy", "Die Prüfung läuft noch")
	}
	if err := h.opts.Store.DeleteModuleRun(ctx, r.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.module.run.delete", ResourceType: "scan_module_run", ResourceID: r.ID, ResourceName: r.TargetName,
		EnvironmentID: r.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"module": r.Module}})
	return api.DeleteModuleRun204Response{}, nil
}

func (h *handlers) ExportModuleRun(ctx context.Context, req api.ExportModuleRunRequestObject) (api.ExportModuleRunResponseObject, error) {
	r, err := h.loadModuleRun(ctx, auth.PermScanRead, req.RunId)
	if err != nil {
		return nil, err
	}
	if r.Status == store.ScanRunning {
		return nil, errStatus(http.StatusConflict, "busy", "Die Prüfung läuft noch; der Export ist möglich, sobald sie fertig ist")
	}
	format := "md"
	if req.Params.Format != nil {
		format = string(*req.Params.Format)
	}
	lang := "de"
	if req.Params.Lang != nil && *req.Params.Lang == api.ExportModuleRunParamsLangEn {
		lang = "en"
	}
	if (format == "spdx" || format == "cyclonedx") != (r.Module == scanmods.SBOM) && format != "md" && format != "json" && format != "csv" {
		return nil, badRequest("SPDX und CycloneDX gibt es nur für SBOM-Läufe; SARIF nur für Befunde")
	}
	envName := h.envNames(ctx)[r.EnvironmentID]
	now := time.Now().UTC()
	meta := scanmods.ExportMeta{RunID: r.ID, Module: r.Module, Target: r.TargetName, TargetKind: r.TargetKind, Host: envName,
		Tool: strings.TrimSpace(r.Tool + " " + r.ToolVersion), StartedAt: r.StartedAt, Generator: "CON10ER " + version.Version, GeneratedAt: now, Lang: lang}
	if a := h.moduleAssessmentFor(ctx, r, lang); a != nil {
		meta.Assessment, meta.AssessmentData = assessmentMarkdown(a, lang), assessmentExport(a)
	}
	var (
		body []byte
		ext  = format
		n    int
	)
	if r.Module == scanmods.SBOM {
		list, _, err := h.opts.Store.ListSbomPackages(ctx, []string{r.ID}, store.SbomFilter{})
		if err != nil {
			return nil, err
		}
		pkgs := make([]scanmods.Package, 0, len(list))
		for _, p := range list {
			pkgs = append(pkgs, scanmods.Package{Name: p.Name, Version: p.Version, Type: p.PkgType, PURL: p.PURL, Licenses: scanmods.SplitLicenses(p.Licenses),
				Image: p.Image})
		}
		n = len(pkgs)
		info := scanmods.DocumentInfo{Name: r.TargetName, Namespace: strings.TrimRight(h.publicURL(ctx), "/") + "/spdx/" + r.ID + "-" + uuid.NewString(),
			Tool: "CON10ER-" + version.Version, Created: now, SerialID: uuid.NewString()}
		if !strings.HasPrefix(info.Namespace, "http") {
			info.Namespace = "https://con10er.local/spdx/" + r.ID + "-" + uuid.NewString()
		}
		switch format {
		case "spdx":
			body, err = scanmods.SPDX(info, pkgs)
			ext = "spdx.json"
		case "cyclonedx":
			body, err = scanmods.CycloneDX(info, pkgs)
			ext = "cdx.json"
		default:
			body, err = sbomTable(meta, pkgs, format)
		}
		if err != nil {
			return nil, err
		}
	} else {
		list, _, err := h.opts.Store.ListModuleFindings(ctx, []string{r.ID}, store.ModuleFindingFilter{Limit: maxExportFindings})
		if err != nil {
			return nil, err
		}
		fs := make([]scanmods.Finding, 0, len(list))
		for _, f := range list {
			fs = append(fs, moduleFindingOf(f))
		}
		n = len(fs)
		switch format {
		case "json":
			body, err = scanmods.ExportJSON(meta, fs)
		case "csv":
			body = scanmods.ExportCSV(meta, fs)
		case "sarif":
			body, err = scanmods.ExportSARIF(meta, fs)
		default:
			body = scanmods.ExportMarkdown(meta, fs)
		}
		if err != nil {
			return nil, err
		}
	}
	name := scanmods.ExportFilename(r.Module, r.TargetName, r.StartedAt, ext)
	h.audit(ctx, auditEntry{Action: "scan.module.export", ResourceType: "scan_module_run", ResourceID: r.ID, ResourceName: r.TargetName,
		EnvironmentID: r.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"module": r.Module, "format": format, "items": n}})
	return api.ExportModuleRun200ApplicationoctetStreamResponse{Body: bytes.NewReader(body), ContentLength: int64(len(body)),
		Headers: api.ExportModuleRun200ResponseHeaders{ContentDisposition: ptr(attachmentHeader(name))}}, nil
}

// sbomTable exports packages as Markdown, CSV or JSON.
func sbomTable(m scanmods.ExportMeta, pkgs []scanmods.Package, format string) ([]byte, error) {
	switch format {
	case "json":
		return json.MarshalIndent(map[string]any{"schemaVersion": scanmods.ExportSchemaVersion, "module": scanmods.SBOM, "target": m.Target,
			"host": m.Host, "generatedAt": m.GeneratedAt, "packages": pkgs}, "", "  ")
	case "csv":
		var b bytes.Buffer
		b.WriteString("name,version,type,licenses,license_class,image,purl\n")
		for _, p := range pkgs {
			class, _ := scanmods.ClassifyLicenses(p.Licenses)
			b.WriteString(csvLine(p.Name, p.Version, p.Type, strings.Join(p.Licenses, scanmods.LicenseJoin), class, p.Image, p.PURL))
		}
		return b.Bytes(), nil
	}
	var b bytes.Buffer
	b.WriteString("# SBOM & Lizenzen: " + m.Target + "\n\n| Paket | Version | Typ | Lizenz | Image |\n|---|---|---|---|---|\n")
	for _, p := range pkgs {
		b.WriteString("| " + strings.Join([]string{p.Name, p.Version, p.Type, strings.Join(p.Licenses, scanmods.LicenseJoin), p.Image}, " | ") + " |\n")
	}
	return b.Bytes(), nil
}

func csvLine(fields ...string) string {
	for i, f := range fields {
		if f != "" && strings.ContainsRune("=+-@\t\r", rune(f[0])) {
			f = "'" + f
		}
		if strings.ContainsAny(f, ",\"\n") {
			f = `"` + strings.ReplaceAll(f, `"`, `""`) + `"`
		}
		fields[i] = f
	}
	return strings.Join(fields, ",") + "\n"
}

// latestModuleRuns returns the newest runs per target of a module on hosts,
// optionally only of one stack.
func (h *handlers) latestModuleRuns(ctx context.Context, envs []string, module, stackID string) ([]store.ModuleRun, error) {
	runs, err := h.opts.Store.LatestModuleRuns(store.Unscoped(ctx), envs, module)
	if err != nil {
		return nil, err
	}
	if stackID != "" {
		runs = slices.DeleteFunc(runs, func(r store.ModuleRun) bool { return r.TargetID != stackID })
	}
	return runs, nil
}

func (h *handlers) ListModuleFindings(ctx context.Context, req api.ListModuleFindingsRequestObject) (api.ListModuleFindingsResponseObject, error) {
	module, err := paidModule(string(req.Module))
	if err != nil {
		return nil, err
	}
	envs, err := h.moduleEnvs(ctx, auth.PermScanRead, req.Params.EnvironmentId)
	if err != nil {
		return nil, err
	}
	runs, err := h.latestModuleRuns(ctx, envs, module, deref(req.Params.StackId))
	if err != nil {
		return nil, err
	}
	out := api.ModuleFindingPage{Items: []api.ModuleFinding{}, Runs: []api.ModuleRun{}}
	names := h.envNames(ctx)
	byID := map[string]store.ModuleRun{}
	ids := make([]string, 0, len(runs))
	for _, r := range runs {
		byID[r.ID] = r
		ids = append(ids, r.ID)
		out.Runs = append(out.Runs, toAPIModuleRun(r, names[r.EnvironmentID]))
		t := r.StartedAt
		if out.LastScanAt == nil || t.After(*out.LastScanAt) {
			out.LastScanAt = &t
		}
	}
	f := store.ModuleFindingFilter{Search: deref(req.Params.Q), Limit: 100000}
	if req.Params.Severity != nil {
		f.MinSeverityRank = scanmods.Rank(string(*req.Params.Severity))
	}
	if req.Params.Result != nil {
		f.Result = string(*req.Params.Result)
	}
	list, _, err := h.opts.Store.ListModuleFindings(store.Unscoped(ctx), ids, f)
	if err != nil {
		return nil, err
	}
	status := "open"
	if req.Params.Status != nil {
		status = string(*req.Params.Status)
	}
	a := h.newModuleAnnotator(ctx)
	var all []api.ModuleFinding
	var hostFindings []scanmods.Finding
	blocking := 0
	var counts scanmods.Counts
	for _, sf := range list {
		r := byID[sf.RunID]
		mf := moduleFindingOf(sf)
		af := toAPIModuleFinding(sf, r)
		a.annotate(&af, mf, r)
		if af.Excepted {
			out.Excepted++
		}
		if (status == "open" && af.Excepted) || (status == "excepted" && !af.Excepted) {
			continue
		}
		if module == scanmods.Host {
			hostFindings = append(hostFindings, mf)
		}
		if !af.Excepted && (module != scanmods.Host || sf.Result == scanmods.ResultFail || sf.Result == scanmods.ResultWarn) {
			counts.Add(sf.Severity)
		}
		if af.Action != nil && *af.Action == api.ScanPolicyAction(store.ScanActionBlock) && !af.Excepted {
			blocking++
		}
		all = append(all, af)
	}
	out.Total, out.Blocking = len(all), ptr(blocking)
	out.Counts = api.ModuleCounts{Critical: counts.Critical, High: counts.High, Medium: counts.Medium, Low: counts.Low, Info: counts.Info}
	if module == scanmods.Host && len(hostFindings) > 0 {
		s := scanmods.ScoreHost(hostFindings)
		out.Score = &api.HostScore{Pass: s.Pass, Warn: s.Warn, Fail: s.Fail, Info: s.Info, Na: s.NA, Total: s.Total, Percent: s.Percent, DaemonFail: s.DaemonFail}
	}
	limit, offset := pageParams(req.Params.Limit, req.Params.Offset, 200)
	if offset < len(all) {
		out.Items = all[offset:min(offset+limit, len(all))]
	}
	return api.ListModuleFindings200JSONResponse(out), nil
}

func (h *handlers) ListSbomPackages(ctx context.Context, req api.ListSbomPackagesRequestObject) (api.ListSbomPackagesResponseObject, error) {
	envs, err := h.moduleEnvs(ctx, auth.PermScanRead, req.Params.EnvironmentId)
	if err != nil {
		return nil, err
	}
	runs, err := h.latestModuleRuns(ctx, envs, scanmods.SBOM, deref(req.Params.StackId))
	if err != nil {
		return nil, err
	}
	out := api.SbomPackagePage{Items: []api.SbomPackage{}, Images: []string{}, Runs: []api.ModuleRun{}}
	out.Families = []struct {
		Count  int    `json:"count"`
		Family string `json:"family"`
	}{}
	out.Reviews = []struct {
		Hint     string `json:"hint"`
		License  string `json:"license"`
		Packages []struct {
			Image   string `json:"image"`
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"packages"`
	}{}
	names := h.envNames(ctx)
	ids := make([]string, 0, len(runs))
	for _, r := range runs {
		ids = append(ids, r.ID)
		out.Runs = append(out.Runs, toAPIModuleRun(r, names[r.EnvironmentID]))
		t := r.StartedAt
		if out.GeneratedAt == nil || t.After(*out.GeneratedAt) {
			out.GeneratedAt = &t
		}
	}
	all, _, err := h.opts.Store.ListSbomPackages(store.Unscoped(ctx), ids, store.SbomFilter{})
	if err != nil {
		return nil, err
	}
	fam := map[string]int{}
	reviews := map[string]int{}
	for _, p := range all {
		if !slices.Contains(out.Images, p.Image) {
			out.Images = append(out.Images, p.Image)
		}
		if req.Params.Image != nil && *req.Params.Image != "" && p.Image != *req.Params.Image {
			continue
		}
		out.PackageCount++
		fam[p.Family]++
		if p.LicenseClass != scanmods.LicenseReview {
			continue
		}
		lic := p.Licenses
		i, ok := reviews[lic]
		if !ok {
			i = len(out.Reviews)
			reviews[lic] = i
			out.Reviews = append(out.Reviews, struct {
				Hint     string `json:"hint"`
				License  string `json:"license"`
				Packages []struct {
					Image   string `json:"image"`
					Name    string `json:"name"`
					Version string `json:"version"`
				} `json:"packages"`
			}{Hint: scanmods.LicenseHint(lic), License: lic})
		}
		out.Reviews[i].Packages = append(out.Reviews[i].Packages, struct {
			Image   string `json:"image"`
			Name    string `json:"name"`
			Version string `json:"version"`
		}{p.Image, p.Name, p.Version})
	}
	slices.Sort(out.Images)
	for _, f := range scanmods.Families {
		if fam[f] > 0 {
			out.Families = append(out.Families, struct {
				Count  int    `json:"count"`
				Family string `json:"family"`
			}{fam[f], f})
		}
	}
	limit, offset := pageParams(req.Params.Limit, req.Params.Offset, 50)
	f := store.SbomFilter{Image: deref(req.Params.Image), Search: deref(req.Params.Q), Limit: limit, Offset: offset}
	if req.Params.LicenseClass != nil {
		f.LicenseClass = string(*req.Params.LicenseClass)
	}
	page, total, err := h.opts.Store.ListSbomPackages(store.Unscoped(ctx), ids, f)
	if err != nil {
		return nil, err
	}
	out.Total = total
	for _, p := range page {
		out.Items = append(out.Items, api.SbomPackage{Name: p.Name, Version: p.Version, Type: p.PkgType, Purl: nonEmpty(p.PURL),
			Licenses: scanmods.SplitLicenses(p.Licenses), LicenseClass: api.SbomPackageLicenseClass(p.LicenseClass), Family: p.Family, Image: p.Image})
	}
	return api.ListSbomPackages200JSONResponse(out), nil
}

// ---- overview ----

func (h *handlers) GetScanModuleOverview(ctx context.Context, req api.GetScanModuleOverviewRequestObject) (api.GetScanModuleOverviewResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.moduleEnvs(ctx, auth.PermScanRead, req.Params.EnvironmentId)
	if err != nil {
		return nil, err
	}
	status, err := h.scanModuleStatus(ctx, p)
	if err != nil {
		return nil, err
	}
	names := h.envNames(ctx)
	out := api.ScanModuleOverview{Modules: []api.ScanModuleCard{}, Urgent: []api.UrgentFinding{}}
	var open scanmods.Counts
	add := func(sev string) {
		if scanmods.Rank(sev) >= scanmods.Rank(scanmods.SevMedium) {
			open.Add(sev)
		}
	}
	// Images: newest scan per image of each host.
	imgCard := api.ScanModuleCard{Key: api.ScanModuleKey(scanmods.Images), Mode: ptr(api.ScanModuleMode("included"))}
	var fixable int
	for _, envID := range envs {
		latest, err := h.opts.Store.LatestScans(store.Unscoped(ctx), envID)
		if err != nil {
			return nil, err
		}
		for _, r := range latest {
			var s scan.Summary
			_ = json.Unmarshal([]byte(r.Summary), &s)
			imgCard.Targets++
			imgCard.Counts.Critical += s.BySeverity.Critical
			imgCard.Counts.High += s.BySeverity.High
			imgCard.Counts.Medium += s.BySeverity.Medium
			imgCard.Counts.Low += s.BySeverity.Low
			fixable += s.Fixable
			open.Critical += s.BySeverity.Critical
			open.High += s.BySeverity.High
			open.Medium += s.BySeverity.Medium
			t := r.StartedAt
			if imgCard.LastScanAt == nil || t.After(*imgCard.LastScanAt) {
				imgCard.LastScanAt = &t
			}
			if s.BySeverity.Critical+s.BySeverity.High == 0 {
				continue
			}
			vulns, _, err := h.opts.Store.ListVulnerabilities(store.Unscoped(ctx), r.ID, store.FindingFilter{MinSeverityRank: scan.SeverityHigh.Rank(), Limit: 3})
			if err != nil {
				return nil, err
			}
			for _, v := range vulns {
				action, detail := "view", "nicht behebbar"
				if v.FixedVersion != "" {
					action, detail = "update", "behoben in "+v.FixedVersion
				}
				out.Urgent = append(out.Urgent, api.UrgentFinding{Module: api.ScanModuleKey(scanmods.Images), Severity: api.ModuleSeverity(v.Severity),
					Title: v.VulnID + " · " + v.PkgName, Target: r.ImageRef, TargetKind: ptr("image"), Detail: detail, Action: api.UrgentFindingAction(action),
					EnvironmentId: r.EnvironmentID, ScanId: ptr(r.ID)})
			}
		}
	}
	imgCard.Total, imgCard.Fixable = imgCard.Counts.Critical, ptr(fixable)
	out.Modules = append(out.Modules, imgCard)
	a := h.newModuleAnnotator(ctx)
	for _, info := range status.Modules {
		if !scanmods.IsPaid(string(info.Key)) {
			continue
		}
		module := string(info.Key)
		soft := info.Reason != nil && (*info.Reason == scanmods.ReasonQuotaEmpty || *info.Reason == scanmods.ReasonCapReached)
		card := api.ScanModuleCard{Key: info.Key, Locked: !info.Usable && !soft, Mode: ptr(info.Access.Mode), PriceCents: ptr(info.Access.PriceCents)}
		if info.Reason != nil {
			card.Reason = ptr(string(*info.Reason))
		}
		if module == scanmods.External {
			urgent, err := h.externalCard(ctx, &card, add)
			if err != nil {
				return nil, err
			}
			out.Urgent = append(out.Urgent, urgent...)
			out.Modules = append(out.Modules, card)
			continue
		}
		runs, err := h.latestModuleRuns(ctx, envs, module, "")
		if err != nil {
			return nil, err
		}
		card.Targets = len(runs)
		ids := []string{}
		byID := map[string]store.ModuleRun{}
		for _, r := range runs {
			ids = append(ids, r.ID)
			byID[r.ID] = r
			t := r.StartedAt
			if card.LastScanAt == nil || t.After(*card.LastScanAt) {
				card.LastScanAt = &t
			}
		}
		switch module {
		case scanmods.SBOM:
			pkgs, _, err := h.opts.Store.ListSbomPackages(store.Unscoped(ctx), ids, store.SbomFilter{LicenseClass: scanmods.LicenseReview})
			if err != nil {
				return nil, err
			}
			var lics []string
			for _, p := range pkgs {
				for _, l := range scanmods.SplitLicenses(p.Licenses) {
					if !slices.Contains(lics, l) {
						lics = append(lics, l)
					}
				}
			}
			card.Total, card.ReviewLicenses = len(pkgs), &lics
			n := 0
			for _, r := range runs {
				ar := toAPIModuleRun(r, "")
				if ar.Packages != nil {
					n += *ar.Packages
				}
			}
			card.Packages = ptr(n)
			out.Modules = append(out.Modules, card)
			continue
		case scanmods.Host:
			worst := -1
			for _, r := range runs {
				ar := toAPIModuleRun(r, names[r.EnvironmentID])
				if ar.Score != nil && (worst < 0 || ar.Score.Percent < worst) {
					worst = ar.Score.Percent
					card.HostName = ptr(names[r.EnvironmentID])
					card.Total = ar.Score.Fail
					card.Warning = ar.Score.Warn
				}
			}
			if worst >= 0 {
				card.Percent = ptr(worst)
			}
			if card.HostName == nil && len(envs) > 0 {
				card.HostName = ptr(names[envs[0]])
			}
		}
		list, _, err := h.opts.Store.ListModuleFindings(store.Unscoped(ctx), ids, store.ModuleFindingFilter{Limit: 100000})
		if err != nil {
			return nil, err
		}
		falseAlarms := 0
		for _, sf := range list {
			r := byID[sf.RunID]
			mf := moduleFindingOf(sf)
			af := toAPIModuleFinding(sf, r)
			a.annotate(&af, mf, r)
			if af.Excepted {
				if af.FalsePositive != nil {
					falseAlarms++
				}
				continue
			}
			if module == scanmods.Host {
				if sf.Result != scanmods.ResultFail {
					continue
				}
			}
			if module == scanmods.Config && af.Action != nil && *af.Action == api.ScanPolicyAction(store.ScanActionShow) {
				continue
			}
			if module != scanmods.Host {
				card.Total++
			}
			switch sf.Severity {
			case scanmods.SevCritical:
				card.Counts.Critical++
			case scanmods.SevHigh:
				card.Counts.High++
			case scanmods.SevMedium:
				card.Counts.Medium++
			case scanmods.SevLow:
				card.Counts.Low++
			default:
				card.Counts.Info++
			}
			blocking := af.Action != nil && *af.Action == api.ScanPolicyAction(store.ScanActionBlock)
			if blocking {
				card.Blocking++
				out.Blocking++
			} else if af.Action != nil && *af.Action == api.ScanPolicyAction(store.ScanActionWarn) {
				card.Warning++
			}
			add(sf.Severity)
			if scanmods.Rank(sf.Severity) < scanmods.Rank(scanmods.SevMedium) {
				continue
			}
			u := api.UrgentFinding{Module: info.Key, Severity: api.ModuleSeverity(sf.Severity), Title: sf.Title, Target: r.TargetName,
				TargetKind: ptr(r.TargetKind), Blocking: blocking, EnvironmentId: r.EnvironmentID, RunId: ptr(r.ID), Seq: ptr(sf.Seq), Action: "view"}
			if r.TargetKind == scanmods.TargetStack {
				u.StackId = ptr(r.TargetID)
			}
			switch module {
			case scanmods.Secrets:
				u.Detail = strings.TrimSpace(sf.Location + " · " + mf.Detail.Variable)
				if r.TargetKind == scanmods.TargetImage || (sf.Location != "compose.yaml" && sf.Location != ".env") {
					u.Detail = r.TargetName + " · " + sf.Location
				} else if mf.Detail.Variable != "" {
					u.Action = "vault"
				}
			case scanmods.Config:
				u.Detail = "Stack " + r.TargetName + " · Dienst " + sf.Service
				if mf.Detail.Value != "" {
					u.Detail += " · " + mf.Detail.Value
				}
				if !blocking {
					u.Action = "assistant"
				}
			case scanmods.Host:
				u.Detail = "CIS " + sf.RuleID + " · " + names[r.EnvironmentID]
			case scanmods.Kubernetes:
				u.Detail = sf.Service + " · Cluster " + names[r.EnvironmentID]
				if mf.Detail.Manifest != "" {
					u.Action = "assistant"
				}
			}
			out.Urgent = append(out.Urgent, u)
		}
		if module == scanmods.Secrets {
			card.FalseAlarms = ptr(falseAlarms)
		}
		out.Modules = append(out.Modules, card)
	}
	slices.SortStableFunc(out.Urgent, func(x, y api.UrgentFinding) int {
		if d := scanmods.Rank(string(y.Severity)) - scanmods.Rank(string(x.Severity)); d != 0 {
			return d
		}
		if x.Blocking != y.Blocking {
			if x.Blocking {
				return -1
			}
			return 1
		}
		return 0
	})
	if len(out.Urgent) > 20 {
		out.Urgent = out.Urgent[:20]
	}
	out.Counts = api.ModuleCounts{Critical: open.Critical, High: open.High, Medium: open.Medium}
	out.Open = open.Critical + open.High + open.Medium
	return api.GetScanModuleOverview200JSONResponse(out), nil
}

// ---- move a secret into the stack's secrets ----

func (h *handlers) MoveSecretToVault(ctx context.Context, req api.MoveSecretToVaultRequestObject) (api.MoveSecretToVaultResponseObject, error) {
	r, err := h.loadModuleRun(ctx, auth.PermScanRead, req.Body.RunId)
	if err != nil {
		return nil, err
	}
	if r.Module != scanmods.Secrets || r.TargetKind != scanmods.TargetStack {
		return nil, badRequest("Nur Secrets aus Stack-Dateien lassen sich verschieben")
	}
	s, _, err := h.loadStack(ctx, auth.PermStackWrite, r.TargetID)
	if err != nil {
		return nil, err
	}
	list, _, err := h.opts.Store.ListModuleFindings(ctx, []string{r.ID}, store.ModuleFindingFilter{Limit: 100000})
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(f store.ModuleFinding) bool { return f.Seq == req.Body.Seq })
	if i < 0 {
		return nil, errStatus(http.StatusNotFound, "not_found", "Befund nicht gefunden")
	}
	f := moduleFindingOf(list[i])
	name := f.Detail.Variable
	if name == "" || (f.Location != "compose.yaml" && f.Location != ".env") {
		return nil, badRequest("Dieser Befund hat keine Variable, die sich verschieben lässt")
	}
	secretName := name
	if req.Body.Name != nil && *req.Body.Name != "" {
		secretName = *req.Body.Name
	}
	ct, et, value, ok := replaceSecretValue(s.DraftCompose, s.DraftEnv, f, secretName)
	if !ok {
		return nil, errStatus(http.StatusConflict, "draft_changed", "Der Entwurf des Stacks hat sich seit der Prüfung geändert – bitte erneut prüfen")
	}
	if _, err := h.SetStackSecret(ctx, api.SetStackSecretRequestObject{StackId: s.ID, Name: secretName,
		Body: &api.SetStackSecretJSONRequestBody{Value: &value}}); err != nil {
		return nil, err
	}
	res, err := h.SaveStackDraft(ctx, api.SaveStackDraftRequestObject{StackId: s.ID,
		Body: &api.SaveStackDraftJSONRequestBody{Compose: ct, Env: &et, Version: int(s.DraftVersion)}})
	if err != nil {
		return nil, err
	}
	d, ok := res.(api.SaveStackDraft200JSONResponse)
	if !ok {
		return nil, errStatus(http.StatusConflict, "draft_changed", "Der Entwurf ließ sich nicht speichern")
	}
	h.audit(ctx, auditEntry{Action: "scan.module.secret.move", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"variable": name, "secret": secretName, "file": f.Location}})
	return api.MoveSecretToVault200JSONResponse(api.MoveSecretResult{StackId: s.ID, SecretName: secretName, File: f.Location, DraftVersion: d.Version}), nil
}

// replaceSecretValue finds the literal value of a variable in the draft at
// the line of a finding and replaces it by ${secretName}.
func replaceSecretValue(composeText, envText string, f scanmods.Finding, secretName string) (string, string, string, bool) {
	text := composeText
	if f.Location == ".env" {
		text = envText
	}
	lines := strings.Split(text, "\n")
	if f.Line < 1 || f.Line > len(lines) {
		return "", "", "", false
	}
	line := lines[f.Line-1]
	name := f.Detail.Variable
	idx := strings.Index(line, name)
	if idx < 0 {
		return "", "", "", false
	}
	rest := line[idx+len(name):]
	sep := strings.IndexAny(rest, ":=")
	if sep < 0 {
		return "", "", "", false
	}
	prefix := line[:idx+len(name)+sep+1]
	raw := strings.TrimSpace(rest[sep+1:])
	value := raw
	quote := ""
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		quote, value = value[:1], value[1:len(value)-1]
	}
	if value == "" || strings.HasPrefix(value, "$") {
		return "", "", "", false
	}
	if masked, n := scanmods.Mask(value); masked != f.Detail.Masked || n != f.Detail.Length {
		return "", "", "", false
	}
	space := ""
	if strings.HasPrefix(rest[sep+1:], " ") {
		space = " "
	}
	ref := "${" + secretName + "}"
	if f.Location == ".env" {
		// .env cannot reference a stack secret; drop the line, the secret
		// is set in the environment of compose.
		lines = slices.Delete(lines, f.Line-1, f.Line)
		return composeText, strings.Join(lines, "\n"), value, true
	}
	lines[f.Line-1] = prefix + space + quote + ref + quote
	return strings.Join(lines, "\n"), envText, value, true
}
