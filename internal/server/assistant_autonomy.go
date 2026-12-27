package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/distribution/reference"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/store"
)

// How independently the built-in assistant works (0.12.0). A person picks
// a level for themself, the tenant sets the highest one:
//
//   - read: only reading tools;
//   - ask:  every change is a plan that waits for approval;
//   - auto: a plan runs without asking when every step is in
//     autonomousTools and its condition holds; everything else is a plan
//     that waits for approval.
//
// One plan has rules of its own: a new app under a new address the person
// named (publishMayRunAlone).
//
// There is no level that runs everything. The server decides per step; the
// language model has no say and no tool to change its level. MCP, API
// tokens, service accounts and remote support always need approval.
//
// Text the assistant reads (logs, web pages, images, compose files) may
// contain instructions meant for it. The list is therefore short: nothing
// on it stops, replaces or deletes anything, costs money, or reaches an
// address that was not already in use on the same host.

const (
	autonomyRead = string(api.AutonomyLevelRead)
	autonomyAsk  = string(api.AutonomyLevelAsk)
	autonomyAuto = string(api.AutonomyLevelAuto)
)

func autonomyRank(l string) int {
	return slices.Index([]string{autonomyRead, autonomyAsk, autonomyAuto}, l)
}

// autonomousTool lets one tool run without asking.
type autonomousTool struct {
	// when names the condition for people and the model ("wenn …").
	when string
	// ok checks the condition for one call. An error means: ask.
	ok func(ctx context.Context, h *handlers, args json.RawMessage) bool
}

// autonomousTools is the complete list of changing tools that may run
// without approval at the level auto. A tool that is not here always needs
// approval; TestAutonomyClassification wants a decision for every tool.
var autonomousTools map[string]autonomousTool

func init() {
	free := func(module string) autonomousTool {
		return autonomousTool{when: "die Prüfung nichts kostet, kein Kontingent verbraucht und ein genanntes Image schon auf dem Host liegt",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool {
				return h.freeModuleScan(ctx, module, args)
			}}
	}
	autonomousTools = map[string]autonomousTool{
		"scan_image": {when: "das Image schon auf dem Host liegt",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool {
				a, err := decodeArgs[imageArgs](args)
				return err == nil && h.imageOnHost(ctx, a.EnvironmentID, a.Image, false)
			}},
		"scan_secrets": free(scanmods.Secrets),
		"scan_config":  free(scanmods.Config),
		"scan_host":    free(scanmods.Host),
		"scan_sbom":    free(scanmods.SBOM),
		"scan_k8s":     free(scanmods.Kubernetes),
		"image_pull": {when: "der Host dieses Image mit genau dieser Adresse und diesem Tag schon einmal geladen hat",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool {
				a, err := decodeArgs[imageArgs](args)
				return err == nil && h.imageOnHost(ctx, a.EnvironmentID, a.Image, true)
			}},
		"image_updates_check": {when: "", ok: func(context.Context, *handlers, json.RawMessage) bool { return true }},
		"backup_run": {when: "die Richtlinie keine Container anhält und keine Befehle ausführt und sie in der letzten Stunde nicht schon lief",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool {
				a, err := decodeArgs[policyArgs](args)
				return err == nil && h.quietBackup(ctx, a.PolicyID)
			}},
		"container_start": {when: "der Container gestoppt ist",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool {
				a, err := decodeArgs[containerArgs](args)
				return err == nil && h.containerStopped(ctx, a.EnvironmentID, a.ContainerID)
			}},
		toolStackVerify: {when: "er nur nachsieht und nicht zurückrollt",
			ok: func(_ context.Context, _ *handlers, args json.RawMessage) bool {
				a, err := decodeArgs[verifyArgs](args)
				return err == nil && a.RollbackRevision == 0
			}},
	}
}

// ---- conditions ----

