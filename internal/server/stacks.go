package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/scanpolicy"
	"github.com/callmetechie/con10er/internal/store"
)

const (
	composeServiceLabel = "com.docker.compose.service"
	maxStackFile        = 512 << 10
	maxOpLog            = 1 << 20
	opTimeout           = 30 * time.Minute
)

// opRegistry tracks running stack operations (one per stack).
type opRegistry struct {
	mu   sync.Mutex
	live map[string]*liveOp // by stack ID
}

type liveOp struct {
	id  string
	mu  sync.Mutex
	buf []byte

	done chan struct{} // closed when the operation finished
	err  error         // outcome, valid after done
}

// wait blocks until the operation finished or ctx ends.
func (l *liveOp) wait(ctx context.Context) error {
	select {
	case <-l.done:
		return l.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *liveOp) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, b...)
	if len(l.buf) > maxOpLog {
		l.buf = append([]byte("[…]\n"), l.buf[len(l.buf)-maxOpLog:]...)
	}
	return len(b), nil
}

func (l *liveOp) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.buf)
}

// busy reports whether something is going on with a stack.
func (r *opRegistry) busy(stackID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.live[stackID] != nil
}

func (r *opRegistry) start(stackID, opID string) (*liveOp, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live == nil {
		r.live = map[string]*liveOp{}
	}
	if _, busy := r.live[stackID]; busy {
		return nil, false
	}
	l := &liveOp{id: opID, done: make(chan struct{})}
	r.live[stackID] = l
	return l, true
}

func (r *opRegistry) get(stackID string) *liveOp {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.live[stackID]
}

func (r *opRegistry) done(stackID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.live, stackID)
}

var errComposeMissing = errStatus(http.StatusNotImplemented, "compose_unavailable", "docker-compose ist auf dem Server nicht verfügbar")

// loadStack returns a stack and its environment if the caller holds perm there.
func (h *handlers) loadStack(ctx context.Context, perm, id string) (store.Stack, store.Environment, error) {
	s, err := h.opts.Store.GetStack(ctx, id)
	if err != nil {
		if isStoreNotFound(err) {
			return s, store.Environment{}, errStatus(http.StatusNotFound, "not_found", "Stack nicht gefunden")
		}
		return s, store.Environment{}, err
	}
	if _, err := requireEnv(ctx, perm, s.EnvironmentID); err != nil {
		return s, store.Environment{}, err
	}
	e, err := h.opts.Store.GetEnvironment(ctx, s.EnvironmentID)
	return s, e, err
}

// dockerHostFor returns a DOCKER_HOST value for compose.
func (h *handlers) dockerHostFor(e store.Environment) (string, error) {
	switch e.Kind {
	case store.EnvironmentLocal, store.EnvironmentSocket:
		return e.DockerHost, nil
	case store.EnvironmentTCP:
		// Compose gets a private socket that forwards through the TLS dialer, so
		// the client key never touches the disk.
		h, err := h.opts.Docker.SocketFor(e.ID, h.opts.SocketDir)
		if err != nil {
			return "", errStatus(http.StatusServiceUnavailable, "environment_unavailable", "Umgebung ist nicht verbunden")
		}
		return h, nil
	case store.EnvironmentAgent:
		if h.opts.Hub == nil || !h.opts.Hub.Online(e.ID) {
			return "", errStatus(http.StatusServiceUnavailable, "environment_unavailable", "Agent nicht verbunden")
		}
		return h.opts.Hub.DockerHostFor(e.ID, h.opts.SocketDir)
	case store.EnvironmentCloud:
		if err := h.slotReady(e.ID); err != nil {
			return "", err
		}
		return h.opts.Docker.SocketFor(e.ID, h.opts.SocketDir)
	}
	return "", errStatus(http.StatusConflict, "conflict", "Unbekannte Umgebungsart")
}

func (h *handlers) stackSecrets(ctx context.Context, stackID string) (map[string]string, []store.StackSecret, error) {
	list, err := h.opts.Store.ListStackSecrets(ctx, stackID)
	if err != nil {
		return nil, nil, err
	}
	out := make(map[string]string, len(list))
	entries := map[string]store.VaultEntry{}
	for _, s := range list {
		v, err := h.resolveStackSecret(ctx, stackID, s, entries)
		if err != nil {
			return nil, nil, err
		}
		out[s.Name] = v
	}
	return out, list, nil
}

// projectContainers lists all containers of compose projects on a host.
func (h *handlers) projectContainers(ctx context.Context, envID, project string) ([]container.Summary, error) {
	c, err := h.opts.Docker.Get(envID)
	if err != nil {
		return nil, err
	}
	f := client.Filters{}
	if project != "" {
		f = f.Add("label", docker.ComposeProjectLabel+"="+project)
	} else {
		f = f.Add("label", docker.ComposeProjectLabel)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f})
	if err != nil {
		return nil, err
	}
	return res.Items, nil
}

func countStates(cs []container.Summary) api.ContainerCounts {
	var n api.ContainerCounts
	for _, c := range cs {
		n.Total++
		switch c.State {
		case container.StateRunning:
			n.Running++
		case container.StatePaused:
			n.Paused++
		default:
			n.Stopped++
		}
	}
	return n
}

// stackCounts counts the containers of a stack by state, without those that
// did their only job and ended (finishedJobs).
func stackCounts(cs []container.Summary) api.ContainerCounts {
	done := finishedJobs(cs)
	return countStates(slices.DeleteFunc(slices.Clone(cs), func(c container.Summary) bool { return done[c.ID] }))
}

// finishedJobs are the containers that ended with code 0 while another service
// of their project waits for exactly that (`service_completed_successfully`,
// e.g. a container that prepares a volume): they are done, not stopped.
func finishedJobs(cs []container.Summary) map[string]bool {
	jobs := map[string]bool{}
	for _, c := range cs {
		for d := range strings.SplitSeq(c.Labels[composeDependsLabel], ",") {
			if svc, cond, _ := strings.Cut(d, ":"); strings.HasPrefix(cond, "service_completed_successfully") {
				jobs[c.Labels[docker.ComposeProjectLabel]+"/"+svc] = true
			}
		}
	}
	done := map[string]bool{}
	for _, c := range cs {
		if c.State == container.StateExited && strings.HasPrefix(c.Status, "Exited (0)") &&
			jobs[c.Labels[docker.ComposeProjectLabel]+"/"+c.Labels[composeServiceLabel]] {
			done[c.ID] = true
		}
	}
	return done
}

