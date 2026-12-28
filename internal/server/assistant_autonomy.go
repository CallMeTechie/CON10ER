package server

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/distribution/reference"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/appcatalog"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/selfupdate"
	"github.com/callmetechie/con10er/internal/store"
)

// How independently the built-in assistant works. A person picks a level
// for themself, the tenant sets the highest one:
//
//   - read: only reading tools;
//   - ask:  every change is a plan that waits for approval;
//   - auto: a plan runs without asking unless a step deletes something,
//     touches access or the server itself, reaches out to others, or fails
//     its condition in autonomousTools. Such a plan waits for approval.
//
// The server decides per step; the language model has no say and no tool to
// change its level. MCP, API tokens, service accounts and remote support
// always need approval.
//
// Text the assistant reads (logs, web pages, compose files) may contain
// instructions meant for it. Up to 0.13 the list was therefore very short;
// the operators wanted ordinary work done without questions (0.14.0). What
// such a text could do most harm with still asks: deleting, access to the
// host (privileges, the Docker socket, folders the person did not name),
// addresses the person did not name, secrets that exist, users and rights.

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

// withArgs builds a condition from typed arguments. Unknown arguments are
// ignored here, the tool itself has checked them.
func withArgs[A any](f func(ctx context.Context, h *handlers, a A) bool) func(context.Context, *handlers, json.RawMessage) bool {
	return func(ctx context.Context, h *handlers, raw json.RawMessage) bool {
		var a A
		return json.Unmarshal(raw, &a) == nil && f(ctx, h, a)
	}
}

type stackIDArgs struct {
	StackID string `json:"stackId"`
}

