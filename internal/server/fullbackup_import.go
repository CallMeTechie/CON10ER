package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/fullbackup"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// Import of a .c10backup file: Datei → Entsperren → Vorschau → Einspielen
// → Bericht. Until "Einspielen" nothing changes. The data key lives only
// in memory of this session; the passphrase is not kept at all.

// fbUndoWindow is how long an import can be undone with one click.
const fbUndoWindow = 7 * 24 * time.Hour

// fbSessionTTL ends idle import sessions.
const fbSessionTTL = 2 * time.Hour

// Run statuses.
const (
	fbRunFile     = "file"     // file there, not unlocked
	fbRunPreview  = "preview"  // unlocked, preview computed
	fbRunApplying = "running"  // Einspielen runs
	fbRunDone     = "done"     // finished (maybe with notes)
	fbRunFailed   = "failed"   // failed, nothing or partly changed (see report)
	fbRunUndone   = "undone"   // undone
	fbRunCanceled = "canceled" // given up before Einspielen
)

// fbImport is an import session.
type fbImport struct {
	mu sync.Mutex
	// scope is set once when the session opens; run.Scope may only be read
	// under mu (Einspielen holds mu and writes run).
	scope    string
	run      store.FullBackupRun
	path     string
	temp     bool // path is removed with the session
	fh       *os.File
	file     *fullbackup.File
	verify   fullbackup.Verification
	dataKey  []byte
	content  *fbContent
	settings fbPlanSettings
	plan     *fbPlan
	expires  time.Time
	userID   string
	userName string
	// tenant is the target tenant (active tenant of the person importing).
	tenant string
	// platform may import any tenant's file and server files.
	platform bool
	// undoOf is set for the import that undoes another run.
	undoOf string
	steps  []fbStep
	log    strings.Builder
	report fbReport
	// sourceFileID is the file record the import came from ("" for uploads).
	sourceFileID string
	// ownFile: this server wrote the file, unchanged since.
	ownFile bool
	// guard holds the rights of the person who started Einspielen (nil for
	// the restore of a whole server).
	guard *fbGuard
	// server is set for the restore of a whole server.
	server bool
	// setupToken lets the person of a fresh-server restore follow it.
	setupToken string
}

// fbStep is a step of Einspielen.
type fbStep struct {
	Key        string         `json:"key"`
	Status     string         `json:"status"`
	Detail     map[string]any `json:"detail,omitempty"`
	DurationMS int64          `json:"durationMs"`
}

// fbReport is what the person sees after Einspielen.
type fbReport struct {
	Result    *fbApplyResult `json:"result,omitempty"`
	Summary   fbPlanSummary  `json:"summary"`
	Conflicts []fbReportItem `json:"conflicts,omitempty"`
	Notes     []fbNote       `json:"notes,omitempty"`
	Notified  []fbNotified   `json:"notified,omitempty"`
	DNS       []fbDNSCheck   `json:"dns,omitempty"`
	Hosts     []fbHostJoin   `json:"hosts,omitempty"`
	OnlyHere  []fbReportItem `json:"onlyHere,omitempty"`
}

// warnings counts the notes that ask for action (info notes do not).
func (r *fbReport) warnings() int {
	n := 0
	for _, note := range r.Notes {
		if note.Level == "warn" {
			n++
		}
	}
	return n
}

type fbReportItem struct {
	Category string `json:"category"`
	Label    string `json:"label"`
	Choice   string `json:"choice,omitempty"`
	Value    string `json:"value,omitempty"`
	Type     string `json:"type,omitempty"`
}

type fbNote struct {
	Level string         `json:"level"` // warn, info
	Code  string         `json:"code"`
	Args  map[string]any `json:"args,omitempty"`
}

type fbNotified struct {
	Kind  string `json:"kind"` // admins, user, provider
	Name  string `json:"name"`
	Where string `json:"where"` // inbox+mail, mail, audit
	What  string `json:"what"`
}

type fbDNSCheck struct {
	Domain    string   `json:"domain"`
	Addresses []string `json:"addresses"`
	Expected  []string `json:"expected"`
	OK        bool     `json:"ok"`
}

// fbHostJoin is a host that has to connect to the new server (server restore).
type fbHostJoin struct {
	EnvID   string `json:"envId"`
	Name    string `json:"name"`
	Command string `json:"command,omitempty"`
}

