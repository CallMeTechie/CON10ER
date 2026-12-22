package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/store"
)

// moduleScanJob is the job type of module scans.
const moduleScanJob = "module_scan"

// moduleScanTarget is the target of a module scan job.
type moduleScanTarget struct {
	Module  string `json:"module"`
	StackID string `json:"stackId,omitempty"`
	Image   string `json:"image,omitempty"`
	// Host checks the host itself (module host).
	Host bool `json:"host,omitempty"`
	// AllStacks scans every stack of the host (schedules).
	AllStacks bool `json:"allStacks,omitempty"`
	// Cluster checks a Kubernetes cluster (module kubernetes).
	Cluster bool `json:"cluster,omitempty"`
	// Source is manual, assistant or deploy (set by the server).
	Source string `json:"source,omitempty"`
}

func (h *handlers) registerModuleScanJob() {
	h.registerJobKind(jobKind{
		name: moduleScanJob,
		description: "Scanner-Modul: Secret-Scan, Konfigurations-Prüfung, Host-Check (CIS Docker Benchmark) oder SBOM eines Stacks, Images oder Hosts; " +
			"Kubernetes-Prüfung eines Clusters",
		perms: staticPerms(auth.PermScanRun),
		targetSchema: map[string]any{"type": "object", "required": []string{"module"}, "properties": map[string]any{
			"module":    map[string]any{"type": "string", "enum": jobModules()},
			"stackId":   map[string]any{"type": "string"},
			"image":     map[string]any{"type": "string"},
			"host":      map[string]any{"type": "boolean"},
			"allStacks": map[string]any{"type": "boolean"},
			"cluster":   map[string]any{"type": "boolean"}}},
		prepare: func(ctx context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t moduleScanTarget
			if err := json.Unmarshal(raw, &t); err != nil {
				return nil, "", badRequest("target: " + err.Error())
			}
			if err := h.validModuleTarget(ctx, envID, &t); err != nil {
				return nil, "", err
			}
			b, _ := json.Marshal(t)
			// Scanners of one host share their cache: one scan at a time.
			return b, "scan:" + envID, nil
		},
		run:         h.runModuleScanJob,
		timeout:     2 * time.Hour,
		maxAttempts: 1,
		backoff:     time.Minute,
	})
}

// validModuleTarget checks and normalises the target of a module scan.
func (h *handlers) validModuleTarget(ctx context.Context, envID string, t *moduleScanTarget) error {
	if !scanmods.IsPaid(t.Module) || t.Module == scanmods.External {
		return badRequest("module: secrets, config, host, sbom oder kubernetes")
	}
	e, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return envNotFound(err)
	}
	if (e.Kind == environmentKubernetes) != (t.Module == scanmods.Kubernetes) {
		if t.Module == scanmods.Kubernetes {
			return badRequest("Die Kubernetes-Prüfung prüft Kubernetes-Umgebungen")
		}
		return badRequest(scanmods.Name(t.Module) + " prüft Docker-Hosts, keine Kubernetes-Cluster")
	}
	t.Image = strings.TrimSpace(t.Image)
	switch t.Source {
	case "", scanmods.SourceManual, scanmods.SourceAssistant, scanmods.SourceDeploy, scanmods.SourceSchedule:
	default:
		return badRequest("source: unbekannt")
	}
	n := 0
	for _, b := range []bool{t.StackID != "", t.Image != "", t.Host, t.AllStacks, t.Cluster} {
		if b {
			n++
		}
	}
	if n != 1 {
		return badRequest("Ziel: genau eines von stackId, image, host, allStacks oder cluster")
	}
	switch t.Module {
	case scanmods.Kubernetes:
		if !t.Cluster {
			return badRequest("Die Kubernetes-Prüfung prüft den Cluster (cluster: true)")
		}
	case scanmods.Host:
		if !t.Host {
			return badRequest("Der Host-Check prüft den Host selbst (host: true)")
		}
	case scanmods.Config:
		if t.Image != "" || t.Host {
			return badRequest("Die Konfigurations-Prüfung prüft Stacks (stackId oder allStacks)")
		}
	default:
		if t.Host || t.Cluster {
			return badRequest("Ziel: stackId, image oder allStacks")
		}
	}
	if t.Image != "" && !validImageRef(t.Image) {
		return badRequest("Ungültige Image-Referenz: " + t.Image)
	}
	if t.StackID != "" {
		s, err := h.opts.Store.GetStack(ctx, t.StackID)
		if err != nil || s.EnvironmentID != envID {
			return errStatus(http.StatusNotFound, "not_found", "Stack nicht gefunden")
		}
	}
	return nil
}

