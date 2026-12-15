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
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/store"
)

// scanTarget is the target of a scan job: one image, a list or all tagged
// images of the host.
type scanTarget struct {
	Image     string   `json:"image,omitempty"`
	Images    []string `json:"images,omitempty"`
	AllImages bool     `json:"allImages,omitempty"`
	Scanner   string   `json:"scanner,omitempty"`
	// Pull loads images that are not on the host before scanning them
	// (scan before a deploy).
	Pull bool `json:"pull,omitempty"`
}

func validImageRef(ref string) bool {
	return imageRefRe.MatchString(ref) && !strings.Contains(ref, "..")
}

func (h *handlers) registerScanJob() {
	h.registerJobKind(jobKind{
		name:        "scan",
		description: "Schwachstellen-Scan eines Images (oder aller Images des Hosts) mit Grype oder Trivy",
		perms:       staticPerms(auth.PermScanRun),
		prepare: func(_ context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t scanTarget
			if err := json.Unmarshal(raw, &t); err != nil {
				return nil, "", badRequest("target: " + err.Error())
			}
			t.Image = strings.TrimSpace(t.Image)
			if t.Image != "" {
				t.Images = append([]string{t.Image}, t.Images...)
				t.Image = ""
			}
			if !t.AllImages && len(t.Images) == 0 {
				return nil, "", badRequest("target: image, images oder allImages angeben")
			}
			if len(t.Images) > 200 {
				return nil, "", badRequest("target: höchstens 200 Images")
			}
			for _, im := range t.Images {
				if !validImageRef(im) {
					return nil, "", badRequest("Ungültige Image-Referenz: " + im)
				}
			}
			switch t.Scanner {
			case "", scan.Grype, scan.Trivy:
			default:
				return nil, "", badRequest("scanner: grype oder trivy")
			}
			if len(t.Images) == 1 {
				t.Image, t.Images = t.Images[0], nil
			}
			b, _ := json.Marshal(t)
			// One scan per host at a time: scanners share their database cache.
			return b, "scan:" + envID, nil
		},
		run:         h.runScanJob,
		timeout:     2 * time.Hour,
		maxAttempts: 2,
		backoff:     time.Minute,
	})
}

func (h *handlers) scanEngine(c *client.Client) scan.Engine {
	if h.opts.ScanEngine != nil {
		return h.opts.ScanEngine(c)
	}
	return scan.NewDockerEngine(c)
}

// scannerFor picks the scanner: explicit, environment setting, server default.
func (h *handlers) scannerFor(explicit string, e store.Environment) string {
	for _, s := range []string{explicit, e.Scanner, h.opts.DefaultScanner} {
		if s == scan.Grype || s == scan.Trivy {
			return s
		}
	}
	return scan.Grype
}

