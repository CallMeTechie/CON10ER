package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/fullbackup"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// fbState is the Komplettsicherung's state in memory.
type fbState struct {
	mu       sync.Mutex
	sessions map[string]*fbImport // import sessions by run ID
	busy     map[string]string    // scope → what runs (one export or import at a time)
	// setupRuns lets the person who restored a fresh server follow the
	// restore with the (then used up) setup token.
	setupRuns map[string]string
	spools    map[string]*fbSpool // files to import, by path
	wg        sync.WaitGroup
	// now is replaced by tests.
	now func() time.Time
	// forget removes a file from its backup target (replaced by tests).
	forget func(ctx context.Context, f store.FullBackupFile) error
}

func (h *handlers) startFullBackup() {
	h.fb = &fbState{sessions: map[string]*fbImport{}, busy: map[string]string{}, setupRuns: map[string]string{}, spools: map[string]*fbSpool{}, now: time.Now,
		forget: h.fbForget}
	if h.opts.Store == nil {
		return
	}
	if err := h.opts.Store.FailRunningFullBackups(h.bg, time.Now()); err != nil {
		h.log.Error("recover full backups", "error", err)
	}
	if h.opts.JobsDisabled {
		return
	}
	h.loops.Add(1)
	go func() { defer h.loops.Done(); h.fbLoop(h.bg) }()
}

// fbClaim marks a scope busy; it fails while another export or import runs.
func (h *handlers) fbClaim(scope, what string) error {
	h.fb.mu.Lock()
	defer h.fb.mu.Unlock()
	if cur, ok := h.fb.busy[scope]; ok {
		return errStatus(409, "busy", "Es läuft gerade schon etwas: "+cur)
	}
	h.fb.busy[scope] = what
	return nil
}

func (h *handlers) fbRelease(scope string) {
	h.fb.mu.Lock()
	delete(h.fb.busy, scope)
	h.fb.mu.Unlock()
}

// fbDir returns (and creates) a directory below <data>/fullbackup.
func (h *handlers) fbDir(sub string) (string, error) {
	dir := filepath.Join(h.dataDir(), "fullbackup", sub)
	return dir, os.MkdirAll(dir, 0o700)
}

const settingFBSigningKey = "fullbackup.signing_key"

const fbSigningAAD = "fullbackup/signing-key"