func stackStatus(managed, deployed bool, n api.ContainerCounts) api.StackStatus {
	switch {
	case !managed:
		return api.StackStatusUnmanaged
	case n.Total == 0 && !deployed:
		return api.StackStatusDraft
	case n.Total > 0 && n.Running == n.Total:
		return api.StackStatusRunning
	case n.Running > 0:
		return api.StackStatusPartial
	}
	return api.StackStatusStopped
}

func toAPIOperation(o store.StackOperation) api.StackOperation {
	out := api.StackOperation{Id: o.ID, Kind: api.StackOperationKind(o.Kind), Status: api.StackOperationStatus(o.Status),
		StartedAt: o.StartedAt, FinishedAt: o.FinishedAt, StartedBy: o.StartedBy}
	if o.Revision != nil {
		out.Revision = ptr(int(*o.Revision))
	}
	if o.Log != "" {
		out.Log = ptr(o.Log)
	}
	return out
}

func (h *handlers) summary(ctx context.Context, s store.Stack, cs []container.Summary) api.StackSummary {
	n := stackCounts(cs)
	out := api.StackSummary{Id: ptr(s.ID), Name: s.Name, EnvironmentId: s.EnvironmentID, Managed: true,
		Status: stackStatus(true, s.ActiveRevision != nil, n), Services: n, DeployedAt: s.DeployedAt, UpdatedAt: ptr(s.DraftUpdatedAt)}
	if s.ActiveRevision != nil {
		out.ActiveRevision = ptr(int(*s.ActiveRevision))
	}
	if ops, err := h.opts.Store.ListStackOperations(ctx, s.ID, 1); err == nil && len(ops) > 0 {
		out.LastOperation = ptr(toAPIOperation(ops[0]))
	}
	return out
}

// selfProject reports whether a Compose project is CON10ER itself: one of its
// containers carries the CON10ER role label (server or agent, as install.sh
// and the deploy files set it) or is the container this server runs in.
func selfProject(cs []container.Summary) bool {
	host, _ := os.Hostname()
	for _, c := range cs {
		if c.Labels[docker.ProtectedLabel] != "" || len(host) >= 12 && strings.HasPrefix(c.ID, host) {
			return true
		}
	}
	return false
}