func envTenant(e store.Environment) string {
	if e.TenantID == "" {
		return store.DefaultTenantID
	}
	return e.TenantID
}

// errModuleLocked is the answer when the licence or the booking do not allow a scan.
func errModuleLocked(d scanmods.Decision) error {
	switch d.Reason {
	case scanmods.ReasonQuotaEmpty, scanmods.ReasonCapReached:
		return errStatus(http.StatusConflict, d.Reason, d.Message)
	}
	return errStatus(http.StatusPaymentRequired, "module_locked", d.Message)
}

func (h *handlers) StartModuleScan(ctx context.Context, req api.StartModuleScanRequestObject) (api.StartModuleScanResponseObject, error) {
	module, err := paidModule(string(req.Module))
	if err != nil {
		return nil, err
	}
	p, err := requireEnv(ctx, auth.PermScanRun, req.Body.EnvironmentId)
	if err != nil {
		return nil, err
	}
	e, err := h.opts.Store.GetEnvironment(ctx, req.Body.EnvironmentId)
	if err != nil {
		return nil, envNotFound(err)
	}
	if module == scanmods.External {
		return nil, badRequest("Der Externe Scan prüft Domains: POST /external-scan/scans")
	}
	t := moduleScanTarget{Module: module, StackID: deref(req.Body.StackId), Image: deref(req.Body.Image), Source: moduleSource(ctx)}
	switch module {
	case scanmods.Host:
		t.Host = true
	case scanmods.Kubernetes:
		t.Cluster = true
	}
	if err := h.validModuleTarget(ctx, e.ID, &t); err != nil {
		return nil, err
	}
	tenant := envTenant(e)
	now := time.Now().UTC()
	d, err := h.gateModule(ctx, moduleScanCtx{tenant: tenant, module: module, source: t.Source,
		freeRecheck: h.freeRecheck(ctx, tenant, module, t.Source, t.StackID, now)}, now)
	if err != nil {
		return nil, err
	}
	if !d.Allowed {
		return nil, errModuleLocked(d)
	}
	if req.Body.AcceptPriceCents != nil && *req.Body.AcceptPriceCents != d.PriceCents {
		return nil, errStatus(http.StatusConflict, "price_changed",
			fmt.Sprintf("Der Preis hat sich geändert: %s statt %s", euro(d.PriceCents), euro(*req.Body.AcceptPriceCents)))
	}
	j, err := h.enqueueAs(ctx, p, moduleScanJob, e.ID, marshalTarget(t), 0, "")
	if err != nil {
		return nil, err
	}
	return api.StartModuleScan202JSONResponse(toAPIJob(j)), nil
}

// euro formats cents as German euro amount.
func euro(cents int) string {
	s := fmt.Sprintf("%d,%02d €", cents/100, cents%100)
	if cents < 0 {
		s = "-" + s
	}
	return s
}

// moduleTarget is one target a module job scans.
type moduleTarget struct {
	kind, id, name string
	stack          *store.Stack
}