func (h *handlers) runScanJob(ctx context.Context, run *jobs.Run) (any, error) {
	var t scanTarget
	if err := run.Target(&t); err != nil {
		return nil, err
	}
	c, e, err := h.engine(ctx, run.Job.EnvironmentID)
	if err != nil {
		return nil, errors.New(errMessage(err))
	}
	scanner := h.scannerFor(t.Scanner, e)
	images := t.Images
	if t.Image != "" {
		images = append([]string{t.Image}, images...)
	}
	if t.AllImages {
		res, err := c.ImageList(ctx, client.ImageListOptions{})
		if err != nil {
			return nil, fmt.Errorf("images auflisten: %s", cleanDockerMessage(err))
		}
		for _, im := range res.Items {
			for _, tag := range im.RepoTags {
				if tag != "<none>:<none>" {
					images = append(images, tag)
					break
				}
			}
		}
	}
	type item struct {
		Image  string `json:"image"`
		ScanID string `json:"scanId,omitempty"`
		Total  int    `json:"total"`
		Error  string `json:"error,omitempty"`
	}
	out := struct {
		Scanner string `json:"scanner"`
		Scans   []item `json:"scans"`
	}{Scanner: scanner, Scans: []item{}}
	var failed []string
	for _, ref := range images {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		run.Logf("Scanne %s mit %s …", ref, scanner)
		if t.Pull {
			if err := h.ensureImage(ctx, c, e.ID, ref); err != nil {
				run.Logf("  Image kann nicht geladen werden: %s", err)
			}
		}
		sr, err := h.scanImage(ctx, run, c, e, scanner, ref)
		it := item{Image: ref, ScanID: sr.ID, Total: sr.Total}
		if err != nil {
			run.Logf("  Fehler: %s", err)
			it.Error = err.Error()
			failed = append(failed, ref)
			if len(images) == 1 || errors.Is(err, errScanBlocked) {
				return nil, err
			}
		} else {
			run.Logf("  %d Befunde (%d kritisch, %d hoch, %d behebbar)", sr.Total, sr.Critical, sr.High, sr.Fixable)
		}
		out.Scans = append(out.Scans, it)
	}
	if len(failed) > 0 {
		return nil, jobs.Permanent(fmt.Errorf("%d von %d Scans fehlgeschlagen: %s", len(failed), len(images), strings.Join(failed, ", ")))
	}
	return out, nil
}

var errScanBlocked = errors.New("der Agent dieses Hosts lässt keine Container mit eingebundenem Docker-Socket zu " +
	"(CON10ER_AGENT_DENY_PRIVILEGED=true); Scans sind auf diesem Host nicht möglich")

// scanError makes Docker errors of the scanner container readable.
func scanError(err error) error {
	msg := cleanDockerMessage(err)
	switch {
	case strings.Contains(msg, "CON10ER_AGENT_DENY_PRIVILEGED"):
		return jobs.Permanent(errScanBlocked)
	case strings.Contains(msg, "blocked by con10er-agent allowlist"):
		return jobs.Permanent(errors.New("der Agent dieses Hosts erlaubt die für Scans nötigen Docker-Aufrufe nicht (Agent aktualisieren)"))
	case errors.Is(err, scan.ErrScanFailed):
		return jobs.Permanent(errors.New(msg))
	}
	return errors.New(msg)
}

// scanImage scans one image and stores the run with its findings.
func (h *handlers) scanImage(ctx context.Context, run *jobs.Run, c *client.Client, e store.Environment, scanner, ref string) (store.ScanRun, error) {
	return h.scanImageAs(ctx, run.Job.ID, run.Job.CreatedBy, c, e, scanner, ref)
}