// fbSigningKey returns the Ed25519 key of this installation that signs
// backup files, creating it on first use.
func (h *handlers) fbSigningKey(ctx context.Context) (ed25519.PrivateKey, error) {
	ctx = store.Unscoped(ctx)
	if raw, err := h.opts.Store.GetSetting(ctx, settingFBSigningKey); err == nil && raw != "" {
		sealed, err := base64.StdEncoding.DecodeString(raw)
		if err == nil {
			if seed, err := h.opts.Secrets.Open(sealed, fbSigningAAD); err == nil && len(seed) == ed25519.SeedSize {
				return ed25519.NewKeyFromSeed(seed), nil
			}
		}
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.SetSetting(ctx, settingFBSigningKey,
		base64.StdEncoding.EncodeToString(h.opts.Secrets.Seal(priv.Seed(), fbSigningAAD))); err != nil {
		return nil, err
	}
	return priv, nil
}

// fbExportRequest describes a file to write.
type fbExportRequest struct {
	Scope    string
	TenantID string
	Kind     string // tenant, partial, server, checkpoint
	Origin   string // auto, manual, checkpoint
	// Categories limits a tenant file (nil: all); checkpoints only save
	// what an import changes.
	Categories []string
	// Selection makes a partial file: these stacks (IDs) with their
	// dependencies, and volumes ("envID/name").
	Selection *fbSelectionRequest
	// WithData puts the data of these volumes into the file; otherwise the
	// file references the newest snapshots of the backup policies.
	WithData bool
	Volumes  []string
	Audit    bool
	// Subtenants adds the sub-tenants of a provider.
	Subtenants bool
	// Wrap: key (backup key of the scope), passphrase (own), local.
	Wrap       string
	Passphrase string
	Hint       string
	// Destination: download, target, both or local (checkpoints).
	Destination  string
	RepositoryID string
	SecondRepoID string
	Folder       string
	CreatedBy    string
	CreatedByID  string
	// Notify tells the tenant's admins (operator exported a tenant).
	NotifyTenant bool
}

type fbSelectionRequest struct {
	Stacks  []string `json:"stacks,omitempty"`
	Volumes []string `json:"volumes,omitempty"`
}

// fbFileName builds "kanzlei-weber_2026-12-18_0300.c10backup".
func fbFileName(prefix string, at time.Time, suffix string) string {
	name := prefix + "_" + at.Format("2006-01-02_1504")
	if suffix != "" {
		name += "_" + suffix
	}
	return name + fullbackup.Extension
}

// fbStartExport creates the file record and writes the file in the
// background.
func (h *handlers) fbStartExport(ctx context.Context, req fbExportRequest) (store.FullBackupFile, error) {
	if err := h.fbClaim(req.Scope, "Sicherung"); err != nil {
		return store.FullBackupFile{}, err
	}
	rec, err := h.fbNewRecord(ctx, req)
	if err != nil {
		h.fbRelease(req.Scope)
		return rec, err
	}
	h.fb.wg.Add(1)
	bctx := context.WithoutCancel(ctx)
	go func() {
		defer h.fb.wg.Done()
		defer h.fbRelease(req.Scope)
		_, _ = h.fbRunExport(bctx, req, rec)
	}()
	return rec, nil
}

func (h *handlers) fbNewRecord(ctx context.Context, req fbExportRequest) (store.FullBackupFile, error) {
	now := h.fb.now().UTC()
	prefix := "con10er-server"
	if req.TenantID != "" {
		t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), req.TenantID)
		if err != nil {
			return store.FullBackupFile{}, err
		}
		prefix = t.Slug
	}
	suffix := ""
	switch req.Kind {
	case fullbackup.KindPartial:
		suffix = "teil"
	case "checkpoint":
		suffix = "vor-import"
	}
	rec := store.FullBackupFile{ID: uuid.NewString(), Scope: req.Scope, TenantID: req.TenantID, Kind: req.Kind, Origin: req.Origin,
		Name: fbFileName(prefix, h.fbLocalTime(ctx, now), suffix), Summary: "{}", WithData: req.WithData, Status: store.FullBackupRunning,
		RepositoryID: req.RepositoryID, CreatedBy: req.CreatedBy, CreatedAt: now}
	if req.Destination != "download" && req.Destination != "local" && req.RepositoryID != "" {
		rec.Location = fbTargetPath(req.Folder, rec.Name)
	}
	return rec, h.opts.Store.CreateFullBackupFile(store.Unscoped(ctx), rec)
}

// fbLocalTime is the time in the zone of the schedule (file names).
func (h *handlers) fbLocalTime(_ context.Context, t time.Time) time.Time {
	if loc := h.opts.MonitoringLocation; loc != nil {
		return t.In(loc)
	}
	return t.Local()
}

// fbTargetPath is where a file lives in the restic repository.
func fbTargetPath(folder, name string) string {
	folder = strings.Trim(path.Clean("/"+strings.TrimSpace(folder)), "/")
	if folder == "" || folder == "." {
		folder = "komplett"
	}
	return "/c10backup/" + folder + "/" + name
}

