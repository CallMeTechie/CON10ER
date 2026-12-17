package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/imageupdate"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

func decodeTarget(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badRequest("target: " + err.Error())
	}
	return nil
}

func marshalTarget(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// stackInEnv loads a managed stack and checks that it belongs to envID.
func (h *handlers) stackInEnv(ctx context.Context, envID, stackID string) (store.Stack, error) {
	if stackID == "" {
		return store.Stack{}, badRequest("target: stackId fehlt")
	}
	s, err := h.opts.Store.GetStack(ctx, stackID)
	if err != nil || s.EnvironmentID != envID {
		if err == nil || isStoreNotFound(err) {
			return s, badRequest("Stack nicht gefunden oder gehört nicht zu dieser Umgebung")
		}
		return s, err
	}
	return s, nil
}

// ---- image update check ----

type imageCheckTarget struct {
	StackID string `json:"stackId,omitempty"`
}

func (h *handlers) registerImageUpdateJob() {
	h.registerJobKind(jobKind{
		name:        "image_update_check",
		description: "Prüft in den Registries, ob für die Images der Container (aller oder eines Stacks) neuere Stände vorliegen",
		perms:       staticPerms(auth.PermImageRead),
		prepare: func(ctx context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t imageCheckTarget
			if err := decodeTarget(raw, &t); err != nil {
				return nil, "", err
			}
			if t.StackID != "" {
				if _, err := h.stackInEnv(ctx, envID, t.StackID); err != nil {
					return nil, "", err
				}
			}
			return marshalTarget(t), "imagecheck:" + envID, nil
		},
		run: func(ctx context.Context, run *jobs.Run) (any, error) {
			var t imageCheckTarget
			if err := run.Target(&t); err != nil {
				return nil, err
			}
			project := ""
			if t.StackID != "" {
				s, err := h.opts.Store.GetStack(ctx, t.StackID)
				if err != nil {
					return nil, jobs.Permanent(fmt.Errorf("stack nicht gefunden: %w", err))
				}
				project = s.Name
			}
			res, err := h.checkImages(ctx, run, run.Job.EnvironmentID, project)
			if err != nil {
				return nil, err
			}
			return summarizeChecks(res), nil
		},
		timeout:     30 * time.Minute,
		maxAttempts: 2,
		backoff:     5 * time.Minute,
	})
}

type checkSummary struct {
	Checked int                `json:"checked"`
	Updates int                `json:"updates"`
	Errors  int                `json:"errors"`
	Images  []checkSummaryItem `json:"images"`
}

type checkSummaryItem struct {
	Image  string `json:"image"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

func summarizeChecks(list []store.ImageUpdateCheck) checkSummary {
	out := checkSummary{Checked: len(list), Images: []checkSummaryItem{}}
	for _, c := range list {
		switch c.Status {
		case string(imageupdate.StatusUpdateAvailable):
			out.Updates++
		case "error":
			out.Errors++
		}
		out.Images = append(out.Images, checkSummaryItem{Image: c.ImageRef, Status: c.Status, Error: c.Error})
	}
	return out
}

func (h *handlers) registryChecker() *imageupdate.Checker {
	hc := h.opts.RegistryClient
	if hc == nil {
		hc = (&netguard.Dialer{Policy: h.opts.RegistryPolicy}).Client(30 * time.Second)
	}
	plain := h.opts.RegistryPlainHTTP
	return &imageupdate.Checker{Client: hc, UserAgent: "con10er",
		PlainHTTP: func(host string) bool { return slices.Contains(plain, strings.ToLower(host)) }}
}

// usedImages returns the image references of the containers on a host (of
// one compose project if project is set) with the image IDs they run.
func usedImages(ctx context.Context, c *client.Client, project string) (map[string]string, error) {
	f := client.Filters{}
	if project != "" {
		f = f.Add("label", docker.ComposeProjectLabel+"="+project)
	}
	res, err := c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f})
	if err != nil {
		return nil, errors.New(cleanDockerMessage(err))
	}
	out := map[string]string{}
	for _, ct := range res.Items {
		if ct.Image == "" || strings.HasPrefix(ct.Image, "sha256:") || !validImageRef(ct.Image) {
			continue
		}
		out[ct.Image] = ct.ImageID
	}
	return out, nil
}

// checkImages checks the images used on a host against their registries,
// stores the results and notifies about new updates.
func (h *handlers) checkImages(ctx context.Context, run *jobs.Run, envID, project string) ([]store.ImageUpdateCheck, error) {
	c, e, err := h.engine(ctx, envID)
	if err != nil {
		return nil, errors.New(errMessage(err))
	}
	used, err := usedImages(ctx, c, project)
	if err != nil {
		return nil, err
	}
	prev := map[string]store.ImageUpdateCheck{}
	if list, err := h.opts.Store.ListImageUpdateChecks(ctx, envID); err == nil {
		for _, p := range list {
			prev[p.ImageRef] = p
		}
	}
	checker := h.registryChecker()
	refs := sortedKeys(used)
	out := make([]store.ImageUpdateCheck, 0, len(refs))
	for _, ref := range refs {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		chk := store.ImageUpdateCheck{EnvironmentID: envID, ImageRef: ref, ImageID: used[ref], CheckedAt: time.Now().UTC()}
		if parsed, err := imageupdate.ParseReference(ref); err == nil {
			chk.ImageRef = parsed.String()
		}
		var digests []string
		if insp, err := c.ImageInspect(ctx, used[ref]); err == nil {
			digests = insp.RepoDigests
		}
		creds, ca := h.registryCredsFor(ctx, envID, ref)
		chk1 := checker
		if ca != "" {
			chk1 = h.registryCheckerWithCA(ca)
		}
		res, err := chk1.Check(ctx, ref, digests, creds)
		if err != nil {
			chk.Status, chk.Error = "error", truncate(err.Error(), 500)
			chk.LocalDigests = digests
			run.Logf("%s: Fehler: %s", chk.ImageRef, chk.Error)
		} else {
			chk.Status, chk.RemoteDigest, chk.LocalDigests = string(res.Status), res.RemoteDigest, res.LocalDigests
			run.Logf("%s: %s", chk.ImageRef, res.Status)
		}
		if chk.LocalDigests == nil {
			chk.LocalDigests = []string{}
		}
		chk.NotifiedDigest = prev[chk.ImageRef].NotifiedDigest
		if chk.Status == string(imageupdate.StatusUpdateAvailable) && chk.RemoteDigest != chk.NotifiedDigest {
			chk.NotifiedDigest = chk.RemoteDigest
			h.notify(ctx, envID, message{event: eventImageUpdateAvailable, severity: sevInfo, title: "Image-Update verfügbar: " + chk.ImageRef,
				body: fmt.Sprintf("Für %s auf %s gibt es einen neueren Stand in der Registry (%s).", chk.ImageRef, e.Name, shortDigest(chk.RemoteDigest)),
				link: "/images?env=" + envID})
		}
		if err := h.opts.Store.PutImageUpdateCheck(ctx, chk); err != nil {
			return nil, err
		}
		out = append(out, chk)
	}
	return out, nil
}

func shortDigest(d string) string {
	if i := strings.Index(d, ":"); i >= 0 && len(d) > i+13 {
		return d[:i+13]
	}
	return d
}

func toAPIImageUpdate(c store.ImageUpdateCheck) api.ImageUpdate {
	return api.ImageUpdate{EnvironmentId: c.EnvironmentID, Image: c.ImageRef, ImageId: nonEmpty(c.ImageID), LocalDigests: c.LocalDigests,
		RemoteDigest: nonEmpty(c.RemoteDigest), Status: api.ImageUpdateStatus(c.Status), Error: nonEmpty(c.Error), CheckedAt: c.CheckedAt}
}

func (h *handlers) ListImageUpdates(ctx context.Context, req api.ListImageUpdatesRequestObject) (api.ListImageUpdatesResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermImageRead, req.EnvId); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListImageUpdateChecks(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	var only map[string]bool
	if id := deref(req.Params.StackId); id != "" {
		s, err := h.stackInEnv(ctx, req.EnvId, id)
		if err != nil {
			return nil, errStatus(http.StatusNotFound, "not_found", "Stack nicht gefunden")
		}
		c, _, err := h.engine(ctx, req.EnvId)
		if err != nil {
			return nil, err
		}
		used, err := usedImages(ctx, c, s.Name)
		if err != nil {
			return nil, err
		}
		only = map[string]bool{}
		for ref := range used {
			if p, err := imageupdate.ParseReference(ref); err == nil {
				ref = p.String()
			}
			only[ref] = true
		}
	}
	out := api.ListImageUpdates200JSONResponse{}
	for _, c := range list {
		if only == nil || only[c.ImageRef] {
			out = append(out, toAPIImageUpdate(c))
		}
	}
	return out, nil
}

func (h *handlers) CheckImageUpdates(ctx context.Context, req api.CheckImageUpdatesRequestObject) (api.CheckImageUpdatesResponseObject, error) {
	t := imageCheckTarget{}
	if req.Body != nil {
		t.StackID = deref(req.Body.StackId)
	}
	j, err := h.enqueueJob(ctx, "image_update_check", req.EnvId, marshalTarget(t), 0, "")
	if err != nil {
		return nil, err
	}
	return api.CheckImageUpdates202JSONResponse(toAPIJob(j)), nil
}

// ---- system prune ----

type pruneTarget struct {
	Containers bool `json:"containers,omitempty"`
	Images     bool `json:"images,omitempty"`
	AllImages  bool `json:"allImages,omitempty"`
	Networks   bool `json:"networks,omitempty"`
	Volumes    bool `json:"volumes,omitempty"`
}

func (h *handlers) registerPruneJob() {
	h.registerJobKind(jobKind{
		name:        "system_prune",
		description: "Entfernt ungenutzte Container, Images, Netzwerke und/oder Volumes eines Hosts",
		perms: func(raw json.RawMessage) []string {
			if raw == nil {
				return []string{auth.PermContainerRemove + " (containers)", auth.PermImageManage + " (images)",
					auth.PermNetworkManage + " (networks)", auth.PermVolumeManage + " (volumes)"}
			}
			var t pruneTarget
			_ = json.Unmarshal(raw, &t)
			var out []string
			if t.Containers {
				out = append(out, auth.PermContainerRemove)
			}
			if t.Images {
				out = append(out, auth.PermImageManage)
			}
			if t.Networks {
				out = append(out, auth.PermNetworkManage)
			}
			if t.Volumes {
				out = append(out, auth.PermVolumeManage)
			}
			return out
		},
		prepare: func(_ context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t pruneTarget
			if err := decodeTarget(raw, &t); err != nil {
				return nil, "", err
			}
			if !t.Containers && !t.Images && !t.Networks && !t.Volumes {
				return nil, "", badRequest("target: nichts ausgewählt (containers, images, networks, volumes)")
			}
			return marshalTarget(t), "prune:" + envID, nil
		},
		run: func(ctx context.Context, run *jobs.Run) (any, error) {
			var t pruneTarget
			if err := run.Target(&t); err != nil {
				return nil, err
			}
			c, _, err := h.engine(ctx, run.Job.EnvironmentID)
			if err != nil {
				return nil, errors.New(errMessage(err))
			}
			out, err := pruneHost(ctx, c, pruneOpts{containers: t.Containers, images: t.Images, allImages: t.AllImages,
				networks: t.Networks, volumes: t.Volumes})
			if err != nil {
				return nil, errors.New(errMessage(err))
			}
			run.Logf("Images entfernt: %d, Netzwerke entfernt: %d, Volumes entfernt: %d, freigegeben: %d Bytes",
				out.ImagesDeleted, out.NetworksDeleted, out.VolumesDeleted, out.SpaceReclaimedBytes)
			return out, nil
		},
		mutating:    true,
		timeout:     30 * time.Minute,
		maxAttempts: 2,
		backoff:     5 * time.Minute,
	})
}

// ---- git sync ----

type gitSyncTarget struct {
	StackID string `json:"stackId"`
	Deploy  bool   `json:"deploy,omitempty"`
	Force   bool   `json:"force,omitempty"`
	Pull    bool   `json:"pull,omitempty"`
}

func (h *handlers) registerGitSyncJob() {
	h.registerJobKind(jobKind{
		name:        "git_sync",
		description: "Gleicht einen Stack mit seinem Git-Repository ab und deployt optional",
		perms: func(raw json.RawMessage) []string {
			var t gitSyncTarget
			_ = json.Unmarshal(raw, &t)
			if raw == nil {
				return []string{auth.PermGitManage, auth.PermStackDeploy + " (deploy)"}
			}
			if t.Deploy {
				return []string{auth.PermGitManage, auth.PermStackDeploy}
			}
			return []string{auth.PermGitManage}
		},
		prepare: func(ctx context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t gitSyncTarget
			if err := decodeTarget(raw, &t); err != nil {
				return nil, "", err
			}
			if _, err := h.stackInEnv(ctx, envID, t.StackID); err != nil {
				return nil, "", err
			}
			if _, err := h.opts.Store.GetStackGit(ctx, t.StackID); err != nil {
				if isStoreNotFound(err) {
					return nil, "", errGitNotConnected
				}
				return nil, "", err
			}
			return marshalTarget(t), "stack:" + t.StackID, nil
		},
		run: func(ctx context.Context, run *jobs.Run) (any, error) {
			var t gitSyncTarget
			if err := run.Target(&t); err != nil {
				return nil, err
			}
			ctx = withActor(ctx, jobActor(run.Job))
			out, err := h.gitSync(ctx, t.StackID, syncOpts{force: t.Force, trigger: "job"})
			if err != nil {
				if errors.Is(err, errLocalChanges) || errors.Is(err, errGitNotConnected) || isStoreNotFound(err) {
					return nil, jobs.Permanent(errors.New(errMessage(err)))
				}
				return nil, errors.New(errMessage(err))
			}
			run.Logf("Commit %s, Entwurf aktualisiert: %v", shortSHA(out.res.Commit), out.updated)
			result := map[string]any{"commit": out.res.Commit, "changed": out.changed, "updated": out.updated, "deployed": false}
			if !t.Deploy {
				return result, nil
			}
			s, err := h.opts.Store.GetStack(ctx, t.StackID)
			if err != nil {
				return nil, err
			}
			if s.ActiveRevision != nil {
				if r, err := h.opts.Store.GetStackRevision(ctx, s.ID, *s.ActiveRevision); err == nil && r.Compose == s.DraftCompose && r.Env == s.DraftEnv {
					run.Logf("Aktive Revision entspricht bereits dem Git-Stand – kein Deploy nötig")
					return result, nil
				}
			}
			op, live, err := h.gitDeployWait(ctx, t.StackID, out.res.Commit, t.Pull, "job")
			if err != nil {
				return nil, errors.New(errMessage(err))
			}
			run.Logf("Deploy gestartet (Vorgang %s)", op.Id)
			if err := live.wait(ctx); err != nil {
				_, _ = io.WriteString(run.Log(), live.String())
				return nil, fmt.Errorf("deploy fehlgeschlagen: %w", err)
			}
			_, _ = io.WriteString(run.Log(), live.String())
			result["deployed"], result["operation"] = true, op.Id
			return result, nil
		},
		mutating:    true,
		timeout:     40 * time.Minute,
		maxAttempts: 3,
		backoff:     2 * time.Minute,
	})
}

// ---- stack auto-update ----

type stackUpdateTarget struct {
	StackID string `json:"stackId"`
	Force   bool   `json:"force,omitempty"`
}

func (h *handlers) registerStackUpdateJob() {
	h.registerJobKind(jobKind{
		name:        "stack_update",
		description: "Auto-Update: prüft die Images eines Stacks und deployt die aktive Revision mit frischen Images, wenn es Updates gibt",
		perms:       staticPerms(auth.PermStackDeploy),
		prepare: func(ctx context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t stackUpdateTarget
			if err := decodeTarget(raw, &t); err != nil {
				return nil, "", err
			}
			if _, err := h.stackInEnv(ctx, envID, t.StackID); err != nil {
				return nil, "", err
			}
			return marshalTarget(t), "stack:" + t.StackID, nil
		},
		run:         h.runStackUpdate,
		mutating:    true,
		timeout:     45 * time.Minute,
		maxAttempts: 3,
		backoff:     2 * time.Minute,
	})
}

func (h *handlers) runStackUpdate(ctx context.Context, run *jobs.Run) (any, error) {
	var t stackUpdateTarget
	if err := run.Target(&t); err != nil {
		return nil, err
	}
	ctx = withActor(ctx, jobActor(run.Job))
	s, err := h.opts.Store.GetStack(ctx, t.StackID)
	if err != nil {
		return nil, jobs.Permanent(fmt.Errorf("stack nicht gefunden: %w", err))
	}
	if s.ActiveRevision == nil {
		return nil, jobs.Permanent(errors.New("stack wurde noch nie deployt"))
	}
	rev, err := h.opts.Store.GetStackRevision(ctx, s.ID, *s.ActiveRevision)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"updated": false}
	if !t.Force {
		checks, err := h.checkImages(ctx, run, s.EnvironmentID, s.Name)
		if err != nil {
			return nil, err
		}
		var updates []string
		for _, c := range checks {
			if c.Status == string(imageupdate.StatusUpdateAvailable) {
				updates = append(updates, c.ImageRef)
			}
		}
		sort.Strings(updates)
		result["updates"] = updates
		if len(updates) == 0 {
			run.Logf("Keine Image-Updates – nichts zu tun")
			return result, nil
		}
		run.Logf("Updates für: %s", strings.Join(updates, ", "))
	}
	e, err := h.opts.Store.GetEnvironment(ctx, s.EnvironmentID)
	if err != nil {
		return nil, err
	}
	// Under the deploy rule of four eyes the update becomes a request.
	if _, on := h.fourEyesRule(ctx, store.RuleDeploy, e.ID); on {
		title := fmt.Sprintf("Auto-Update %s (Revision %d)", s.Name, rev.Revision)
		if err := h.fileAutoDeploy(ctx, s, run.Job.CreatedBy, title, fourEyesDeployArgs{StackID: s.ID, Revision: int(rev.Revision), Pull: true,
			Comment: fmt.Sprintf("Auto-Update (Revision %d mit aktuellen Images)", rev.Revision)}); err != nil {
			return nil, jobs.Permanent(fmt.Errorf("vier-Augen-Antrag: %w", err))
		}
		run.Logf("Vier-Augen-Regel: Antrag „%s“ angelegt statt direkt zu deployen", title)
		result["fourEyes"] = true
		return result, nil
	}
	op, live, err := h.deploy(ctx, s, e, deployment{kind: "deploy", compose: rev.Compose, env: rev.Env, pull: true,
		comment: fmt.Sprintf("Auto-Update (Revision %d mit aktuellen Images)", rev.Revision)})
	if err != nil {
		if he := (*httpError)(nil); errors.As(err, &he) && he.Status == http.StatusUnprocessableEntity {
			return nil, jobs.Permanent(errors.New(he.Message))
		}
		return nil, errors.New(errMessage(err))
	}
	run.Logf("Deploy gestartet (Vorgang %s)", op.Id)
	werr := live.wait(ctx)
	_, _ = io.WriteString(run.Log(), live.String())
	if werr != nil {
		return nil, fmt.Errorf("deploy fehlgeschlagen: %w", werr)
	}
	result["updated"], result["operation"] = true, op.Id
	return result, nil
}

// ---- container exec ----

type execTarget struct {
	Container      string   `json:"container"`
	Cmd            []string `json:"cmd"`
	User           string   `json:"user,omitempty"`
	Workdir        string   `json:"workdir,omitempty"`
	TimeoutSeconds int      `json:"timeoutSeconds,omitempty"`
}

const (
	execDefaultTimeout = 300
	execMaxTimeout     = 3600
	execMaxOutput      = 4 << 10
)

func (h *handlers) registerExecJob() {
	h.registerJobKind(jobKind{
		name:        "container_exec",
		description: "Führt einen Befehl (Argumentliste, ohne Shell) in einem laufenden Container aus und speichert die Ausgabe",
		perms:       staticPerms(auth.PermContainerExec),
		prepare: func(_ context.Context, _ string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t execTarget
			if err := decodeTarget(raw, &t); err != nil {
				return nil, "", err
			}
			t.Container = strings.TrimSpace(t.Container)
			if t.Container == "" || len(t.Container) > 255 {
				return nil, "", badRequest("target: container fehlt")
			}
			if len(t.Cmd) == 0 || len(t.Cmd) > 256 || t.Cmd[0] == "" {
				return nil, "", badRequest("target: cmd muss 1 bis 256 Argumente enthalten")
			}
			total := 0
			for _, a := range t.Cmd {
				total += len(a)
				if strings.ContainsRune(a, 0) {
					return nil, "", badRequest("target: cmd enthält ein Nullzeichen")
				}
			}
			if total > 64<<10 {
				return nil, "", badRequest("target: cmd ist zu lang")
			}
			if len(t.User) > 64 || len(t.Workdir) > 1024 {
				return nil, "", badRequest("target: user oder workdir zu lang")
			}
			if t.TimeoutSeconds == 0 {
				t.TimeoutSeconds = execDefaultTimeout
			}
			if t.TimeoutSeconds < 1 || t.TimeoutSeconds > execMaxTimeout {
				return nil, "", badRequest(fmt.Sprintf("target: timeoutSeconds 1 bis %d", execMaxTimeout))
			}
			return marshalTarget(t), "", nil
		},
		run:      h.runExec,
		mutating: true,
		timeout:  (execMaxTimeout + 60) * time.Second,
	})
}

type execResult struct {
	ExitCode int    `json:"exitCode"`
	Output   string `json:"output"`
}

func (h *handlers) runExec(ctx context.Context, run *jobs.Run) (any, error) {
	var t execTarget
	if err := run.Target(&t); err != nil {
		return nil, err
	}
	c, _, err := h.engine(ctx, run.Job.EnvironmentID)
	if err != nil {
		return nil, errors.New(errMessage(err))
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(t.TimeoutSeconds)*time.Second)
	defer cancel()
	ct, err := c.ContainerInspect(ctx, t.Container, client.ContainerInspectOptions{})
	if err != nil {
		if docker.IsNotFound(err) {
			return nil, jobs.Permanent(fmt.Errorf("container %s nicht gefunden", t.Container))
		}
		return nil, errors.New(cleanDockerMessage(err))
	}
	if ct.Container.State == nil || !ct.Container.State.Running {
		return nil, jobs.Permanent(fmt.Errorf("container %s läuft nicht", t.Container))
	}
	run.Logf("$ %s", strings.Join(t.Cmd, " "))
	ex, err := c.ExecCreate(ctx, ct.Container.ID, client.ExecCreateOptions{Cmd: t.Cmd, User: t.User, WorkingDir: t.Workdir,
		AttachStdout: true, AttachStderr: true})
	if err != nil {
		return nil, jobs.Permanent(errors.New(cleanDockerMessage(err)))
	}
	att, err := c.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{})
	if err != nil {
		return nil, errors.New(cleanDockerMessage(err))
	}
	defer att.Close()
	stop := context.AfterFunc(ctx, att.Close)
	defer stop()
	out := &tailBuffer{limit: execMaxOutput}
	w := io.MultiWriter(run.Log(), out)
	if _, err := stdcopy.StdCopy(w, w, att.Reader); err != nil && ctx.Err() == nil {
		return nil, fmt.Errorf("ausgabe lesen: %w", err)
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, jobs.Permanent(fmt.Errorf("zeitlimit von %d s überschritten", t.TimeoutSeconds))
		}
		return nil, ctx.Err()
	}
	ictx, icancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer icancel()
	var insp client.ExecInspectResult
	for range 50 {
		if insp, err = c.ExecInspect(ictx, ex.ID, client.ExecInspectOptions{}); err != nil || !insp.Running {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return nil, errors.New(cleanDockerMessage(err))
	}
	res := execResult{ExitCode: insp.ExitCode, Output: out.String()}
	run.Logf("Exit-Code %d", insp.ExitCode)
	if insp.ExitCode != 0 {
		return nil, jobs.Permanent(fmt.Errorf("befehl endete mit Exit-Code %d", insp.ExitCode))
	}
	return res, nil
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	limit int
	buf   []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.limit {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.limit:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string { return string(b.buf) }