// scanImageAs scans one image outside a job run (jobID may be empty).
func (h *handlers) scanImageAs(ctx context.Context, jobID, by string, c *client.Client, e store.Environment, scanner, ref string) (store.ScanRun, error) {
	sr := store.ScanRun{ID: uuid.NewString(), EnvironmentID: e.ID, ImageRef: ref, Scanner: scanner, Status: store.ScanRunning,
		JobID: jobID, StartedAt: time.Now().UTC(), CreatedBy: by}
	insp, err := c.ImageInspect(ctx, ref)
	if err != nil {
		if docker.IsNotFound(err) {
			return sr, jobs.Permanent(fmt.Errorf("image %s ist auf dem Host nicht vorhanden", ref))
		}
		return sr, errors.New(cleanDockerMessage(err))
	}
	sr.ImageID = insp.ID
	if len(insp.RepoDigests) > 0 {
		sr.ImageDigest = insp.RepoDigests[0]
	}
	if err := h.opts.Store.CreateScanRun(ctx, sr); err != nil {
		return sr, err
	}
	r := scan.Runner{Engine: h.scanEngine(c), GrypeImage: h.opts.ScanGrypeImage, TrivyImage: h.opts.ScanTrivyImage,
		RegistryEnv: h.scannerEnvFor(ctx, e.ID, scanner, ref), SocketPath: scanSocketPath(e)}
	rep, err := r.Scan(ctx, scanner, ref)
	now := time.Now().UTC()
	sr.FinishedAt = &now
	sr.ScannerImage = rep.ScannerImage
	if err != nil {
		err = scanError(err)
		sr.Status, sr.Error = store.ScanFailed, truncate(err.Error(), 2000)
		if ferr := h.opts.Store.FinishScanRun(context.WithoutCancel(ctx), sr, nil); ferr != nil {
			h.log.ErrorContext(ctx, "finish scan run", "error", ferr)
		}
		return sr, err
	}
	findings := make([]store.Vulnerability, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		findings = append(findings, store.Vulnerability{VulnID: f.VulnID, PkgName: f.PkgName, PkgType: f.PkgType,
			InstalledVersion: f.InstalledVersion, FixedVersion: f.FixedVersion, Severity: string(f.Severity), SeverityRank: f.Severity.Rank(),
			Title: truncate(f.Title, 500), URL: truncate(f.URL, 500)})
	}
	sum, _ := json.Marshal(rep.Summary)
	sr.Status, sr.Summary = store.ScanSucceeded, string(sum)
	sr.ScannerVersion, sr.DBVersion = rep.ScannerVersion, rep.DBVersion
	if rep.ImageDigest != "" {
		sr.ImageDigest = rep.ImageDigest
	}
	sr.Total, sr.Critical, sr.High, sr.Fixable = rep.Summary.Total, rep.Summary.BySeverity.Critical, rep.Summary.BySeverity.High, rep.Summary.Fixable
	if err := h.opts.Store.FinishScanRun(ctx, sr, findings); err != nil {
		return sr, err
	}
	h.notifyScan(ctx, e, sr, rep.Summary)
	return sr, nil
}

func (h *handlers) notifyScan(ctx context.Context, e store.Environment, sr store.ScanRun, s scan.Summary) {
	sev := sevInfo
	switch {
	case s.BySeverity.Critical > 0:
		sev = sevCritical
	case s.BySeverity.High > 0:
		sev = sevError
	case s.BySeverity.Medium > 0:
		sev = sevWarning
	}
	body := fmt.Sprintf("%s auf %s: %d Befunde (kritisch %d, hoch %d, mittel %d, niedrig %d), davon %d behebbar.", sr.ImageRef, e.Name,
		s.Total, s.BySeverity.Critical, s.BySeverity.High, s.BySeverity.Medium, s.BySeverity.Low, s.Fixable)
	h.notify(ctx, e.ID, message{event: eventScanCompleted, severity: sev, title: "Scan abgeschlossen: " + sr.ImageRef, body: body,
		link: "/scans/" + sr.ID})
}

// ---- API ----

func toAPIScan(r store.ScanRun) api.ScanRun {
	out := api.ScanRun{Id: r.ID, EnvironmentId: r.EnvironmentID, Image: r.ImageRef, ImageId: nonEmpty(r.ImageID),
		ImageDigest: nonEmpty(r.ImageDigest), Scanner: api.ScanRunScanner(r.Scanner), ScannerImage: nonEmpty(r.ScannerImage),
		ScannerVersion: nonEmpty(r.ScannerVersion), DbVersion: nonEmpty(r.DBVersion), Status: api.ScanRunStatus(r.Status),
		JobId: nonEmpty(r.JobID), StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Error: nonEmpty(r.Error), CreatedBy: nonEmpty(r.CreatedBy)}
	var s scan.Summary
	_ = json.Unmarshal([]byte(r.Summary), &s)
	out.Summary = api.ScanSummary{Total: s.Total, Fixable: s.Fixable, BySeverity: toAPICounts(s.BySeverity),
		FixableBySeverity: toAPICounts(s.FixableSeverity)}
	return out
}

