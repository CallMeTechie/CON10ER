package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/schedule"
	"github.com/callmetechie/con10er/internal/store"
)

// policySource is a source of a policy as stored.
type policySource struct {
	Type    string `json:"type"`
	Name    string `json:"name,omitempty"`
	StackID string `json:"stackId,omitempty"`
	// Path and Label of a bind mount (host path, as written in the stack).
	Path  string `json:"path,omitempty"`
	Label string `json:"label,omitempty"`
	// BeforeUpdate: back up the database before CON10ER updates itself.
	BeforeUpdate bool `json:"beforeUpdate,omitempty"`
}

// Source types besides volume and stack.
const (
	sourceDatabase  = "database"
	sourceBindMount = "bindMount"
)

// isDatabasePolicy reports whether a policy backs up CON10ER's own
// database (the built-in source).
func isDatabasePolicy(sources []policySource) bool {
	return len(sources) == 1 && sources[0].Type == sourceDatabase
}

// policyHook is a hook as stored (timeout in seconds).
type policyHook struct {
	When           string   `json:"when"`
	Kind           string   `json:"kind"`
	Container      string   `json:"container"`
	Command        []string `json:"command,omitempty"`
	TimeoutSeconds int      `json:"timeoutSeconds,omitempty"`
}

func (p policyHook) restic() restic.Hook {
	return restic.Hook{When: restic.HookWhen(p.When), Kind: restic.HookKind(p.Kind), Container: p.Container, Command: p.Command,
		Timeout: time.Duration(p.TimeoutSeconds) * time.Second}
}

// reservedTagPrefixes are set by CON10ER itself.
var reservedTagPrefixes = []string{"policy:", "env:", "volume:", "stack:", "bind:", "db:", "schema:", "reason:", "update-to:"}

func decodePolicyParts(p store.BackupPolicy) ([]policySource, []policyHook, *restic.Policy) {
	var sources []policySource
	var hooks []policyHook
	_ = json.Unmarshal([]byte(p.Sources), &sources)
	_ = json.Unmarshal([]byte(p.Hooks), &hooks)
	var ret *restic.Policy
	if p.Retention != "" {
		var r restic.Policy
		if json.Unmarshal([]byte(p.Retention), &r) == nil {
			ret = &r
		}
	}
	return sources, hooks, ret
}

func (h *handlers) toAPIPolicy(ctx context.Context, p store.BackupPolicy, language string) api.BackupPolicy {
	sources, hooks, ret := decodePolicyParts(p)
	out := api.BackupPolicy{Id: p.ID, Name: p.Name, EnvironmentId: p.EnvironmentID, RepositoryId: p.RepositoryID, Tags: p.Tags,
		Excludes: p.Excludes, Prune: p.Prune, LastRunAt: p.LastRunAt, LastError: nonEmpty(p.LastError), LastJobId: nonEmpty(p.LastJobID),
		LastSnapshotId: nonEmpty(p.LastSnapshotID), CreatedAt: p.CreatedAt, CreatedBy: p.CreatedBy, UpdatedAt: p.UpdatedAt,
		UpdatedBy: nonEmpty(p.UpdatedBy), Sources: []api.BackupSource{}, Hooks: []api.BackupHook{}}
	if out.Tags == nil {
		out.Tags = []string{}
	}
	if out.Excludes == nil {
		out.Excludes = []string{}
	}
	if p.LastStatus != "" {
		out.LastStatus = ptr(api.BackupPolicyLastStatus(p.LastStatus))
	}
	out.Builtin = ptr(isDatabasePolicy(sources))
	for _, s := range sources {
		as := api.BackupSource{Type: api.BackupSourceType(s.Type), Name: nonEmpty(s.Name), StackId: nonEmpty(s.StackID), Path: nonEmpty(s.Path),
			Label: nonEmpty(s.Label)}
		if s.Type == sourceDatabase {
			as.BeforeUpdate = ptr(s.BeforeUpdate)
		}
		if s.StackID != "" {
			if st, err := h.opts.Store.GetStack(ctx, s.StackID); err == nil {
				as.StackName = ptr(st.Name)
			}
		}
		out.Sources = append(out.Sources, as)
	}
	for _, hk := range hooks {
		ah := api.BackupHook{When: api.BackupHookWhen(hk.When), Kind: api.BackupHookKind(hk.Kind), Container: hk.Container}
		if len(hk.Command) > 0 {
			ah.Command = ptr(hk.Command)
		}
		if hk.TimeoutSeconds > 0 {
			ah.TimeoutSeconds = ptr(hk.TimeoutSeconds)
		}
		out.Hooks = append(out.Hooks, ah)
	}
	if ret != nil {
		nz := func(v int) *int {
			if v == 0 {
				return nil
			}
			return ptr(v)
		}
		out.Retention = &api.BackupRetention{KeepLast: nz(ret.KeepLast), KeepHourly: nz(ret.KeepHourly), KeepDaily: nz(ret.KeepDaily),
			KeepWeekly: nz(ret.KeepWeekly), KeepMonthly: nz(ret.KeepMonthly), KeepYearly: nz(ret.KeepYearly), KeepWithin: nonEmpty(ret.KeepWithin)}
		out.RetentionDescription = ptr(ret.Describe(language))
	}
	out.Schedules = ptr(h.policySchedules(ctx, p.ID, language))
	if p.LastJobID != "" {
		if j, err := h.opts.Store.GetJob(ctx, p.LastJobID); err == nil && j.StartedAt != nil && j.FinishedAt != nil {
			out.LastDurationSeconds = ptr(float32(j.FinishedAt.Sub(*j.StartedAt).Seconds()))
		}
	}
	if p.LastSnapshotID != "" {
		if snap, err := h.opts.Store.GetBackupSnapshot(ctx, p.RepositoryID, p.LastSnapshotID); err == nil {
			out.LastSnapshotSize = snapshotSize(snap)
		}
	}
	return out
}