func (h *handlers) runModuleScanJob(ctx context.Context, run *jobs.Run) (any, error) {
	var t moduleScanTarget
	if err := run.Target(&t); err != nil {
		return nil, err
	}
	var (
		c   *client.Client
		e   store.Environment
		err error
	)
	if t.Module == scanmods.Kubernetes {
		if e, err = h.opts.Store.GetEnvironment(ctx, run.Job.EnvironmentID); err != nil {
			return nil, jobs.Permanent(errors.New("die Umgebung gibt es nicht mehr"))
		}
	} else if c, e, err = h.engine(ctx, run.Job.EnvironmentID); err != nil {
		return nil, errors.New(errMessage(err))
	}
	source := t.Source
	switch {
	case run.Job.ScheduleID != "":
		source = scanmods.SourceSchedule
	case run.Job.ActorType == "assistant":
		source = scanmods.SourceAssistant
	case source == "":
		source = scanmods.SourceManual
	}
	var targets []moduleTarget
	switch {
	case t.Cluster:
		targets = []moduleTarget{{kind: scanmods.TargetCluster, id: e.ID, name: e.Name}}
	case t.Host:
		targets = []moduleTarget{{kind: scanmods.TargetHost, id: e.ID, name: e.Name}}
	case t.Image != "":
		targets = []moduleTarget{{kind: scanmods.TargetImage, id: t.Image, name: t.Image}}
	case t.StackID != "":
		s, err := h.opts.Store.GetStack(ctx, t.StackID)
		if err != nil {
			return nil, jobs.Permanent(errors.New("stack nicht gefunden"))
		}
		targets = []moduleTarget{{kind: scanmods.TargetStack, id: s.ID, name: s.Name, stack: &s}}
	case t.AllStacks:
		stacks, err := h.opts.Store.ListStacks(ctx, e.ID)
		if err != nil {
			return nil, err
		}
		for i := range stacks {
			targets = append(targets, moduleTarget{kind: scanmods.TargetStack, id: stacks[i].ID, name: stacks[i].Name, stack: &stacks[i]})
		}
	}
	type item struct {
		Target string `json:"target"`
		RunID  string `json:"runId,omitempty"`
		Total  int    `json:"total"`
		Error  string `json:"error,omitempty"`
	}
	out := struct {
		Module string `json:"module"`
		Runs   []item `json:"runs"`
	}{Module: t.Module, Runs: []item{}}
	var failed []string
	tenant := envTenant(e)
	by := run.Job.CreatedBy
	for _, tg := range targets {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		now := time.Now().UTC()
		sc := moduleScanCtx{tenant: tenant, module: t.Module, source: source, envID: e.ID, targetID: tg.id, targetName: tg.name,
			freeRecheck: h.freeRecheck(ctx, tenant, t.Module, source, tg.id, now)}
		d, usageID, err := h.admitModuleScan(ctx, sc, by)
		if err != nil {
			return nil, err
		}
		if !d.Allowed {
			run.Logf("%s: %s", tg.name, d.Message)
			if len(targets) == 1 {
				return nil, jobs.Permanent(errors.New(d.Message))
			}
			out.Runs = append(out.Runs, item{Target: tg.name, Error: d.Message})
			failed = append(failed, tg.name)
			continue
		}
		price := ""
		switch {
		case d.FreeReason != "":
			price = " (kostenlose Nachprüfung)"
		case d.Billable:
			price = " (" + euro(d.PriceCents) + ")"
		}
		run.Logf("%s: %s%s …", scanmods.Name(t.Module), tg.name, price)
		r, err := h.runModule(ctx, run.Logf, c, e, t.Module, tg, source, run.Job.ID, by)
		if usageID != "" && r.ID != "" {
			_ = h.opts.Store.SetModuleUsageRun(store.Unscoped(ctx), usageID, r.ID)
		}
		it := item{Target: tg.name, RunID: r.ID, Total: r.Total}
		if err != nil {
			run.Logf("  Fehler: %s", err)
			it.Error = err.Error()
			failed = append(failed, tg.name)
		} else {
			run.Logf("  %d Befunde (%d kritisch, %d hoch, %d mittel)", r.Total, r.Critical, r.High, r.Medium)
		}
		out.Runs = append(out.Runs, it)
	}
	if len(failed) > 0 {
		return nil, jobs.Permanent(fmt.Errorf("%d von %d Prüfungen fehlgeschlagen: %s", len(failed), len(targets), strings.Join(failed, ", ")))
	}
	return out, nil
}