func toAPICounts(c scan.Counts) api.SeverityCounts {
	return api.SeverityCounts{Critical: c.Critical, High: c.High, Medium: c.Medium, Low: c.Low, Negligible: c.Negligible, Unknown: c.Unknown}
}

func (h *handlers) StartScan(ctx context.Context, req api.StartScanRequestObject) (api.StartScanResponseObject, error) {
	p, err := requireEnv(ctx, auth.PermScanRun, req.EnvId)
	if err != nil {
		return nil, err
	}
	t := map[string]any{"image": req.Body.Image}
	if req.Body.Scanner != nil {
		t["scanner"] = string(*req.Body.Scanner)
	}
	b, _ := json.Marshal(t)
	j, err := h.enqueueAs(ctx, p, "scan", req.EnvId, b, 0, "")
	if err != nil {
		return nil, err
	}
	return api.StartScan202JSONResponse(toAPIJob(j)), nil
}

func (h *handlers) ListLatestScans(ctx context.Context, req api.ListLatestScansRequestObject) (api.ListLatestScansResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermScanRead, req.EnvId); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.LatestScans(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	out := api.ListLatestScans200JSONResponse{}
	for _, r := range list {
		out = append(out, toAPIScan(r))
	}
	return out, nil
}

func pageParams(limit, offset *int, def int) (int, int) {
	l, o := deref(limit), deref(offset)
	if l <= 0 || l > 500 {
		l = def
	}
	return l, max(o, 0)
}

func (h *handlers) ListScans(ctx context.Context, req api.ListScansRequestObject) (api.ListScansResponseObject, error) {
	envs, err := h.envFilter(ctx, auth.PermScanRead, req.Params.EnvironmentId)
	if err != nil {
		return nil, err
	}
	limit, offset := pageParams(req.Params.Limit, req.Params.Offset, 50)
	f := store.ScanFilter{EnvironmentIDs: envs, ImageRef: deref(req.Params.Image), Limit: limit, Offset: offset}
	if req.Params.Status != nil {
		f.Status = string(*req.Params.Status)
	}
	list, total, err := h.opts.Store.ListScanRuns(ctx, f)
	if err != nil {
		return nil, err
	}
	page := api.ScanPage{Items: make([]api.ScanRun, 0, len(list)), Total: total}
	for _, r := range list {
		page.Items = append(page.Items, toAPIScan(r))
	}
	return api.ListScans200JSONResponse(page), nil
}

var errScanNotFound = errStatus(http.StatusNotFound, "not_found", "Scan nicht gefunden")

func (h *handlers) loadScan(ctx context.Context, perm, id string) (store.ScanRun, error) {
	if _, err := require(ctx, ""); err != nil {
		return store.ScanRun{}, err
	}
	r, err := h.opts.Store.GetScanRun(ctx, id)
	if err != nil {
		if isStoreNotFound(err) {
			return r, errScanNotFound
		}
		return r, err
	}
	if _, err := requireEnv(ctx, perm, r.EnvironmentID); err != nil {
		return r, err
	}
	return r, nil
}

func (h *handlers) GetScan(ctx context.Context, req api.GetScanRequestObject) (api.GetScanResponseObject, error) {
	r, err := h.loadScan(ctx, auth.PermScanRead, req.ScanId)
	if err != nil {
		return nil, err
	}
	limit, offset := pageParams(req.Params.Limit, req.Params.Offset, 100)
	f := store.FindingFilter{FixableOnly: deref(req.Params.Fixable), Search: deref(req.Params.Q), Limit: limit, Offset: offset}
	if req.Params.Severity != nil {
		f.MinSeverityRank = scan.Severity(*req.Params.Severity).Rank()
	}
	list, total, err := h.opts.Store.ListVulnerabilities(ctx, r.ID, f)
	if err != nil {
		return nil, err
	}
	out := api.ScanDetail{Run: toAPIScan(r), FindingsTotal: total, Findings: make([]api.Vulnerability, 0, len(list))}
	for _, v := range list {
		out.Findings = append(out.Findings, api.Vulnerability{VulnId: v.VulnID, PkgName: v.PkgName, PkgType: v.PkgType,
			InstalledVersion: v.InstalledVersion, FixedVersion: nonEmpty(v.FixedVersion), Severity: api.VulnerabilitySeverity(v.Severity),
			Title: nonEmpty(v.Title), Url: nonEmpty(v.URL)})
	}
	return api.GetScan200JSONResponse(out), nil
}