// policySchedules returns the schedules that run a policy.
func (h *handlers) policySchedules(ctx context.Context, policyID, language string) []api.BackupPolicySchedule {
	out := []api.BackupPolicySchedule{}
	list, err := h.opts.Store.ListSchedules(ctx)
	if err != nil {
		return out
	}
	for _, sc := range list {
		if sc.JobType != jobBackup {
			continue
		}
		var t backupTarget
		if json.Unmarshal([]byte(sc.Target), &t) != nil || t.PolicyID != policyID {
			continue
		}
		out = append(out, api.BackupPolicySchedule{Id: sc.ID, Description: schedule.Describe(sc.Cron, language), Enabled: sc.Enabled,
			NextRunAt: sc.NextRunAt})
	}
	return out
}

// applyPolicyRequest validates a request and fills p. It returns the
// permissions the hooks need.
func (h *handlers) applyPolicyRequest(ctx context.Context, p *store.BackupPolicy, b api.BackupPolicyRequest) ([]string, error) {
	var err error
	if p.Name, err = validBackupName(b.Name); err != nil {
		return nil, err
	}
	repo, err := h.getBackupRepo(ctx, b.RepositoryId)
	if err != nil {
		if errors.Is(err, errBackupRepoNotFound) {
			return nil, badRequest("Backup-Ziel nicht gefunden")
		}
		return nil, err
	}
	if repo.EnvironmentID != "" && repo.EnvironmentID != p.EnvironmentID {
		return nil, badRequest("Das Backup-Ziel ist an einen anderen Host gebunden")
	}
	p.RepositoryID = repo.ID

	if len(b.Sources) == 0 || len(b.Sources) > 100 {
		return nil, badRequest("sources: 1 bis 100 Quellen")
	}
	sources := []policySource{}
	seen := map[string]bool{}
	oldSources, _, _ := decodePolicyParts(*p)
	bindMounts := map[string][]api.BackupBindMount{}
	for _, s := range b.Sources {
		var ps policySource
		switch s.Type {
		case api.BackupSourceTypeDatabase:
			// The database holds every tenant (M35): only platform administrators back it up.
			if pr, ok := principalFrom(ctx); ok && !pr.Grants.PlatformAdmin() {
				return nil, errStatus(http.StatusForbidden, "forbidden", "Die CON10ER-Datenbank sichern nur Plattform-Admins")
			}
			if len(b.Sources) != 1 {
				return nil, badRequest("Die CON10ER-Datenbank muss die einzige Quelle ihrer Richtlinie sein")
			}
			if len(deref(b.Hooks)) > 0 || len(deref(b.Excludes)) > 0 {
				return nil, badRequest("Eine Richtlinie für die CON10ER-Datenbank hat keine Hooks und Ausschlüsse")
			}
			ps = policySource{Type: sourceDatabase, BeforeUpdate: deref(s.BeforeUpdate)}
		case api.BackupSourceTypeBindMount:
			st, err := h.stackInEnv(ctx, p.EnvironmentID, deref(s.StackId))
			if err != nil {
				return nil, err
			}
			path := strings.TrimSpace(deref(s.Path))
			if i := slices.IndexFunc(oldSources, func(o policySource) bool {
				return o.Type == sourceBindMount && o.StackID == st.ID && o.Path == path
			}); i >= 0 {
				ps = oldSources[i] // unchanged: no need to ask the host again
				break
			}
			mounts, ok := bindMounts[st.ID]
			if !ok {
				if mounts, err = h.stackBindMounts(ctx, p.EnvironmentID, st); err != nil {
					return nil, err
				}
				bindMounts[st.ID] = mounts
			}
			i := slices.IndexFunc(mounts, func(m api.BackupBindMount) bool { return m.Source == path })
			if i < 0 {
				return nil, badRequest("Kein Bind-Mount des Stacks " + st.Name + ": " + path)
			}
			ps = policySource{Type: sourceBindMount, StackID: st.ID, Path: path, Label: mounts[i].Label}
		case api.BackupSourceTypeVolume:
			name := strings.TrimSpace(deref(s.Name))
			if !backup.ValidVolumeName(name) {
				return nil, badRequest("Ungültiger Volume-Name: " + name)
			}
			ps = policySource{Type: string(s.Type), Name: name}
		case api.BackupSourceTypeStack:
			st, err := h.stackInEnv(ctx, p.EnvironmentID, deref(s.StackId))
			if err != nil {
				return nil, err
			}
			ps = policySource{Type: string(s.Type), StackID: st.ID}
		default:
			return nil, badRequest("Unbekannte Quellart: " + string(s.Type))
		}
		key := ps.Type + "/" + ps.Name + ps.StackID + "/" + ps.Path
		if seen[key] {
			continue
		}
		seen[key] = true
		sources = append(sources, ps)
	}
	src, _ := json.Marshal(sources)
	p.Sources = string(src)

	p.Tags = []string{}
	for _, t := range deref(b.Tags) {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if t == backup.TagCon10er || slices.ContainsFunc(reservedTagPrefixes, func(pre string) bool { return strings.HasPrefix(t, pre) }) {
			return nil, badRequest("Tag ist reserviert: " + t)
		}
		p.Tags = append(p.Tags, t)
	}
	if len(p.Tags) > 20 {
		return nil, badRequest("tags: höchstens 20")
	}
	if err := restic.ValidateTags(p.Tags); err != nil {
		return nil, badRequest(err.Error())
	}
	p.Excludes = []string{}
	for _, e := range deref(b.Excludes) {
		if e == "" || len(e) > 1024 || strings.ContainsFunc(e, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return nil, badRequest("Ungültiges Ausschlussmuster")
		}
		p.Excludes = append(p.Excludes, e)
	}
	if len(p.Excludes) > 100 {
		return nil, badRequest("excludes: höchstens 100")
	}

	hooks := []policyHook{}
	perms := map[string]bool{}
	if len(deref(b.Hooks)) > 50 {
		return nil, badRequest("hooks: höchstens 50")
	}
	for i, hk := range deref(b.Hooks) {
		ph := policyHook{When: string(hk.When), Kind: string(hk.Kind), Container: strings.TrimSpace(hk.Container), Command: deref(hk.Command),
			TimeoutSeconds: deref(hk.TimeoutSeconds)}
		if err := ph.restic().Validate(); err != nil {
			return nil, badRequest("hooks[" + strconv.Itoa(i) + "]: " + err.Error())
		}
		total := 0
		for _, a := range ph.Command {
			total += len(a)
			if strings.ContainsRune(a, 0) {
				return nil, badRequest("hooks: Befehl enthält ein Nullzeichen")
			}
		}
		if len(ph.Command) > 256 || total > 64<<10 {
			return nil, badRequest("hooks: Befehl zu lang")
		}
		switch ph.Kind {
		case string(restic.HookExec):
			perms[auth.PermContainerExec] = true
		case string(restic.HookStop):
			perms[auth.PermContainerStop] = true
			perms[auth.PermContainerStart] = true // stopped containers are started again
		case string(restic.HookStart):
			perms[auth.PermContainerStart] = true
		}
		hooks = append(hooks, ph)
	}
	hb, _ := json.Marshal(hooks)
	p.Hooks = string(hb)

	p.Retention = ""
	if r := b.Retention; r != nil {
		pol := restic.Policy{KeepLast: deref(r.KeepLast), KeepHourly: deref(r.KeepHourly), KeepDaily: deref(r.KeepDaily),
			KeepWeekly: deref(r.KeepWeekly), KeepMonthly: deref(r.KeepMonthly), KeepYearly: deref(r.KeepYearly),
			KeepWithin: strings.TrimSpace(deref(r.KeepWithin))}
		if pol.KeepLast != 0 || pol.KeepHourly != 0 || pol.KeepDaily != 0 || pol.KeepWeekly != 0 || pol.KeepMonthly != 0 ||
			pol.KeepYearly != 0 || pol.KeepWithin != "" {
			if err := pol.Validate(); err != nil {
				return nil, badRequest("retention: " + err.Error())
			}
			rb, _ := json.Marshal(pol)
			p.Retention = string(rb)
		}
	}
	p.Prune = deref(b.Prune)
	return sortedKeys(perms), nil
}

