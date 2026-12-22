package server

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/callmetechie/con10er/internal/store"
)

// The preview (dry run) of an import: every item of the file is compared
// with what is here and gets an action. Nothing is changed.

// Import modes.
const (
	fbModeMissing = "missing" // only add what is missing
	fbModeReplace = "replace" // restore the state of the file
	fbModeCopy    = "copy"    // add everything as a renamed copy
)

// Item actions.
const (
	fbActNew      = "new"
	fbActReplace  = "replace"
	fbActSame     = "same"
	fbActSkip     = "skip"
	fbActConflict = "conflict"
	fbActCopy     = "copy"
	fbActDelete   = "delete"
	fbActKeep     = "keep" // exists here and differs, mode missing
)

// Conflict types and choices.
const (
	fbConflictRoute  = "route_owner"   // the domain belongs to another stack here
	fbConflictTaken  = "taken"         // the name is used by another tenant on this server
	fbConflictVolume = "volume_exists" // the volume exists here

	fbChoiceFile      = "file"
	fbChoiceKeep      = "keep"
	fbChoiceRename    = "rename"
	fbChoiceSkip      = "skip"
	fbChoiceOverwrite = "overwrite"
)

// fbPlanSettings are the choices of the person importing.
type fbPlanSettings struct {
	Mode          string                  `json:"mode"`
	DeleteMissing bool                    `json:"deleteMissing"`
	Environments  map[string]string       `json:"environments"`
	Tenants       map[string]string       `json:"tenants"`
	DataFrom      map[string]string       `json:"dataFrom"`
	Resolutions   map[string]fbResolution `json:"resolutions"`
	NotifyUsers   map[string]bool         `json:"notifyUsers"`
	RestoreData   bool                    `json:"restoreData"`
	StartStacks   bool                    `json:"startStacks"`
	// Categories limits the import (nil: all of the file).
	Categories []string `json:"categories,omitempty"`
}

type fbResolution struct {
	Choice string `json:"choice"`
	Value  string `json:"value,omitempty"`
}

// fbDetail explains an item without secret values.
type fbDetail struct {
	Changed        []string `json:"changed,omitempty"`
	SecretsDiffer  *bool    `json:"secretsDiffer,omitempty"`
	SecretsSame    int      `json:"secretsSame,omitempty"`
	SecretsChanged int      `json:"secretsChanged,omitempty"`
	SecretsNew     int      `json:"secretsNew,omitempty"`
	ComposeLines   int      `json:"composeLines,omitempty"`
	EnvValues      int      `json:"envValues,omitempty"`
	PermsFile      int      `json:"permsFile,omitempty"`
	PermsHere      int      `json:"permsHere,omitempty"`
	Env            string   `json:"env,omitempty"`
	Target         string   `json:"target,omitempty"`
	Containers     int      `json:"containers,omitempty"`
	Volumes        []string `json:"volumes,omitempty"`
}

type fbConflict struct {
	Type    string   `json:"type"`
	Owner   string   `json:"owner,omitempty"`
	Options []string `json:"options"`
	Choice  string   `json:"choice,omitempty"`
	Value   string   `json:"value,omitempty"`
}

// fbItem is one line of the preview.
type fbItem struct {
	ID       string      `json:"id"`
	Section  string      `json:"section"`
	Category string      `json:"category"`
	Table    string      `json:"table"`
	Kind     string      `json:"kind"`
	Label    string      `json:"label"`
	Action   string      `json:"action"`
	Reason   string      `json:"reason,omitempty"`
	NewName  string      `json:"newName,omitempty"`
	Detail   fbDetail    `json:"detail"`
	Conflict *fbConflict `json:"conflict,omitempty"`
	Notify   bool        `json:"notify,omitempty"`

	key            string
	t              *fbTable
	file           store.Row
	fileChildren   map[string][]store.Row
	target         store.Row
	targetChildren map[string][]store.Row
	targetTenant   string
	finalID        string
	// written is the row fbApplyDB wrote (keys for the check).
	written store.Row
	// draftOnly: revisions of the stack are not imported (see mayDeploy).
	draftOnly bool
}

// fbVolumeItem is a volume whose data the import restores.
type fbVolumeItem struct {
	ID           string      `json:"id"`
	EnvID        string      `json:"envId"`
	EnvName      string      `json:"envName"`
	Name         string      `json:"name"`
	Stack        string      `json:"stack,omitempty"`
	Bind         bool        `json:"bind,omitempty"`
	Source       string      `json:"source"` // file or snapshot
	SnapshotID   string      `json:"snapshotId,omitempty"`
	RepositoryID string      `json:"repositoryId,omitempty"`
	Repository   string      `json:"repository,omitempty"`
	Size         int64       `json:"size,omitempty"`
	Exists       bool        `json:"exists"`
	Action       string      `json:"action"`
	Reason       string      `json:"reason,omitempty"`
	Conflict     *fbConflict `json:"conflict,omitempty"`

	part    string
	section string
}