func (imp *fbImport) logf(format string, args ...any) {
	fmt.Fprintf(&imp.log, "%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

func (imp *fbImport) close() {
	if imp.fh != nil {
		_ = imp.fh.Close()
		imp.fh = nil
	}
	if imp.temp && imp.path != "" {
		_ = os.Remove(imp.path)
	}
	clear(imp.dataKey)
	imp.dataKey = nil
	imp.content = nil
}

// fbSaveRun stores the session's run record.
func (h *handlers) fbSaveRun(ctx context.Context, imp *fbImport) {
	steps, _ := json.Marshal(imp.steps)
	rep, _ := json.Marshal(imp.report)
	imp.run.Steps, imp.run.Report, imp.run.Log = string(steps), string(rep), imp.log.String()
	wctx, cancel := context.WithTimeout(context.WithoutCancel(store.Unscoped(ctx)), storeWriteTimeout)
	defer cancel()
	if err := h.opts.Store.SaveFullBackupRun(wctx, imp.run); err != nil {
		h.log.Error("saving an import run failed", "error", err)
	}
}

// fbOpenImport starts a session for a file on disk.
func (h *handlers) fbOpenImport(ctx context.Context, p *principal, scope, tenant, path, name string, temp bool, sourceFileID string) (*fbImport, error) {
	f, err := os.Open(path) //nolint:gosec // path built by the server
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	bf, err := fullbackup.Open(f, st.Size())
	if err != nil {
		_ = f.Close()
		return nil, badRequest(errMessage(err))
	}
	v, err := bf.Verify()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	imp := &fbImport{path: path, temp: temp, fh: f, file: bf, verify: v, expires: time.Now().Add(fbSessionTTL), tenant: tenant,
		sourceFileID: sourceFileID}
	if p != nil {
		imp.userID, imp.userName, imp.platform = p.User.ID, p.User.Username, p.Grants.PlatformAdmin()
	}
	kind := "import"
	if scope == store.FullBackupServerScope {
		kind = "server_import"
	}
	imp.scope = scope
	imp.run = store.FullBackupRun{ID: uuid.NewString(), Scope: scope, TenantID: tenant, Kind: kind, Status: fbRunFile, FileName: name,
		FileSHA256: bf.End.SHA256, Steps: "[]", Report: "{}", CreatedBy: imp.userName, CreatedByID: imp.userID, CreatedAt: time.Now().UTC()}
	h.fb.mu.Lock()
	for id, s := range h.fb.sessions {
		// A session that is busy (Einspielen holds mu) is never dropped.
		if !time.Now().After(s.expires) || !s.mu.TryLock() {
			continue
		}
		if s.run.Status != fbRunApplying {
			s.close()
			delete(h.fb.sessions, id)
		}
		s.mu.Unlock()
	}
	h.fbCloseOldestLocked(scope)
	h.fb.sessions[imp.run.ID] = imp
	h.fb.mu.Unlock()
	h.fbSaveRun(ctx, imp)
	return imp, nil
}

// fbSession returns a session of the caller's scope.
func (h *handlers) fbSession(id, scope string) (*fbImport, error) {
	h.fb.mu.Lock()
	defer h.fb.mu.Unlock()
	imp, ok := h.fb.sessions[id]
	if !ok || imp.scope != scope {
		return nil, errStatus(404, "not_found", "Import nicht gefunden oder abgelaufen – bitte die Datei neu öffnen")
	}
	imp.expires = time.Now().Add(fbSessionTTL)
	return imp, nil
}

// fbCheckFile refuses files that cannot be imported here.
func (h *handlers) fbCheckFile(imp *fbImport) error {
	if err := imp.file.CheckCompatible(version.Version, fbSchemaOf); err != nil {
		return errStatus(409, "needs_update", "Bitte zuerst CON10ER aktualisieren: die Datei stammt aus CON10ER "+imp.file.Header.Con10er+
			", dieser Server hat "+version.Version+".")
	}
	if !imp.verify.OK() {
		return errStatus(422, "file_damaged", "Die Datei ist beschädigt oder wurde verändert: "+strings.Join(imp.verify.Problems, "; "))
	}
	kind := imp.file.Header.Kind
	if kind == fullbackup.KindServer && !imp.server {
		return errStatus(403, "server_file", "Server-Sicherungen spielt nur der Betreiber unter Einstellungen › Server ein")
	}
	if kind != fullbackup.KindServer && imp.server {
		return errStatus(422, "not_server_file", "Das ist keine Server-Sicherung")
	}
	return nil
}

func fbSchemaOf(part string) (int, bool) {
	v, ok := fbSchemas[fbPartBase(part)]
	return v, ok
}

// fbUnlock opens the data key and reads the content.
func (h *handlers) fbUnlock(ctx context.Context, imp *fbImport, secret string, local bool) error {
	if err := h.fbCheckFile(imp); err != nil {
		return err
	}
	w := imp.file.Header.Wrap
	var (
		key []byte
		err error
	)
	switch {
	case local:
		key, err = w.UnlockLocally(h.opts.Secrets, imp.file.Header.FileID)
	default:
		var extra []fullbackup.KeySlot
		if w.Mode == fullbackup.WrapKey {
			if k, err := h.fbKey(ctx, imp.run.Scope); err == nil && k.Fingerprint() == w.KeyID {
				extra = k.Slots
			}
		}
		key, err = w.Unlock(secret, extra...)
	}
	if err != nil {
		if errors.Is(err, fullbackup.ErrWrongSecret) {
			return errStatus(403, "wrong_secret", "Passphrase oder Wiederherstellungscode passt nicht")
		}
		return badRequest(errMessage(err))
	}
	if err := imp.file.CheckDataKey(key); err != nil {
		return errStatus(403, "wrong_secret", "Passphrase oder Wiederherstellungscode passt nicht")
	}
	limit := fbMaxContentUploaded
	if local || imp.platform || imp.server || imp.ownFile {
		limit = fbMaxContent
	}
	content, err := fbReadContent(imp.file, key, limit)
	if errors.Is(err, errFbContent) {
		return errStatus(413, "content_too_large", "In der Datei steckt zu viel Konfiguration, um sie als Mandant einzuspielen. Bitte den Betreiber darum.")
	}
	if err != nil {
		return errStatus(422, "file_damaged", "Die Datei lässt sich nicht lesen: "+errMessage(err))
	}
	// A tenant admin imports only files of the own tenant.
	if !imp.platform && !imp.server && len(content.Sections) > 0 {
		t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), imp.tenant)
		if err != nil {
			return err
		}
		ft := content.Sections[0].Tenant
		if ft.ID != t.ID && ft.Slug != t.Slug {
			return errStatus(403, "foreign_tenant", "Die Datei gehört dem Mandanten „"+ft.Name+"“ – fremde Mandanten spielt nur der Betreiber ein")
		}
	}
	imp.dataKey, imp.content = key, content
	imp.settings = h.fbDefaultSettings(ctx, imp)
	return nil
}