func (h *handlers) DeleteScan(ctx context.Context, req api.DeleteScanRequestObject) (api.DeleteScanResponseObject, error) {
	r, err := h.loadScan(ctx, auth.PermScanRun, req.ScanId)
	if err != nil {
		return nil, err
	}
	if r.Status == store.ScanRunning {
		return nil, errStatus(http.StatusConflict, "busy", "Der Scan läuft noch")
	}
	if err := h.opts.Store.DeleteScanRun(ctx, r.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.delete", ResourceType: "scan", ResourceID: r.ID, ResourceName: r.ImageRef,
		EnvironmentID: r.EnvironmentID, Outcome: outcomeSuccess})
	return api.DeleteScan204Response{}, nil
}

// afterDeploy reports the outcome of a deploy and, if the environment asks
// for it, scans the images of the stack.
func (h *handlers) afterDeploy(ctx context.Context, s store.Stack, err error, log string) {
	if err != nil {
		h.notify(ctx, s.EnvironmentID, message{event: eventStackDeployFailed, severity: sevError,
			title: "Deploy von Stack " + s.Name + " fehlgeschlagen", body: truncate(tail(log, 1500), 1500), link: "/stacks/" + s.ID})
		return
	}
	h.notify(ctx, s.EnvironmentID, message{event: eventStackDeploySucceeded, severity: sevInfo,
		title: "Stack " + s.Name + " deployt", body: "Der Stack " + s.Name + " wurde erfolgreich deployt.", link: "/stacks/" + s.ID})
	// Routes of the stack: the gateway follows recreated containers and networks.
	if routes, err := h.opts.Store.ListProxyRoutes(ctx, s.EnvironmentID); err == nil &&
		slices.ContainsFunc(routes, func(r store.ProxyRoute) bool { return r.TargetProject == s.Name && r.Enabled }) {
		h.kickRoutes(s.EnvironmentID)
	}
	e, gerr := h.opts.Store.GetEnvironment(ctx, s.EnvironmentID)
	if gerr != nil || !e.ScanAfterDeploy || h.runner == nil || h.opts.JobsDisabled {
		return
	}
	cs, lerr := h.projectContainers(ctx, s.EnvironmentID, s.Name)
	if lerr != nil {
		return
	}
	seen := map[string]bool{}
	var images []string
	for _, c := range cs {
		if c.Image != "" && !seen[c.Image] && validImageRef(c.Image) && !strings.HasPrefix(c.Image, "sha256:") {
			seen[c.Image] = true
			images = append(images, c.Image)
		}
	}
	if len(images) == 0 {
		return
	}
	j, qerr := h.runner.Enqueue(ctx, jobs.Spec{Type: "scan", EnvironmentID: s.EnvironmentID, Target: scanTarget{Images: images},
		LockKey: "scan:" + s.EnvironmentID, CreatedBy: "scan-after-deploy", ActorType: "system"})
	sctx := withActor(ctx, actor{Type: "system", Name: "scan-after-deploy"})
	if qerr != nil {
		h.log.ErrorContext(ctx, "enqueue scan after deploy", "error", qerr)
		return
	}
	h.audit(sctx, auditEntry{Action: "job.create", ResourceType: "job", ResourceID: j.ID, ResourceName: "scan", EnvironmentID: s.EnvironmentID,
		Outcome: outcomeSuccess, Details: map[string]any{"type": "scan", "stack": s.ID, "images": images}})
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