// fbPlanSummary counts the actions.
type fbPlanSummary struct {
	New       int   `json:"new"`
	Replace   int   `json:"replace"`
	Same      int   `json:"same"`
	Skip      int   `json:"skip"`
	Conflicts int   `json:"conflicts"`
	Open      int   `json:"open"`
	Delete    int   `json:"delete"`
	Copy      int   `json:"copy"`
	Keep      int   `json:"keep"`
	Total     int   `json:"total"`
	DataBytes int64 `json:"dataBytes"`
	Audit     int   `json:"audit"`
}

// fbPlan is the result of a dry run.
type fbPlan struct {
	Items    []*fbItem       `json:"items"`
	Volumes  []*fbVolumeItem `json:"volumes"`
	OnlyHere []*fbItem       `json:"onlyHere"`
	Summary  fbPlanSummary   `json:"summary"`
	Warnings []string        `json:"warnings"`
	// remap maps IDs of the file to the IDs they get here.
	remap      map[string]string
	roleRename map[string]string
	audit      []store.Row
	auditTo    string
	// server: the whole server is brought back, whatever the plans say.
	server bool
}

// newPeople counts the accounts of people the plan adds to the tenant.
func (p *fbPlan) newPeople() int {
	n := 0
	for _, it := range p.Items {
		if it.Table == "users" && (it.Action == fbActNew || it.Action == fbActCopy) && it.file.Str("kind") != store.UserKindService {
			n++
		}
	}
	return n
}

// fbTargetIndex caches what is here for one target tenant.
type fbTargetIndex struct {
	tenant string
	rows   map[string][]store.Row // root and child tables
	users  map[string]string      // id → username
	groups map[string]string      // id → name
}

func (h *handlers) fbLoadTarget(ctx context.Context, q store.Querier, tenant string, cats []string) (*fbTargetIndex, error) {
	ix := &fbTargetIndex{tenant: tenant, rows: map[string][]store.Row{}, users: map[string]string{}, groups: map[string]string{}}
	for _, cat := range cats {
		if cat == fbCatAudit {
			continue
		}
		c, _, err := h.fbCollectCategory(ctx, q, tenant, cat)
		if err != nil {
			return nil, err
		}
		for k, v := range c.Tables {
			ix.rows[k] = v
		}
	}
	// Users and groups are needed for the keys of role bindings even if
	// their category is not imported.
	if _, ok := ix.rows["users"]; !ok {
		rows, err := h.opts.Store.SelectRows(ctx, q, "users", "tenant_id = ?", tenant)
		if err != nil {
			return nil, err
		}
		ix.rows["users"] = rows
	}
	if _, ok := ix.rows["user_groups"]; !ok {
		rows, err := h.opts.Store.SelectRows(ctx, q, "user_groups", "tenant_id = ?", tenant)
		if err != nil {
			return nil, err
		}
		ix.rows["user_groups"] = rows
	}
	for _, r := range ix.rows["users"] {
		ix.users[r.Str("id")] = strings.ToLower(r.Str("username"))
	}
	for _, r := range ix.rows["user_groups"] {
		ix.groups[r.Str("id")] = strings.ToLower(r.Str("name"))
	}
	return ix, nil
}

var fbUUIDRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// fbRemapString replaces IDs of the file in text (JSON lists and objects
// included).
func fbRemapString(s string, remap map[string]string) string {
	if len(remap) == 0 || len(s) < 36 {
		if to, ok := remap[s]; ok {
			return to
		}
		return s
	}
	if to, ok := remap[s]; ok {
		return to
	}
	return fbUUIDRe.ReplaceAllStringFunc(s, func(id string) string {
		if to, ok := remap[id]; ok {
			return to
		}
		return id
	})
}

func fbRemapRow(r store.Row, remap map[string]string) store.Row {
	out := r.Clone()
	for k, v := range out {
		if s, ok := v.(string); ok {
			out[k] = fbRemapString(s, remap)
		}
	}
	return out
}