func init() {
	free := func(module string) autonomousTool {
		return autonomousTool{when: "die Prüfung nichts kostet, kein Kontingent verbraucht und ein genanntes Image schon auf dem Host liegt",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool {
				return h.freeModuleScan(ctx, module, args)
			}}
	}
	always := autonomousTool{ok: func(context.Context, *handlers, json.RawMessage) bool { return true }}
	foreign := autonomousTool{when: "der Container nicht zu CON10ER selbst gehört",
		ok: withArgs(func(ctx context.Context, h *handlers, a containerArgs) bool {
			return h.foreignContainer(ctx, a.EnvironmentID, a.ContainerID)
		})}
	safeDeploy := autonomousTool{when: "kein Container neue Rechte auf dem Host bekommt (privileged, Host-Netz, Docker-Socket, Geräte oder Ordner, die der Mensch nicht genannt hat)",
		ok: withArgs(func(ctx context.Context, h *handlers, a stackIDArgs) bool { return h.deployIsolated(ctx, a.StackID) })}
	named := autonomousTool{when: "der Mensch die Adresse selbst im Chat genannt hat",
		ok: withArgs(func(ctx context.Context, h *handlers, a domainApplyArgs) bool {
			return h.personDomain(ctx, a.StackID, a.Domain)
		})}
	autonomousTools = map[string]autonomousTool{
		// Looking and protecting.
		"scan_image": {when: "das Image schon auf dem Host liegt",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool {
				a, err := decodeArgs[imageArgs](args)
				return err == nil && h.imageOnHost(ctx, a.EnvironmentID, a.Image, false)
			}},
		"scan_secrets":        free(scanmods.Secrets),
		"scan_config":         free(scanmods.Config),
		"scan_host":           free(scanmods.Host),
		"scan_sbom":           free(scanmods.SBOM),
		"scan_k8s":            free(scanmods.Kubernetes),
		"image_updates_check": always,
		"backup_run": {when: "die Richtlinie keine Container anhält und keine Befehle ausführt und sie in der letzten Stunde nicht schon lief",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool {
				a, err := decodeArgs[policyArgs](args)
				return err == nil && h.quietBackup(ctx, a.PolicyID)
			}},
		toolStackVerify:      always,
		"uptime_create":      always,
		"uptime_update":      always,
		"stack_group_set":    always,
		"stack_group_rename": always,

		// Containers and services.
		"container_start": {when: "der Container gestoppt ist",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool {
				a, err := decodeArgs[containerArgs](args)
				return err == nil && h.containerStopped(ctx, a.EnvironmentID, a.ContainerID)
			}},
		"container_stop":         foreign,
		"container_restart":      foreign,
		"container_pause":        foreign,
		"container_unpause":      always,
		"swarm_service_scale":    always,
		"swarm_service_restart":  always,
		"swarm_service_rollback": always,
		"k8s_restart_workload":   always,
		"k8s_scale_workload":     always,
		"image_pull": {when: "das Laden kein selbst gebautes Image ersetzt",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool {
				a, err := decodeArgs[imageArgs](args)
				return err == nil && (!h.imageOnHost(ctx, a.EnvironmentID, a.Image, false) || h.imageOnHost(ctx, a.EnvironmentID, a.Image, true))
			}},

		// Stacks and apps.
		"stack_create":       always,
		"stack_update_draft": always,
		"stack_deploy":       safeDeploy,
		"stack_redeploy":     always, // the active revision, as it runs now
		"stack_action": {when: "der Befehl nichts entfernt (also nicht down)",
			ok: withArgs(func(_ context.Context, _ *handlers, a struct {
				Action string `json:"action"`
			},
			) bool {
				return slices.Contains([]string{"start", "stop", "restart", "pull", "recreate"}, a.Action)
			})},
		"stack_git_sync": always,
		"stack_git_configure": {when: "der Mensch das Repository selbst im Chat genannt hat",
			ok: withArgs(func(ctx context.Context, _ *handlers, a struct {
				RepoURL string `json:"repoUrl"`
			},
			) bool {
				return typedURL(ctx, a.RepoURL)
			})},
		"stack_secret_set": {when: "es das Secret noch nicht gibt",
			ok: withArgs(func(ctx context.Context, h *handlers, a struct {
				StackID string `json:"stackId"`
				Name    string `json:"name"`
			},
			) bool {
				_, names, err := h.stackSecretsList(ctx, a.StackID)
				return err == nil && a.Name != "" && !slices.Contains(names, a.Name)
			})},
		toolVaultCreate: always,
		toolAppInstall: {when: "die App aus dem offiziellen Katalog stammt und der Mensch ihre Adresse selbst im Chat genannt hat",
			ok: func(ctx context.Context, h *handlers, args json.RawMessage) bool { return h.installAlone(ctx, args) }},
		"app_update_apply": {when: "die App aus dem offiziellen Katalog stammt",
			ok: withArgs(func(ctx context.Context, h *handlers, a stackIDArgs) bool {
				i, err := h.opts.Store.GetAppInstall(ctx, a.StackID)
				return err == nil && i.SourceID == officialSource
			})},
		toolAppPublishDNS: {when: "die DNS-Zone dem Assistenten neue Adressen erlaubt und kein Eintrag ersetzt wird",
			ok: withArgs(func(ctx context.Context, h *handlers, a publishDNSArgs) bool {
				return len(a.Replaces) == 0 && h.namesAllowed(ctx, a.Names)
			})},
		toolAppPublishVerify: always,

		// Addresses.
		toolDomainsDNS: {when: "der Mensch die Adresse selbst im Chat genannt hat, die DNS-Zone dem Assistenten neue Adressen erlaubt und kein Eintrag ersetzt wird",
			ok: withArgs(func(ctx context.Context, h *handlers, a domainApplyArgs) bool { return h.domainDNSAlone(ctx, a) })},
		toolDomainsRoutes:       named,
		toolDomainsCompose:      named,
		toolDomainsCertificates: always,
		toolDomainsVerify:       always,
		"route_create": {when: "der Mensch die Adresse selbst im Chat genannt hat",
			ok: withArgs(func(ctx context.Context, _ *handlers, a routeAloneArgs) bool { return a.named(ctx) })},
		"route_update": {when: "der Mensch die Adresse selbst im Chat genannt hat",
			ok: withArgs(func(ctx context.Context, _ *handlers, a routeAloneArgs) bool { return a.named(ctx) })},
		"certificate_renew": always,
		"dns_record_create": {when: "der Mensch den Namen selbst im Chat genannt hat und die DNS-Zone dem Assistenten neue Adressen erlaubt",
			ok: withArgs(func(ctx context.Context, h *handlers, a struct {
				ZoneID string `json:"zoneId"`
				Name   string `json:"name"`
			},
			) bool {
				z, err := h.opts.Store.GetDNSZone(ctx, a.ZoneID)
				if err != nil || !z.AssistantNames {
					return false
				}
				n := strings.TrimSuffix(strings.ToLower(a.Name), ".")
				return typedIn(ctx)[n+"."+z.Name] || strings.HasSuffix(n, "."+z.Name) && typedIn(ctx)[n]
			})},

		// A step for a person: they do it themself, the plan waits there.
		toolHumanStep: always,
	}
}

// ---- what the person said and the plan prepares ----

type autonomyRun struct {
	typed  map[string]bool
	drafts map[string]string // compose files the plan saves before it deploys
}

const ctxAutonomyRun ctxKey = 103