func (h *handlers) ListStacks(ctx context.Context, req api.ListStacksRequestObject) (api.ListStacksResponseObject, error) {
	if req.EnvId == cloudTarget && h.opts.Cloud.Enabled {
		return h.listCloudStacks(ctx)
	}
	if _, err := requireEnv(ctx, auth.PermStackRead, req.EnvId); err != nil {
		return nil, err
	}
	e, err := h.opts.Store.GetEnvironment(ctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	backups, holds, setups := h.lastCloudBackups(ctx, e), h.stackHolds(ctx, e.ID), h.setupApps(ctx)
	stacks, err := h.opts.Store.ListStacks(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	byProject := map[string][]container.Summary{}
	if cs, err := h.projectContainers(ctx, req.EnvId, ""); err == nil {
		for _, c := range cs {
			p := c.Labels[docker.ComposeProjectLabel]
			byProject[p] = append(byProject[p], c)
		}
	}
	out := api.ListStacks200JSONResponse{}
	doms := map[string]string{}
	if list, err := h.opts.Store.ListStackDomains(ctx); err == nil {
		for _, d := range list {
			doms[d.StackID] = d.Domain
		}
	}
	envRoutes, _ := h.opts.Store.ListProxyRoutes(ctx, req.EnvId)
	groups := h.stackGroupRefs(ctx, req.EnvId)
	for _, s := range stacks {
		sum := h.summary(ctx, s, byProject[s.Name])
		setSummaryDomain(&sum, doms[s.ID], projectRoutes(envRoutes, s.Name))
		sum.Group = groups[s.Name]
		if t, ok := backups[s.ID]; ok {
			sum.LastBackupAt = ptr(t.UTC())
		}
		if why, ok := holds[s.Name]; ok {
			sum.Hold = &why
		}
		sum.Hold = h.upkeepHold(s.ID, sum.Hold)
		if sum.Domain != nil {
			sum.SetupApp = nonEmpty(setups[s.ID])
		}
		out = append(out, sum)
		delete(byProject, s.Name)
	}
	for p, cs := range byProject {
		n := stackCounts(cs)
		sum := api.StackSummary{Name: p, EnvironmentId: req.EnvId, Managed: false, Status: api.StackStatusUnmanaged, Services: n}
		if selfProject(cs) {
			sum.Self = ptr(true)
		}
		setSummaryDomain(&sum, "", projectRoutes(envRoutes, p))
		sum.DomainAdoptable = nil
		sum.Group = groups[p]
		out = append(out, sum)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (h *handlers) stackDetail(ctx context.Context, s store.Stack) (api.StackDetail, error) {
	cs, _ := h.projectContainers(ctx, s.EnvironmentID, s.Name)
	sum := h.summary(ctx, s, cs)
	_, secrets, err := h.stackSecretsList(ctx, s.ID)
	if err != nil {
		return api.StackDetail{}, err
	}
	services := map[string][]api.ContainerSummary{}
	for _, c := range cs {
		svc := c.Labels[composeServiceLabel]
		services[svc] = append(services[svc], toSummary(c))
	}
	names := make([]string, 0, len(services))
	for n := range services {
		names = append(names, n)
	}
	sort.Strings(names)
	det := api.StackDetail{
		Id: sum.Id, Name: sum.Name, EnvironmentId: sum.EnvironmentId, Managed: true, Status: sum.Status, Services: sum.Services,
		ActiveRevision: sum.ActiveRevision, DeployedAt: sum.DeployedAt, UpdatedAt: sum.UpdatedAt, LastOperation: sum.LastOperation,
		Draft: api.StackDraft{Compose: s.DraftCompose, Env: s.DraftEnv, Version: int(s.DraftVersion), UpdatedAt: s.DraftUpdatedAt,
			UpdatedBy: nonEmpty(s.DraftUpdatedBy)},
		ServicesDetail: make([]api.StackService, 0, len(names)), SecretNames: secrets,
		Busy: ptr(h.ops.get(s.ID) != nil),
	}
	if _, err := h.opts.Store.GetStackGit(ctx, s.ID); err == nil {
		det.GitConnected = true
	} else if !isStoreNotFound(err) {
		return api.StackDetail{}, err
	}
	if s.ActiveRevision != nil {
		if r, err := h.opts.Store.GetStackRevision(ctx, s.ID, *s.ActiveRevision); err == nil {
			det.Draft.DiffersFromActive = ptr(r.Compose != s.DraftCompose || r.Env != s.DraftEnv)
		}
	} else {
		det.Draft.DiffersFromActive = ptr(true)
	}
	for _, n := range names {
		det.ServicesDetail = append(det.ServicesDetail, api.StackService{Name: n, Containers: services[n]})
	}
	saved := ""
	if sd, err := h.opts.Store.GetStackDomain(ctx, s.ID); err == nil {
		saved = sd.Domain
	}
	if rs, err := h.opts.Store.ListProxyRoutes(ctx, s.EnvironmentID); err == nil {
		var sum api.StackSummary
		setSummaryDomain(&sum, saved, projectRoutes(rs, s.Name))
		det.Domain, det.DomainMore, det.DomainAdoptable = sum.Domain, sum.DomainMore, sum.DomainAdoptable
	} else if saved != "" {
		det.Domain = ptr(saved)
	}
	det.Group = h.stackGroupRefs(ctx, s.EnvironmentID)[s.Name]
	if h.opts.Cloud.Enabled {
		if why, ok := h.stackHolds(ctx, s.EnvironmentID)[s.Name]; ok {
			det.Hold = &why
		}
		det.Hold = h.upkeepHold(s.ID, det.Hold)
		if e, err := h.opts.Store.GetEnvironment(store.Unscoped(ctx), s.EnvironmentID); err == nil {
			if t, ok := h.lastCloudBackups(ctx, e)[s.ID]; ok {
				det.LastBackupAt = ptr(t.UTC())
			}
		}
	}
	return det, nil
}

func (h *handlers) stackSecretsList(ctx context.Context, stackID string) ([]store.StackSecret, []string, error) {
	list, err := h.opts.Store.ListStackSecrets(ctx, stackID)
	if err != nil {
		return nil, nil, err
	}
	names := make([]string, 0, len(list))
	for _, s := range list {
		names = append(names, s.Name)
	}
	return list, names, nil
}

func checkStackContent(compose, env string) error {
	if strings.TrimSpace(compose) == "" {
		return badRequest("Die Compose-Datei ist leer")
	}
	if len(compose) > maxStackFile || len(env) > maxStackFile {
		return badRequest("Datei ist zu groß (max. 512 KiB)")
	}
	return nil
}

func (h *handlers) CreateStack(ctx context.Context, req api.CreateStackRequestObject) (api.CreateStackResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	e, err := h.targetEnv(ctx, auth.PermStackWrite, req.EnvId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if !compose.ValidName(b.Name) {
		return nil, badRequest("Name: Kleinbuchstaben, Ziffern, - und _ (max. 63 Zeichen, beginnt mit Buchstabe oder Ziffer)")
	}
	env := deref(b.Env)
	if err := checkStackContent(b.Compose, env); err != nil {
		return nil, err
	}
	domain, err := validStackDomain(deref(b.Domain))
	if err != nil {
		return nil, err
	}
	if domain != "" {
		// Everything that could go wrong with the domain before a place is taken.
		if !isSlot(e) {
			return nil, badRequest("domain gibt es nur für Stacks in der CON10ER Cloud")
		}
		if err := h.askRouteOwner(ctx, e.TenantID, domain); err != nil {
			return nil, err
		}
	}
	if err := h.checkStackQuota(ctx, e.ID); err != nil {
		return nil, err
	}
	if err := h.checkStackPlan(ctx, e.TenantID, 1); err != nil {
		return nil, err
	}
	if deref(b.Adopt) {
		if isSlot(e) {
			return nil, errNotInCloud("Das Übernehmen laufender Projekte")
		}
		if cs, err := h.projectContainers(ctx, e.ID, b.Name); err == nil && selfProject(cs) {
			return nil, errStatus(http.StatusConflict, "self_project",
				"Das ist CON10ER selbst – Updates über Einstellungen › Server › Updates oder install.sh, nicht als Stack übernehmen")
		}
	} else {
		if cs, err := h.projectContainers(ctx, e.ID, b.Name); err == nil && len(cs) > 0 {
			if isSlot(e) {
				return nil, errStackExists(e)
			}
			return nil, errStatus(http.StatusConflict, "project_exists",
				"Auf dem Host läuft bereits ein Compose-Projekt mit diesem Namen – zum Übernehmen „adopt“ verwenden")
		}
	}
	now := time.Now()
	s := store.Stack{ID: uuid.NewString(), Name: b.Name, CreatedAt: now, CreatedBy: p.User.Username,
		DraftCompose: b.Compose, DraftEnv: env}
	if e, err = h.createStack(ctx, &s, e); err != nil {
		return nil, err
	}
	if b.Domain != nil && isSlot(e) {
		if domain == "" {
			err = h.opts.Store.SetCloudNoAddress(ctx, s.ID)
		} else {
			_, _, err = h.applyDomainNow(ctx, s.ID, domainInput{domain: domain, clientIP: clientAddr(ctx)})
		}
		if err != nil {
			h.dropStack(ctx, s)
			return nil, err
		}
	}
	h.audit(ctx, auditEntry{Action: "stack.create", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: e.ID,
		Outcome: "success", Details: map[string]any{"adopt": deref(b.Adopt)}})
	s, _ = h.opts.Store.GetStack(ctx, s.ID)
	det, err := h.stackDetail(ctx, s)
	if err != nil {
		return nil, err
	}
	return api.CreateStack201JSONResponse(det), nil
}

func (h *handlers) GetStack(ctx context.Context, req api.GetStackRequestObject) (api.GetStackResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackRead, req.StackId)
	if err != nil {
		return nil, err
	}
	det, err := h.stackDetail(ctx, s)
	if err != nil {
		return nil, err
	}
	return api.GetStack200JSONResponse(det), nil
}

func (h *handlers) SaveStackDraft(ctx context.Context, req api.SaveStackDraftRequestObject) (api.SaveStackDraftResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackWrite, req.StackId)
	if err != nil {
		return nil, err
	}
	env := deref(req.Body.Env)
	if err := checkStackContent(req.Body.Compose, env); err != nil {
		return nil, err
	}
	now := time.Now()
	v, err := h.opts.Store.SaveStackDraft(ctx, s.ID, req.Body.Compose, env, int64(req.Body.Version), p.User.Username, now)
	if errors.Is(err, store.ErrVersionConflict) {
		cur, _ := h.opts.Store.GetStack(ctx, s.ID)
		return nil, errStatus(http.StatusConflict, "draft_conflict",
			fmt.Sprintf("Der Entwurf wurde inzwischen von %s geändert (Version %d)", cur.DraftUpdatedBy, cur.DraftVersion))
	}
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "stack.draft.save", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: "success", Details: map[string]any{"version": v}})
	out := api.StackDraft{Compose: req.Body.Compose, Env: env, Version: int(v), UpdatedAt: now, UpdatedBy: ptr(p.User.Username)}
	if s.ActiveRevision != nil {
		if r, err := h.opts.Store.GetStackRevision(ctx, s.ID, *s.ActiveRevision); err == nil {
			out.DiffersFromActive = ptr(r.Compose != out.Compose || r.Env != out.Env)
		}
	}
	return api.SaveStackDraft200JSONResponse(out), nil
}

// toAPIVariables converts the variable analysis (names and status only).
func toAPIVariables(vars []compose.Variable) []api.StackVariable {
	out := make([]api.StackVariable, 0, len(vars))
	for _, v := range vars {
		out = append(out, api.StackVariable{Name: v.Name, Status: api.StackVariableStatus(v.Status), Required: v.Required,
			HasDefault: v.HasDefault, Suggest: api.StackVariableSuggest(v.Suggest), Line: v.Line})
	}
	return out
}

func toAPIValidation(v compose.Validation, vars []compose.Variable) api.ValidationResult {
	out := api.ValidationResult{Valid: v.Valid, Issues: make([]api.ValidationIssue, 0, len(v.Issues)), Services: v.Services}
	if out.Services == nil {
		out.Services = []string{}
	}
	for _, is := range v.Issues {
		ai := api.ValidationIssue{Severity: api.ValidationIssueSeverity(is.Severity), Message: is.Message, Service: nonEmpty(is.Service)}
		if is.Line > 0 {
			ai.Line = ptr(is.Line)
		}
		out.Issues = append(out.Issues, ai)
	}
	// "compose config" stops at the first required variable without value and
	// reports unset variables only as warnings: the analysis adds all of them.
	missing := append([]string(nil), v.MissingVariables...)
	for _, va := range vars {
		if va.Status == compose.VarMissing && !slices.Contains(missing, va.Name) {
			missing = append(missing, va.Name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		out.MissingVariables = &missing
	}
	apiVars := toAPIVariables(vars)
	out.Variables = &apiVars
	return out
}

func (h *handlers) ValidateStack(ctx context.Context, req api.ValidateStackRequestObject) (api.ValidateStackResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	if h.opts.Compose == nil {
		return nil, errComposeMissing
	}
	s, _, err := h.loadStack(ctx, auth.PermStackRead, req.StackId)
	if err != nil {
		return nil, err
	}
	env := deref(req.Body.Env)
	if err := checkStackContent(req.Body.Compose, env); err != nil {
		return nil, err
	}
	sec, _, err := h.stackSecrets(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	v, err := h.opts.Compose.Validate(ctx, h.project(ctx, s.EnvironmentID, compose.Project{Name: s.Name, Compose: req.Body.Compose, Env: env, Secrets: sec}))
	if err != nil {
		return nil, err
	}
	vars := compose.Variables(req.Body.Compose, env, slices.Sorted(maps.Keys(sec)))
	return api.ValidateStack200JSONResponse(toAPIValidation(v, vars)), nil
}

func (h *handlers) GetStackVariables(ctx context.Context, req api.GetStackVariablesRequestObject) (api.GetStackVariablesResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackRead, req.StackId)
	if err != nil {
		return nil, err
	}
	_, names, err := h.stackSecretsList(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	return api.GetStackVariables200JSONResponse(toAPIVariables(compose.Variables(s.DraftCompose, s.DraftEnv, names))), nil
}

func (h *handlers) PlanStack(ctx context.Context, req api.PlanStackRequestObject) (api.PlanStackResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	if h.opts.Compose == nil {
		return nil, errComposeMissing
	}
	s, e, err := h.loadStack(ctx, auth.PermStackDeploy, req.StackId)
	if err != nil {
		return nil, err
	}
	if err := h.checkSlotStorage(ctx, e); err != nil { // a preview pulls images
		return nil, err
	}
	host, err := h.dockerHostFor(e)
	if err != nil {
		return nil, err
	}
	sec, _, err := h.stackSecrets(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	if req.Body != nil {
		env := deref(req.Body.Env)
		if err := checkStackContent(req.Body.Compose, env); err != nil {
			return nil, err
		}
		s.DraftCompose, s.DraftEnv = req.Body.Compose, env
	}
	out := api.StackPlan{DraftCompose: s.DraftCompose, DraftEnv: ptr(s.DraftEnv)}
	if s.ActiveRevision != nil {
		if r, err := h.opts.Store.GetStackRevision(ctx, s.ID, *s.ActiveRevision); err == nil {
			out.ActiveCompose, out.ActiveEnv = r.Compose, ptr(r.Env)
		}
	}
	buf := &liveOp{}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	// The pull and the dry run need the same registry logins as the deploy;
	// without them private images fail with "unauthorized" although the
	// deploy itself would work.
	proj := h.withRegistryLogins(ctx, s.EnvironmentID,
		h.project(ctx, s.EnvironmentID, compose.Project{Name: s.Name, Compose: s.DraftCompose, Env: s.DraftEnv, Secrets: sec}))
	// "up --dry-run" only pretends to pull: it reports a new image tag as
	// pulled and then fails with "No such image" when it recreates the
	// container. So the images are really pulled first; a tag that does not
	// exist fails here with the registry's own message.
	err = h.opts.Compose.Run(pctx, host, proj, buf, "pull", "--ignore-buildable")
	if err == nil {
		err = h.opts.Compose.Run(pctx, host, proj, buf, "up", "-d", "--dry-run", "--remove-orphans")
	}
	out.Valid = err == nil
	out.Output = buf.String()
	if err != nil && out.Output == "" {
		out.Output = err.Error()
	}
	if services := h.planServices(ctx, s, sec, out); services != nil {
		out.Services = &services
	}
	// Port check: the containers of this stack hold its ports already.
	if bs := h.composeBindings(ctx, h.project(ctx, s.EnvironmentID, compose.Project{Name: s.Name, Compose: s.DraftCompose, Env: s.DraftEnv, Secrets: sec})); len(bs) > 0 && !isSlot(e) {
		pc := h.checkPorts(ctx, e, bs, s.Name, true)
		out.Ports = &pc
	}
	return api.PlanStack200JSONResponse(out), nil
}

// planServices explains the dry run per service. It returns nil if the draft
// cannot be read (the dry run output then shows why).
func (h *handlers) planServices(ctx context.Context, s store.Stack, sec map[string]string, plan api.StackPlan) []api.StackPlanService {
	draft, err := h.opts.Compose.Services(ctx, h.project(ctx, s.EnvironmentID, compose.Project{Name: s.Name, Compose: s.DraftCompose, Env: s.DraftEnv, Secrets: sec}))
	if err != nil {
		return nil
	}
	var active map[string]json.RawMessage
	if plan.ActiveCompose != "" {
		active, _ = h.opts.Compose.Services(ctx, h.project(ctx, s.EnvironmentID, compose.Project{Name: s.Name, Compose: plan.ActiveCompose, Env: deref(plan.ActiveEnv), Secrets: sec}))
	}
	known := map[string]string{}
	if cs, err := h.projectContainers(ctx, s.EnvironmentID, s.Name); err == nil {
		for _, c := range cs {
			known[docker.ContainerName(c.Names)] = c.Labels[composeServiceLabel]
		}
	}
	plans := compose.PlanServices(s.Name, plan.Output, known, active, draft)
	out := make([]api.StackPlanService, 0, len(plans))
	for _, p := range plans {
		ps := api.StackPlanService{Name: p.Name, Action: api.StackPlanServiceAction(p.Action), Changes: p.Changes,
			ImageFrom: nonEmpty(p.ImageFrom), ImageTo: nonEmpty(p.ImageTo)}
		if len(p.DependsOn) > 0 {
			ps.DependsOn = &p.DependsOn
		}
		out = append(out, ps)
	}
	return out
}

// startOperation runs fn in the background and records the result. The
// returned liveOp can be waited for.
func (h *handlers) startOperation(ctx context.Context, s store.Stack, kind string, rev *int64,
	fn func(ctx context.Context, log *liveOp) (*int64, error),
) (api.StackOperation, *liveOp, error) {
	op := store.StackOperation{ID: uuid.NewString(), StackID: s.ID, Kind: kind, Status: "running", Revision: rev,
		StartedAt: time.Now(), StartedBy: actorName(ctx)}
	live, ok := h.ops.start(s.ID, op.ID)
	if !ok {
		return api.StackOperation{}, nil, h.errStackBusy(s.ID, "Für diesen Stack läuft bereits ein Vorgang")
	}
	// It may have been deleted since the caller read it.
	_, err := h.opts.Store.GetStack(ctx, s.ID)
	if isStoreNotFound(err) {
		err = errStatus(http.StatusNotFound, "not_found", "Stack nicht gefunden")
	}
	if err == nil {
		err = h.opts.Store.CreateStackOperation(ctx, op)
	}
	if err != nil {
		h.ops.done(s.ID)
		return api.StackOperation{}, nil, err
	}
	auditCtx := context.WithoutCancel(ctx)
	go func() { //nolint:gosec // G118: the operation must outlive the request that started it
		var err error
		defer func() {
			live.err = err
			h.ops.done(s.ID)
			close(live.done)
		}()
		bctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		var newRev *int64
		newRev, err = fn(bctx, live)
		status, outcome := "succeeded", "success"
		if err != nil {
			status, outcome = "failed", "failure"
			_, _ = fmt.Fprintf(live, "\nFehler: %v\n", err)
		}
		if newRev == nil {
			newRev = rev
		}
		fctx, fcancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer fcancel()
		if err := h.opts.Store.FinishStackOperation(fctx, op.ID, status, live.String(), newRev, time.Now()); err != nil {
			h.log.Error("finish stack operation", "err", err)
		}
		details := map[string]any{"operation": op.ID}
		if newRev != nil {
			details["revision"] = *newRev
		}
		h.audit(auditCtx, auditEntry{Action: "stack." + kind, ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
			EnvironmentID: s.EnvironmentID, Outcome: outcome, Details: details})
		if kind == "deploy" || kind == "rollback" {
			h.afterDeploy(auditCtx, s, err, live.String())
		}
	}()
	return toAPIOperation(op), live, nil
}

func (h *handlers) DeployStack(ctx context.Context, req api.DeployStackRequestObject) (api.DeployStackResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	if h.opts.Compose == nil {
		return nil, errComposeMissing
	}
	s, e, err := h.loadStack(ctx, auth.PermStackDeploy, req.StackId)
	if err != nil {
		return nil, err
	}
	if _, on := h.fourEyesRule(ctx, store.RuleDeploy, e.ID); on && !approvedByFourEyes(ctx) {
		args := fourEyesDeployArgs{StackID: s.ID, Pull: deref(req.Body.Pull), Comment: strings.TrimSpace(deref(req.Body.Comment))}
		title := "Deploy " + s.Name
		if req.Body.Revision != nil {
			args.Revision = *req.Body.Revision
			title = fmt.Sprintf("Deploy %s Revision %d", s.Name, *req.Body.Revision)
		}
		return nil, h.fileFourEyes(ctx, title+" auf "+e.Name, toolFourEyesDeploy, args)
	}
	d := deployment{kind: "deploy", compose: s.DraftCompose, env: s.DraftEnv, comment: strings.TrimSpace(deref(req.Body.Comment)),
		pull: deref(req.Body.Pull), override: strings.TrimSpace(deref(req.Body.OverrideReason))}
	if req.Body.Revision != nil {
		r, err := h.opts.Store.GetStackRevision(ctx, s.ID, int64(*req.Body.Revision))
		if err != nil {
			return nil, errStatus(http.StatusNotFound, "not_found", "Revision nicht gefunden")
		}
		d.kind, d.compose, d.env, d.fromRev = "rollback", r.Compose, r.Env, &r.Revision
		if d.comment == "" {
			d.comment = fmt.Sprintf("Rollback auf Revision %d", r.Revision)
		}
	}
	op, _, err := h.deploy(ctx, s, e, d)
	if err != nil {
		return nil, err
	}
	return api.DeployStack202JSONResponse(op), nil
}

// deployment describes what deploy runs.
type deployment struct {
	kind         string // deploy or rollback
	compose, env string
	comment      string
	pull         bool
	fromRev      *int64 // rollback: the draft is reset to this content
	// override is the reason for deploying despite a blocking scan policy.
	override string
	// before runs inside the operation before anything else (e.g. a backup);
	// after runs when the deploy succeeded.
	before func(ctx context.Context, log io.Writer) error
	after  func(ctx context.Context)
}

// deploy validates the content and starts "docker compose up" as a stack
// operation. The author is the principal or actor of ctx.
func (h *handlers) deploy(ctx context.Context, s store.Stack, e store.Environment, d deployment) (api.StackOperation, *liveOp, error) {
	if h.opts.Compose == nil {
		return api.StackOperation{}, nil, errComposeMissing
	}
	if err := h.checkSlotStorage(ctx, e); err != nil {
		return api.StackOperation{}, nil, err
	}
	host, err := h.dockerHostFor(e)
	if err != nil {
		return api.StackOperation{}, nil, err
	}
	sec, secList, err := h.stackSecrets(ctx, s.ID)
	if err != nil {
		return api.StackOperation{}, nil, err
	}
	v, err := h.opts.Compose.Validate(ctx, h.project(ctx, s.EnvironmentID, compose.Project{Name: s.Name, Compose: d.compose, Env: d.env, Secrets: sec}))
	if err != nil {
		return api.StackOperation{}, nil, err
	}
	if !v.Valid {
		return api.StackOperation{}, nil, invalidCompose(e, v)
	}
	// Ports become internal in CON10ER Cloud: say so where people look.
	var portNotes []string
	if isSlot(e) {
		for _, is := range v.Issues {
			if is.Severity == "warning" && !slices.Contains(portNotes, is.Text()) {
				portNotes = append(portNotes, is.Text())
			}
		}
	}
	proj := h.project(ctx, s.EnvironmentID, compose.Project{Name: s.Name, Compose: d.compose, Env: d.env, Secrets: sec})
	images, err := h.stackImages(ctx, proj)
	if err != nil {
		return api.StackOperation{}, nil, err
	}
	proj.DockerConfig = h.dockerConfigFor(ctx, e.ID, refsOf(images))
	ev, err := h.evaluateStack(ctx, s, images, time.Now())
	if err != nil {
		return api.StackOperation{}, nil, err
	}
	// Configuration check and secret scan of the content (scanner modules).
	mc := h.deployModuleChecks(ctx, s, e, ev.policy, d.compose, d.env)
	if err := h.enforceModules(ctx, s, ev.policy, mc, d.override); err != nil {
		return api.StackOperation{}, nil, err
	}
	// Results that are recent enough decide right away; otherwise the
	// operation scans first and decides then.
	rescan := ev.needsScan()
	if !rescan {
		if err := h.enforcePolicy(ctx, s, ev, d.override); err != nil {
			return api.StackOperation{}, nil, err
		}
	}
	by := actorName(ctx)
	pctx := context.WithoutCancel(ctx)
	h.logStackVaultUse(ctx, s, secList, "Beim Deploy eingesetzt")
	return h.startOperation(ctx, s, d.kind, nil, func(bctx context.Context, log *liveOp) (*int64, error) {
		if d.before != nil {
			if err := d.before(bctx, log); err != nil {
				return nil, err
			}
		}
		if isSlot(e) && s.ActiveRevision == nil {
			// Not earlier: only now nobody deletes the stack meanwhile.
			ds := s
			ds.DraftCompose, ds.DraftEnv = d.compose, d.env
			if addr, err := h.autoAddress(pctx, ds, e); err != nil {
				h.log.WarnContext(pctx, "automatic address", "stack", s.ID, "error", err)
				portNotes = append(portNotes, "Die automatische Adresse ließ sich nicht einrichten. Unter Domains kannst du sie selbst anlegen.")
			} else if addr != "" {
				portNotes = append(portNotes, "Adresse: https://"+addr)
			}
		}
		for _, l := range portNotes {
			_, _ = fmt.Fprintln(log, l)
		}
		for _, l := range mc.lines {
			_, _ = fmt.Fprintln(log, l)
		}
		if rescan {
			ev = h.rescanBeforeDeploy(bctx, log, s, images, ev, "", by)
			if err := h.enforcePolicy(pctx, s, ev, d.override); err != nil {
				return nil, errors.New(errMessage(err))
			}
		}
		switch ev.result.Decision {
		case scanpolicy.Block:
			_, _ = fmt.Fprintf(log, "Scan-Richtlinie (%s) blockiert, mit Begründung übergangen: %s\n", policyName(ev.policy, s.Name), d.override)
		case scanpolicy.Warn:
			_, _ = fmt.Fprintf(log, "Warnung der Scan-Richtlinie (%s): %d Befunde, siehe Schwachstellen\n", policyName(ev.policy, s.Name),
				len(ev.result.Items))
		}
		if d.pull {
			_, _ = fmt.Fprintln(log, "$ docker compose pull")
			if err := h.opts.Compose.Run(bctx, host, proj, log, "pull"); err != nil {
				return nil, err
			}
		}
		_, _ = fmt.Fprintln(log, "$ docker compose up -d --remove-orphans")
		if err := h.opts.Compose.Run(bctx, host, proj, log, "up", "-d", "--remove-orphans"); err != nil {
			return nil, err
		}
		rev, err := h.opts.Store.AddStackRevision(bctx, store.StackRevision{StackID: s.ID, Compose: d.compose, Env: d.env,
			Comment: d.comment, CreatedAt: time.Now(), CreatedBy: by})
		if err != nil {
			return nil, err
		}
		if d.fromRev != nil {
			// The editor should show what is running now.
			cur, err := h.opts.Store.GetStack(bctx, s.ID)
			if err == nil {
				_, _ = h.opts.Store.SaveStackDraft(bctx, s.ID, d.compose, d.env, cur.DraftVersion, by, time.Now())
			}
		}
		if isSlot(e) && s.ActiveRevision == nil {
			// Now the images are there and tell their ports.
			ds := s
			ds.DraftCompose, ds.DraftEnv = d.compose, d.env
			if addr, err := h.autoAddress(pctx, ds, e); err != nil {
				h.log.WarnContext(pctx, "automatic address", "stack", s.ID, "error", err)
			} else if addr != "" {
				_, _ = fmt.Fprintln(log, "Adresse: https://"+addr)
			}
		}
		_, _ = fmt.Fprintf(log, "\nRevision %d ist aktiv.\n", rev)
		if d.after != nil {
			d.after(bctx)
		}
		return &rev, nil
	})
}

// activeProject returns the content compose commands should use.
func (h *handlers) activeProject(ctx context.Context, s store.Stack) (compose.Project, error) {
	sec, _, err := h.stackSecrets(ctx, s.ID)
	if err != nil {
		return compose.Project{}, err
	}
	p := h.project(ctx, s.EnvironmentID, compose.Project{Name: s.Name, Compose: s.DraftCompose, Env: s.DraftEnv, Secrets: sec})
	if s.ActiveRevision != nil {
		r, err := h.opts.Store.GetStackRevision(ctx, s.ID, *s.ActiveRevision)
		if err != nil {
			return p, err
		}
		p.Compose, p.Env = r.Compose, r.Env
	}
	// Registry logins for pulls ("pull", "recreate").
	return h.withRegistryLogins(ctx, s.EnvironmentID, p), nil
}

// withRegistryLogins adds the registry logins for the images of a project
// on a host, for compose commands that may pull. Without stored
// credentials it skips reading the images.
func (h *handlers) withRegistryLogins(ctx context.Context, envID string, p compose.Project) compose.Project {
	if creds, _ := h.opts.Store.ListRegistryCredentialsForEnvironment(ctx, envID); len(creds) > 0 {
		if images, err := h.stackImages(ctx, p); err == nil {
			p.DockerConfig = h.dockerConfigFor(ctx, envID, refsOf(images))
		}
	}
	return p
}

func (h *handlers) StackAction(ctx context.Context, req api.StackActionRequestObject) (api.StackActionResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	if h.opts.Compose == nil {
		return nil, errComposeMissing
	}
	s, e, err := h.loadStack(ctx, auth.PermStackDeploy, req.StackId)
	if err != nil {
		return nil, err
	}
	host, err := h.dockerHostFor(e)
	if err != nil {
		return nil, err
	}
	proj, err := h.activeProject(ctx, s)
	if err != nil {
		return nil, err
	}
	var services []string
	volumes, pull := false, false
	if req.Body != nil {
		if req.Body.Services != nil {
			services = *req.Body.Services
		}
		volumes, pull = deref(req.Body.Volumes), deref(req.Body.Pull)
	}
	for _, svc := range services {
		if !compose.ValidName(svc) && !compose.ValidSecretName(svc) {
			return nil, badRequest("Ungültiger Dienstname: " + svc)
		}
	}
	var args []string
	switch req.Action {
	case api.StackActionDown:
		args = []string{"down", "--remove-orphans"}
		if volumes {
			args = append(args, "--volumes")
		}
		services = nil
	case api.StackActionStop, api.StackActionStart, api.StackActionRestart, api.StackActionPull:
		args = []string{string(req.Action)}
	case api.StackActionRecreate:
		if s.ActiveRevision == nil {
			return nil, errStatus(http.StatusConflict, "not_deployed", "Der Stack wurde noch nicht deployt")
		}
		args = []string{"up", "-d", "--force-recreate", "--no-deps"}
		if pull {
			args = append(args, "--pull", "always")
		}

	default:
		return nil, badRequest("Unbekannte Aktion")
	}
	args = append(args, services...)
	if pull || req.Action == api.StackActionPull || req.Action == api.StackActionRecreate {
		if err := h.checkSlotStorage(ctx, e); err != nil {
			return nil, err
		}
	}
	// Restarting, stopping or removing a stack changes what runs: the deploy
	// rule of four eyes applies (pulling images does not).
	if req.Action != api.StackActionPull {
		if _, on := h.fourEyesRule(ctx, store.RuleDeploy, e.ID); on && !approvedByFourEyes(ctx) {
			a := fourEyesActionArgs{StackID: s.ID, Action: string(req.Action), Services: services, Volumes: volumes, Pull: pull}
			return nil, h.fileFourEyes(ctx, fmt.Sprintf("Stack %s: %s auf %s", s.Name, req.Action, e.Name), toolFourEyesAction, a)
		}
	}
	op, _, err := h.startOperation(ctx, s, string(req.Action), s.ActiveRevision, func(bctx context.Context, log *liveOp) (*int64, error) {
		if volumes && req.Action == api.StackActionDown {
			// With its data gone the app starts with its first setup again.
			if err := h.setupAgain(context.WithoutCancel(ctx), s); err != nil {
				return nil, err
			}
		}
		_, _ = fmt.Fprintf(log, "$ docker compose %s\n", strings.Join(args, " "))
		return nil, h.opts.Compose.Run(bctx, host, proj, log, args...)
	})
	if err != nil {
		return nil, err
	}
	if req.Action == api.StackActionRecreate {
		if list, err := h.opts.Store.ListStackSecrets(ctx, s.ID); err == nil {
			h.logStackVaultUse(ctx, s, list, "Beim Neustart eingesetzt")
		}
	}
	return api.StackAction202JSONResponse(op), nil
}

func (h *handlers) ListStackOperations(ctx context.Context, req api.ListStackOperationsRequestObject) (api.ListStackOperationsResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	if _, _, err := h.loadStack(ctx, auth.PermStackRead, req.StackId); err != nil {
		return nil, err
	}
	ops, err := h.opts.Store.ListStackOperations(ctx, req.StackId, 50)
	if err != nil {
		return nil, err
	}
	out := make(api.ListStackOperations200JSONResponse, 0, len(ops))
	for _, o := range ops {
		out = append(out, toAPIOperation(o))
	}
	return out, nil
}

func (h *handlers) GetStackOperation(ctx context.Context, req api.GetStackOperationRequestObject) (api.GetStackOperationResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	if _, _, err := h.loadStack(ctx, auth.PermStackRead, req.StackId); err != nil {
		return nil, err
	}
	o, err := h.opts.Store.GetStackOperation(ctx, req.StackId, req.OperationId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Vorgang nicht gefunden")
		}
		return nil, err
	}
	if o.Status == "running" {
		if l := h.ops.get(req.StackId); l != nil && l.id == o.ID {
			o.Log = l.String()
		}
	}
	return api.GetStackOperation200JSONResponse(toAPIOperation(o)), nil
}

func (h *handlers) ListStackRevisions(ctx context.Context, req api.ListStackRevisionsRequestObject) (api.ListStackRevisionsResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackRead, req.StackId)
	if err != nil {
		return nil, err
	}
	revs, err := h.opts.Store.ListStackRevisions(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	out := make(api.ListStackRevisions200JSONResponse, 0, len(revs))
	for _, r := range revs {
		out = append(out, api.StackRevision{Revision: int(r.Revision), CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy,
			Comment: nonEmpty(r.Comment), Active: ptr(s.ActiveRevision != nil && *s.ActiveRevision == r.Revision)})
	}
	return out, nil
}

func (h *handlers) GetStackRevision(ctx context.Context, req api.GetStackRevisionRequestObject) (api.GetStackRevisionResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackRead, req.StackId)
	if err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetStackRevision(ctx, s.ID, int64(req.Revision))
	if err != nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Revision nicht gefunden")
	}
	return api.GetStackRevision200JSONResponse{Revision: int(r.Revision), CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy,
		Comment: nonEmpty(r.Comment), Compose: ptr(r.Compose), Env: ptr(r.Env),
		Active: ptr(s.ActiveRevision != nil && *s.ActiveRevision == r.Revision)}, nil
}

func (h *handlers) DeleteStack(ctx context.Context, req api.DeleteStackRequestObject) (api.DeleteStackResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackDeploy, req.StackId)
	if err != nil {
		return nil, err
	}
	// No deploy starts until the stack is gone: it would bring back containers
	// that belong to no stack.
	if _, ok := h.ops.start(s.ID, "delete-"+uuid.NewString()); !ok {
		return nil, h.errStackBusy(s.ID, "Für diesen Stack läuft gerade ein Vorgang")
	}
	defer h.ops.done(s.ID)
	s, e, err := h.loadStack(ctx, auth.PermStackDeploy, req.StackId)
	if err != nil {
		return nil, err // somebody else was faster
	}
	down := req.Params.Down == nil || *req.Params.Down || isSlot(e)
	if down {
		if h.opts.Compose == nil {
			return nil, errComposeMissing
		}
		if isSlot(e) {
			// Offline: remembered and removed later, never forgotten.
			if err := h.removeCloudStack(ctx, s, e, deref(req.Params.Volumes)); err != nil {
				return nil, err
			}
		} else if cs, err := h.projectContainers(ctx, e.ID, s.Name); err != nil || len(cs) > 0 {
			host, err := h.dockerHostFor(e)
			if err != nil {
				return nil, err
			}
			proj, err := h.activeProject(ctx, s)
			if err != nil {
				return nil, err
			}
			args := []string{"down", "--remove-orphans"}
			if deref(req.Params.Volumes) {
				args = append(args, "--volumes")
			}
			buf := &liveOp{}
			dctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			err = h.opts.Compose.Run(dctx, host, proj, buf, args...)
			if refusedCompose(err) {
				// The file may no longer be given to compose; its objects can go.
				err = h.removeProject(dctx, e.ID, s.Name, deref(req.Params.Volumes))
			}
			if err != nil {
				return nil, errStatus(http.StatusBadGateway, "compose_failed", "docker compose down fehlgeschlagen: "+truncate(lastLine(buf.String()), 300))
			}
		}
	}
	if err := h.opts.Store.DeleteStack(ctx, s.ID); err != nil {
		return nil, err
	}
	if isSlot(e) {
		h.dropStackRoutes(ctx, s)
	}
	if down {
		// The project is gone with its containers: so is its place in a
		// stack group. Without down it stays as an unmanaged project and
		// keeps its group.
		if _, err := h.opts.Store.ClearStackGroup(ctx, e.ID, s.Name); err != nil && !isStoreNotFound(err) {
			h.log.Warn("stack group of deleted stack", "stack", s.Name, "err", err)
		}
	}
	h.audit(ctx, auditEntry{Action: "stack.delete", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: e.ID,
		Outcome: "success", Details: map[string]any{"down": down, "volumes": deref(req.Params.Volumes)}})
	return api.DeleteStack204Response{}, nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

func (h *handlers) ListStackSecrets(ctx context.Context, req api.ListStackSecretsRequestObject) (api.ListStackSecretsResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackRead, req.StackId)
	if err != nil {
		return nil, err
	}
	list, _, err := h.stackSecretsList(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	return api.ListStackSecrets200JSONResponse(h.stackSecretAPI(ctx, s, list)), nil
}

func (h *handlers) SetStackSecret(ctx context.Context, req api.SetStackSecretRequestObject) (api.SetStackSecretResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if h.opts.Secrets == nil {
		return nil, errStatus(http.StatusNotImplemented, "secrets_unavailable", "Kein Schlüssel für Secrets konfiguriert")
	}
	s, _, err := h.loadStack(ctx, auth.PermStackWrite, req.StackId)
	if err != nil {
		return nil, err
	}
	if !compose.ValidSecretName(req.Name) {
		return nil, badRequest("Name: Buchstaben, Ziffern und _, beginnt nicht mit einer Ziffer")
	}
	if compose.ControlVariable(req.Name) && h.guardedTenant(ctx, tenantOfCtx(ctx)) {
		return nil, badRequest("Der Name " + req.Name + " ist für das System reserviert. Bitte wähle einen anderen.")
	}
	b := req.Body
	now := time.Now()
	var (
		sec     store.StackSecret
		details = map[string]any{"secret": req.Name}
	)
	if id := deref(b.VaultEntryId); id != "" {
		if b.Value != nil {
			return nil, badRequest("Entweder ein eigener Wert oder ein Tresor-Eintrag")
		}
		var e store.VaultEntry
		if sec, e, err = h.linkStackSecret(ctx, p, s, req.Name, id, string(deref(b.VaultField))); err != nil {
			return nil, err
		}
		details["vaultEntry"], details["field"] = e.Name, sec.VaultField
	} else {
		if b.Value == nil {
			return nil, badRequest("Wert fehlt")
		}
		if len(*b.Value) > 65536 {
			return nil, badRequest("Wert ist zu lang")
		}
		sec = store.StackSecret{StackID: s.ID, Name: req.Name, Value: h.opts.Secrets.Seal([]byte(*b.Value), s.ID+"/"+req.Name),
			ValueHash: h.opts.Secrets.Digest([]byte(*b.Value)), UpdatedAt: now, UpdatedBy: p.User.Username}
	}
	if err := h.opts.Store.SetStackSecret(ctx, sec); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "stack.secret.set", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: "success", Details: details})
	h.invalidateSecretCache()
	return api.SetStackSecret200JSONResponse(h.stackSecretAPI(ctx, s, []store.StackSecret{sec})[0]), nil
}