// fbReadContent reads the index and every category of a file, at most limit
// bytes in all.
func fbReadContent(f *fullbackup.File, key []byte, limit int64) (*fbContent, error) {
	c := &fbContent{}
	for _, p := range f.Header.Parts {
		base := fbPartBase(p.Name)
		if base == "data" {
			continue
		}
		r, err := f.Part(p.Name, key)
		if err != nil {
			return nil, err
		}
		r = limitContent{r, &limit}
		switch p.Name {
		case "index":
			if err := readJSONPart(r, base, p.Schema, &c.Index); err != nil {
				return nil, err
			}
		case "server":
			c.Server = &fbServerContent{}
			if err := readJSONPart(r, base, p.Schema, c.Server); err != nil {
				return nil, err
			}
		default:
			secID, _, _ := strings.Cut(p.Name, "/")
			if _, known := fbSchemas[base]; !known {
				// Unknown part of a newer minor version: skipped, named in the report.
				_, _ = io.Copy(io.Discard, r)
				continue
			}
			cat := &fbCategory{}
			if err := readJSONPart(r, base, p.Schema, cat); err != nil {
				return nil, err
			}
			sec := c.section(secID)
			if sec == nil {
				sec = &fbSection{ID: secID, Cats: map[string]*fbCategory{}}
				c.Sections = append(c.Sections, sec)
			}
			sec.Cats[base] = cat
		}
	}
	for _, s := range c.Sections {
		for _, info := range c.Index.Sections {
			if info.ID == s.ID {
				s.Tenant = info.Tenant
			}
		}
	}
	slices.SortFunc(c.Sections, func(a, b *fbSection) int { return strings.Compare(a.ID, b.ID) })
	return c, nil
}

// fbDefaultSettings proposes the mapping: same host, else the host of the
// same name, else the only host of the tenant.
func (h *handlers) fbDefaultSettings(ctx context.Context, imp *fbImport) fbPlanSettings {
	ctx = store.Unscoped(ctx)
	s := fbPlanSettings{Mode: fbModeReplace, Environments: map[string]string{}, Tenants: map[string]string{}, DataFrom: map[string]string{},
		Resolutions: map[string]fbResolution{}, NotifyUsers: map[string]bool{}, RestoreData: true, StartStacks: true}
	c := imp.content
	all, _ := h.opts.Store.ListTenants(ctx)
	if imp.server {
		for _, sec := range c.Sections {
			s.Tenants[sec.ID] = sec.Tenant.ID
		}
	} else if len(c.Sections) > 0 {
		s.Tenants[c.Sections[0].ID] = imp.tenant
		for _, sec := range c.Sections[1:] {
			for _, t := range all {
				if t.ParentID == imp.tenant && (t.Slug == sec.Tenant.Slug || t.ID == sec.Tenant.ID) {
					s.Tenants[sec.ID] = t.ID
				}
			}
		}
	}
	envs, _ := h.opts.Store.ListEnvironments(ctx)
	for _, ref := range c.Index.Environments {
		target := s.Tenants[fbSectionOfTenant(c, ref.TenantID)]
		if imp.server {
			s.Environments[ref.ID] = ref.ID
			continue
		}
		cloud := false
		if h.opts.Cloud.Enabled {
			_, cloud = h.cloudOf(ctx, target)
		}
		var mine []store.Environment
		for _, e := range envs {
			if e.TenantID == target {
				mine = append(mine, e)
			}
		}
		switch {
		case slices.ContainsFunc(mine, func(e store.Environment) bool { return e.ID == ref.ID }):
			s.Environments[ref.ID] = ref.ID
		case slices.ContainsFunc(mine, func(e store.Environment) bool { return strings.EqualFold(e.Name, ref.Name) }):
			i := slices.IndexFunc(mine, func(e store.Environment) bool { return strings.EqualFold(e.Name, ref.Name) })
			s.Environments[ref.ID] = mine[i].ID
		case cloud && (ref.Kind == store.EnvironmentCloud || len(mine) == 0):
			s.Environments[ref.ID] = h.fbCloudEnv(ctx, target)
		case len(mine) == 1:
			s.Environments[ref.ID] = mine[0].ID
		default:
			s.Environments[ref.ID] = ""
		}
	}
	repos, _ := h.opts.Store.ListBackupRepositories(ctx)
	if !imp.server {
		// Only targets of the tenants imported into: a file must not find out
		// or use those of others.
		tenantOf := h.fbRepoTenants(ctx)
		repos = slices.DeleteFunc(repos, func(r store.BackupRepository) bool {
			t := tenantOf[r.ID]
			for _, to := range s.Tenants {
				if to != "" && to == t {
					return false
				}
			}
			return true
		})
	}
	for _, r := range c.Index.Snapshots {
		if _, ok := s.DataFrom[r.RepositoryID]; ok {
			continue
		}
		s.DataFrom[r.RepositoryID] = ""
		for _, repo := range repos {
			if repo.ID == r.RepositoryID {
				s.DataFrom[r.RepositoryID] = repo.ID
				break
			}
			if strings.EqualFold(repo.Name, r.RepositoryName) {
				s.DataFrom[r.RepositoryID] = repo.ID
			}
		}
	}
	return s
}

func fbSectionOfTenant(c *fbContent, tenantID string) string {
	for _, s := range c.Sections {
		if s.Tenant.ID == tenantID {
			return s.ID
		}
	}
	return "t0"
}