// fbRunExport writes the file and stores it where it was asked to go.
func (h *handlers) fbRunExport(ctx context.Context, req fbExportRequest, rec store.FullBackupFile) (store.FullBackupFile, error) {
	ctx = store.Unscoped(ctx)
	start := time.Now()
	fail := func(err error) (store.FullBackupFile, error) {
		rec.Status, rec.Error = store.FullBackupFailed, truncate(errMessage(err), 1000)
		fin := time.Now().UTC()
		rec.FinishedAt, rec.DurationMS = &fin, time.Since(start).Milliseconds()
		if rec.LocalPath != "" && req.Destination == "target" {
			_ = os.Remove(rec.LocalPath)
			rec.LocalPath = ""
		}
		_ = h.opts.Store.UpdateFullBackupFile(ctx, rec)
		h.fbAuditFile(ctx, req, rec, outcomeFailure)
		h.fbNotifyFailure(ctx, req, rec)
		return rec, err
	}
	dir, err := h.fbDir("files")
	if err != nil {
		return fail(err)
	}
	rec.LocalPath = filepath.Join(dir, rec.ID+fullbackup.Extension)
	sum, err := h.fbWriteFile(ctx, req, rec, rec.LocalPath)
	if err != nil {
		_ = os.Remove(rec.LocalPath)
		return fail(err)
	}
	st, err := os.Stat(rec.LocalPath)
	if err != nil {
		return fail(err)
	}
	rec.Size, rec.SHA256, rec.KeyID, rec.WrapMode = st.Size(), sum.sha256, sum.keyID, sum.wrap
	b, _ := json.Marshal(sum.summary)
	rec.Summary = string(b)
	// Probe: the file reads back, checksum and signature hold.
	if v, err := fbVerifyPath(rec.LocalPath); err != nil || !v.OK() {
		if err == nil {
			err = errors.New(strings.Join(v.Problems, "; "))
		}
		return fail(fmt.Errorf("probe nach dem Schreiben fehlgeschlagen: %w", err))
	}
	now := time.Now().UTC()
	rec.CheckStatus, rec.CheckAt, rec.CheckDetail = "ok", &now, "Probe nach dem Schreiben"
	if req.Destination == "target" || req.Destination == "both" {
		snap, err := h.fbUpload(ctx, req.RepositoryID, rec)
		if err != nil {
			return fail(fmt.Errorf("auf das Backup-Ziel schreiben: %w", err))
		}
		rec.SnapshotID = snap
		if req.SecondRepoID != "" {
			if _, err := h.fbUpload(ctx, req.SecondRepoID, rec); err != nil {
				h.log.Warn("second copy of a full backup failed", "error", err, "file", rec.ID)
			}
		}
	}
	switch req.Destination {
	case "target":
		_ = os.Remove(rec.LocalPath)
		rec.LocalPath = ""
	case "both", "download":
		exp := now.Add(24 * time.Hour)
		rec.LocalExpiresAt = &exp
	case "local":
		exp := now.Add(fbUndoWindow + 24*time.Hour)
		rec.LocalExpiresAt = &exp
	}
	rec.Status = store.FullBackupOK
	fin := time.Now().UTC()
	rec.FinishedAt, rec.DurationMS = &fin, time.Since(start).Milliseconds()
	if err := h.opts.Store.UpdateFullBackupFile(ctx, rec); err != nil {
		return rec, err
	}
	if req.Origin != "checkpoint" {
		h.fbAuditFile(ctx, req, rec, outcomeSuccess)
		if req.NotifyTenant {
			h.fbNotifyTenantExported(ctx, req, rec)
		}
	}
	if req.Origin == "auto" {
		h.fbApplyRetention(ctx, req.Scope)
	}
	return rec, nil
}

type fbWriteSummary struct {
	sha256  string
	keyID   string
	wrap    string
	summary fbFileSummary
}

// fbFileSummary is shown in the list of files (JSON in the record).
type fbFileSummary struct {
	Description  string         `json:"description"`
	Stacks       []string       `json:"stacks,omitempty"`
	Volumes      int            `json:"volumes"`
	Snapshots    int            `json:"snapshots"`
	Counts       map[string]int `json:"counts"`
	Tenants      int            `json:"tenants,omitempty"`
	Dependencies []string       `json:"dependencies,omitempty"`
	Hint         string         `json:"hint,omitempty"`
}