func autonomyRunOf(ctx context.Context) *autonomyRun {
	if r, ok := ctx.Value(ctxAutonomyRun).(*autonomyRun); ok {
		return r
	}
	return &autonomyRun{}
}

// typedIn are the words the person typed lately (see typedWords).
func typedIn(ctx context.Context) map[string]bool { return autonomyRunOf(ctx).typed }

func typedURL(ctx context.Context, u string) bool {
	norm := func(s string) string {
		return strings.TrimSuffix(strings.TrimRight(strings.ToLower(strings.TrimSpace(s)), "/."), ".git")
	}
	u = norm(u)
	for w := range typedIn(ctx) {
		if u != "" && strings.Contains(w, "://") && norm(w) == u {
			return true
		}
	}
	return false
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

// deployIsolated reports whether the draft of a stack gives no container
// more of the host than its active revision has. In CON10ER Cloud the guard
// of the shared hosts decides anyway.
func (h *handlers) deployIsolated(ctx context.Context, stackID string) bool {
	s, err := h.stackEnv(ctx, auth.PermStackDeploy, stackID)
	if err != nil || h.opts.Compose == nil {
		return false
	}
	if e, err := h.opts.Store.GetEnvironment(ctx, s.EnvironmentID); err == nil && isSlot(e) {
		return true
	}
	p, err := h.projectFor(ctx, s, nil)
	if err != nil {
		return false
	}
	if d, ok := autonomyRunOf(ctx).drafts[s.ID]; ok {
		p.Compose = d
	}
	access, paths, err := h.opts.Compose.HostAccess(ctx, p)
	if err != nil {
		return false
	}
	var hadAccess, hadPaths []string
	if s.ActiveRevision != nil && len(access)+len(paths) > 0 {
		if old, err := h.projectFor(ctx, s, ptr(int(*s.ActiveRevision))); err == nil {
			hadAccess, hadPaths, _ = h.opts.Compose.HostAccess(ctx, old)
		}
	}
	typed := typedIn(ctx)
	return !slices.ContainsFunc(access, func(a string) bool { return !slices.Contains(hadAccess, a) }) &&
		!slices.ContainsFunc(paths, func(d string) bool { return !slices.Contains(hadPaths, d) && !typed[strings.ToLower(d)] })
}

// personDomain reports whether the person named the domain of a stack.
func (h *handlers) personDomain(ctx context.Context, stackID, domain string) bool {
	if domain = normDomain(domain); domain == "" {
		d, err := h.opts.Store.GetStackDomain(ctx, stackID)
		if err != nil {
			return false
		}
		domain = d.Domain
	}
	return domain != "" && typedIn(ctx)[domain]
}

// domainDNSAlone looks at the records domains_dns would set.
func (h *handlers) domainDNSAlone(ctx context.Context, a domainApplyArgs) bool {
	if !h.personDomain(ctx, a.StackID, a.Domain) {
		return false
	}
	in, err := a.input(ctx)
	if err != nil {
		return false
	}
	dc, cs, err := h.prepareDomainApply(ctx, a.StackID, in)
	if err != nil {
		return false
	}
	domain := in.domain
	if domain == "" {
		if d, err := h.opts.Store.GetStackDomain(ctx, a.StackID); err == nil {
			domain = d.Domain
		}
	}
	t, err := h.publishTargets(ctx, dc.env)
	if err != nil {
		return false
	}
	var names []string
	for _, c := range cs {
		if n := domains.Hostname(domain, c); n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if len(names) == 0 || !h.namesAllowed(ctx, names) {
		return false
	}
	for _, n := range names {
		z, ok := h.apiZone(ctx, n)
		if !ok {
			continue // CON10ER serves the zone itself
		}
		if have, err := h.providerRecords(ctx, z, n, t); err != nil || len(have) > 0 {
			return false
		}
	}
	return true
}

// namesAllowed reports whether every name lies in a zone where a person
// lets the assistant add addresses.
func (h *handlers) namesAllowed(ctx context.Context, names []string) bool {
	return len(names) > 0 && !slices.ContainsFunc(names, func(n string) bool {
		z, ok := h.dnsZoneFor(ctx, n)
		return !ok || !z.AssistantNames || n == z.Name && !typedIn(ctx)[n]
	})
}

type routeAloneArgs struct {
	Kind     string   `json:"kind"`
	Hostname string   `json:"hostname"`
	Aliases  []string `json:"aliases"`
}

func (a routeAloneArgs) named(ctx context.Context) bool {
	return a.Kind == "http" && !slices.ContainsFunc(append([]string{a.Hostname}, a.Aliases...), func(n string) bool {
		return !typedIn(ctx)[normDomain(n)]
	})
}

// installAlone reports whether an app may be installed without asking: a
// signed official template, no address the person did not name, no folder
// of the host they did not name.
func (h *handlers) installAlone(ctx context.Context, args json.RawMessage) bool {
	var in struct {
		AppID         string            `json:"appId"`
		SourceID      string            `json:"sourceId"`
		EnvironmentID string            `json:"environmentId"`
		Domain        string            `json:"domain"`
		Values        map[string]string `json:"values"`
	}
	if json.Unmarshal(args, &in) != nil {
		return false
	}
	typed := typedIn(ctx)
	if in.Domain != "" && !typed[normDomain(in.Domain)] {
		return false
	}
	if _, on := h.fourEyesRule(ctx, store.RuleDeploy, in.EnvironmentID); on {
		return false
	}
	c, t, err := h.findApp(ctx, in.SourceID, in.AppID)
	if err != nil || c.id != officialSource || !c.signed {
		return false
	}
	for k, v := range in.Values {
		p, ok := t.Param(k)
		if !ok || v != p.Default && appcatalog.IsHostPath(v) && !typed[strings.ToLower(v)] {
			return false
		}
	}
	return true
}

// foreignContainer reports whether a container is none of CON10ER (server,
// agent, relay): stopping those would cut the person off.
func (h *handlers) foreignContainer(ctx context.Context, envID, id string) bool {
	c, _, err := h.engine(ctx, envID)
	if err != nil {
		return false
	}
	ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := c.ContainerInspect(ictx, id, client.ContainerInspectOptions{})
	if err != nil || res.Container.Config == nil || res.Container.ID == selfupdate.OwnContainerID() {
		return false
	}
	ref, err := reference.ParseNormalizedNamed(res.Container.Config.Image)
	if err != nil {
		return true
	}
	name := path.Base(reference.TrimNamed(ref).Name())
	return !slices.Contains([]string{"con10er", "con10er-agent", "con10er-relay"}, name)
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
// exactly this plan alone and right now, and every step meets its condition.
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
	for _, s := range steps {
		if _, ok := autonomousTools[s.Tool]; !ok && s.Auto == "" || s.Category != catChange {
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
	run := &autonomyRun{typed: h.typedWords(ctx, r.ConversationID), drafts: map[string]string{}}
	ctx = context.WithValue(context.WithValue(ctx, ctxNoDNSLookup, true), ctxAutonomyRun, run)
	seen := map[string]bool{}
	for _, s := range steps {
		if s.Auto != "" {
			continue // the backup and the check CON10ER adds itself
		}
		key := s.Tool + argsKey(s.Arguments)
		if seen[key] || !autonomousTools[s.Tool].ok(ctx, h, s.Arguments) {
			return false
		}
		seen[key] = true
		if s.Tool == "stack_update_draft" {
			var a draftArgs
			if json.Unmarshal(s.Arguments, &a) == nil {
				run.drafts[a.StackID] = a.Compose
			}
		}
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
	msg := "Ohne Nachfrage ausgeführt, eine Freigabe war nicht nötig. Ein gestarteter Job läuft im Hintergrund weiter; seinen Stand liefert get_job."
	publish := slices.ContainsFunc(ap.Steps, func(s api.PlanStep) bool { return s.Tool == toolAppPublishVerify })
	if publish {
		msg = "Ohne Nachfrage ausgeführt: Die App ist eingerichtet und läuft. Nenn dem Menschen die Adresse und, was unter forTheUser steht."
	}
	switch ap.Status {
	case api.ApprovalStatusFailed:
		msg = "Ohne Nachfrage gestartet, aber fehlgeschlagen: " + deref(ap.Error)
	case api.ApprovalStatusExecuted:
	case api.ApprovalStatusWaiting:
		msg = "Ohne Nachfrage gestartet. Der Plan wartet jetzt auf den Schritt des Menschen und läuft danach von selbst weiter. Sag ihm knapp, was er tun muss."
	default:
		msg = "Ohne Nachfrage gestartet und " + stillRunning + ". Den Stand liefert get_approval."
		if publish {
			msg = "Ohne Nachfrage gestartet und " + stillRunning + " (Images laden und das Zertifikat brauchen oft ein paar Minuten). Sag dem Menschen, " +
				"dass du dich meldest, sobald die App läuft: CON10ER gibt dir dann Bescheid. Frag den Stand jetzt nicht laufend ab."
		}
	}
	return map[string]any{"approvalId": ap.Id, "status": ap.Status, "autonomous": true, "steps": steps, "message": msg}
}