// runModule runs one module against one target and stores the run.
func (h *handlers) runModule(ctx context.Context, logf func(string, ...any), c *client.Client, e store.Environment, module string,
	tg moduleTarget, source, jobID, by string,
) (store.ModuleRun, error) {
	r := store.ModuleRun{ID: uuid.NewString(), TenantID: envTenant(e), EnvironmentID: e.ID, Module: module, TargetKind: tg.kind,
		TargetID: tg.id, TargetName: tg.name, Status: store.ScanRunning, Source: source, JobID: jobID, StartedAt: time.Now().UTC(), CreatedBy: by}
	if err := h.opts.Store.CreateModuleRun(store.Unscoped(ctx), r); err != nil {
		return r, err
	}
	res, err := h.executeModule(ctx, logf, c, e, module, tg)
	now := time.Now().UTC()
	r.FinishedAt, r.Tool, r.ToolVersion = &now, res.tool, res.toolVersion
	if err != nil {
		r.Status, r.Error = store.ScanFailed, truncate(err.Error(), 2000)
		if ferr := h.opts.Store.FinishModuleRun(context.WithoutCancel(store.Unscoped(ctx)), r, nil, nil); ferr != nil {
			h.log.ErrorContext(ctx, "finish module run", "error", ferr)
		}
		return r, err
	}
	findings, packages := moduleRows(res)
	var counts scanmods.Counts
	for _, f := range res.findings {
		if module == scanmods.Host && f.Result != scanmods.ResultFail && f.Result != scanmods.ResultWarn {
			continue
		}
		counts.Add(f.Severity)
	}
	summary := map[string]any{"counts": counts}
	if module == scanmods.Host {
		summary["score"] = scanmods.ScoreHost(res.findings)
	}
	if module == scanmods.SBOM {
		review := 0
		for _, p := range packages {
			if p.LicenseClass == scanmods.LicenseReview {
				review++
			}
		}
		summary["packages"], summary["review"] = len(packages), review
		counts = scanmods.Counts{Medium: review}
	}
	if len(res.notes) > 0 {
		summary["notes"] = res.notes
	}
	if res.cluster != nil {
		summary["cluster"] = res.cluster
	}
	b, _ := json.Marshal(summary)
	r.Summary, r.Status = string(b), store.ScanSucceeded
	r.Critical, r.High, r.Medium, r.Low = counts.Critical, counts.High, counts.Medium, counts.Low
	r.Total = counts.Critical + counts.High + counts.Medium + counts.Low
	if module != scanmods.Host && module != scanmods.SBOM {
		r.Total += counts.Info
	}
	if err := h.opts.Store.FinishModuleRun(store.Unscoped(ctx), r, findings, packages); err != nil {
		return r, err
	}
	return r, nil
}

// moduleResult is what a module found.
type moduleResult struct {
	findings    []scanmods.Finding
	packages    []scanmods.Package
	tool        string
	toolVersion string
	notes       []string
	cluster     *clusterInfo
}

func moduleRows(res moduleResult) ([]store.ModuleFinding, []store.SbomPackage) {
	fs := make([]store.ModuleFinding, 0, len(res.findings))
	for _, f := range res.findings {
		d, _ := json.Marshal(f.Detail)
		fs = append(fs, store.ModuleFinding{RuleID: f.RuleID, Severity: f.Severity, SeverityRank: scanmods.Rank(f.Severity), Result: f.Result,
			Title: truncate(f.Title, 500), Section: f.Section, Service: truncate(f.Service, 300), Location: truncate(f.Location, 500), Line: f.Line,
			Fingerprint: f.Fingerprint, Detail: string(d)})
	}
	ps := make([]store.SbomPackage, 0, len(res.packages))
	for _, p := range res.packages {
		class, fam := scanmods.ClassifyLicenses(p.Licenses)
		ps = append(ps, store.SbomPackage{Name: truncate(p.Name, 300), Version: truncate(p.Version, 200), PkgType: p.Type, PURL: truncate(p.PURL, 1000),
			Licenses: truncate(strings.Join(p.Licenses, scanmods.LicenseJoin), 1000), LicenseClass: class, Family: fam, Image: p.Image})
	}
	return fs, ps
}

// stackContent is the deployed content of a stack (the draft if it was never deployed).
func (h *handlers) stackContent(ctx context.Context, s store.Stack) (composeText, envText string) {
	composeText, envText = s.DraftCompose, s.DraftEnv
	if s.ActiveRevision != nil {
		if r, err := h.opts.Store.GetStackRevision(ctx, s.ID, *s.ActiveRevision); err == nil {
			composeText, envText = r.Compose, r.Env
		}
	}
	return composeText, envText
}

// stackImageRefs returns the images of a stack: of its containers, else of its compose file.
func (h *handlers) stackImageRefs(ctx context.Context, s store.Stack) []string {
	var out []string
	if cs, err := h.projectContainers(ctx, s.EnvironmentID, s.Name); err == nil {
		for _, c := range cs {
			if c.Image != "" && !strings.HasPrefix(c.Image, "sha256:") && validImageRef(c.Image) && !slices.Contains(out, c.Image) {
				out = append(out, c.Image)
			}
		}
	}
	if len(out) == 0 {
		if p, err := h.activeProject(ctx, s); err == nil {
			if images, err := h.stackImages(ctx, p); err == nil {
				out = refsOf(images)
			}
		}
	}
	slices.Sort(out)
	return out
}