// fbWriteFile gathers the content and writes the file to p.
func (h *handlers) fbWriteFile(ctx context.Context, req fbExportRequest, rec store.FullBackupFile, p string) (fbWriteSummary, error) {
	content, volumes, err := h.fbGather(ctx, req)
	if err != nil {
		return fbWriteSummary{}, err
	}
	dataKey := fullbackup.NewDataKey()
	var wrap fullbackup.Wrap
	switch req.Wrap {
	case fullbackup.WrapPassphrase:
		wrap, err = fullbackup.WrapWithPassphrase(req.Passphrase, dataKey)
	case fullbackup.WrapLocal:
		wrap = fullbackup.WrapLocally(h.opts.Secrets, rec.ID, dataKey)
	default:
		var k fullbackup.BackupKey
		k, err = h.fbKey(ctx, req.Scope)
		if err == nil {
			wrap, err = fullbackup.WrapForKey(k, dataKey)
		}
	}
	if err != nil {
		return fbWriteSummary{}, err
	}
	kind := req.Kind
	if kind == "checkpoint" {
		kind = fullbackup.KindTenant
	}
	schema, _ := h.opts.Store.SchemaVersion(ctx)
	head := fullbackup.Header{FileID: rec.ID, Con10er: version.Version, CreatedAt: rec.CreatedAt, Kind: kind, Trigger: req.Origin,
		Data: req.WithData, Wrap: wrap, Hint: strings.TrimSpace(req.Hint), DBSchema: schema}
	head.Parts = append(head.Parts, fullbackup.PartInfo{Name: "index", Schema: fbSchemas["index"]})
	for _, s := range content.Sections {
		for _, cat := range fbCategoryOrder {
			if _, ok := s.Cats[cat]; ok {
				head.Parts = append(head.Parts, fullbackup.PartInfo{Name: fbPartName(s.ID, cat), Schema: fbSchemas[cat]})
			}
		}
	}
	if content.Server != nil {
		head.Parts = append(head.Parts, fullbackup.PartInfo{Name: "server", Schema: fbSchemas["server"]})
	}
	for i := range volumes {
		volumes[i].Part = fmt.Sprintf("data/%d", i+1)
		head.Parts = append(head.Parts, fullbackup.PartInfo{Name: volumes[i].Part, Schema: fbSchemas["data"]})
	}
	content.Index.Volumes = append(content.Index.Volumes, volumes...)
	signer, err := h.fbSigningKey(ctx)
	if err != nil {
		return fbWriteSummary{}, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // path built by the server
	if err != nil {
		return fbWriteSummary{}, err
	}
	defer func() { _ = f.Close() }()
	w, err := fullbackup.NewWriter(f, head, dataKey, signer)
	if err != nil {
		return fbWriteSummary{}, err
	}
	if err := writeJSONPart(w, "index", content.Index); err != nil {
		return fbWriteSummary{}, err
	}
	for _, s := range content.Sections {
		for _, cat := range fbCategoryOrder {
			if c, ok := s.Cats[cat]; ok {
				if err := writeJSONPart(w, fbPartName(s.ID, cat), c); err != nil {
					return fbWriteSummary{}, err
				}
			}
		}
	}
	if content.Server != nil {
		if err := writeJSONPart(w, "server", content.Server); err != nil {
			return fbWriteSummary{}, err
		}
	}
	for _, v := range volumes {
		pw, err := w.Part(v.Part)
		if err != nil {
			return fbWriteSummary{}, err
		}
		if err := h.fbTarVolume(ctx, v, pw); err != nil {
			_ = pw.Close()
			return fbWriteSummary{}, fmt.Errorf("daten von %s: %w", v.Name, err)
		}
		if err := pw.Close(); err != nil {
			return fbWriteSummary{}, err
		}
	}
	end, err := w.Close()
	if err != nil {
		return fbWriteSummary{}, err
	}
	if err := f.Sync(); err != nil {
		return fbWriteSummary{}, err
	}
	sum := fbWriteSummary{sha256: end.SHA256, keyID: wrap.KeyID, wrap: wrap.Mode,
		summary: fbFileSummary{Volumes: len(volumes), Snapshots: len(content.Index.Snapshots), Counts: map[string]int{}, Hint: head.Hint}}
	for _, s := range content.Sections {
		for k, v := range fbCounts(s.Cats) {
			sum.summary.Counts[k] += v
		}
	}
	sum.summary.Tenants = len(content.Sections)
	if sel := content.Index.Selection; sel != nil {
		sum.summary.Description = sel.Description
		sum.summary.Dependencies = sel.Dependencies
	}
	if c := content.Sections; len(c) > 0 {
		for _, r := range c[0].Cats[fbCatStacks].rows("stacks") {
			sum.summary.Stacks = append(sum.summary.Stacks, r.Str("name"))
		}
	}
	return sum, nil
}

// fbGather reads everything that goes into a file.
func (h *handlers) fbGather(ctx context.Context, req fbExportRequest) (*fbContent, []fbVolume, error) {
	content := &fbContent{Index: fbIndex{Kind: req.Kind, CreatedBy: req.CreatedBy, Audit: req.Audit}}
	if req.Kind == "checkpoint" {
		content.Index.Kind = fullbackup.KindTenant
	}
	var tenants []store.Tenant
	if req.Kind == fullbackup.KindServer {
		all, err := h.opts.Store.ListTenants(ctx)
		if err != nil {
			return nil, nil, err
		}
		tenants = all
	} else {
		t, err := h.opts.Store.GetTenant(ctx, req.TenantID)
		if err != nil {
			return nil, nil, err
		}
		tenants = []store.Tenant{t}
		if req.Subtenants && t.Provider {
			subs, err := h.opts.Store.ListTenants(ctx)
			if err != nil {
				return nil, nil, err
			}
			for _, s := range subs {
				if s.ParentID == t.ID {
					tenants = append(tenants, s)
				}
			}
		}
	}
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, nil, err
	}
	tenantOfEnv := map[string]string{}
	for _, e := range envs {
		tenantOfEnv[e.ID] = e.TenantID
	}
	cats := req.Categories
	if cats == nil {
		cats = slices.DeleteFunc(slices.Clone(fbCategoryOrder), func(c string) bool { return c == fbCatAudit })
		if req.Audit {
			cats = append(cats, fbCatAudit)
		}
	}
	var volumes []fbVolume
	for i, t := range tenants {
		sec := &fbSection{ID: fmt.Sprintf("t%d", i), Tenant: fbTenantInfo{ID: t.ID, Name: t.Name, Slug: t.Slug, ParentID: t.ParentID,
			Provider: t.Provider}, Cats: map[string]*fbCategory{}}
		for _, cat := range cats {
			var c *fbCategory
			if cat == fbCatAudit {
				c, err = h.fbAuditCategory(ctx, t.ID)
			} else {
				var problems []string
				c, problems, err = h.fbCollectCategory(ctx, nil, t.ID, cat)
				for _, p := range problems {
					h.log.Warn("full backup: a secret could not be opened and is left out", "column", p, "tenant", t.ID)
				}
			}
			if err != nil {
				return nil, nil, err
			}
			sec.Cats[cat] = c
		}
		if req.Selection != nil && i == 0 {
			deps, desc, err := h.fbApplySelection(ctx, sec, req.Selection)
			if err != nil {
				return nil, nil, err
			}
			content.Index.Selection = &fbSelection{Stacks: req.Selection.Stacks, Volumes: req.Selection.Volumes, Dependencies: deps,
				Description: desc}
		}
		info := fbSectionInfo{ID: sec.ID, Tenant: sec.Tenant, Counts: fbCounts(sec.Cats)}
		for _, cat := range fbCategoryOrder {
			if _, ok := sec.Cats[cat]; ok {
				info.Categories = append(info.Categories, cat)
			}
		}
		content.Index.Sections = append(content.Index.Sections, info)
		content.Sections = append(content.Sections, sec)
		for _, e := range envs {
			if e.TenantID == t.ID {
				content.Index.Environments = append(content.Index.Environments, fbEnvRef{ID: e.ID, Name: e.Name, Kind: e.Kind,
					Hostname: e.Hostname, TenantID: e.TenantID})
			}
		}
		if req.Kind == "checkpoint" {
			continue
		}
		refs, err := h.fbSnapshotRefs(ctx, sec)
		if err != nil {
			return nil, nil, err
		}
		content.Index.Snapshots = append(content.Index.Snapshots, refs...)
		if req.WithData {
			vols, err := h.fbDataVolumes(ctx, sec, req.Volumes)
			if err != nil {
				return nil, nil, err
			}
			volumes = append(volumes, vols...)
		}
	}
	if req.Kind == fullbackup.KindServer {
		srv, err := h.fbGatherServer(ctx, envs)
		if err != nil {
			return nil, nil, err
		}
		content.Server = srv
		content.Index.Server = &srv.Info
		// Hosts of no tenant are referenced as well.
		for _, e := range envs {
			if _, ok := tenantOfEnv[e.ID]; ok && slices.ContainsFunc(content.Index.Environments, func(r fbEnvRef) bool { return r.ID == e.ID }) {
				continue
			}
			content.Index.Environments = append(content.Index.Environments, fbEnvRef{ID: e.ID, Name: e.Name, Kind: e.Kind, Hostname: e.Hostname,
				TenantID: e.TenantID})
		}
	}
	return content, volumes, nil
}