// fbComparable is the content of a row for comparison: without keys,
// tenant, volatile status columns and secrets.
func fbComparable(t *fbTable, r store.Row) map[string]string {
	out := map[string]string{}
	for k := range r {
		if slices.Contains(t.pk, k) || k == t.fk || k == "tenant_id" || fbVolatile[k] || k == "created_at" || k == "created_by" {
			continue
		}
		if slices.ContainsFunc(t.sealed, func(s fbSealed) bool { return s.col == k }) {
			continue
		}
		out[k] = fmt.Sprint(normalizeCompare(r[k]))
	}
	return out
}

func normalizeCompare(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

func fbSecretsEqual(t *fbTable, a, b store.Row) (bool, bool) {
	has := false
	for _, s := range t.sealed {
		av, bv := a.Bytes(s.col), b.Bytes(s.col)
		if len(av) == 0 && len(bv) == 0 {
			continue
		}
		has = true
		if string(av) != string(bv) {
			return false, true
		}
	}
	return true, has
}

// fbChildKey identifies a child row within its parent.
func fbChildKey(t *fbTable, r store.Row) string {
	var parts []string
	for _, k := range t.pk {
		if k == t.fk {
			continue
		}
		parts = append(parts, r.Str(k))
	}
	if t.name == "notification_rules" || t.name == "dns_records" || t.name == "webauthn_credentials" {
		// Generated IDs: compare by content.
		c := fbComparable(t, r)
		keys := make([]string, 0, len(c))
		for k := range c {
			keys = append(keys, k+"="+c[k])
		}
		sort.Strings(keys)
		return strings.Join(keys, "|")
	}
	return strings.Join(parts, "|")
}

// fbCompare returns the changed columns of the root, whether its
// children differ and how secrets compare.
func fbCompare(t *fbTable, file, here store.Row, fileCh, hereCh map[string][]store.Row) (changed []string, childDiff bool, secretsDiffer bool,
	hasSecrets bool,
) {
	a, b := fbComparable(t, file), fbComparable(t, here)
	for k, v := range a {
		if bv, ok := b[k]; ok && bv != v {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	eq, has := fbSecretsEqual(t, file, here)
	secretsDiffer, hasSecrets = !eq, has
	for _, ct := range fbChildren(t.name) {
		fa, hb := fileCh[ct.name], hereCh[ct.name]
		if len(fa) != len(hb) {
			childDiff = true
			continue
		}
		hm := map[string]store.Row{}
		for _, r := range hb {
			hm[fbChildKey(ct, r)] = r
		}
		for _, r := range fa {
			o, ok := hm[fbChildKey(ct, r)]
			if !ok {
				childDiff = true
				break
			}
			ca, cb := fbComparable(ct, r), fbComparable(ct, o)
			if fmt.Sprint(ca) != fmt.Sprint(cb) {
				childDiff = true
			}
			if e, h := fbSecretsEqual(ct, r, o); h {
				hasSecrets = true
				if !e {
					secretsDiffer = true
				}
			}
		}
	}
	return changed, childDiff, secretsDiffer, hasSecrets
}

// fbChildrenOf groups child rows by their parent key.
func fbChildrenOf(rows map[string][]store.Row, t *fbTable, parent store.Row) map[string][]store.Row {
	out := map[string][]store.Row{}
	for _, ct := range fbChildren(t.name) {
		for _, r := range rows[ct.name] {
			if r.Str(ct.fk) == parent.Str(t.pk[0]) {
				out[ct.name] = append(out[ct.name], r)
			}
		}
	}
	return out
}

// fbPlanInput is what a plan is computed from.
type fbPlanInput struct {
	content  *fbContent
	settings fbPlanSettings
	// userID and userName are the person importing (never overwritten).
	userID, userName string
	// targets maps section IDs to target tenants.
	targets map[string]string
	// envNames are the names of the hosts here.
	envNames map[string]string
	// existingVolumes reports whether a volume exists on a host here (nil:
	// unknown).
	volumeExists func(envID, name string, bind bool) (bool, error)
	// repos are the backup targets here (id → name).
	repos map[string]string
}

// fbComputePlan compares the file with what is here.
func (h *handlers) fbComputePlan(ctx context.Context, q store.Querier, in fbPlanInput) (*fbPlan, error) {
	ctx = store.Unscoped(ctx)
	plan := &fbPlan{Items: []*fbItem{}, Volumes: []*fbVolumeItem{}, OnlyHere: []*fbItem{}, Warnings: []string{}, remap: map[string]string{},
		roleRename: map[string]string{}, server: in.content.Server != nil}
	s := in.settings
	if s.Mode == "" {
		s.Mode = fbModeReplace
	}
	mapEnv := func(id string) string {
		if id == "" {
			return ""
		}
		return s.Environments[id]
	}
	for fileEnv, target := range s.Environments {
		if target != "" && fileEnv != target {
			plan.remap[fileEnv] = target
		}
	}
	for _, sec := range in.content.Sections {
		target := in.targets[sec.ID]
		if target == "" {
			if len(sec.Cats) > 0 && sec.ID != "t0" {
				plan.Warnings = append(plan.Warnings, "subtenant_skipped:"+sec.Tenant.Name)
			}
			continue
		}
		var cats []string
		for _, c := range fbCategoryOrder {
			if _, ok := sec.Cats[c]; ok && (s.Categories == nil || slices.Contains(s.Categories, c)) {
				cats = append(cats, c)
			}
		}
		here, err := h.fbLoadTarget(ctx, q, target, cats)
		if err != nil {
			return nil, err
		}
		fileUsers, fileGroups := map[string]string{}, map[string]string{}
		if c := sec.Cats[fbCatUsers]; c != nil {
			for _, r := range c.rows("users") {
				fileUsers[r.Str("id")] = strings.ToLower(r.Str("username"))
			}
			for _, r := range c.rows("user_groups") {
				fileGroups[r.Str("id")] = strings.ToLower(r.Str("name"))
			}
		}
		fileCtx := &fbKeyCtx{env: func(id string) string {
			if m := mapEnv(id); m != "" {
				return m
			}
			if id == "" {
				return ""
			}
			return "?" + id
		}, user: func(id string) string { return fileUsers[id] }, group: func(id string) string { return fileGroups[id] }}
		hereCtx := &fbKeyCtx{env: func(id string) string { return id }, user: func(id string) string { return here.users[id] },
			group: func(id string) string { return here.groups[id] }}

		// Pass 1: match roots and decide final IDs.
		var items []*fbItem
		for _, cat := range cats {
			if cat == fbCatAudit {
				rows := sec.Cats[cat].rows("audit_events")
				plan.audit = append(plan.audit, rows...)
				plan.auditTo = target
				plan.Summary.Audit += len(rows)
				continue
			}
			c := sec.Cats[cat]
			for _, t := range fbTablesOf(cat) {
				if t.parent != "" {
					continue
				}
				hereRows := here.rows[t.name]
				byKey := map[string]store.Row{}
				for _, r := range hereRows {
					byKey[t.key(r, hereCtx)] = r
				}
				matched := map[string]bool{}
				for _, fr := range c.rows(t.name) {
					k := t.key(fr, fileCtx)
					it := &fbItem{ID: sec.ID + "/" + t.name + "/" + k, Section: sec.ID, Category: cat, Table: t.name, Kind: t.kind,
						key: k, t: t, file: fr, fileChildren: fbChildrenOf(c.Tables, t, fr), targetTenant: target}
					if t.label != nil {
						it.Label = t.label(fr)
					}
					if t.name == "role_bindings" {
						it.Label = fbBindingLabel(fr, fileUsers, fileGroups)
					}
					if hr, ok := byKey[k]; ok {
						it.target = hr
						it.targetChildren = fbChildrenOf(here.rows, t, hr)
						matched[k] = true
						if t.pk[0] == "id" && fr.Str("id") != hr.Str("id") {
							plan.remap[fr.Str("id")] = hr.Str("id")
						}
					}
					items = append(items, it)
				}
				for _, hr := range hereRows {
					k := t.key(hr, hereCtx)
					if matched[k] {
						continue
					}
					it := &fbItem{ID: sec.ID + "/" + t.name + "/" + k, Section: sec.ID, Category: cat, Table: t.name, Kind: t.kind, key: k, t: t,
						target: hr, targetChildren: fbChildrenOf(here.rows, t, hr), targetTenant: target, Action: fbActDelete}
					if t.label != nil {
						it.Label = t.label(hr)
					}
					if t.name == "role_bindings" {
						it.Label = fbBindingLabel(hr, here.users, here.groups)
					}
					if t.name == "users" && (hr.Str("id") == in.userID || strings.EqualFold(hr.Str("username"), in.userName)) {
						continue
					}
					if s.Mode == fbModeReplace && s.DeleteMissing {
						items = append(items, it)
					} else {
						plan.OnlyHere = append(plan.OnlyHere, it)
					}
				}
			}
		}
		// Pass 2: actions.
		for _, it := range items {
			if it.Action == fbActDelete {
				plan.Items = append(plan.Items, it)
				continue
			}
			h.fbDecide(ctx, q, plan, it, s, in, mapEnv)
			plan.Items = append(plan.Items, it)
		}
	}
	h.fbPlanVolumes(plan, in, mapEnv)
	for _, it := range plan.Items {
		plan.Summary.Total++
		switch it.Action {
		case fbActNew:
			plan.Summary.New++
		case fbActReplace:
			plan.Summary.Replace++
		case fbActSame:
			plan.Summary.Same++
		case fbActSkip:
			plan.Summary.Skip++
		case fbActDelete:
			plan.Summary.Delete++
		case fbActCopy:
			plan.Summary.Copy++
		case fbActKeep:
			plan.Summary.Keep++
		}
		if it.Conflict != nil {
			plan.Summary.Conflicts++
			if it.Action == fbActConflict {
				plan.Summary.Open++
			}
		}
	}
	for _, v := range plan.Volumes {
		if v.Conflict != nil {
			plan.Summary.Conflicts++
			if v.Action == fbActConflict {
				plan.Summary.Open++
			}
		}
		if v.Action == fbActNew || v.Action == fbChoiceOverwrite {
			plan.Summary.DataBytes += v.Size
		}
	}
	return plan, nil
}

func fbBindingLabel(r store.Row, users, groups map[string]string) string {
	subj := users[r.Str("subject_id")]
	if r.Str("subject_type") != store.SubjectUser {
		subj = groups[r.Str("subject_id")]
	}
	return r.Str("role") + " → " + subj
}

// fbDecide sets the action of an item of the file.
func (h *handlers) fbDecide(ctx context.Context, q store.Querier, plan *fbPlan, it *fbItem, s fbPlanSettings, in fbPlanInput,
	mapEnv func(string) string,
) {
	t := it.t
	// Hosts.
	for _, c := range t.envCols {
		id := it.file.Str(c)
		if id == "" {
			continue
		}
		m := mapEnv(id)
		if m == "" && (t.name == "stacks" || t.name == "proxy_routes" || t.name == "schedules" || t.name == "backup_policies" ||
			t.name == "role_bindings") {
			it.Action, it.Reason = fbActSkip, "env_unmapped"
			return
		}
		if c == "environment_id" {
			it.Detail.Env = in.envNames[m]
		}
	}
	if t.name != "users" {
		if why := h.fbCloudRefuses(ctx, it, mapEnv(it.file.Str("environment_id"))); why != "" {
			it.Action, it.Reason = fbActSkip, why
			return
		}
	}
	// The own account is never touched.
	if t.name == "users" {
		if (it.target != nil && it.target.Str("id") == in.userID) || strings.EqualFold(it.file.Str("username"), in.userName) {
			it.Action, it.Reason = fbActSkip, "own_account"
			return
		}
	}
	if t.name == "role_bindings" && it.file.Str("subject_type") == store.SubjectUser {
		if fbRemapString(it.file.Str("subject_id"), plan.remap) == in.userID {
			it.Action, it.Reason = fbActSkip, "own_account"
			return
		}
	}
	if t.name == "proxy_routes" {
		it.Detail.Target = it.file.Str("target_project")
		if svc := it.file.Str("target_service"); svc != "" {
			it.Detail.Target += "/" + svc
		}
		if p := it.file.Int("target_port"); p > 0 {
			it.Detail.Target += fmt.Sprintf(":%d", p)
		}
	}
	if t.name == "stacks" {
		it.Detail.Volumes = fbStackVolumes(in.content, it.file.Str("id"))
	}
	res, hasRes := s.Resolutions[it.ID]
	if it.target == nil {
		it.Action = fbActNew
		if t.name == "users" {
			it.Notify = true
			if v, ok := s.NotifyUsers[it.ID]; ok {
				it.Notify = v
			}
		}
		if s.Mode == fbModeCopy {
			it.Action = fbActNew
		}
		h.fbCheckTaken(ctx, q, plan, it, res, hasRes)
		if it.Action == fbActNew {
			h.fbFinalID(ctx, q, plan, it, false)
		}
		return
	}
	// Matched: compare (with IDs of the file mapped to the ones here).
	fileRow := fbRemapRow(it.file, plan.remap)
	fileCh := map[string][]store.Row{}
	for k, rows := range it.fileChildren {
		for _, r := range rows {
			fileCh[k] = append(fileCh[k], fbRemapRow(r, plan.remap))
		}
	}
	changed, childDiff, secretsDiffer, hasSecrets := fbCompare(t, fileRow, it.target, fileCh, it.targetChildren)
	it.Detail.Changed = changed
	if hasSecrets {
		it.Detail.SecretsDiffer = &secretsDiffer
	}
	h.fbExplain(it, fileRow, fileCh)
	same := len(changed) == 0 && !childDiff && !secretsDiffer
	// The domain belongs to another stack here.
	if t.name == "proxy_routes" && it.target.Str("target_project") != fileRow.Str("target_project") {
		it.Conflict = &fbConflict{Type: fbConflictRoute, Owner: it.target.Str("target_project"),
			Options: []string{fbChoiceFile, fbChoiceKeep, fbChoiceRename}}
		if hasRes && slices.Contains(it.Conflict.Options, res.Choice) && (res.Choice != fbChoiceRename || fbValidRename(t, res.Value)) {
			it.Conflict.Choice, it.Conflict.Value = res.Choice, res.Value
			switch res.Choice {
			case fbChoiceFile:
				it.Action = fbActReplace
			case fbChoiceKeep:
				it.Action, it.Reason = fbActSkip, "kept"
			case fbChoiceRename:
				it.Action, it.NewName = fbActNew, strings.ToLower(strings.TrimSpace(res.Value))
				if why := h.fbCloudRefuses(ctx, it, mapEnv(it.file.Str("environment_id"))); why != "" {
					it.Action, it.Reason = fbActSkip, why
					return
				}
				h.fbCheckTaken(ctx, q, plan, it, fbResolution{}, false)
				if it.Action == fbActNew {
					h.fbFinalID(ctx, q, plan, it, true)
				}
			}
			return
		}
		it.Action = fbActConflict
		return
	}
	switch s.Mode {
	case fbModeMissing:
		if same {
			it.Action = fbActSame
		} else {
			it.Action, it.Reason = fbActKeep, "exists"
		}
	case fbModeCopy:
		if t.noCopy || t.rename == "" {
			if same {
				it.Action = fbActSame
			} else {
				it.Action, it.Reason = fbActKeep, "no_copy"
			}
			return
		}
		it.Action = fbActCopy
		it.NewName = h.fbCopyName(ctx, q, plan, it)
		h.fbFinalID(ctx, q, plan, it, true)
	default:
		if same {
			it.Action = fbActSame
		} else {
			it.Action = fbActReplace
			it.finalID = it.target.Str(t.pk[0])
		}
	}
}

func fbValidRename(t *fbTable, v string) bool {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 253 {
		return false
	}
	if t.name == "proxy_routes" {
		return fbHostnameRE.MatchString(strings.ToLower(v))
	}
	return !strings.ContainsAny(v, "\x00\n\r\t")
}

var fbHostnameRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// fbCheckTaken turns a new item into a conflict when its name is used by
// another tenant on this server.
func (h *handlers) fbCheckTaken(ctx context.Context, q store.Querier, plan *fbPlan, it *fbItem, res fbResolution, hasRes bool) {
	t := it.t
	type check struct{ col, val string }
	var checks []check
	switch {
	case t.name == "proxy_routes" && it.file.Str("kind") == "tcp":
		checks = append(checks, check{"entry_port", it.file.Str("entry_port")})
	case t.name == "proxy_routes":
		host := it.file.Str("hostname")
		if it.NewName != "" {
			host = it.NewName
		}
		checks = append(checks, check{"hostname", host})
	default:
		for _, c := range t.unique {
			v := it.file.Str(c)
			if c == t.rename && it.NewName != "" {
				v = it.NewName
			}
			if v != "" {
				checks = append(checks, check{c, v})
			}
		}
	}
	for _, c := range checks {
		where := "lower(" + c.col + ") = lower(?)"
		args := []any{c.val}
		if t.name == "proxy_routes" && c.col == "hostname" {
			where += " AND path_prefix = ? AND kind = 'http'"
			args = append(args, it.file.Str("path_prefix"))
		}
		if t.name == "proxy_routes" && c.col == "entry_port" {
			where = "entry_port = ? AND kind = 'tcp'"
		}
		rows, err := h.opts.Store.SelectRows(ctx, q, t.name, where, args...)
		if err != nil || len(rows) == 0 {
			continue
		}
		owner := "other_tenant"
		if rows[0].Str("tenant_id") == it.targetTenant {
			owner = rows[0].Str(t.rename)
		}
		it.Conflict = &fbConflict{Type: fbConflictTaken, Owner: owner, Options: []string{fbChoiceSkip, fbChoiceRename}}
		if t.name == "proxy_routes" && c.col == "entry_port" {
			it.Conflict.Options = []string{fbChoiceSkip}
		}
		if hasRes && slices.Contains(it.Conflict.Options, res.Choice) && (res.Choice != fbChoiceRename || fbValidRename(t, res.Value)) {
			it.Conflict.Choice, it.Conflict.Value = res.Choice, res.Value
			if res.Choice == fbChoiceSkip {
				it.Action, it.Reason = fbActSkip, "taken"
				return
			}
			it.NewName = strings.TrimSpace(res.Value)
			if t.name == "proxy_routes" {
				it.NewName = strings.ToLower(it.NewName)
			}
			// The new name must be free as well.
			it.Conflict = nil
			h.fbCheckTaken(ctx, q, plan, it, fbResolution{}, false)
			if it.Conflict == nil {
				it.Conflict = &fbConflict{Type: fbConflictTaken, Owner: owner, Options: []string{fbChoiceSkip, fbChoiceRename},
					Choice: res.Choice, Value: res.Value}
				it.Action = fbActNew
				if why := h.fbCloudRefuses(ctx, it, ""); why != "" {
					it.Action, it.Reason = fbActSkip, why
				}
			}
			return
		}
		it.Action = fbActConflict
		return
	}
}

// fbCopyName finds a free name "<name>-kopie", "<name>-kopie-2", …
func (h *handlers) fbCopyName(ctx context.Context, q store.Querier, plan *fbPlan, it *fbItem) string {
	t := it.t
	base := it.file.Str(t.rename)
	for i := 1; i < 100; i++ {
		name := base + "-kopie"
		if i > 1 {
			name = fmt.Sprintf("%s-kopie-%d", base, i)
		}
		taken := false
		for _, o := range plan.Items {
			if o.t == t && (o.NewName == name || (o.target != nil && o.target.Str(t.rename) == name)) {
				taken = true
			}
		}
		where := "lower(" + t.rename + ") = lower(?)"
		args := []any{name}
		if !slices.Contains(t.unique, t.rename) && slices.ContainsFunc(fbColumnsOf(ctx, h, t.name), func(c string) bool { return c == "tenant_id" }) {
			where += " AND tenant_id = ?"
			args = append(args, it.targetTenant)
		}
		if rows, err := h.opts.Store.SelectRows(ctx, q, t.name, where, args...); err == nil && len(rows) > 0 {
			taken = true
		}
		if !taken {
			return name
		}
	}
	return base + "-kopie-" + newShortID()
}

func fbColumnsOf(ctx context.Context, h *handlers, table string) []string {
	cols, err := h.opts.Store.Columns(ctx, table)
	if err != nil {
		return nil
	}
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = c.Name
	}
	return out
}

// fbFinalID decides the ID a new row gets: the one of the file unless it
// is taken on this server (or fresh is set).
func (h *handlers) fbFinalID(ctx context.Context, q store.Querier, plan *fbPlan, it *fbItem, fresh bool) {
	t := it.t
	old := it.file.Str(t.pk[0])
	if t.pk[0] == "tenant_id" {
		// Rows of a tenant only ever go into the target tenant.
		it.finalID = it.targetTenant
		return
	}
	if t.pk[0] != "id" {
		if it.NewName != "" && t.name == "roles" {
			plan.roleRename[old] = it.NewName
			it.finalID = it.NewName
		} else {
			it.finalID = old
		}
		return
	}
	if !fresh {
		rows, err := h.opts.Store.SelectRows(ctx, q, t.name, "id = ?", old)
		if err == nil && len(rows) == 0 {
			it.finalID = old
			return
		}
	}
	it.finalID = newUUID()
	plan.remap[old] = it.finalID
}

// fbStackVolumes lists the volumes of a stack in the file.
func fbStackVolumes(c *fbContent, stackID string) []string {
	var out []string
	for _, v := range c.Index.Volumes {
		if v.StackID == stackID {
			out = append(out, v.Name)
		}
	}
	return out
}

// fbExplain fills the details of a matched item (no secret values).
func (h *handlers) fbExplain(it *fbItem, file store.Row, fileCh map[string][]store.Row) {
	switch it.t.name {
	case "stacks":
		it.Detail.ComposeLines = fbLineDiff(file.Str("draft_compose"), it.target.Str("draft_compose"))
		it.Detail.EnvValues = fbEnvDiff(file.Str("draft_env"), it.target.Str("draft_env"))
		here := map[string]store.Row{}
		for _, r := range it.targetChildren["stack_secrets"] {
			here[r.Str("name")] = r
		}
		for _, r := range fileCh["stack_secrets"] {
			o, ok := here[r.Str("name")]
			switch {
			case !ok:
				it.Detail.SecretsNew++
			case string(o.Bytes("value")) == string(r.Bytes("value")) && o.Str("vault_entry_id") == r.Str("vault_entry_id"):
				it.Detail.SecretsSame++
			default:
				it.Detail.SecretsChanged++
			}
		}
	case "roles":
		it.Detail.PermsFile = len(fileCh["role_permissions"])
		it.Detail.PermsHere = len(it.targetChildren["role_permissions"])
	}
}

// fbLineDiff counts lines present in only one of the texts.
func fbLineDiff(a, b string) int {
	count := func(s string) map[string]int {
		m := map[string]int{}
		for _, l := range strings.Split(s, "\n") {
			m[strings.TrimRight(l, " \t\r")]++
		}
		return m
	}
	ma, mb := count(a), count(b)
	n := 0
	for l, c := range ma {
		if d := c - mb[l]; d > 0 {
			n += d
		}
	}
	return n
}

// fbEnvDiff counts variables of a .env that differ.
func fbEnvDiff(a, b string) int {
	parse := func(s string) map[string]string {
		m := map[string]string{}
		for _, l := range strings.Split(s, "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			k, v, _ := strings.Cut(l, "=")
			m[strings.TrimSpace(k)] = v
		}
		return m
	}
	ma, mb := parse(a), parse(b)
	n := 0
	for k, v := range ma {
		if mb[k] != v {
			n++
		}
	}
	for k := range mb {
		if _, ok := ma[k]; !ok {
			n++
		}
	}
	return n
}

// fbPlanVolumes decides which volume data is restored.
func (h *handlers) fbPlanVolumes(plan *fbPlan, in fbPlanInput, mapEnv func(string) string) {
	s := in.settings
	add := func(v *fbVolumeItem, fileEnv string) {
		v.EnvID = mapEnv(fileEnv)
		v.EnvName = in.envNames[v.EnvID]
		v.ID = "volume/" + fileEnv + "/" + v.Name
		switch {
		case !s.RestoreData:
			v.Action, v.Reason = fbActSkip, "data_off"
		case v.EnvID == "":
			v.Action, v.Reason = fbActSkip, "env_unmapped"
		case (v.EnvID == cloudTarget || h.slotOf(v.EnvID) != nil) && (v.Bind || v.Source == "snapshot"):
			v.Action, v.Reason = fbActSkip, "cloud_not_supported"
		case v.Source == "snapshot" && v.RepositoryID == "":
			v.Action, v.Reason = fbActSkip, "repository_unmapped"
		default:
			v.Action = fbActNew
			if in.volumeExists != nil {
				exists, err := in.volumeExists(v.EnvID, v.Name, v.Bind)
				if err != nil {
					v.Action, v.Reason = fbActSkip, "env_offline"
					break
				}
				v.Exists = exists
			}
			if v.Exists {
				v.Conflict = &fbConflict{Type: fbConflictVolume, Options: []string{fbChoiceOverwrite, fbChoiceKeep}}
				if r, ok := s.Resolutions[v.ID]; ok && slices.Contains(v.Conflict.Options, r.Choice) {
					v.Conflict.Choice = r.Choice
					if r.Choice == fbChoiceKeep {
						v.Action, v.Reason = fbActSkip, "kept"
					} else {
						v.Action = fbChoiceOverwrite
					}
				} else {
					v.Action = fbActConflict
				}
			}
		}
		plan.Volumes = append(plan.Volumes, v)
	}
	imported := map[string]bool{}
	for sec, t := range in.targets {
		if t != "" {
			imported[sec] = true
		}
	}
	seen := map[string]bool{}
	for _, v := range in.content.Index.Volumes {
		if v.Part == "" || !imported[fbSectionOr(v.Section)] {
			continue
		}
		seen[v.EnvID+"/"+v.Name] = true
		add(&fbVolumeItem{Name: v.Name, Stack: v.Stack, Bind: v.Bind, Source: "file", Size: v.Size, part: v.Part, section: v.Section}, v.EnvID)
	}
	for _, r := range in.content.Index.Snapshots {
		if !imported[fbSectionOr(r.Section)] {
			continue
		}
		repo := s.DataFrom[r.RepositoryID]
		for _, vol := range r.Volumes {
			if seen[r.EnvID+"/"+vol] {
				continue
			}
			seen[r.EnvID+"/"+vol] = true
			stack := ""
			if len(r.Stacks) > 0 {
				stack = strings.Join(r.Stacks, ", ")
			}
			add(&fbVolumeItem{Name: vol, Stack: stack, Source: "snapshot", SnapshotID: r.SnapshotID, RepositoryID: repo,
				Repository: in.repos[repo], section: r.Section}, r.EnvID)
		}
	}
}

func fbSectionOr(s string) string {
	if s == "" {
		return "t0"
	}
	return s
}