// fbPlanInputFor builds the input of a plan for a session.
func (h *handlers) fbPlanInputFor(ctx context.Context, imp *fbImport) fbPlanInput {
	ctx = store.Unscoped(ctx)
	in := fbPlanInput{content: imp.content, settings: imp.settings, userID: imp.userID, userName: imp.userName,
		targets: imp.settings.Tenants, envNames: map[string]string{}, repos: map[string]string{}}
	envs, _ := h.opts.Store.ListEnvironments(ctx)
	for _, e := range envs {
		in.envNames[e.ID] = e.Name
	}
	in.envNames[cloudTarget] = store.CloudSlotName
	repos, _ := h.opts.Store.ListBackupRepositories(ctx)
	for _, r := range repos {
		in.repos[r.ID] = r.Name
	}
	in.volumeExists = func(envID, name string, bind bool) (bool, error) {
		if bind {
			return true, nil
		}
		if envID == cloudTarget {
			return false, nil
		}
		c, _, err := h.engine(ctx, envID)
		if err != nil {
			return false, err
		}
		return h.backupHost(c).VolumeExists(ctx, name)
	}
	return in
}

// fbPreview computes the plan of a session.
func (h *handlers) fbPreview(ctx context.Context, imp *fbImport) error {
	plan, err := h.fbComputePlan(ctx, nil, h.fbPlanInputFor(ctx, imp))
	if err != nil {
		return err
	}
	imp.plan = plan
	imp.run.Mode = imp.settings.Mode
	if imp.run.Status == fbRunFile {
		imp.run.Status = fbRunPreview
	}
	return nil
}

// fbStartApply checks the plan and runs Einspielen in the background.
func (h *handlers) fbStartApply(ctx context.Context, imp *fbImport, checkpoint bool) error {
	if imp.plan == nil || imp.content == nil {
		return errStatus(409, "not_unlocked", "Die Datei ist noch nicht entsperrt")
	}
	if imp.run.Status != fbRunPreview {
		return errStatus(409, "wrong_state", "Dieser Import läuft schon oder ist abgeschlossen")
	}
	// Checked again with what holds now, also when no plan was ever sent.
	if !imp.server {
		p, err := requireAccount(ctx)
		if err != nil {
			return err
		}
		if imp.settings, err = h.fbValidateSettings(ctx, imp, imp.settings); err != nil {
			return err
		}
		imp.guard = h.fbNewGuard(p, imp.undoOf != "")
	}
	// The preview is computed again: nothing may have changed unseen.
	if err := h.fbPreview(ctx, imp); err != nil {
		return err
	}
	if imp.plan.Summary.Open > 0 {
		return errStatus(409, "open_conflicts", fmt.Sprintf("Erst %d offene Konflikte entscheiden", imp.plan.Summary.Open))
	}
	if err := h.cloudCheckNewUsers(ctx, imp.run.TenantID, imp.plan.newPeople()); err != nil {
		return err
	}
	if err := h.fbPlaceStacks(ctx, imp); err != nil {
		return err
	}
	scope := imp.run.Scope
	if err := h.fbClaim(scope, "Import"); err != nil {
		return err
	}
	imp.run.Status = fbRunApplying
	imp.steps = []fbStep{}
	keys := []string{"checkpoint", "vault", "users", "data", "stacks", "domains", "other", "check"}
	if imp.server {
		keys = append([]string{"server"}, keys[1:]...)
		checkpoint = false
	}
	for _, k := range keys {
		if k == "checkpoint" && !checkpoint {
			continue
		}
		imp.steps = append(imp.steps, fbStep{Key: k, Status: "pending"})
	}
	h.fbSaveRun(ctx, imp)
	h.fb.wg.Add(1)
	bctx := context.WithoutCancel(ctx)
	go func() {
		defer h.fb.wg.Done()
		defer h.fbRelease(scope)
		h.fbRunApply(bctx, imp, checkpoint)
	}()
	return nil
}

func (imp *fbImport) step(key string) *fbStep {
	for i := range imp.steps {
		if imp.steps[i].Key == key {
			return &imp.steps[i]
		}
	}
	imp.steps = append(imp.steps, fbStep{Key: key, Status: "pending"})
	return &imp.steps[len(imp.steps)-1]
}