func (h *handlers) loadPolicy(ctx context.Context, perm, id string) (store.BackupPolicy, *principal, error) {
	if _, err := require(ctx, ""); err != nil {
		return store.BackupPolicy{}, nil, err
	}
	p, err := h.opts.Store.GetBackupPolicy(ctx, id)
	if err != nil {
		if isStoreNotFound(err) {
			return p, nil, errBackupPolicyNotFound
		}
		return p, nil, err
	}
	pr, err := requireEnv(ctx, perm, p.EnvironmentID)
	if err != nil {
		return p, nil, err
	}
	return p, pr, nil
}

func (h *handlers) ListBackupPolicies(ctx context.Context, req api.ListBackupPoliciesRequestObject) (api.ListBackupPoliciesResponseObject, error) {
	envs, err := h.envFilter(ctx, auth.PermBackupRead, req.Params.EnvironmentId)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListBackupPolicies(ctx, deref(req.Params.RepositoryId))
	if err != nil {
		return nil, err
	}
	language := lang(ctx, req.Params.Lang)
	out := api.ListBackupPolicies200JSONResponse{}
	for _, p := range list {
		if envs != nil && !slices.Contains(envs, p.EnvironmentID) {
			continue
		}
		out = append(out, h.toAPIPolicy(ctx, p, language))
	}
	return out, nil
}