func (h *handlers) DeleteStackSecret(ctx context.Context, req api.DeleteStackSecretRequestObject) (api.DeleteStackSecretResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackWrite, req.StackId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteStackSecret(ctx, s.ID, req.Name); err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Secret nicht gefunden")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "stack.secret.delete", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: "success", Details: map[string]any{"secret": req.Name}})
	return api.DeleteStackSecret204Response{}, nil
}

func (h *handlers) RevealStackSecret(ctx context.Context, req api.RevealStackSecretRequestObject) (api.RevealStackSecretResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackSecretsRead, req.StackId)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListStackSecrets(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(x store.StackSecret) bool { return x.Name == req.Name })
	if i < 0 {
		return nil, errStatus(http.StatusNotFound, "not_found", "Secret nicht gefunden")
	}
	if list[i].VaultEntryID != "" {
		return nil, errStatus(http.StatusConflict, "vault_value",
			"Der Wert kommt aus dem Tresor und lässt sich nicht anzeigen – auch nicht für Administratoren")
	}
	v, err := h.resolveStackSecret(ctx, s.ID, list[i], nil)
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "stack.secret.reveal", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: "success", Details: map[string]any{"secret": req.Name}})
	return api.RevealStackSecret200JSONResponse{Name: req.Name, Value: v}, nil
}