// fbSnapshotRefs finds the newest snapshot of every backup policy of a
// section (from the snapshot cache).
func (h *handlers) fbSnapshotRefs(ctx context.Context, sec *fbSection) ([]fbSnapshotRef, error) {
	c := sec.Cats[fbCatBackup]
	if c == nil {
		return nil, nil
	}
	repos := map[string]string{}
	for _, r := range c.rows("backup_repositories") {
		repos[r.Str("id")] = r.Str("name")
	}
	var out []fbSnapshotRef
	for _, p := range c.rows("backup_policies") {
		snaps, err := h.opts.Store.ListBackupSnapshots(ctx, store.BackupSnapshotFilter{RepositoryID: p.Str("repository_id"),
			PolicyID: p.Str("id"), Limit: 1})
		if err != nil {
			return nil, err
		}
		if len(snaps) == 0 {
			continue
		}
		s := snaps[0]
		info := backup.ParseTags(s.Tags)
		out = append(out, fbSnapshotRef{RepositoryID: s.RepositoryID, RepositoryName: repos[s.RepositoryID], PolicyID: p.Str("id"),
			PolicyName: p.Str("name"), SnapshotID: s.ID, Time: s.Time, EnvID: p.Str("environment_id"), Volumes: info.Volumes,
			Stacks: info.Stacks, Paths: s.Paths, Section: sec.ID})
	}
	return out, nil
}