// fbRunApply is Einspielen: checkpoint, database, data, stacks, domains,
// final check, report, notifications.
func (h *handlers) fbRunApply(ctx context.Context, imp *fbImport, checkpoint bool) {
	imp.mu.Lock()
	defer imp.mu.Unlock()
	// A finished import keeps only its record: the data key leaves memory.
	defer func() {
		h.fb.mu.Lock()
		delete(h.fb.sessions, imp.run.ID)
		h.fb.mu.Unlock()
		imp.close()
	}()
	ctx = store.Unscoped(ctx)
	if imp.userID != "" {
		if u, err := h.opts.Store.GetUser(ctx, imp.userID); err == nil {
			ctx = withActorUser(ctx, u)
		}
	}
	plan, s := imp.plan, imp.settings
	imp.logf("import  start  mode=%s  file=%s", s.Mode, shortSum(imp.run.FileSHA256))
	timed := func(key string, fn func(st *fbStep) error) error {
		st := imp.step(key)
		st.Status = "running"
		h.fbSaveRun(ctx, imp)
		start := time.Now()
		err := fn(st)
		st.DurationMS = time.Since(start).Milliseconds()
		switch {
		case err != nil:
			st.Status = "failed"
			if st.Detail == nil {
				st.Detail = map[string]any{}
			}
			st.Detail["error"] = errMessage(err)
		case st.Status == "running":
			st.Status = "ok"
		}
		h.fbSaveRun(ctx, imp)
		return err
	}
	fail := func(err error) {
		imp.run.Status, imp.run.Error = fbRunFailed, truncate(errMessage(err), 1000)
		now := time.Now().UTC()
		imp.run.FinishedAt = &now
		imp.logf("fail    %s", imp.run.Error)
		imp.report.Summary = plan.Summary
		h.fbSaveRun(ctx, imp)
		h.fbAuditImport(ctx, imp, outcomeFailure)
	}
	if checkpoint {
		err := timed("checkpoint", func(st *fbStep) error {
			rec, err := h.fbCheckpoint(ctx, imp)
			if err != nil {
				return err
			}
			imp.run.CheckpointID = rec.ID
			until := time.Now().Add(fbUndoWindow).UTC()
			imp.run.UndoUntil = &until
			st.Detail = map[string]any{"name": rec.Name, "size": rec.Size}
			imp.logf("ok      checkpoint  %s", humanBytes(rec.Size))
			return nil
		})
		if err != nil {
			fail(fmt.Errorf("sicherungspunkt: %w", err))
			return
		}
	}
	if imp.server {
		if err := timed("server", func(st *fbStep) error { return h.fbServerBefore(ctx, imp, st) }); err != nil {
			fail(fmt.Errorf("server-Einstellungen: %w", err))
			return
		}
	}
	if imp.guard != nil {
		imp.guard.before(ctx, plan)
	}
	// Stacks that disappear are taken down first.
	for _, it := range plan.Items {
		if imp.guard != nil && imp.guard.skip[it] != nil {
			continue
		}
		if it.Action == fbActDelete && it.Table == "stacks" {
			h.fbStackDown(ctx, it.target, imp)
		}
	}
	var res *fbApplyResult
	err := timed("vault", func(st *fbStep) error {
		var err error
		res, err = h.fbApplyDB(ctx, plan, s, imp.guard, imp.run.ID)
		if err != nil {
			return err
		}
		st.Detail = fbStepCounts(res, fbCatVault)
		imp.logf("ok      vault  +%d ~%d  (Werte nicht geloggt)", len(res.Created[fbCatVault]), len(res.Replaced[fbCatVault]))
		return nil
	})
	if err != nil {
		fail(err)
		return
	}
	imp.report.Result = res
	if imp.server {
		if err := h.fbServerAfter(ctx, imp); err != nil {
			imp.report.Notes = append(imp.report.Notes, fbNote{Level: "warn", Code: "server_bindings", Args: map[string]any{"error": errMessage(err)}})
		}
	}
	_ = timed("users", func(st *fbStep) error {
		st.Detail = fbStepCounts(res, fbCatUsers)
		imp.logf("ok      users  +%d ~%d", len(res.Created[fbCatUsers]), len(res.Replaced[fbCatUsers]))
		return nil
	})
	dataOK := true
	_ = timed("data", func(st *fbStep) error {
		n, bytes, err := h.fbRestoreData(ctx, imp, st)
		dataOK = err == nil
		st.Detail = map[string]any{"volumes": n, "bytes": bytes}
		if err != nil {
			st.Status = "warn"
			st.Detail["error"] = errMessage(err)
			imp.report.Notes = append(imp.report.Notes, fbNote{Level: "warn", Code: "data_failed", Args: map[string]any{"error": errMessage(err)}})
		}
		return nil
	})
	_ = timed("stacks", func(st *fbStep) error {
		h.fbProtectApps(ctx, imp, res, dataOK)
		started, failed := h.fbStartStacks(ctx, imp, res)
		st.Detail = map[string]any{"started": started, "failed": failed, "created": res.Created[fbCatStacks], "replaced": res.Replaced[fbCatStacks]}
		if len(failed) > 0 {
			st.Status = "warn"
			for _, f := range failed {
				imp.report.Notes = append(imp.report.Notes, fbNote{Level: "warn", Code: "stack_failed", Args: map[string]any{"stack": f}})
			}
		}
		return nil
	})
	_ = timed("domains", func(st *fbStep) error {
		checks := h.fbDomainsAfterImport(ctx, imp, plan)
		imp.report.DNS = checks
		bad := 0
		for _, c := range checks {
			if !c.OK {
				bad++
				imp.logf("warn    acme %s  DNS %s ≠ %s  neuer Versuch alle 15 Min", c.Domain, strings.Join(c.Addresses, ","),
					strings.Join(c.Expected, ","))
				imp.report.Notes = append(imp.report.Notes, fbNote{Level: "warn", Code: "dns_mismatch",
					Args: map[string]any{"domain": c.Domain, "addresses": c.Addresses, "expected": c.Expected}})
			}
		}
		st.Detail = map[string]any{"created": res.Created[fbCatDomains], "replaced": res.Replaced[fbCatDomains], "dnsPending": bad}
		if bad > 0 {
			st.Status = "warn"
		}
		return nil
	})
	_ = timed("other", func(st *fbStep) error {
		d := map[string]any{}
		for _, cat := range []string{fbCatNotifications, fbCatSchedules, fbCatBackup, fbCatSettings, fbCatMonitoring} {
			d[cat] = fbStepCounts(res, cat)
		}
		st.Detail = d
		imp.logf("ok      schedules +%d  policies +%d", len(res.Created[fbCatSchedules]), len(res.Created[fbCatBackup]))
		return nil
	})
	_ = timed("check", func(st *fbStep) error {
		running, total := h.fbFinalCheck(ctx, res)
		st.Detail = map[string]any{"running": running, "total": total}
		imp.logf("ok      health %d/%d", running, total)
		if running < total {
			st.Status = "warn"
		}
		return nil
	})
	for _, it := range plan.Items {
		if it.Conflict != nil && it.Conflict.Choice != "" {
			imp.report.Conflicts = append(imp.report.Conflicts, fbReportItem{Category: it.Category, Label: it.Label, Choice: it.Conflict.Choice,
				Value: it.Conflict.Value, Type: it.Conflict.Type})
			if it.Conflict.Type == fbConflictRoute && it.Conflict.Choice == fbChoiceFile {
				imp.report.Notes = append(imp.report.Notes, fbNote{Level: "info", Code: "stack_lost_domain",
					Args: map[string]any{"stack": it.Conflict.Owner, "domain": it.Label}})
			}
		}
	}
	for _, v := range plan.Volumes {
		if v.Conflict != nil && v.Conflict.Choice != "" {
			imp.report.Conflicts = append(imp.report.Conflicts, fbReportItem{Category: "data", Label: v.Name, Choice: v.Conflict.Choice,
				Type: v.Conflict.Type})
		}
	}
	for _, it := range plan.OnlyHere {
		imp.report.OnlyHere = append(imp.report.OnlyHere, fbReportItem{Category: it.Category, Label: it.Label})
	}
	for _, r := range res.Refused {
		imp.logf("warn    %s %q nicht eingespielt: %s", r.Kind, r.Label, r.Reason)
		imp.report.Notes = append(imp.report.Notes, fbNote{Level: "warn", Code: "import_refused",
			Args: map[string]any{"category": r.Category, "label": r.Label, "reason": r.Reason}})
	}
	for _, it := range plan.Items {
		if it.draftOnly {
			imp.report.Notes = append(imp.report.Notes, fbNote{Level: "warn", Code: "import_draft_only", Args: map[string]any{"stack": it.Label}})
		}
	}
	for _, w := range res.Warnings {
		code, arg, _ := strings.Cut(w, ":")
		imp.report.Notes = append(imp.report.Notes, fbNote{Level: "warn", Code: code, Args: map[string]any{"label": arg}})
	}
	imp.report.Summary = plan.Summary
	if imp.server {
		h.fbServerReport(ctx, imp)
	}
	if imp.undoOf != "" {
		if orig, err := h.opts.Store.GetFullBackupRun(ctx, imp.undoOf); err == nil {
			now := time.Now().UTC()
			orig.Status, orig.UndoneAt = fbRunUndone, &now
			_ = h.opts.Store.SaveFullBackupRun(ctx, orig)
		}
	}
	imp.run.Status = fbRunDone
	now := time.Now().UTC()
	imp.run.FinishedAt = &now
	imp.logf("import  fertig  %d Hinweis(e)", imp.report.warnings())
	if imp.undoOf == "" {
		h.fbNotifyImport(ctx, imp, res)
	}
	h.fbSaveRun(ctx, imp)
	h.fbAuditImport(ctx, imp, outcomeSuccess)
}

