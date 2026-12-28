package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

// Safety nets of the assistant: the backup step inserted before changing
// steps, the health check with rollback after deploys and the wait for
// stack operations, so that the steps of a plan run one after another.

// Automatic steps.
const (
	autoBackup = "backup"
	autoVerify = "verify"
)

// Internal tools: inserted by the rules, never proposed directly.
const (
	toolAssistantBackup = "assistant_backup"
	toolStackVerify     = "stack_verify"
	toolProposePlan     = "propose_plan"
)

// jobAssistantBackup is the job type of the backup before changes.
const jobAssistantBackup = "assistant_backup"

// tagAssistantBackup marks snapshots of the backup before changes; its
// retention only touches these.
const tagAssistantBackup = "assistant-backup"

// ---- plan state ----

// planState lets the steps of one plan see what earlier steps will have
// changed (a deploy after a draft change deploys the new draft).
type planState struct {
	drafts   map[string]pendingDraft
	deployed map[string]int64 // stack → active revision before the plan (0: none)
	// pos is the position (as proposed, 1-based) of the step being prepared.
	pos int
	// secretRefs maps positions of secret steps for people to their reference.
	secretRefs map[int]string
	// hostKeys are host:port pairs whose host key a person confirms in the plan.
	hostKeys map[string]bool
	// stepRefs maps positions as proposed to the references of the steps.
	stepRefs map[int]string
}

type pendingDraft struct {
	compose string
	version int64
}

const ctxPlanState ctxKey = 101

// ctxNoDNSLookup keeps planApp from asking public resolvers for the domain.
const ctxNoDNSLookup ctxKey = 102

func withPlanState(ctx context.Context) (context.Context, *planState) {
	ps := &planState{drafts: map[string]pendingDraft{}, deployed: map[string]int64{}, secretRefs: map[int]string{},
		hostKeys: map[string]bool{}, stepRefs: map[int]string{}}
	return context.WithValue(ctx, ctxPlanState, ps), ps
}

func planStateFrom(ctx context.Context) *planState {
	ps, _ := ctx.Value(ctxPlanState).(*planState)
	return ps
}

// ---- compose helpers ----

// composeServices returns the text of every service block of a compose
// file by name. It reads the indentation only, which is enough to see
// which services a change touches.
func composeServices(src string) map[string]string {
	out := map[string]string{}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	inServices, indent, cur := false, -1, ""
	var block []string
	flush := func() {
		if cur != "" {
			out[cur] = strings.Join(block, "\n")
		}
		cur, block = "", nil
	}
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if cur != "" {
				block = append(block, l)
			}
			continue
		}
		ind := len(l) - len(strings.TrimLeft(l, " \t"))
		if ind == 0 {
			flush()
			inServices = strings.HasPrefix(trimmed, "services:")
			indent = -1
			continue
		}
		if !inServices {
			continue
		}
		if indent < 0 {
			indent = ind
		}
		if ind == indent {
			flush()
			cur = strings.Trim(strings.TrimSpace(strings.SplitN(trimmed, ":", 2)[0]), `"'`)
			continue
		}
		if cur != "" {
			block = append(block, strings.TrimRight(l, " \t"))
		}
	}
	flush()
	return out
}