// fbDataVolumes lists the volumes and bind mounts of the section's stacks
// whose data goes into the file (only those in want, if given).
func (h *handlers) fbDataVolumes(ctx context.Context, sec *fbSection, want []string) ([]fbVolume, error) {
	var out []fbVolume
	for _, st := range sec.Cats[fbCatStacks].rows("stacks") {
		envID := st.Str("environment_id")
		c, _, err := h.engine(ctx, envID)
		if err != nil {
			continue // host offline: its data cannot be included
		}
		host := h.backupHost(c)
		vols, err := host.ProjectVolumes(ctx, st.Str("name"))
		if err != nil {
			return nil, err
		}
		for _, v := range vols {
			key := envID + "/" + v
			if want != nil && !slices.Contains(want, key) {
				continue
			}
			out = append(out, fbVolume{EnvID: envID, Name: v, Stack: st.Str("name"), StackID: st.Str("id"), Section: sec.ID})
		}
		binds, err := host.ProjectBindMounts(ctx, st.Str("name"))
		if err != nil {
			return nil, err
		}
		for _, b := range binds {
			key := envID + "/" + b.Source
			if !bindSourceAllowed(b.Source) || (want != nil && !slices.Contains(want, key)) {
				continue
			}
			out = append(out, fbVolume{EnvID: envID, Name: b.Source, Stack: st.Str("name"), StackID: st.Str("id"), Bind: true, Section: sec.ID})
		}
	}
	return out, nil
}