func (h *handlers) GetBackupPolicy(ctx context.Context, req api.GetBackupPolicyRequestObject) (api.GetBackupPolicyResponseObject, error) {
	p, _, err := h.loadPolicy(ctx, auth.PermBackupRead, req.PolicyId)
	if err != nil {
		return nil, err
	}
	return api.GetBackupPolicy200JSONResponse(h.toAPIPolicy(ctx, p, lang(ctx, req.Params.Lang))), nil
}

func requirePerms(ctx context.Context, envID string, perms []string) error {
	for _, perm := range perms {
		if _, err := requireEnv(ctx, perm, envID); err != nil {
			return err
		}
	}
	return nil
}

var errPolicyNameTaken = errStatus(http.StatusConflict, "conflict", "Eine Richtlinie mit diesem Namen existiert bereits")

func (h *handlers) CreateBackupPolicy(ctx context.Context, req api.CreateBackupPolicyRequestObject) (api.CreateBackupPolicyResponseObject, error) {
	b := req.Body
	pr, err := requireEnv(ctx, auth.PermBackupManage, b.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if _, err := h.opts.Store.GetEnvironment(ctx, b.EnvironmentId); err != nil {
		return nil, envNotFound(err)
	}
	now := time.Now().UTC()
	p := store.BackupPolicy{ID: uuid.NewString(), EnvironmentID: b.EnvironmentId, CreatedBy: pr.User.Username, CreatedAt: now,
		UpdatedBy: pr.User.Username, UpdatedAt: now}
	perms, err := h.applyPolicyRequest(ctx, &p, *b)
	if err != nil {
		return nil, err
	}
	if err := requirePerms(ctx, p.EnvironmentID, perms); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateBackupPolicy(ctx, p); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errPolicyNameTaken
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "backup.policy.create", ResourceType: "backup_policy", ResourceID: p.ID, ResourceName: p.Name,
		EnvironmentID: p.EnvironmentID, Outcome: outcomeSuccess, Details: policyAuditDetails(p)})
	return api.CreateBackupPolicy201JSONResponse(h.toAPIPolicy(ctx, p, lang(ctx, req.Params.Lang))), nil
}