// changedServices names the services that differ between two compose
// files (added, changed or removed), sorted.
func changedServices(before, after string) (changed []string, total int) {
	a, b := composeServices(before), composeServices(after)
	for name, blk := range b {
		if o, ok := a[name]; !ok || strings.TrimSpace(o) != strings.TrimSpace(blk) {
			changed = append(changed, name)
		}
	}
	for name := range a {
		if _, ok := b[name]; !ok {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	return changed, len(b)
}

func serviceBlockImage(block string) string {
	for _, l := range strings.Split(block, "\n") {
		t := strings.TrimSpace(l)
		if v, ok := strings.CutPrefix(t, "image:"); ok {
			return strings.Trim(strings.TrimSpace(strings.SplitN(v, " #", 2)[0]), `"'`)
		}
	}
	return ""
}

// imageChanges describes image updates between two compose files
// ("postgres:16.2 → 16.6"), or nil when anything else changed too.
func imageChanges(before, after string) []string {
	a, b := composeServices(before), composeServices(after)
	var out []string
	for _, name := range sortedKeys(b) {
		o, ok := a[name]
		if !ok {
			return nil
		}
		if strings.TrimSpace(o) == strings.TrimSpace(b[name]) {
			continue
		}
		oi, ni := serviceBlockImage(o), serviceBlockImage(b[name])
		if oi == "" || ni == "" || oi == ni || strings.ReplaceAll(strings.TrimSpace(o), oi, ni) != strings.TrimSpace(b[name]) {
			return nil
		}
		repo, tag, ok := strings.Cut(ni, ":")
		if orepo, _, _ := strings.Cut(oi, ":"); ok && orepo == repo && !strings.Contains(tag, "/") {
			out = append(out, oi+" → "+tag)
		} else {
			out = append(out, oi+" → "+ni)
		}
	}
	if len(a) != len(b) {
		return nil
	}
	return out
}

func joinAnd(list []string) string {
	switch len(list) {
	case 0:
		return ""
	case 1:
		return list[0]
	}
	return strings.Join(list[:len(list)-1], ", ") + " und " + list[len(list)-1]
}

// ---- waiting for stack operations ----

// waitStackOperation waits until the stack operation opID finished and
// returns its error.
func (h *handlers) waitStackOperation(ctx context.Context, stackID, opID string) error {
	if l := h.ops.get(stackID); l != nil && l.id == opID {
		if err := l.wait(ctx); err != nil {
			return errStatus(http.StatusConflict, "deploy_failed", "Deploy fehlgeschlagen: "+lastLine(err.Error()))
		}
		return nil
	}
	op, err := h.opts.Store.GetStackOperation(ctx, stackID, opID)
	if err != nil {
		return err
	}
	if op.Status == "failed" {
		return errStatus(http.StatusConflict, "deploy_failed", "Deploy fehlgeschlagen: "+lastLine(op.Log))
	}
	return nil
}

// deployAndWait starts a deploy and waits for it.
func (h *handlers) deployAndWait(ctx context.Context, req api.DeployStackRequestObject) (api.StackOperation, error) {
	res, err := h.DeployStack(ctx, req)
	if err != nil {
		return api.StackOperation{}, err
	}
	op, ok := res.(api.DeployStack202JSONResponse)
	if !ok {
		return api.StackOperation{}, errors.New("unexpected deploy response")
	}
	if err := h.waitStackOperation(ctx, req.StackId, op.Id); err != nil {
		return api.StackOperation(op), err
	}
	return api.StackOperation(op), nil
}

// ---- health check with rollback ----

type verifyArgs struct {
	StackID          string `json:"stackId"`
	TimeoutSeconds   int    `json:"timeoutSeconds,omitempty"`
	Reason           string `json:"reason,omitempty"`
	RollbackRevision int64  `json:"rollbackRevision,omitempty"`
}

// verifyTimeout is how long a health check waits for the containers by
// default; tests shorten it.
var verifyTimeout = 90 * time.Second

// verifyInterval is the time between two looks at the containers;
// verifySettle how long failing containers get to recover (restart
// policies) before the check fails.
var (
	verifyInterval = 3 * time.Second
	verifySettle   = 15 * time.Second
	// verifyStable is how long the containers have to run without a restart.
	// Docker starts a crashing container again within seconds at first, so
	// that a single look finds it running.
	verifyStable = 20 * time.Second
)

// workDone reports a container that did its work and ended without an
// error, e.g. a migration before the app starts.
func workDone(c container.Summary) bool {
	return c.State == container.StateExited && strings.HasPrefix(c.Status, "Exited (0)")
}

// stackHealth looks at the containers of a stack: ok when all run and
// none is unhealthy; pending while a health check is still starting.
func stackHealth(cs []container.Summary) (ok, pending bool, problem string) {
	if !slices.ContainsFunc(cs, func(c container.Summary) bool { return !workDone(c) }) {
		return false, false, "kein Container läuft"
	}
	for _, c := range cs {
		if workDone(c) {
			continue
		}
		name := strings.TrimPrefix(first(c.Names), "/")
		switch {
		case c.State != container.StateRunning:
			return false, c.State == container.StateCreated || c.State == container.StateRestarting,
				fmt.Sprintf("%s ist %s", name, c.State)
		case c.Health != nil && c.Health.Status == container.Unhealthy:
			return false, false, name + " ist unhealthy"
		case c.Health != nil && c.Health.Status == container.Starting:
			pending, problem = true, name+" startet noch"
		}
	}
	return !pending, pending, problem
}

// stableRun follows the containers of a stack over several looks.
type stableRun struct {
	starts    map[string]time.Time // by container, when it started
	since     time.Time            // since when all run without a restart
	restarts  int
	restarted string
}

func (r *stableRun) look(starts map[string]time.Time, ok bool, now time.Time) {
	for name, at := range starts {
		if old, seen := r.starts[name]; seen && at.After(old) {
			r.restarts, r.restarted, r.since = r.restarts+1, name, time.Time{}
		}
	}
	if r.starts == nil {
		r.starts = map[string]time.Time{}
	}
	maps.Copy(r.starts, starts)
	switch {
	case !ok:
		r.since = time.Time{}
	case r.since.IsZero():
		r.since = now
	}
}

// containerStarts returns when the containers were started last (those that
// can be inspected).
func (h *handlers) containerStarts(ctx context.Context, envID string, cs []container.Summary) map[string]time.Time {
	out := map[string]time.Time{}
	c, _, err := h.engine(ctx, envID)
	if err != nil {
		return out
	}
	ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, x := range cs {
		res, err := c.ContainerInspect(ictx, x.ID, client.ContainerInspectOptions{})
		if err != nil || res.Container.State == nil {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, res.Container.State.StartedAt); err == nil {
			out[strings.TrimPrefix(first(x.Names), "/")] = at
		}
	}
	return out
}

func (h *handlers) runVerify(ctx context.Context, a *verifyArgs) (any, error) {
	s, err := h.stackEnv(ctx, auth.PermStackDeploy, a.StackID)
	if err != nil {
		return nil, err
	}
	if l := h.ops.get(s.ID); l != nil {
		_ = l.wait(ctx)
	}
	timeout := verifyTimeout
	if a.TimeoutSeconds > 0 {
		timeout = time.Duration(a.TimeoutSeconds) * time.Second
	}
	start := time.Now()
	deadline := start.Add(timeout)
	problem, run := "", stableRun{}
	for {
		cs, err := h.projectContainers(ctx, s.EnvironmentID, s.Name)
		if err != nil {
			return nil, errStatus(http.StatusServiceUnavailable, "environment_unavailable", "Container nicht abrufbar: "+cleanDockerMessage(err))
		}
		ok, pending, why := stackHealth(cs)
		if !ok {
			problem = why
		}
		if ok || pending {
			run.look(h.containerStarts(ctx, s.EnvironmentID, cs), ok, time.Now())
		}
		healthy := map[string]any{"stack": s.Name, "healthy": true, "containers": len(cs)}
		if run.restarted != "" {
			healthy["restarted"] = run.restarted + " ist beim Start einmal neu gestartet, läuft seitdem aber stabil"
		}
		if run.restarts >= 2 {
			problem = run.restarted + " stürzt ab und startet immer wieder neu"
			break
		}
		if ok && !run.since.IsZero() && time.Since(run.since) >= verifyStable {
			return healthy, nil
		}
		if !ok && !pending && time.Since(start) > verifySettle {
			break
		}
		if time.Now().After(deadline) {
			if ok && run.restarts == 0 {
				return healthy, nil
			}
			if ok {
				problem = run.restarted + " ist neu gestartet und läuft noch nicht lange genug"
			}
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(verifyInterval):
		}
	}
	msg := fmt.Sprintf("Healthcheck von %s fehlgeschlagen: %s", s.Name, problem)
	rules, _ := h.assistantRules(ctx)
	if a.RollbackRevision <= 0 || !rules.RollbackOnFailure {
		return nil, errStatus(http.StatusConflict, "unhealthy", msg)
	}
	if s.ActiveRevision != nil && *s.ActiveRevision == a.RollbackRevision {
		return nil, errStatus(http.StatusConflict, "unhealthy", msg+" (Revision "+fmt.Sprint(a.RollbackRevision)+" ist schon aktiv)")
	}
	_, rerr := h.deployAndWait(ctx, api.DeployStackRequestObject{StackId: s.ID, Body: &api.DeployStackJSONRequestBody{
		Revision: ptr(int(a.RollbackRevision)), Comment: ptr(fmt.Sprintf("Automatisch zurückgerollt nach fehlgeschlagenem Healthcheck (Revision %d)",
			a.RollbackRevision))}})
	if rerr != nil {
		return nil, errStatus(http.StatusConflict, "unhealthy", fmt.Sprintf("%s; Zurückrollen auf Revision %d fehlgeschlagen: %s", msg,
			a.RollbackRevision, errMessage(rerr)))
	}
	return nil, errStatus(http.StatusConflict, "rolled_back", fmt.Sprintf("%s; automatisch auf Revision %d zurückgerollt", msg, a.RollbackRevision))
}

func (h *handlers) prepareVerify(ctx context.Context, a *verifyArgs) (toolPrep, error) {
	s, err := h.stackEnv(ctx, auth.PermStackDeploy, a.StackID)
	if err != nil {
		return toolPrep{}, err
	}
	if a.TimeoutSeconds < 0 || a.TimeoutSeconds > 900 {
		return toolPrep{}, badRequest("timeoutSeconds: 0 bis 900")
	}
	a.RollbackRevision = 0
	rules, _ := h.assistantRules(ctx)
	if ps := planStateFrom(ctx); ps != nil && rules.RollbackOnFailure {
		if rev, ok := ps.deployed[s.ID]; ok {
			a.RollbackRevision = rev
		}
	}
	sum := fmt.Sprintf("Healthchecks von Stack %s prüfen", s.Name)
	if a.RollbackRevision > 0 {
		sum = fmt.Sprintf("Healthchecks von Stack %s prüfen, bei Fehler automatisch auf Revision %d zurück", s.Name, a.RollbackRevision)
	}
	return toolPrep{envID: s.EnvironmentID, summary: sum, stackID: s.ID}, nil
}

func verifyTool() toolDef {
	return tool(toolDef{name: toolStackVerify, title: "Healthchecks prüfen", category: catChange, perm: auth.PermStackDeploy,
		description: "Prüft nach einem Deploy, ob alle Container des Stacks laufen und gesund sind. Folgt der Schritt auf einen Deploy " +
			"im selben Plan und ist das Zurückrollen in den Regeln an, rollt er bei einem Fehler auf die vorherige Revision zurück.",
		schema: objSchema(withReason(map[string]any{"stackId": strProp("ID des Stacks"),
			"timeoutSeconds": intProp("Wartezeit auf gesunde Container (Standard 90)", 0, 900)}), "stackId")},
		func(ctx context.Context, h *handlers, a *verifyArgs) (toolPrep, error) {
			return h.prepareVerify(ctx, a)
		},
		func(ctx context.Context, h *handlers, a *verifyArgs) (any, error) { return h.runVerify(ctx, a) })
}

// ---- backup before changes ----

type assistantBackupArgs struct {
	RepositoryID  string   `json:"repositoryId"`
	EnvironmentID string   `json:"environmentId"`
	StackID       string   `json:"stackId,omitempty"`
	Volumes       []string `json:"volumes,omitempty"`
	RetentionDays int      `json:"retentionDays"`
}

func (a assistantBackupArgs) sources() []policySource {
	var out []policySource
	if a.StackID != "" {
		out = append(out, policySource{Type: "stack", StackID: a.StackID})
	}
	for _, v := range a.Volumes {
		out = append(out, policySource{Type: "volume", Name: v})
	}
	return out
}

// changeTarget is what a changing step touches and would be backed up.
type changeTarget struct {
	key  string
	args assistantBackupArgs
}

// backupTargetOf returns what a step changes on disk, if anything.
func (h *handlers) backupTargetOf(ctx context.Context, s planStep) (changeTarget, bool) {
	switch s.Tool {
	case "volume_remove":
		var a struct {
			EnvID      string `json:"envId"`
			VolumeName string `json:"volumeName"`
		}
		if json.Unmarshal(s.Arguments, &a) != nil || !backup.ValidVolumeName(a.VolumeName) {
			return changeTarget{}, false
		}
		return changeTarget{key: "volumes:" + a.VolumeName, args: assistantBackupArgs{EnvironmentID: a.EnvID, Volumes: []string{a.VolumeName}}}, true
	case "stack_update_draft", "stack_deploy", "stack_redeploy", "stack_delete", "stack_action", "stack_git_apply",
		toolDomainsApply, toolDomainsRoutes, toolDomainsCompose:
		var a struct {
			StackID string `json:"stackId"`
		}
		if json.Unmarshal(s.Arguments, &a) != nil || a.StackID == "" || strings.HasPrefix(a.StackID, "$") {
			return changeTarget{}, false
		}
		return changeTarget{key: "stack:" + a.StackID, args: assistantBackupArgs{EnvironmentID: s.EnvironmentID, StackID: a.StackID}}, true
	case "container_remove":
		var a struct {
			EnvironmentID string `json:"environmentId"`
			ContainerID   string `json:"containerId"`
		}
		if json.Unmarshal(s.Arguments, &a) != nil {
			return changeTarget{}, false
		}
		c, err := h.opts.Docker.Get(a.EnvironmentID)
		if err != nil {
			return changeTarget{}, false
		}
		ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		res, err := c.ContainerInspect(ictx, a.ContainerID, client.ContainerInspectOptions{})
		if err != nil || res.Container.Config == nil {
			return changeTarget{}, false
		}
		if project := res.Container.Config.Labels[docker.ComposeProjectLabel]; project != "" {
			if list, err := h.opts.Store.ListStacks(ctx, a.EnvironmentID); err == nil {
				if i := slices.IndexFunc(list, func(st store.Stack) bool { return st.Name == project }); i >= 0 {
					return changeTarget{key: "stack:" + list[i].ID, args: assistantBackupArgs{EnvironmentID: a.EnvironmentID, StackID: list[i].ID}}, true
				}
			}
		}
		var vols []string
		for _, m := range res.Container.Mounts {
			if m.Type == "volume" && m.Name != "" && backup.ValidVolumeName(m.Name) {
				vols = append(vols, m.Name)
			}
		}
		if len(vols) == 0 {
			return changeTarget{}, false
		}
		slices.Sort(vols)
		return changeTarget{key: "volumes:" + strings.Join(vols, ","), args: assistantBackupArgs{EnvironmentID: a.EnvironmentID, Volumes: vols}}, true
	}
	return changeTarget{}, false
}

// stackVolumes lists the volumes of a stack on its host (best effort).
func (h *handlers) stackVolumes(ctx context.Context, envID, project string) []string {
	c, err := h.opts.Docker.Get(envID)
	if err != nil {
		return nil
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	vols, err := h.backupHost(c).ProjectVolumes(vctx, project)
	if err != nil {
		return nil
	}
	return vols
}

func (h *handlers) prepareAssistantBackup(ctx context.Context, a *assistantBackupArgs) (toolPrep, error) {
	if err := errors.Join(requireArg("repositoryId", a.RepositoryID), requireArg("environmentId", a.EnvironmentID)); err != nil {
		return toolPrep{}, err
	}
	if _, err := requireEnv(ctx, auth.PermBackupRun, a.EnvironmentID); err != nil {
		return toolPrep{}, errStatus(http.StatusForbidden, "forbidden",
			"„Backup vor Änderungen“ ist an: dafür braucht der Plan das Recht backup:run in der Umgebung")
	}
	if err := h.repoUsableFrom(ctx, a.RepositoryID, a.EnvironmentID); err != nil {
		return toolPrep{}, errStatus(http.StatusConflict, "backup_target", "Backup vor Änderungen: "+errMessage(err))
	}
	repo, err := h.opts.Store.GetBackupRepository(ctx, a.RepositoryID)
	if err != nil {
		return toolPrep{}, err
	}
	parts := make([]string, 0, len(a.Volumes)+2)
	for _, v := range a.Volumes {
		parts = append(parts, "**"+v+"**")
	}
	actions := len(a.Volumes)
	if a.StackID != "" {
		st, err := h.opts.Store.GetStack(ctx, a.StackID)
		if err != nil {
			return toolPrep{}, badRequest("Stack nicht gefunden")
		}
		vols := h.stackVolumes(ctx, st.EnvironmentID, st.Name)
		for _, v := range vols {
			parts = append(parts, "**"+v+"**")
		}
		parts = append(parts, "Compose-Datei von **"+st.Name+"**")
		actions += len(vols) + 1
	}
	return toolPrep{envID: a.EnvironmentID, summary: fmt.Sprintf("Backup von %s nach %s", joinAnd(parts), repo.Name),
		actions: max(actions, 1), perms: []string{auth.PermBackupRun}}, nil
}

// runAssistantBackup starts the backup as a job and waits for it, so the
// next step only runs on top of a fresh snapshot.
func (h *handlers) runAssistantBackup(ctx context.Context, a *assistantBackupArgs) (any, error) {
	if _, err := requireEnv(ctx, auth.PermBackupRun, a.EnvironmentID); err != nil {
		return nil, err
	}
	if h.opts.JobsDisabled || h.runner == nil {
		return nil, errStatus(http.StatusServiceUnavailable, "jobs_disabled", "Hintergrund-Jobs sind abgeschaltet")
	}
	if err := h.repoUsableFrom(ctx, a.RepositoryID, a.EnvironmentID); err != nil {
		return nil, err
	}
	j, err := h.runner.Enqueue(ctx, jobs.Spec{Type: jobAssistantBackup, EnvironmentID: a.EnvironmentID, Target: a,
		LockKey: backupLockPrefix + a.RepositoryID, CreatedBy: actorName(ctx), ActorType: "system"})
	if err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			_, _ = h.runner.Cancel(context.WithoutCancel(ctx), j.ID)
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		cur, err := h.opts.Store.GetJob(ctx, j.ID)
		if err != nil {
			return nil, err
		}
		switch cur.Status {
		case store.JobSucceeded:
			var res any
			_ = json.Unmarshal([]byte(cur.Result), &res)
			return map[string]any{"jobId": j.ID, "backup": res}, nil
		case store.JobFailed, store.JobCancelled:
			return nil, errStatus(http.StatusConflict, "backup_failed", "Backup vor der Änderung fehlgeschlagen: "+truncate(cur.Error, 500))
		}
	}
}

func assistantBackupTool() toolDef {
	return tool(toolDef{name: toolAssistantBackup, title: "Backup vor Änderungen", category: catChange, perm: auth.PermBackupRun,
		description: "Wird automatisch vor ändernden Schritten eingefügt.", schema: objSchema(map[string]any{})},
		func(ctx context.Context, h *handlers, a *assistantBackupArgs) (toolPrep, error) {
			return h.prepareAssistantBackup(ctx, a)
		},
		func(ctx context.Context, h *handlers, a *assistantBackupArgs) (any, error) {
			return h.runAssistantBackup(ctx, a)
		})
}

// registerAssistantJobKinds adds the internal job types of the assistant
// to the runner. They are not offered by the jobs API.
func (h *handlers) registerAssistantJobKinds() {
	h.runner.Register(jobs.Type{Name: jobAssistantBackup, Handler: h.runAssistantBackupJob, Timeout: 12 * time.Hour, MaxAttempts: 1})
	h.runner.Register(jobs.Type{Name: jobApprovalExecute, Handler: h.runApprovalJob, Timeout: 24 * time.Hour, MaxAttempts: 1})
}

func (h *handlers) runAssistantBackupJob(ctx context.Context, run *jobs.Run) (any, error) {
	var a assistantBackupArgs
	if err := run.Target(&a); err != nil {
		return nil, jobs.Permanent(err)
	}
	r, err := h.opts.Store.GetBackupRepository(ctx, a.RepositoryID)
	if err != nil {
		return nil, jobs.Permanent(fmt.Errorf("backup-Ziel nicht gefunden: %w", err))
	}
	c, _, err := h.engine(ctx, a.EnvironmentID)
	if err != nil {
		return nil, errors.New(errMessage(err))
	}
	src, err := h.resolveSources(ctx, h.backupHost(c), a.sources())
	if err != nil {
		return nil, err
	}
	if len(src.volumes) == 0 && len(src.files) == 0 {
		return nil, jobs.Permanent(errors.New("keine Daten zu sichern"))
	}
	mounts := make([]backup.Mount, 0, len(src.volumes))
	paths := make([]string, 0, len(src.volumes)+len(src.files))
	tags := []string{backup.TagCon10er, tagAssistantBackup, backup.EnvTag(a.EnvironmentID)}
	for _, v := range src.volumes {
		mounts = append(mounts, backup.Mount{Volume: true, Source: v, Target: backup.VolumePath(v), ReadOnly: true})
		paths = append(paths, backup.VolumePath(v))
		tags = append(tags, backup.VolumeTag(v))
	}
	for i, f := range src.files {
		paths = append(paths, path.Dir(f.Path))
		tags = append(tags, backup.StackTag(src.stacks[i]))
	}
	rr, err := h.resticOn(ctx, a.EnvironmentID, r, mounts, src.files, backup.ReadCaps)
	if err != nil {
		return nil, errors.New(errMessage(err))
	}
	run.Redact(rr.repo.Password, rr.repo.SecretAccessKey, rr.repo.AccountKey, rr.repo.RESTPassword)
	run.Logf("Backup vor Änderungen: sichere %s nach %s auf %s", strings.Join(paths, ", "), r.Name, rr.env.Name)
	sum, err := rr.runner.Backup(ctx, rr.repo, paths, restic.BackupOptions{Tags: tags, Host: rr.env.Name,
		Progress: progressLogger(run), OnError: func(e restic.BackupError) { run.Logf("Fehler bei %s: %s", e.Item, e.Message) }})
	if err != nil {
		if sum.SnapshotID != "" {
			_, _ = h.refreshSnapshots(context.WithoutCancel(ctx), rr, r.ID)
		}
		return nil, resticJobError(err, rr.repo)
	}
	run.Logf("Snapshot %s angelegt", shortSnap(sum.SnapshotID))
	res := backupResult{SnapshotID: sum.SnapshotID, Volumes: src.volumes, Stacks: src.stacks, FilesNew: sum.FilesNew,
		FilesChanged: sum.FilesChanged, FilesUnmodified: sum.FilesUnmodified, DataAdded: sum.DataAdded,
		TotalBytesProcessed: sum.TotalBytesProcessed, DurationSeconds: sum.TotalDuration}
	if a.RetentionDays > 0 {
		pol := restic.Policy{KeepWithin: fmt.Sprintf("%dd", a.RetentionDays), Tags: []string{tagAssistantBackup, backup.EnvTag(a.EnvironmentID)}}
		groups, ferr := rr.runner.Forget(ctx, rr.repo, pol, false)
		if ferr != nil {
			run.Logf("Aufbewahrung fehlgeschlagen: %s", rr.repo.Redactor().Redact(ferr.Error()))
		} else {
			for _, g := range groups {
				res.Forgotten += len(g.Remove)
			}
			run.Logf("Aufbewahrung %d Tage: %d ältere Snapshots entfernt", a.RetentionDays, res.Forgotten)
		}
	}
	if _, err := h.refreshSnapshots(ctx, rr, r.ID); err != nil {
		run.Logf("Snapshot-Liste konnte nicht aktualisiert werden: %s", rr.repo.Redactor().Redact(err.Error()))
	}
	return res, nil
}

// insertSafetySteps adds the automatic steps of the rules to an assistant
// plan: a backup before the first step that changes a stack or volumes,
// and a health check after every step that starts containers. With "roll
// back on failure" that check also goes back to the revision before.
func (h *handlers) insertSafetySteps(ctx context.Context, rules assistantRules, steps []planStep) ([]planStep, error) {
	backupTool, _ := h.toolByName(toolAssistantBackup)
	verify, _ := h.toolByName(toolStackVerify)
	out := make([]planStep, 0, len(steps)+2)
	backedUp := map[string]bool{}
	for i, s := range steps {
		if rules.BackupBeforeChange && s.Auto == "" {
			if t, ok := h.backupTargetOf(ctx, s); ok && !backedUp[t.key] {
				backedUp[t.key] = true
				a := t.args
				a.RepositoryID, a.RetentionDays = rules.BackupRepositoryID, rules.BackupRetentionDays
				raw, _ := json.Marshal(a)
				prep, err := backupTool.prepare(ctx, h, raw)
				if err != nil {
					return nil, err
				}
				norm, _ := json.Marshal(prep.args)
				out = append(out, planStep{Tool: toolAssistantBackup, Arguments: norm, Summary: prep.summary, Category: catChange,
					Permissions: []string{auth.PermBackupRun}, EnvironmentID: prep.envID, Status: stepPending, Auto: autoBackup,
					Bound: s.Number, Actions: prep.actions})
			}
		}
		out = append(out, s)
		if s.Tool == toolAppInstall && (i+1 == len(steps) || steps[i+1].Tool != toolAppPublishVerify) {
			raw, _ := json.Marshal(publishVerifyArgs{StackID: resultRefPrefix + strconv.Itoa(s.Number)})
			tl, _ := h.toolByName(toolAppPublishVerify)
			prep, err := tl.prepare(ctx, h, raw)
			if err != nil {
				return nil, err
			}
			norm, _ := json.Marshal(prep.args)
			out = append(out, planStep{Tool: toolAppPublishVerify, Arguments: norm, Summary: prep.summary, Category: catChange,
				Permissions: []string{auth.PermStackRead, auth.PermProxyRead}, EnvironmentID: s.EnvironmentID, Status: stepPending,
				Auto: autoVerify, Bound: s.Number, Actions: 1})
			continue
		}
		if !slices.Contains([]string{"stack_deploy", "stack_redeploy", "stack_git_apply", "app_update_apply"}, s.Tool) {
			continue
		}
		var a struct {
			StackID string `json:"stackId"`
		}
		_ = json.Unmarshal(s.Arguments, &a)
		explicit := slices.ContainsFunc(steps[i+1:], func(n planStep) bool {
			var b struct {
				StackID string `json:"stackId"`
			}
			_ = json.Unmarshal(n.Arguments, &b)
			return n.Tool == toolStackVerify && b.StackID == a.StackID
		})
		if explicit {
			continue
		}
		raw, _ := json.Marshal(verifyArgs{StackID: a.StackID})
		prep, err := verify.prepare(ctx, h, raw)
		if err != nil {
			return nil, err
		}
		norm, _ := json.Marshal(prep.args)
		out = append(out, planStep{Tool: toolStackVerify, Arguments: norm, Summary: prep.summary, Category: catChange,
			Permissions: []string{auth.PermStackDeploy}, EnvironmentID: prep.envID, Status: stepPending, Auto: autoVerify,
			Bound: s.Number, Actions: 1})
	}
	return out, nil
}