// fbHelper runs a short-lived helper container (the restic image's tar
// and sh) on a host.
func (h *handlers) fbHelper(ctx context.Context, envID string, mounts []backup.Mount, files []backup.File, caps []string,
	entrypoint []string, stdout io.Writer,
) error {
	c, _, err := h.engine(ctx, envID)
	if err == nil && h.slotOf(envID) != nil {
		if err = h.slotReady(envID); err == nil {
			c, err = h.helperEngine(envID)
		}
	}
	if err != nil {
		return err
	}
	ex := &backup.ContainerExecutor{Client: c, Image: h.backupImage(), Mounts: mounts, Files: files, CapAdd: caps, Entrypoint: entrypoint,
		NetworkMode: "none",
		Labels:      map[string]string{"io.con10er.environment": envID, "io.con10er.purpose": "fullbackup"}}
	var stderr strings.Builder
	code, err := ex.Execute(ctx, restic.Command{Stdout: stdout, Stderr: &stderr})
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("%s endete mit Code %d: %s", entrypoint[0], code, lastLines(stderr.String(), 3))
	}
	return nil
}

// fbTarVolume streams the content of a volume or bind mount as tar.
func (h *handlers) fbTarVolume(ctx context.Context, v fbVolume, w io.Writer) error {
	m := backup.Mount{Volume: !v.Bind, Source: v.Name, Target: "/data", ReadOnly: true}
	return h.fbHelper(ctx, v.EnvID, []backup.Mount{m}, nil, backup.ReadCaps, []string{"tar", "-C", "/data", "-cf", "-", "."}, w)
}

// fbUpload stores the file in a backup target as a restic snapshot and
// returns its ID.
func (h *handlers) fbUpload(ctx context.Context, repoID string, rec store.FullBackupFile) (string, error) {
	r, err := h.opts.Store.GetBackupRepository(ctx, repoID)
	if err != nil {
		return "", fmt.Errorf("backup-Ziel nicht gefunden: %w", err)
	}
	rctx, envID, err := h.repoHelperEnv(ctx, r)
	if err != nil {
		return "", err
	}
	loc := rec.Location
	if loc == "" {
		loc = fbTargetPath("", rec.Name)
	}
	rr, err := h.resticOn(rctx, envID, r, nil, []backup.File{{Path: loc, Source: rec.LocalPath}}, nil)
	if err != nil {
		return "", errors.New(errMessage(err))
	}
	tags := []string{"c10backup", "c10backup-file:" + rec.ID, "c10backup-kind:" + rec.Kind, "c10backup-origin:" + rec.Origin}
	if rec.TenantID != "" {
		tags = append(tags, "c10backup-tenant:"+rec.TenantID)
	}
	sum, err := rr.runner.Backup(ctx, rr.repo, []string{loc}, restic.BackupOptions{Tags: tags, Host: "con10er"})
	if err != nil {
		return "", errors.New(rr.repo.Redactor().Redact(err.Error()))
	}
	return sum.SnapshotID, nil
}

// fbVerifyPath opens and verifies a file on disk.
func fbVerifyPath(p string) (fullbackup.Verification, error) {
	f, err := os.Open(p) //nolint:gosec // path built by the server
	if err != nil {
		return fullbackup.Verification{}, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return fullbackup.Verification{}, err
	}
	bf, err := fullbackup.Open(f, st.Size())
	if err != nil {
		return fullbackup.Verification{}, err
	}
	return bf.Verify()
}

// fbApplyRetention keeps the newest automatic files of a scope (keep
// last N, plus the first file of each of the last M months) and removes
// the others from their targets.
func (h *handlers) fbApplyRetention(ctx context.Context, scope string) {
	sched, err := h.opts.Store.GetFullBackupSchedule(ctx, scope)
	if err != nil {
		return
	}
	files, err := h.opts.Store.ListFullBackupFiles(ctx, scope, 0)
	if err != nil {
		return
	}
	var auto []store.FullBackupFile
	for _, f := range files {
		if f.Origin == "auto" && f.Status == store.FullBackupOK {
			auto = append(auto, f)
		}
	}
	keep := fbRetain(auto, sched.KeepLast, sched.KeepMonthly)
	for _, f := range auto {
		if keep[f.ID] {
			continue
		}
		if f.SnapshotID != "" && f.RepositoryID != "" {
			if err := h.fbForget(ctx, f); err != nil {
				h.log.Warn("removing an old full backup from its target failed", "file", f.ID, "error", err)
				continue
			}
		}
		if f.LocalPath != "" {
			_ = os.Remove(f.LocalPath)
		}
		_ = h.opts.Store.DeleteFullBackupFile(ctx, f.ID)
	}
}