func withActorUser(ctx context.Context, u store.User) context.Context {
	return context.WithValue(ctx, ctxPrincipal, &principal{User: u})
}

func shortSum(s string) string {
	if len(s) < 12 {
		return s
	}
	return s[:4] + "…" + s[len(s)-4:]
}

func fbStepCounts(res *fbApplyResult, cat string) map[string]any {
	return map[string]any{"created": len(res.Created[cat]), "replaced": len(res.Replaced[cat]), "deleted": len(res.Deleted[cat]),
		"createdLabels": fbNonNil(res.Created[cat]), "replacedLabels": fbNonNil(res.Replaced[cat])}
}

// fbNonNil keeps JSON arrays as [] instead of null.
func fbNonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// fbCheckpoint saves the target tenant before an import, encrypted with
// this installation's key, for "Rückgängig".
func (h *handlers) fbCheckpoint(ctx context.Context, imp *fbImport) (store.FullBackupFile, error) {
	var cats []string
	for _, sec := range imp.content.Sections {
		for c := range sec.Cats {
			if c != fbCatAudit && !slices.Contains(cats, c) {
				cats = append(cats, c)
			}
		}
	}
	if imp.settings.Categories != nil {
		cats = slices.DeleteFunc(cats, func(c string) bool { return !slices.Contains(imp.settings.Categories, c) })
	}
	tenant := imp.settings.Tenants["t0"]
	if tenant == "" {
		tenant = imp.tenant
	}
	req := fbExportRequest{Scope: imp.run.Scope, TenantID: tenant, Kind: "checkpoint", Origin: "checkpoint", Categories: cats,
		Wrap: fullbackup.WrapLocal, Destination: "local", CreatedBy: imp.userName, CreatedByID: imp.userID}
	rec, err := h.fbNewRecord(ctx, req)
	if err != nil {
		return rec, err
	}
	return h.fbRunExport(ctx, req, rec)
}