// executeModule runs the engine of a module.
func (h *handlers) executeModule(ctx context.Context, logf func(string, ...any), c *client.Client, e store.Environment, module string,
	tg moduleTarget,
) (moduleResult, error) {
	var res moduleResult
	switch module {
	case scanmods.Secrets:
		var images []string
		if tg.stack != nil {
			ct, et := h.stackContent(ctx, *tg.stack)
			res.findings = scanmods.ScanStackFiles(tg.stack.Name, ct, et)
			res.tool = "CON10ER"
			images = h.stackImageRefs(ctx, *tg.stack)
		} else {
			images = []string{tg.id}
		}
		for _, ref := range images {
			if _, err := c.ImageInspect(ctx, ref); err != nil {
				res.notes = append(res.notes, "Image "+ref+" ist nicht auf dem Host")
				continue
			}
			logf("  Image %s …", ref)
			out, tool, err := h.runTrivy(ctx, c, e, scanmods.TrivySecretArgs(ref), ref)
			if err != nil {
				return res, err
			}
			fs, ver, err := scanmods.ParseTrivySecrets(ref, out)
			if err != nil {
				return res, err
			}
			res.findings = append(res.findings, fs...)
			res.tool, res.toolVersion = tool, ver
		}
		scanmods.SortFindings(res.findings)
	case scanmods.Config:
		if tg.stack == nil {
			return res, errors.New("die Konfigurations-Prüfung braucht einen Stack")
		}
		fs, err := h.checkStackConfig(ctx, c, *tg.stack, nil)
		if err != nil {
			return res, err
		}
		res.findings, res.tool = fs, "CON10ER"
	case scanmods.SBOM:
		images := []string{tg.id}
		if tg.stack != nil {
			images = h.stackImageRefs(ctx, *tg.stack)
		}
		for _, ref := range images {
			insp, err := c.ImageInspect(ctx, ref)
			if err != nil {
				res.notes = append(res.notes, "Image "+ref+" ist nicht auf dem Host")
				continue
			}
			logf("  Image %s …", ref)
			out, tool, err := h.runTrivy(ctx, c, e, scanmods.TrivySBOMArgs(ref), ref)
			if err != nil {
				return res, err
			}
			pkgs, ver, err := scanmods.ParseCycloneDX(ref, out)
			if err != nil {
				return res, err
			}
			if insp.Config != nil {
				if l := strings.TrimSpace(insp.Config.Labels["org.opencontainers.image.licenses"]); l != "" {
					pkgs = append(pkgs, scanmods.Package{Name: ref, Version: insp.Config.Labels["org.opencontainers.image.version"], Type: "image",
						Licenses: []string{l}, Image: ref})
				}
			}
			res.packages = append(res.packages, pkgs...)
			res.tool, res.toolVersion = tool, strings.TrimPrefix(ver, "trivy ")
		}
		scanmods.SortPackages(res.packages)
	case scanmods.Kubernetes:
		return h.checkCluster(ctx, logf, e)
	case scanmods.Host:
		f, err := h.hostFacts(ctx, c)
		if err != nil {
			return res, err
		}
		res.findings, res.tool, res.toolVersion = scanmods.EvaluateHost(f), scanmods.BenchmarkName, "CON10ER"
		if f.CollectorErr != "" {
			res.notes = append(res.notes, "Dateien des Hosts nicht lesbar: "+f.CollectorErr)
		}
	}
	return res, nil
}

// runTrivy runs Trivy with args on a host and returns its stdout.
func (h *handlers) runTrivy(ctx context.Context, c *client.Client, e store.Environment, args []string, ref string) ([]byte, string, error) {
	img := h.opts.ScanTrivyImage
	if img == "" {
		img = scan.DefaultTrivyImage
	}
	socket := scanSocketPath(e)
	if socket == "" {
		socket = "/var/run/docker.sock"
	}
	spec := scan.ContainerSpec{Image: img, Cmd: args, Labels: map[string]string{scan.LabelScanner: scan.Trivy},
		Env:    h.scannerEnvFor(ctx, e.ID, scan.Trivy, ref),
		Mounts: []scan.Mount{{Source: socket, Target: "/var/run/docker.sock", ReadOnly: true}, {Volume: true, Source: scan.TrivyCacheVolume, Target: "/cache"}}}
	return h.runToolContainer(ctx, c, spec)
}