// fbRetain decides which files (newest first) a retention keeps.
func fbRetain(files []store.FullBackupFile, last, monthly int) map[string]bool {
	keep := map[string]bool{}
	for i, f := range files {
		if i < max(last, 1) {
			keep[f.ID] = true
		}
	}
	// The first file of each month, for the newest `monthly` months.
	byMonth := map[string]store.FullBackupFile{}
	var months []string
	for _, f := range files {
		m := f.CreatedAt.Format("2006-01")
		cur, ok := byMonth[m]
		if !ok {
			months = append(months, m)
		}
		if !ok || f.CreatedAt.Before(cur.CreatedAt) {
			byMonth[m] = f
		}
	}
	slices.Sort(months)
	slices.Reverse(months)
	for i, m := range months {
		if i >= monthly {
			break
		}
		keep[byMonth[m].ID] = true
	}
	return keep
}

// fbForget removes the snapshot of a file from its target.
func (h *handlers) fbForget(ctx context.Context, f store.FullBackupFile) error {
	r, err := h.opts.Store.GetBackupRepository(ctx, f.RepositoryID)
	if err != nil {
		return err
	}
	rctx, envID, err := h.repoHelperEnv(ctx, r)
	if err != nil {
		return err
	}
	rr, err := h.resticOn(rctx, envID, r, nil, nil, nil)
	if err != nil {
		return err
	}
	return rr.runner.ForgetSnapshots(ctx, rr.repo, []string{f.SnapshotID}, true)
}

// fbFetch copies a file from its backup target into w.
func (h *handlers) fbFetch(ctx context.Context, f store.FullBackupFile, w io.Writer) error {
	r, err := h.opts.Store.GetBackupRepository(ctx, f.RepositoryID)
	if err != nil {
		return fmt.Errorf("backup-Ziel nicht gefunden: %w", err)
	}
	rctx, envID, err := h.repoHelperEnv(ctx, r)
	if err != nil {
		return err
	}
	rr, err := h.resticOn(rctx, envID, r, nil, nil, nil)
	if err != nil {
		return errors.New(errMessage(err))
	}
	loc := f.Location
	if loc == "" {
		loc = fbTargetPath("", f.Name)
	}
	if err := rr.runner.Dump(ctx, rr.repo, f.SnapshotID, loc, w); err != nil {
		return errors.New(rr.repo.Redactor().Redact(err.Error()))
	}
	return nil
}

func (h *handlers) fbAuditFile(ctx context.Context, req fbExportRequest, rec store.FullBackupFile, outcome string) {
	action := "fullbackup.create"
	if req.Kind == fullbackup.KindServer {
		action = "fullbackup.server.create"
	}
	details := map[string]any{"kind": rec.Kind, "origin": rec.Origin, "size": rec.Size, "sha256": rec.SHA256, "withData": rec.WithData,
		"destination": req.Destination, "repositoryId": rec.RepositoryID, "wrap": rec.WrapMode}
	if rec.Error != "" {
		details["error"] = rec.Error
	}
	if req.NotifyTenant && req.Kind != fullbackup.KindServer {
		// The operator exported a tenant: in its audit log and the server's.
		action = "fullbackup.tenant.export"
	}
	actx := ctx
	if req.Origin == "auto" {
		actx = withActor(store.Unscoped(ctx), actor{Type: "system", Name: "scheduler"})
	}
	h.audit(actx, auditEntry{Action: action, ResourceType: "fullbackup", ResourceID: rec.ID, ResourceName: rec.Name, Outcome: outcome,
		Details: details, TenantID: rec.TenantID})
}