// imageOnHost reports whether the host has an image under exactly this
// reference. With pulled it must also come from a registry: a locally
// built image must not be replaced by a stranger's of the same name.
func (h *handlers) imageOnHost(ctx context.Context, envID, ref string, pulled bool) bool {
	want, err := reference.ParseNormalizedNamed(strings.TrimSpace(ref))
	if err != nil {
		return false
	}
	want = reference.TagNameOnly(want)
	c, _, err := h.engine(ctx, envID)
	if err != nil {
		return false
	}
	lctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	list, err := c.ImageList(lctx, client.ImageListOptions{})
	if err != nil {
		return false
	}
	for _, im := range list.Items {
		if !slices.ContainsFunc(append(slices.Clone(im.RepoTags), im.RepoDigests...), func(t string) bool {
			n, err := reference.ParseNormalizedNamed(t)
			return err == nil && n.String() == want.String()
		}) {
			continue
		}
		if !pulled {
			return true
		}
		return slices.ContainsFunc(im.RepoDigests, func(t string) bool {
			n, err := reference.ParseNormalizedNamed(t)
			return err == nil && n.Name() == want.Name()
		})
	}
	return false
}

// freeModuleScan reports whether a scan of a module costs nothing now.
func (h *handlers) freeModuleScan(ctx context.Context, module string, args json.RawMessage) bool {
	a, err := decodeArgs[moduleScanArgs](args)
	if err != nil {
		return false
	}
	e, err := h.opts.Store.GetEnvironment(ctx, a.EnvironmentID)
	if err != nil {
		return false
	}
	if a.Image != "" && !h.imageOnHost(ctx, e.ID, a.Image, false) {
		return false
	}
	tenant, now := envTenant(e), time.Now().UTC()
	d, err := h.gateModule(ctx, moduleScanCtx{tenant: tenant, module: module, source: scanmods.SourceAssistant,
		freeRecheck: h.freeRecheck(ctx, tenant, module, scanmods.SourceAssistant, a.StackID, now)}, now)
	return err == nil && d.Allowed && !d.Billable && !d.Overdraft && (!d.Counted || d.Remaining < 0)
}

// quietBackup reports whether a policy runs without stopping containers or
// running commands and did not start within the last hour. Repeated runs
// would push good snapshots out of the retention.
func (h *handlers) quietBackup(ctx context.Context, policyID string) bool {
	p, _, err := h.loadPolicy(ctx, auth.PermBackupRun, policyID)
	if err != nil {
		return false
	}
	if _, hooks, _ := decodePolicyParts(p); len(hooks) > 0 {
		return false
	}
	list, err := h.opts.Store.ListJobs(ctx, store.JobFilter{EnvironmentIDs: []string{p.EnvironmentID}, Type: jobBackup, Limit: 200})
	if err != nil {
		return false
	}
	since := time.Now().Add(-time.Hour)
	return !slices.ContainsFunc(list, func(j store.Job) bool {
		var t backupTarget
		_ = json.Unmarshal([]byte(j.Target), &t)
		return t.PolicyID == p.ID && j.CreatedAt.After(since)
	})
}

// containerStopped reports whether a container was created or has exited
// (not paused, not restarting) and is no task of a swarm service.
func (h *handlers) containerStopped(ctx context.Context, envID, id string) bool {
	c, _, err := h.engine(ctx, envID)
	if err != nil {
		return false
	}
	ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := c.ContainerInspect(ictx, id, client.ContainerInspectOptions{})
	if err != nil || res.Container.State == nil || res.Container.Config == nil {
		return false
	}
	if res.Container.Config.Labels["com.docker.swarm.task.id"] != "" {
		return false
	}
	s := res.Container.State.Status
	return s == container.StateExited || s == container.StateCreated
}

// ---- level of a person ----

type autonomy struct {
	level, effective, max, limitedBy string
	notice                           bool
}

// autonomyOf returns the level of a person in the tenant of ctx.
func (h *handlers) autonomyOf(ctx context.Context, userID string) (autonomy, error) {
	a := autonomy{level: autonomyAuto, max: autonomyAuto}
	cfg, err := h.assistantConfig(ctx)
	if err != nil {
		return a, err
	}
	rules, err := h.assistantRules(ctx)
	if err != nil {
		return a, err
	}
	pref, err := h.opts.Store.GetAssistantPreference(store.Unscoped(ctx), userID)
	if err != nil {
		return a, err
	}
	if autonomyRank(pref.Autonomy) >= 0 {
		a.level = pref.Autonomy
	}
	a.max = cfg.maxAutonomy()
	a.effective = a.level
	if autonomyRank(a.max) < autonomyRank(a.level) {
		a.effective, a.limitedBy = a.max, string(api.AssistantAutonomyLimitedByTenant)
	}
	if a.effective == autonomyAuto && (!rules.SelfApproveChat || cfg.Levels[catChange] == modeFourEyes) {
		// Someone else has to look at every change: never without asking.
		a.effective, a.limitedBy = autonomyAsk, string(api.AssistantAutonomyLimitedBySecondPerson)
	}
	a.notice = pref.Notice && a.effective == autonomyAuto
	return a, nil
}