func (h *handlers) runToolContainer(ctx context.Context, c *client.Client, spec scan.ContainerSpec) ([]byte, string, error) {
	eng := h.scanEngine(c)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	if err := eng.EnsureImage(ctx, spec.Image); err != nil {
		return nil, spec.Image, scanError(fmt.Errorf("scanner image %s: %w", spec.Image, err))
	}
	for _, m := range spec.Mounts {
		if m.Volume {
			if err := eng.EnsureVolume(ctx, m.Source, spec.Labels); err != nil {
				return nil, spec.Image, scanError(err)
			}
		}
	}
	res, err := eng.Run(ctx, spec)
	if err != nil {
		return nil, spec.Image, scanError(err)
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(string(res.Stderr))
		if len(msg) > 600 {
			msg = msg[len(msg)-600:]
		}
		return nil, spec.Image, scanError(fmt.Errorf("%w: %s exited with code %d: %s", scan.ErrScanFailed, spec.Image, res.ExitCode, msg))
	}
	return res.Stdout, spec.Image, nil
}

// checkStackConfig runs the configuration check on a stack (content: nil
// for the deployed content, else the compose project to check).
func (h *handlers) checkStackConfig(ctx context.Context, c *client.Client, s store.Stack, content *[2]string) ([]scanmods.Finding, error) {
	if h.opts.Compose == nil {
		return nil, errComposeMissing
	}
	sec, _, err := h.stackSecrets(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	ct, et := h.stackContent(ctx, s)
	if content != nil {
		ct, et = content[0], content[1]
	}
	services, err := h.opts.Compose.Services(ctx, h.project(ctx, s.EnvironmentID, compose.Project{Name: s.Name, Compose: ct, Env: et, Secrets: sec}))
	if err != nil {
		return nil, fmt.Errorf("die Compose-Datei kann nicht gelesen werden: %s", truncate(err.Error(), 300))
	}
	cache := map[string]scanmods.ImageInfo{}
	info := func(ref string) scanmods.ImageInfo {
		if v, ok := cache[ref]; ok {
			return v
		}
		var out scanmods.ImageInfo
		if c != nil {
			ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
			insp, err := c.ImageInspect(ictx, ref)
			cancel()
			if err == nil && insp.Config != nil {
				out = scanmods.ImageInfo{Known: true, User: insp.Config.User, Healthcheck: insp.Config.Healthcheck != nil &&
					len(insp.Config.Healthcheck.Test) > 0 && insp.Config.Healthcheck.Test[0] != "NONE"}
			}
		}
		cache[ref] = out
		return out
	}
	return scanmods.CheckConfig(s.Name, services, ct, info), nil
}

// hostFacts gathers the facts of the host check: the Docker API and the collector container.
func (h *handlers) hostFacts(ctx context.Context, c *client.Client) (*scanmods.HostFacts, error) {
	f := &scanmods.HostFacts{Files: map[string]scanmods.FileStat{}}
	info, err := c.Info(ctx, client.InfoOptions{})
	if err != nil {
		return nil, errors.New(cleanDockerMessage(err))
	}
	in := info.Info
	f.Daemon = scanmods.DaemonFacts{ServerVersion: in.ServerVersion, DockerRootDir: in.DockerRootDir, Driver: in.Driver,
		LoggingDriver: in.LoggingDriver, CgroupDriver: in.CgroupDriver, SecurityOptions: in.SecurityOptions, LiveRestore: in.LiveRestoreEnabled,
		Experimental: in.ExperimentalBuild, SwarmActive: in.Swarm.LocalNodeState == "active", Images: in.Images}
	if in.RegistryConfig != nil {
		for _, p := range in.RegistryConfig.InsecureRegistryCIDRs {
			f.Daemon.InsecureRegistries = append(f.Daemon.InsecureRegistries, p.String())
		}
		for name, ic := range in.RegistryConfig.IndexConfigs {
			if ic != nil && !ic.Secure && name != "docker.io" {
				f.Daemon.InsecureRegistries = append(f.Daemon.InsecureRegistries, name)
			}
		}
	}
	list, err := c.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, errors.New(cleanDockerMessage(err))
	}
	usedImages := map[string]bool{}
	for _, cs := range list.Items {
		if cs.Labels[scan.LabelScanner] != "" {
			continue
		}
		if cs.State != "running" {
			f.AllStopped++
			continue
		}
		insp, err := c.ContainerInspect(ctx, cs.ID, client.ContainerInspectOptions{})
		if err != nil {
			continue
		}
		f.Containers = append(f.Containers, containerFacts(insp.Container))
		if insp.Container.Config != nil {
			usedImages[insp.Container.Config.Image] = true
		}
	}
	for ref := range usedImages {
		insp, err := c.ImageInspect(ctx, ref)
		if err != nil || insp.Config == nil {
			continue
		}
		hc := insp.Config.Healthcheck != nil && len(insp.Config.Healthcheck.Test) > 0 && insp.Config.Healthcheck.Test[0] != "NONE"
		f.Images = append(f.Images, scanmods.ImageFacts{Ref: ref, User: insp.Config.User, Healthcheck: hc})
	}
	slices.SortFunc(f.Images, func(a, b scanmods.ImageFacts) int { return strings.Compare(a.Ref, b.Ref) })
	if il, err := c.ImageList(ctx, client.ImageListOptions{}); err == nil {
		f.AllImages = len(il.Items)
	}
	spec := scan.ContainerSpec{Image: scanmods.DefaultCollectorImage, Cmd: []string{"sh", "-c", scanmods.CollectorScript()}, HostPID: true,
		Labels: map[string]string{scan.LabelScanner: "hostcheck"}, Mounts: []scan.Mount{{Source: "/", Target: "/host", ReadOnly: true}}}
	if out, _, err := h.runToolContainer(ctx, c, spec); err != nil {
		if errors.Is(err, errScanBlocked) {
			return nil, err
		}
		f.CollectorErr = truncate(errMessage(err), 300)
	} else if err := scanmods.ParseCollector(string(out), f); err != nil {
		f.CollectorErr = err.Error()
	}
	return f, nil
}