// fbStackDown takes a stack down before its row is deleted.
func (h *handlers) fbStackDown(ctx context.Context, row store.Row, imp *fbImport) {
	if h.opts.Compose == nil {
		return
	}
	st, err := h.opts.Store.GetStack(ctx, row.Str("id"))
	if err != nil {
		return
	}
	e, err := h.opts.Store.GetEnvironment(ctx, st.EnvironmentID)
	if err != nil {
		return
	}
	if isSlot(e) {
		// Tried again until it is gone; the volumes stay.
		if err := h.removeCloudStack(ctx, st, e, false); err != nil {
			imp.logf("warn    stack %s down: %s", st.Name, errMessage(err))
		}
		return
	}
	host, err := h.dockerHostFor(e)
	if err != nil {
		return
	}
	proj, err := h.activeProject(ctx, st)
	if err != nil {
		return
	}
	dctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := h.opts.Compose.Run(dctx, host, proj, &liveOp{}, "down", "--remove-orphans"); err != nil {
		imp.logf("warn    stack %s down: %s", st.Name, errMessage(err))
	} else {
		imp.logf("ok      stack %s  compose down", st.Name)
	}
}

// fbRestoreData brings back volume data: from the file or from snapshots.
func (h *handlers) fbRestoreData(ctx context.Context, imp *fbImport, st *fbStep) (int, int64, error) {
	var (
		n     int
		bytes int64
		errs  []string
	)
	for _, v := range imp.plan.Volumes {
		if v.Action != fbActNew && v.Action != fbChoiceOverwrite {
			continue
		}
		err := imp.guard.checkVolume(ctx, v)
		if err != nil {
			imp.logf("fail    restore %s: %s", v.Name, errMessage(err))
			errs = append(errs, v.Name+": "+errMessage(err))
			continue
		}
		switch v.Source {
		case "file":
			var size int64
			size, err = h.fbRestoreFromFile(ctx, imp, v)
			bytes += size
		default:
			err = h.fbRestoreFromSnapshot(ctx, imp, v)
		}
		if err != nil {
			imp.logf("fail    restore %s: %s", v.Name, errMessage(err))
			errs = append(errs, v.Name+": "+errMessage(err))
			continue
		}
		n++
		imp.logf("ok      restore %s", v.Name)
		st.Detail = map[string]any{"volumes": n, "bytes": bytes}
		h.fbSaveRun(ctx, imp)
	}
	if len(errs) > 0 {
		return n, bytes, errors.New(strings.Join(errs, "; "))
	}
	return n, bytes, nil
}

// fbRestoreFromFile decrypts a data part to a temporary tar file and
// unpacks it into the volume (cleared first when overwritten).
func (h *handlers) fbRestoreFromFile(ctx context.Context, imp *fbImport, v *fbVolumeItem) (int64, error) {
	dir, err := h.fbDir("work")
	if err != nil {
		return 0, err
	}
	tmp := filepath.Join(dir, uuid.NewString()+".tar")
	defer func() { _ = os.Remove(tmp) }()
	r, err := imp.file.Part(v.part, imp.dataKey)
	if err != nil {
		return 0, err
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // path built by the server
	if err != nil {
		return 0, err
	}
	size, err := io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	c, _, err := h.engine(ctx, v.EnvID)
	if err != nil {
		return 0, err
	}
	host := h.backupHost(c)
	_ = c
	if !v.Bind {
		exists, err := host.VolumeExists(ctx, v.Name)
		if err != nil {
			return 0, err
		}
		if !exists {
			if err := host.CreateVolume(ctx, v.Name, map[string]string{"io.con10er.restored-from": "c10backup"}); err != nil {
				return 0, err
			}
		}
	}
	script := "tar -xf /in/data.tar -C /restore"
	var hooks []restic.Hook
	if v.Action == fbChoiceOverwrite {
		script = "find /restore -mindepth 1 -delete && " + script
		if !v.Bind {
			// Containers using the volume stop while it is overwritten.
			names, err := host.ContainersUsing(ctx, v.Name)
			if err != nil {
				return 0, err
			}
			for _, n := range names {
				hooks = append(hooks, restic.Hook{When: restic.HookBefore, Kind: restic.HookStop, Container: n})
			}
		}
	}
	m := backup.Mount{Volume: !v.Bind, Source: v.Name, Target: "/restore"}
	err = backup.WithHooks(ctx, host, hooks, imp.logf, func(ctx context.Context) error {
		return h.fbHelper(ctx, v.EnvID, []backup.Mount{m}, []backup.File{{Path: "/in/data.tar", Source: tmp}}, backup.RestoreCaps,
			[]string{"sh", "-c", script}, io.Discard)
	})
	return size, err
}

// fbRestoreFromSnapshot restores a volume from the snapshot of a policy
// with a restore job and waits for it.
func (h *handlers) fbRestoreFromSnapshot(ctx context.Context, imp *fbImport, v *fbVolumeItem) error {
	t := restoreTarget{RepositoryID: v.RepositoryID, SnapshotID: v.SnapshotID, SourcePath: backup.DataDir + "/" + v.Name}
	if v.Exists {
		t.InPlace, t.Confirm, t.StopContainers = true, true, true
	} else {
		t.TargetVolume = v.Name
	}
	raw, _ := json.Marshal(t)
	k := h.kinds[jobBackupRestore]
	actx := withActor(ctx, actor{Type: "user", Name: imp.userName})
	norm, lock, err := k.prepare(actx, v.EnvID, raw)
	if err != nil {
		return err
	}
	j, err := h.runner.Enqueue(actx, jobs.Spec{Type: jobBackupRestore, EnvironmentID: v.EnvID, Target: norm, LockKey: lock, MaxAttempts: 1,
		CreatedBy: imp.userName, ActorType: "user"})
	if err != nil {
		return err
	}
	imp.logf("restic restore %s… %s", shortSnap(v.SnapshotID), v.Name)
	for !jobDone(j.Status) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		if j, err = h.opts.Store.GetJob(ctx, j.ID); err != nil {
			return err
		}
	}
	if j.Status != store.JobSucceeded {
		return fmt.Errorf("wiederherstellung fehlgeschlagen: %s", j.Error)
	}
	return nil
}