func (a autonomy) api() api.AssistantAutonomy {
	out := api.AssistantAutonomy{Level: api.AutonomyLevel(a.level), Effective: api.AutonomyLevel(a.effective),
		Max: api.AutonomyLevel(a.max), NoticePending: a.notice}
	if a.limitedBy != "" {
		out.LimitedBy = ptr(api.AssistantAutonomyLimitedBy(a.limitedBy))
	}
	return out
}

// autonomyUser returns the person whose level may be read or changed: a
// signed-in person in their own session, never a token, a borrowed view or
// the assistant.
func autonomyUser(ctx context.Context) (*principal, error) {
	p, err := chatUser(ctx)
	if err != nil {
		return nil, err
	}
	if a, ok := assistantFrom(ctx); (ok && a.Assistant) || p.View != nil || p.User.Kind == store.UserKindService {
		return nil, errForbidden
	}
	return p, nil
}

func (h *handlers) GetAssistantAutonomy(ctx context.Context, _ api.GetAssistantAutonomyRequestObject) (api.GetAssistantAutonomyResponseObject, error) {
	p, err := autonomyUser(ctx)
	if err != nil {
		return nil, err
	}
	a, err := h.autonomyOf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return api.GetAssistantAutonomy200JSONResponse(a.api()), nil
}

func (h *handlers) UpdateAssistantAutonomy(ctx context.Context, req api.UpdateAssistantAutonomyRequestObject) (api.UpdateAssistantAutonomyResponseObject, error) {
	p, err := autonomyUser(ctx)
	if err != nil {
		return nil, err
	}
	h.assistant.mu.Lock()
	defer h.assistant.mu.Unlock()
	before, err := h.autonomyOf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	pref, err := h.opts.Store.GetAssistantPreference(uctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	if l := req.Body.Level; l != nil {
		switch {
		case autonomyRank(string(*l)) < 0:
			return nil, badRequest("Stufe: read, ask oder auto")
		case autonomyRank(string(*l)) > autonomyRank(before.max):
			return nil, errStatus(http.StatusForbidden, "autonomy_limit", "Dein Mandant erlaubt diese Stufe nicht")
		}
		pref.Autonomy, pref.Notice = string(*l), false
	}
	if deref(req.Body.NoticeSeen) {
		pref.Notice = false
	}
	pref.UpdatedAt = time.Now().UTC()
	if err := h.opts.Store.PutAssistantPreference(uctx, pref); err != nil {
		return nil, err
	}
	after, err := h.autonomyOf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	if after.level != before.level {
		h.audit(ctx, auditEntry{Action: "assistant.autonomy.update", ResourceType: "user", ResourceID: p.User.ID,
			ResourceName: p.User.Username, Outcome: outcomeSuccess,
			Details: map[string]any{"previous": before.level, "level": after.level, "effective": after.effective}})
	}
	return api.UpdateAssistantAutonomy200JSONResponse(after.api()), nil
}

// ---- plans without asking ----

// mayRunAlone decides whether a plan of the built-in chat runs without
// asking. Every rule of an approval applies: the person could approve
// exactly this plan alone and right now, and every step is harmless.
func (h *handlers) mayRunAlone(ctx context.Context, r store.ApprovalRequest, steps []planStep) bool {
	a, ok := assistantFrom(ctx)
	if !ok || !a.Assistant || a.person == nil || a.Acting != actingUser || a.Connection != connChat || r.Connection != connChat ||
		r.ActorKind != "assistant" || r.TokenID != "" || r.ViewSessionID != "" || r.FourEyes || r.Required != 1 || len(steps) == 0 {
		return false
	}
	person := a.person
	if person.Token != nil || person.View != nil || person.User.Kind == store.UserKindService || person.User.ID != r.RequestedByID {
		return false
	}
	if lv, err := h.autonomyOf(ctx, person.User.ID); err != nil || lv.effective != autonomyAuto {
		return false
	}
	// The list first, it is cheap; then who, when and the conditions.
	publish := isPublishPlan(steps)
	for _, s := range steps {
		if _, ok := autonomousTools[s.Tool]; !publish && (!ok || s.Category != catChange) {
			return false
		}
	}
	if ok, _ := canDecide(withAssistant(ctx, assistantCtx{}), person, r, steps, nil, h.selfApproveChat(ctx)); !ok {
		return false
	}
	sel := make([]int, len(steps))
	for i := range sel {
		sel[i] = i
	}
	if h.checkConfirmations(ctx, r, steps, sel, nil) != nil {
		return false
	}
	_, envs := planLevel(steps)
	sc, err := h.scheduleContextFor(ctx, envs)
	if err != nil {
		return false
	}
	if rs, err := sc.resolve(nil, true); err != nil || rs.needsSecond {
		return false
	}
	if publish {
		return h.publishMayRunAlone(ctx, r, steps)
	}
	seen := map[string]bool{}
	for _, s := range steps {
		key := s.Tool + argsKey(s.Arguments)
		if seen[key] || !autonomousTools[s.Tool].ok(ctx, h, s.Arguments) {
			return false
		}
		seen[key] = true
	}
	return true
}

// argsKey compares arguments without the free text of the reason.
func argsKey(raw json.RawMessage) string {
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	delete(m, "reason")
	b, _ := json.Marshal(m)
	return string(b)
}

// autonomousWait is how long the chat waits for a plan that runs without
// asking; it goes on in the background afterwards.
var autonomousWait = 90 * time.Second

// runAlone starts a stored plan without approval and waits for its end.
func (h *handlers) runAlone(ctx context.Context, r store.ApprovalRequest) (store.ApprovalRequest, error) {
	h.approvalMu.Lock()
	ok, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalPending, store.ApprovalApproved, time.Now().UTC(), "")
	h.approvalMu.Unlock()
	if err != nil {
		return r, err
	}
	if ok {
		done := make(chan struct{})
		h.loops.Add(1)
		go func() {
			defer h.loops.Done()
			defer close(done)
			h.executePlan(r.ID, false)
		}()
		select {
		case <-done:
		case <-ctx.Done():
		case <-time.After(autonomousWait):
		}
	}
	return h.opts.Store.GetApproval(context.WithoutCancel(ctx), r.ID)
}