func containerFacts(c container.InspectResponse) scanmods.ContainerFacts {
	out := scanmods.ContainerFacts{Name: strings.TrimPrefix(c.Name, "/"), AppArmor: c.AppArmorProfile}
	if c.Config != nil {
		out.Image, out.User = c.Config.Image, c.Config.User
	}
	if hc := c.HostConfig; hc != nil {
		out.Privileged, out.CapAdd, out.SecurityOpt = hc.Privileged, hc.CapAdd, hc.SecurityOpt
		out.NetworkMode, out.PidMode, out.IpcMode = string(hc.NetworkMode), string(hc.PidMode), string(hc.IpcMode)
		out.UTSMode, out.UsernsMode, out.ReadonlyRootfs = string(hc.UTSMode), string(hc.UsernsMode), hc.ReadonlyRootfs
		out.Memory, out.CPUShares, out.NanoCPUs, out.CPUQuota = hc.Memory, hc.CPUShares, hc.NanoCPUs, hc.CPUQuota
		out.RestartPolicy, out.RestartMax = string(hc.RestartPolicy.Name), hc.RestartPolicy.MaximumRetryCount
		out.Devices, out.CgroupParent = len(hc.Devices), hc.CgroupParent
		if hc.PidsLimit != nil {
			out.PidsLimit = *hc.PidsLimit
		}
		for _, bindings := range hc.PortBindings {
			for _, b := range bindings {
				p := scanmods.PortFacts{}
				if b.HostIP.IsValid() {
					p.HostIP = b.HostIP.String()
				}
				_, _ = fmt.Sscanf(b.HostPort, "%d", &p.HostPort)
				out.Ports = append(out.Ports, p)
			}
		}
	}
	for _, m := range c.Mounts {
		out.Mounts = append(out.Mounts, scanmods.MountFacts{Source: m.Source, Destination: m.Destination, RW: m.RW, Propagation: string(m.Propagation)})
	}
	if c.NetworkSettings != nil {
		for n := range c.NetworkSettings.Networks {
			out.Networks = append(out.Networks, n)
		}
	}
	if c.State != nil && c.State.Health != nil {
		out.HasHealth = true
	}
	return out
}