func policyAuditDetails(p store.BackupPolicy) map[string]any {
	d := map[string]any{"repository": p.RepositoryID, "sources": json.RawMessage(p.Sources), "hooks": json.RawMessage(p.Hooks),
		"tags": p.Tags, "excludes": p.Excludes, "prune": p.Prune}
	if p.Retention != "" {
		d["retention"] = json.RawMessage(p.Retention)
	}
	return d
}

func (h *handlers) UpdateBackupPolicy(ctx context.Context, req api.UpdateBackupPolicyRequestObject) (api.UpdateBackupPolicyResponseObject, error) {
	p, pr, err := h.loadPolicy(ctx, auth.PermBackupManage, req.PolicyId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if b.EnvironmentId != "" && b.EnvironmentId != p.EnvironmentID {
		return nil, badRequest("Der Host einer Richtlinie lässt sich nicht ändern")
	}
	perms, err := h.applyPolicyRequest(ctx, &p, *b)
	if err != nil {
		return nil, err
	}
	if err := requirePerms(ctx, p.EnvironmentID, perms); err != nil {
		return nil, err
	}
	p.UpdatedBy, p.UpdatedAt = pr.User.Username, time.Now().UTC()
	if err := h.opts.Store.UpdateBackupPolicy(ctx, p); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errPolicyNameTaken
		}
		if isStoreNotFound(err) {
			return nil, errBackupPolicyNotFound
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "backup.policy.update", ResourceType: "backup_policy", ResourceID: p.ID, ResourceName: p.Name,
		EnvironmentID: p.EnvironmentID, Outcome: outcomeSuccess, Details: policyAuditDetails(p)})
	return api.UpdateBackupPolicy200JSONResponse(h.toAPIPolicy(ctx, p, lang(ctx, req.Params.Lang))), nil
}

func (h *handlers) DeleteBackupPolicy(ctx context.Context, req api.DeleteBackupPolicyRequestObject) (api.DeleteBackupPolicyResponseObject, error) {
	p, _, err := h.loadPolicy(ctx, auth.PermBackupManage, req.PolicyId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteBackupPolicy(ctx, p.ID); err != nil {
		if isStoreNotFound(err) {
			return nil, errBackupPolicyNotFound
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "backup.policy.delete", ResourceType: "backup_policy", ResourceID: p.ID, ResourceName: p.Name,
		EnvironmentID: p.EnvironmentID, Outcome: outcomeSuccess})
	return api.DeleteBackupPolicy204Response{}, nil
}

func (h *handlers) RunBackupPolicy(ctx context.Context, req api.RunBackupPolicyRequestObject) (api.RunBackupPolicyResponseObject, error) {
	p, pr, err := h.loadPolicy(ctx, auth.PermBackupRun, req.PolicyId)
	if err != nil {
		return nil, err
	}
	j, err := h.enqueueAs(ctx, pr, jobBackup, p.EnvironmentID, marshalTarget(backupTarget{PolicyID: p.ID}), 0, "")
	if err != nil {
		return nil, err
	}
	return api.RunBackupPolicy202JSONResponse(toAPIJob(j)), nil
}