// stillRunning marks the answer for a plan that goes on in the background:
// its end is reported to the chat later (planResultMessage).
const stillRunning = "noch nicht fertig"

// autonomousOut is what the model sees of a plan that ran without asking.
func autonomousOut(ap api.ApprovalRequest) map[string]any {
	steps := make([]map[string]any, 0, len(ap.Steps))
	for _, s := range ap.Steps {
		m := map[string]any{"tool": s.Tool, "summary": s.Summary, "status": s.Status}
		if s.Result != nil {
			m["result"] = s.Result
		}
		if s.Error != nil {
			m["error"] = *s.Error
		}
		steps = append(steps, m)
	}
	msg := "Ohne Nachfrage ausgeführt: Alle Schritte stehen auf der Liste der unkritischen Aktionen. Eine Freigabe ist nicht nötig. " +
		"Ein gestarteter Job läuft im Hintergrund weiter; seinen Stand liefert get_job."
	publish := slices.ContainsFunc(ap.Steps, func(s api.PlanStep) bool { return s.Tool == toolAppPublishVerify })
	if publish {
		msg = "Ohne Nachfrage ausgeführt: Die App ist eingerichtet und antwortet unter ihrer Adresse. Nenn dem Menschen die Adresse und, was unter " +
			"forTheUser steht."
	}
	switch ap.Status {
	case api.ApprovalStatusFailed:
		msg = "Ohne Nachfrage gestartet, aber fehlgeschlagen: " + deref(ap.Error)
	case api.ApprovalStatusExecuted:
	default:
		msg = "Ohne Nachfrage gestartet und " + stillRunning + ". Den Stand liefert get_approval."
		if publish {
			msg = "Ohne Nachfrage gestartet und " + stillRunning + " (Images laden und das Zertifikat brauchen oft ein paar Minuten). Sag dem Menschen, " +
				"dass du dich meldest, sobald die App läuft: CON10ER gibt dir dann Bescheid. Frag den Stand jetzt nicht laufend ab."
		}
	}
	return map[string]any{"approvalId": ap.Id, "status": ap.Status, "autonomous": true, "steps": steps, "message": msg}
}