// fbStartStacks deploys the imported stacks that were running in the file.
func (h *handlers) fbStartStacks(ctx context.Context, imp *fbImport, res *fbApplyResult) (started, failed []string) {
	if !imp.settings.StartStacks || h.opts.Compose == nil {
		return nil, nil
	}
	for _, id := range res.stacks {
		st, err := h.opts.Store.GetStack(ctx, id)
		if err != nil || st.ActiveRevision == nil {
			continue
		}
		e, err := h.opts.Store.GetEnvironment(ctx, st.EnvironmentID)
		if err != nil || !imp.guard.mayDeploy(ctx, e.TenantID, e.ID) {
			continue
		}
		rev, err := h.opts.Store.GetStackRevision(ctx, st.ID, *st.ActiveRevision)
		if err != nil {
			continue
		}
		_, live, err := h.deploy(ctx, st, e, deployment{kind: "deploy", compose: rev.Compose, env: rev.Env, comment: "Import " + imp.run.FileName})
		if err == nil {
			select {
			case <-live.done:
				err = live.err
			case <-time.After(30 * time.Minute):
				err = errors.New("zeitüberschreitung")
			}
		}
		if err != nil {
			imp.logf("fail    stack %s  compose up: %s", st.Name, errMessage(err))
			failed = append(failed, st.Name)
			continue
		}
		imp.logf("ok      stack %s  compose up -d", st.Name)
		started = append(started, st.Name)
		h.kickRoutes(st.EnvironmentID)
	}
	return started, failed
}

// fbDomainsAfterImport syncs the routes and checks whether the imported
// domains point to this server (certificates are issued once they do).
func (h *handlers) fbDomainsAfterImport(ctx context.Context, imp *fbImport, plan *fbPlan) []fbDNSCheck {
	changed := false
	var domains []string
	for _, it := range plan.Items {
		if it.Table == "dns_zones" && (it.Action == fbActNew || it.Action == fbActReplace) {
			h.kickDNS()
		}
		if it.Table != "proxy_routes" || (it.Action != fbActNew && it.Action != fbActReplace) {
			continue
		}
		changed = true
		host := it.file.Str("hostname")
		if it.NewName != "" {
			host = it.NewName
		}
		if host != "" && !slices.Contains(domains, host) {
			domains = append(domains, host)
		}
		imp.logf("route   %s → %s", host, it.Detail.Target)
	}
	if changed {
		h.kickEdge()
		h.kickRoutes("")
	}
	var expected []string
	tenant := imp.settings.Tenants["t0"]
	if v4, v6, ok := h.ingressTargets(ctx, tenant); ok {
		for _, a := range []string{v4, v6} {
			if a != "" {
				expected = append(expected, a)
			}
		}
	}
	return fbCheckDNS(ctx, domains, expected)
}

// fbCheckDNS resolves domains and compares them with the expected addresses.
func fbCheckDNS(ctx context.Context, domains, expected []string) []fbDNSCheck {
	if expected == nil {
		expected = []string{}
	}
	var out []fbDNSCheck
	for _, d := range domains {
		c := fbDNSCheck{Domain: d, Expected: expected, Addresses: []string{}}
		lctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		addrs, err := net.DefaultResolver.LookupHost(lctx, d)
		cancel()
		if err == nil {
			c.Addresses = addrs
		}
		c.OK = len(expected) == 0 && len(addrs) > 0
		for _, a := range addrs {
			if slices.Contains(expected, a) {
				c.OK = true
			}
		}
		out = append(out, c)
	}
	return out
}

// fbFinalCheck counts the running containers of the imported stacks.
func (h *handlers) fbFinalCheck(ctx context.Context, res *fbApplyResult) (running, total int) {
	for _, id := range res.stacks {
		st, err := h.opts.Store.GetStack(ctx, id)
		if err != nil || st.ActiveRevision == nil {
			continue
		}
		cs, err := h.projectContainers(ctx, st.EnvironmentID, st.Name)
		if err != nil {
			continue
		}
		for _, c := range cs {
			total++
			if c.State == "running" {
				running++
			}
		}
	}
	return running, total
}

func (h *handlers) fbAuditImport(ctx context.Context, imp *fbImport, outcome string) {
	action := "fullbackup.import"
	switch {
	case imp.undoOf != "":
		action = "fullbackup.undo"
	case imp.server:
		action = "fullbackup.server.restore"
	}
	d := map[string]any{"file": imp.run.FileName, "sha256": imp.run.FileSHA256, "mode": imp.settings.Mode, "run": imp.run.ID,
		"new": imp.report.Summary.New, "replaced": imp.report.Summary.Replace, "deleted": imp.report.Summary.Delete,
		"conflicts": imp.report.Summary.Conflicts, "checkpoint": imp.run.CheckpointID}
	if imp.undoOf != "" {
		d["undoOf"] = imp.undoOf
	}
	if imp.run.Error != "" {
		d["error"] = imp.run.Error
	}
	h.audit(ctx, auditEntry{Action: action, ResourceType: "fullbackup", ResourceID: imp.run.ID, ResourceName: imp.run.FileName,
		Outcome: outcome, Details: d, TenantID: imp.settings.Tenants["t0"]})
}

// humanBytes formats a size for the log, e.g. "2,3 MB".
func humanBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return strings.Replace(fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp]), ".", ",", 1)
}
