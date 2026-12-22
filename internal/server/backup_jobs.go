package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

// Backup job types.
const (
	jobBackup        = "backup"
	jobBackupCheck   = "backup_check"
	jobBackupPrune   = "backup_prune"
	jobBackupRestore = "backup_restore"
)

// Notification events of backups.
const (
	eventBackupSucceeded = "backup.succeeded"
	eventBackupFailed    = "backup.failed"
)

type backupTarget struct {
	PolicyID string `json:"policyId"`
	// Reason and UpdateTo describe automatic database backups (see
	// BackupDatabase).
	Reason   string `json:"reason,omitempty"`
	UpdateTo string `json:"updateTo,omitempty"`
}

type checkTarget struct {
	RepositoryID   string `json:"repositoryId"`
	ReadDataSubset string `json:"readDataSubset,omitempty"`
}

type pruneRepoTarget struct {
	RepositoryID string `json:"repositoryId"`
	PolicyID     string `json:"policyId,omitempty"`
}

type restoreTarget struct {
	RepositoryID   string   `json:"repositoryId"`
	SnapshotID     string   `json:"snapshotId"`
	SourcePath     string   `json:"sourcePath"`
	TargetVolume   string   `json:"targetVolume,omitempty"`
	InPlace        bool     `json:"inPlace,omitempty"`
	Confirm        bool     `json:"confirm,omitempty"`
	StopContainers bool     `json:"stopContainers,omitempty"`
	Includes       []string `json:"includes,omitempty"`
}

var subsetRe = regexp.MustCompile(`^(\d+/\d+|\d+(\.\d+)?%|\d+[kKmMgGtT]?)$`)

func (h *handlers) registerBackupJobKinds() {
	h.registerJobKind(jobKind{
		name:        jobBackup,
		description: "Sichert die Quellen einer Backup-Richtlinie mit restic (mit Hooks und Aufbewahrung)",
		perms:       staticPerms(auth.PermBackupRun),
		targetSchema: objectSchema(map[string]any{
			"policyId": map[string]any{"type": "string", "description": "Backup-Richtlinie (muss zur Umgebung gehören)"},
			"reason":   map[string]any{"type": "string", "enum": []string{DatabaseBackupManual, DatabaseBackupUpdate}, "description": "Anlass (nur Datenbank)"},
			"updateTo": map[string]any{"type": "string", "description": "Version, auf die aktualisiert wird (Anlass update)"},
		}, "policyId"),
		prepare: func(ctx context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t backupTarget
			if err := decodeTarget(raw, &t); err != nil {
				return nil, "", err
			}
			if t.Reason != "" && t.Reason != DatabaseBackupManual && t.Reason != DatabaseBackupUpdate {
				return nil, "", badRequest("reason: manual oder update")
			}
			if t.UpdateTo != "" && restic.ValidateTags([]string{backup.UpdateToTag(t.UpdateTo)}) != nil {
				return nil, "", badRequest("updateTo: ungültige Version")
			}
			p, err := h.opts.Store.GetBackupPolicy(ctx, t.PolicyID)
			if err != nil || p.EnvironmentID != envID {
				if err == nil || isStoreNotFound(err) {
					return nil, "", badRequest("Backup-Richtlinie nicht gefunden oder gehört nicht zu dieser Umgebung")
				}
				return nil, "", err
			}
			return marshalTarget(t), backupLockPrefix + p.RepositoryID, nil
		},
		run:         h.runBackupJob,
		mutating:    true,
		timeout:     12 * time.Hour,
		maxAttempts: 3,
		backoff:     5 * time.Minute,
	})
	h.registerJobKind(jobKind{
		name:        jobBackupCheck,
		description: "Prüft ein Backup-Ziel mit restic check (optional mit Lesen eines Teils der Daten)",
		perms:       staticPerms(auth.PermBackupRun),
		targetSchema: objectSchema(map[string]any{
			"repositoryId":   map[string]any{"type": "string", "description": "Backup-Ziel"},
			"readDataSubset": map[string]any{"type": "string", "description": "Zusätzlich lesen, z. B. 5%, 1/10 oder 500M"},
		}, "repositoryId"),
		prepare: func(ctx context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t checkTarget
			if err := decodeTarget(raw, &t); err != nil {
				return nil, "", err
			}
			if t.ReadDataSubset != "" && !subsetRe.MatchString(t.ReadDataSubset) {
				return nil, "", badRequest("readDataSubset: z. B. 5%, 1/10 oder 500M")
			}
			if err := h.repoUsableFrom(ctx, t.RepositoryID, envID); err != nil {
				return nil, "", err
			}
			return marshalTarget(t), backupLockPrefix + t.RepositoryID, nil
		},
		run:         h.runBackupCheckJob,
		timeout:     12 * time.Hour,
		maxAttempts: 2,
		backoff:     10 * time.Minute,
	})
	h.registerJobKind(jobKind{
		name:        jobBackupPrune,
		description: "Räumt ein Backup-Ziel auf: mit Richtlinie forget nach deren Aufbewahrung und prune, sonst nur prune",
		perms:       staticPerms(auth.PermBackupRun),
		targetSchema: objectSchema(map[string]any{
			"repositoryId": map[string]any{"type": "string", "description": "Backup-Ziel"},
			"policyId":     map[string]any{"type": "string", "description": "Optional: Richtlinie, deren Aufbewahrung vorher angewendet wird"},
		}, "repositoryId"),
		prepare: func(ctx context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t pruneRepoTarget
			if err := decodeTarget(raw, &t); err != nil {
				return nil, "", err
			}
			if t.PolicyID != "" {
				p, err := h.opts.Store.GetBackupPolicy(ctx, t.PolicyID)
				if err != nil || p.EnvironmentID != envID || (t.RepositoryID != "" && p.RepositoryID != t.RepositoryID) {
					return nil, "", badRequest("Backup-Richtlinie nicht gefunden oder passt nicht zu Umgebung und Ziel")
				}
				if p.Retention == "" {
					return nil, "", badRequest("Die Richtlinie hat keine Aufbewahrungsregel")
				}
				t.RepositoryID = p.RepositoryID
			}
			if err := h.repoUsableFrom(ctx, t.RepositoryID, envID); err != nil {
				return nil, "", err
			}
			return marshalTarget(t), backupLockPrefix + t.RepositoryID, nil
		},
		run:         h.runBackupPruneJob,
		mutating:    true,
		timeout:     12 * time.Hour,
		maxAttempts: 2,
		backoff:     10 * time.Minute,
	})
	h.registerJobKind(jobKind{
		name:        jobBackupRestore,
		description: "Stellt ein Verzeichnis eines Snapshots in ein neues oder (mit Bestätigung) das ursprüngliche Volume wieder her",
		perms:       staticPerms(auth.PermBackupRestore),
		targetSchema: objectSchema(map[string]any{
			"repositoryId":   map[string]any{"type": "string"},
			"snapshotId":     map[string]any{"type": "string"},
			"sourcePath":     map[string]any{"type": "string", "description": "z. B. /data/<volume>"},
			"targetVolume":   map[string]any{"type": "string", "description": "Neues Volume (darf nicht existieren)"},
			"inPlace":        map[string]any{"type": "boolean", "description": "In das ursprüngliche Volume zurückschreiben"},
			"confirm":        map[string]any{"type": "boolean", "description": "Pflicht bei inPlace"},
			"stopContainers": map[string]any{"type": "boolean"},
			"includes":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		}, "repositoryId", "snapshotId", "sourcePath"),
		prepare:     h.prepareRestore,
		run:         h.runRestoreJob,
		mutating:    true,
		timeout:     12 * time.Hour,
		maxAttempts: 1,
	})
	h.registerBackupUsageJob()
}

// objectSchema builds the JSON schema of a job target.
func objectSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// repoUsableFrom checks that a repository exists and may be used from envID.
func (h *handlers) repoUsableFrom(ctx context.Context, repoID, envID string) error {
	if repoID == "" {
		return badRequest("target: repositoryId fehlt")
	}
	r, err := h.opts.Store.GetBackupRepository(ctx, repoID)
	if err != nil {
		if isStoreNotFound(err) {
			return badRequest("Backup-Ziel nicht gefunden")
		}
		return err
	}
	if r.EnvironmentID != "" && r.EnvironmentID != envID {
		return badRequest("Das Backup-Ziel ist an einen anderen Host gebunden")
	}
	e, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return envNotFound(err)
	}
	if isSlot(e) {
		return errTargetInCloud
	}
	return h.checkRepoTenant(ctx, r.ID, e.TenantID, "")
}

var errRepoOtherTenant = errStatus(http.StatusForbidden, "backup_target_tenant",
	"Das Backup-Ziel gehört einem anderen Mandanten als der Host – leg im Mandanten des Hosts ein eigenes Ziel an")

// viaOperatorHostKey marks work of CON10ER itself (Komplettsicherung) that
// may use a host of the operator to reach a target of a tenant without own
// host.
type viaOperatorHostKey struct{}

// jobError is the text of err for the job log; what cannot get better by
// trying again stays permanent.
func jobError(err error) error {
	msg := errors.New(errMessage(err))
	if jobs.IsPermanent(err) {
		return jobs.Permanent(msg)
	}
	return msg
}

// checkRepoTenant refuses a target on a host of another tenant: whoever
// controls the host would see its address, password and keys.
func (h *handlers) checkRepoTenant(ctx context.Context, repoID, hostTenant string, kind restic.Kind) error {
	rows, err := h.opts.Store.SelectRows(store.Unscoped(ctx), nil, "backup_repositories", "id = ?", repoID)
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return errBackupRepoNotFound
	}
	norm := func(t string) string {
		if t == "" {
			return store.DefaultTenantID
		}
		return t
	}
	if norm(rows[0].Str("tenant_id")) == norm(hostTenant) {
		return nil
	}
	if ctx.Value(viaOperatorHostKey{}) != nil && norm(hostTenant) == store.DefaultTenantID && kind != restic.KindLocal && kind != "" {
		return nil
	}
	// Trying again cannot help: the job fails at once.
	return jobs.Permanent(errRepoOtherTenant)
}

// repoHelperEnv picks the host for work of CON10ER on a target without a
// host of its own to work for: the bound host, a connected host of the
// target's tenant, else (never for a directory on a host) one of the operator.
func (h *handlers) repoHelperEnv(ctx context.Context, r store.BackupRepository) (context.Context, string, error) {
	if r.EnvironmentID != "" {
		id, err := h.helperEnv(ctx, "", r.EnvironmentID)
		return ctx, id, err
	}
	tenant := h.fbRepoTenants(ctx)[r.ID]
	id, err := h.helperEnv(store.WithTenant(ctx, tenant), "", "")
	if err == nil || tenant == store.DefaultTenantID || r.Kind == string(restic.KindLocal) {
		return ctx, id, err
	}
	id, err = h.helperEnv(store.WithTenant(ctx, store.DefaultTenantID), "", "")
	return context.WithValue(ctx, viaOperatorHostKey{}, true), id, err
}

// resticJobError marks errors that a retry will not fix as permanent.
func resticJobError(err error, repo restic.Repository) error {
	msg := repo.Redactor().Redact(errMessage(err))
	e := errors.New(msg)
	switch {
	case errors.Is(err, restic.ErrRepoNotFound):
		return jobs.Permanent(fmt.Errorf("repository nicht initialisiert: %s", msg))
	case errors.Is(err, restic.ErrWrongPassword):
		return jobs.Permanent(errors.New("falsches Repository-Passwort"))
	case errors.Is(err, restic.ErrHostKeyChanged):
		return jobs.Permanent(errors.New("der Host-Schlüssel des SFTP-Servers hat sich geändert – bitte unter Backups › Ziele prüfen"))
	case errors.Is(err, restic.ErrNotFound), errors.Is(err, restic.ErrIncomplete), errors.Is(err, restic.ErrCheckFailed):
		return jobs.Permanent(e)
	case jobs.IsPermanent(err):
		return jobs.Permanent(e)
	}
	return e
}

// resolvedSources are the volumes, bind mounts and files a backup covers.
type resolvedSources struct {
	volumes []string
	stacks  []string
	files   []backup.File
	binds   []resolvedBind
}

type resolvedBind struct {
	stack, source, target string
}

func (h *handlers) resolveSources(ctx context.Context, host backup.Host, sources []policySource) (resolvedSources, error) {
	var out resolvedSources
	add := func(v string) {
		if !slices.Contains(out.volumes, v) {
			out.volumes = append(out.volumes, v)
		}
	}
	for _, s := range sources {
		switch s.Type {
		case "volume":
			ok, err := host.VolumeExists(ctx, s.Name)
			if err != nil {
				return out, fmt.Errorf("volume %s: %s", s.Name, cleanDockerMessage(err))
			}
			if !ok {
				return out, jobs.Permanent(fmt.Errorf("volume %s existiert nicht", s.Name))
			}
			add(s.Name)
		case "stack":
			st, err := h.opts.Store.GetStack(ctx, s.StackID)
			if err != nil {
				return out, jobs.Permanent(fmt.Errorf("stack %s nicht gefunden", s.StackID))
			}
			vols, err := host.ProjectVolumes(ctx, st.Name)
			if err != nil {
				return out, fmt.Errorf("volumes des Stacks %s: %s", st.Name, cleanDockerMessage(err))
			}
			for _, v := range vols {
				add(v)
			}
			compose := st.DraftCompose
			if st.ActiveRevision != nil {
				if rev, err := h.opts.Store.GetStackRevision(ctx, st.ID, *st.ActiveRevision); err == nil {
					compose = rev.Compose
				}
			}
			out.stacks = append(out.stacks, st.Name)
			out.files = append(out.files, backup.File{Path: backup.StackConfigPath(st.Name), Data: []byte(compose)})
		case sourceBindMount:
			st, err := h.opts.Store.GetStack(ctx, s.StackID)
			if err != nil {
				return out, jobs.Permanent(fmt.Errorf("stack %s nicht gefunden", s.StackID))
			}
			mounts, err := host.ProjectBindMounts(ctx, st.Name)
			if err != nil {
				return out, fmt.Errorf("bind-Mounts des Stacks %s: %s", st.Name, cleanDockerMessage(err))
			}
			i := slices.IndexFunc(mounts, func(m backup.BindMount) bool { return m.Source == s.Path })
			if i < 0 || !bindSourceAllowed(s.Path) {
				return out, jobs.Permanent(fmt.Errorf("%s ist kein Bind-Mount des Stacks %s mehr", s.Path, st.Name))
			}
			out.binds = append(out.binds, resolvedBind{stack: st.Name, source: s.Path, target: backup.BindPath(st.Name, s.Path, mounts[i].WorkingDir)})
		}
	}
	return out, nil
}

type backupResult struct {
	SnapshotID          string   `json:"snapshotId"`
	Volumes             []string `json:"volumes"`
	Stacks              []string `json:"stacks,omitempty"`
	FilesNew            int64    `json:"filesNew"`
	FilesChanged        int64    `json:"filesChanged"`
	FilesUnmodified     int64    `json:"filesUnmodified"`
	DataAdded           int64    `json:"dataAdded"`
	TotalBytesProcessed int64    `json:"totalBytesProcessed"`
	DurationSeconds     float64  `json:"durationSeconds"`
	Forgotten           int      `json:"forgotten"`
	Pruned              bool     `json:"pruned"`
	// Skipped: a scheduled run whose host was offline.
	Skipped bool   `json:"skipped,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// progressLogger logs backup progress in steps of 10 %.
func progressLogger(run *jobs.Run) func(restic.BackupStatus) {
	last := -1
	return func(st restic.BackupStatus) {
		step := int(st.PercentDone * 10)
		if step <= last || step >= 10 {
			return
		}
		last = step
		run.Logf("Fortschritt: %d %% (%d von %d Dateien, %d von %d Bytes)", step*10, st.FilesDone, st.TotalFiles, st.BytesDone, st.TotalBytes)
	}
}

func (h *handlers) runBackupJob(ctx context.Context, run *jobs.Run) (res any, err error) {
	var t backupTarget
	if err := run.Target(&t); err != nil {
		return nil, err
	}
	p, err := h.opts.Store.GetBackupPolicy(ctx, t.PolicyID)
	if err != nil {
		return nil, jobs.Permanent(fmt.Errorf("backup-Richtlinie nicht gefunden: %w", err))
	}
	snapshotID, status := "", "succeeded"
	defer func() {
		msg := ""
		if err != nil {
			status, msg = "failed", truncate(errMessage(err), 1000)
		} else if status == "skipped" {
			msg = "Host offline"
		}
		if rerr := h.opts.Store.RecordBackupPolicyRun(context.WithoutCancel(ctx), p.ID, time.Now().UTC(), status, msg, run.Job.ID, snapshotID); rerr != nil {
			h.log.Warn("record backup run", "policy", p.ID, "error", rerr)
		}
	}()
	r, err := h.opts.Store.GetBackupRepository(ctx, p.RepositoryID)
	if err != nil {
		return nil, jobs.Permanent(fmt.Errorf("backup-Ziel nicht gefunden: %w", err))
	}
	sources, hooks, retention := decodePolicyParts(p)
	c, env, err := h.engine(ctx, p.EnvironmentID)
	if err != nil {
		var he *httpError
		if run.Job.ScheduleID != "" && errors.As(err, &he) && he.Code == "environment_unavailable" {
			// A scheduled run on a host that is offline is skipped, not
			// failed: the next run will catch up.
			status = "skipped"
			run.Logf("Host %s ist offline – Lauf übersprungen", env.Name)
			return backupResult{Skipped: true}, nil
		}
		return nil, errors.New(errMessage(err))
	}
	var (
		mounts []backup.Mount
		files  []backup.File
		paths  []string
		tags   = []string{backup.TagCon10er, backup.PolicyTag(p.ID), backup.EnvTag(p.EnvironmentID)}
		result backupResult
	)
	if isDatabasePolicy(sources) {
		f, dbTags, err := h.dbBackupParts(ctx, run, c, env, t)
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.Remove(f.Source) }()
		f.ParentsFromDisk = true
		files, paths, tags = []backup.File{f}, []string{f.Path}, append(tags, dbTags...)
		result.Reason = backup.ParseTags(dbTags).Reason
	} else {
		host := h.backupHost(c)
		src, err := h.resolveSources(ctx, host, sources)
		if err != nil {
			return nil, err
		}
		if len(src.volumes) == 0 && len(src.files) == 0 && len(src.binds) == 0 {
			return nil, jobs.Permanent(errors.New("keine Daten zu sichern (die Quellen enthalten keine Volumes)"))
		}
		for _, v := range src.volumes {
			mounts = append(mounts, backup.Mount{Volume: true, Source: v, Target: backup.VolumePath(v), ReadOnly: true})
			paths = append(paths, backup.VolumePath(v))
			tags = append(tags, backup.VolumeTag(v))
		}
		for _, b := range src.binds {
			mounts = append(mounts, backup.Mount{Source: b.source, Target: b.target, ReadOnly: true})
			paths = append(paths, b.target)
			if tag := backup.BindTag(b.stack); !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
		}
		for i, f := range src.files {
			paths = append(paths, path.Dir(f.Path))
			tags = append(tags, backup.StackTag(src.stacks[i]))
		}
		files = src.files
		result.Volumes, result.Stacks = src.volumes, src.stacks
	}
	tags = append(tags, p.Tags...)
	rr, err := h.resticOn(ctx, p.EnvironmentID, r, mounts, files, backup.ReadCaps)
	if err != nil {
		return nil, jobError(err)
	}
	run.Redact(rr.repo.Secrets()...)
	run.Logf("Sichere %s nach %s (%s) auf %s", strings.Join(paths, ", "), r.Name, rr.repo.URL(), rr.env.Name)

	hookList := make([]restic.Hook, 0, len(hooks))
	for _, hk := range hooks {
		hookList = append(hookList, hk.restic())
	}
	var sum restic.BackupSummary
	err = backup.WithHooks(ctx, rr.host, hookList, run.Logf, func(ctx context.Context) error {
		var berr error
		sum, berr = rr.runner.Backup(ctx, rr.repo, paths, restic.BackupOptions{Tags: tags, Host: rr.env.Name, Excludes: p.Excludes,
			Progress: progressLogger(run),
			OnError:  func(e restic.BackupError) { run.Logf("Fehler bei %s: %s", e.Item, e.Message) },
		})
		return berr
	})
	snapshotID = sum.SnapshotID
	if err != nil {
		if snapshotID != "" {
			run.Logf("Snapshot %s wurde trotz Fehler angelegt", shortSnap(snapshotID))
			_, _ = h.refreshSnapshots(context.WithoutCancel(ctx), rr, r.ID)
		}
		if rr.repo.Kind == restic.KindSFTP && errors.Is(err, restic.ErrHostKeyChanged) {
			h.noteHostKeyChange(ctx, r, rr.repo, p.EnvironmentID)
			return nil, jobs.Permanent(errors.New("der Host-Schlüssel des SFTP-Servers hat sich geändert – bitte unter Backups › Ziele prüfen"))
		}
		return nil, resticJobError(err, rr.repo)
	}
	result.SnapshotID, result.FilesNew, result.FilesChanged, result.FilesUnmodified = sum.SnapshotID, sum.FilesNew, sum.FilesChanged, sum.FilesUnmodified
	result.DataAdded, result.TotalBytesProcessed, result.DurationSeconds = sum.DataAdded, sum.TotalBytesProcessed, sum.TotalDuration
	run.Logf("Snapshot %s: %d neue, %d geänderte, %d unveränderte Dateien, %d Bytes hinzugefügt", shortSnap(sum.SnapshotID), sum.FilesNew,
		sum.FilesChanged, sum.FilesUnmodified, sum.DataAdded)
	if retention != nil {
		pol := *retention
		pol.Tags = []string{backup.PolicyTag(p.ID)}
		run.Logf("Wende Aufbewahrung an: %s%s", pol.Describe("de"), map[bool]string{true: " (mit prune)", false: ""}[p.Prune])
		groups, ferr := rr.runner.Forget(ctx, rr.repo, pol, p.Prune)
		if ferr != nil {
			// The snapshot exists: report the failure without retrying the backup.
			_, _ = h.refreshSnapshots(context.WithoutCancel(ctx), rr, r.ID)
			return nil, jobs.Permanent(fmt.Errorf("sicherung erfolgreich, Aufbewahrung fehlgeschlagen: %s", rr.repo.Redactor().Redact(ferr.Error())))
		}
		for _, g := range groups {
			result.Forgotten += len(g.Remove)
		}
		result.Pruned = p.Prune
		run.Logf("%d Snapshots entfernt", result.Forgotten)
	}
	if _, err := h.refreshSnapshots(ctx, rr, r.ID); err != nil {
		run.Logf("Snapshot-Liste konnte nicht aktualisiert werden: %s", rr.repo.Redactor().Redact(err.Error()))
	}
	h.enqueueUsageRefresh(context.WithoutCancel(ctx), r.ID, p.EnvironmentID)
	return result, nil
}

func shortSnap(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (h *handlers) runBackupCheckJob(ctx context.Context, run *jobs.Run) (any, error) {
	var t checkTarget
	if err := run.Target(&t); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetBackupRepository(ctx, t.RepositoryID)
	if err != nil {
		return nil, jobs.Permanent(fmt.Errorf("backup-Ziel nicht gefunden: %w", err))
	}
	rr, err := h.resticOn(ctx, run.Job.EnvironmentID, r, nil, nil, nil)
	if err != nil {
		return nil, jobError(err)
	}
	run.Redact(rr.repo.Secrets()...)
	run.Logf("Prüfe %s (%s)%s", r.Name, rr.repo.URL(), map[bool]string{true: ", lese " + t.ReadDataSubset + " der Daten", false: ""}[t.ReadDataSubset != ""])
	res, err := rr.runner.Check(ctx, rr.repo, t.ReadDataSubset)
	for _, e := range res.Errors {
		run.Logf("Fehler: %s", e)
	}
	now := time.Now().UTC()
	if err != nil {
		h.recordRepoCheck(ctx, r.ID, now, false, rr.repo.Redactor().Redact(err.Error()))
		return nil, resticJobError(err, rr.repo)
	}
	h.recordRepoCheck(ctx, r.ID, now, true, "")
	run.Logf("Keine Fehler gefunden")
	return res, nil
}

func (h *handlers) runBackupPruneJob(ctx context.Context, run *jobs.Run) (any, error) {
	var t pruneRepoTarget
	if err := run.Target(&t); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetBackupRepository(ctx, t.RepositoryID)
	if err != nil {
		return nil, jobs.Permanent(fmt.Errorf("backup-Ziel nicht gefunden: %w", err))
	}
	rr, err := h.resticOn(ctx, run.Job.EnvironmentID, r, nil, nil, nil)
	if err != nil {
		return nil, jobError(err)
	}
	run.Redact(rr.repo.Secrets()...)
	result := map[string]any{"forgotten": 0}
	if t.PolicyID != "" {
		p, err := h.opts.Store.GetBackupPolicy(ctx, t.PolicyID)
		if err != nil {
			return nil, jobs.Permanent(fmt.Errorf("backup-Richtlinie nicht gefunden: %w", err))
		}
		_, _, ret := decodePolicyParts(p)
		if ret == nil {
			return nil, jobs.Permanent(errors.New("die Richtlinie hat keine Aufbewahrungsregel"))
		}
		pol := *ret
		pol.Tags = []string{backup.PolicyTag(p.ID)}
		run.Logf("forget nach „%s“ (%s) und prune", p.Name, pol.Describe("de"))
		groups, err := rr.runner.Forget(ctx, rr.repo, pol, true)
		if err != nil {
			return nil, resticJobError(err, rr.repo)
		}
		n := 0
		for _, g := range groups {
			n += len(g.Remove)
		}
		result["forgotten"] = n
		run.Logf("%d Snapshots entfernt", n)
	} else {
		run.Logf("prune von %s", r.Name)
		if err := rr.runner.Prune(ctx, rr.repo); err != nil {
			return nil, resticJobError(err, rr.repo)
		}
	}
	if list, err := h.refreshSnapshots(ctx, rr, r.ID); err == nil {
		result["snapshots"] = len(list)
	}
	h.enqueueUsageRefresh(context.WithoutCancel(ctx), r.ID, run.Job.EnvironmentID)
	return result, nil
}

// restoreVolume returns the volume a source path belongs to (/data/<v>).
func restoreVolume(sourcePath string) string {
	rest, ok := strings.CutPrefix(sourcePath, backup.DataDir+"/")
	if !ok || strings.Contains(rest, "/") {
		return ""
	}
	return rest
}

func (h *handlers) prepareRestore(ctx context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
	var t restoreTarget
	if err := decodeTarget(raw, &t); err != nil {
		return nil, "", err
	}
	if err := h.repoUsableFrom(ctx, t.RepositoryID, envID); err != nil {
		return nil, "", err
	}
	if !snapshotHexRe.MatchString(t.SnapshotID) {
		return nil, "", badRequest("snapshotId: Snapshot-ID (hex) erwartet")
	}
	sp := t.SourcePath
	if !strings.HasPrefix(sp, "/") || strings.ContainsFunc(sp, func(r rune) bool { return r < 0x20 || r == 0x7f }) ||
		slices.Contains(strings.Split(sp, "/"), "..") || path.Clean(sp) == "/" {
		return nil, "", badRequest("sourcePath: absolutes Verzeichnis im Snapshot erwartet, z. B. /data/<volume>")
	}
	t.SourcePath = path.Clean(sp)
	if t.InPlace {
		vol := restoreVolume(t.SourcePath)
		if vol == "" {
			return nil, "", badRequest("In-place-Wiederherstellung nur für /data/<volume>")
		}
		if t.TargetVolume != "" && t.TargetVolume != vol {
			return nil, "", badRequest("In-place-Wiederherstellung schreibt in das ursprüngliche Volume " + vol)
		}
		if !t.Confirm {
			return nil, "", badRequest("In-place-Wiederherstellung überschreibt Daten und muss bestätigt werden (confirm)")
		}
		t.TargetVolume = vol
	} else {
		t.StopContainers = false
		if !backup.ValidVolumeName(t.TargetVolume) {
			return nil, "", badRequest("targetVolume: gültiger Name eines neuen Volumes erwartet")
		}
	}
	if len(t.Includes) > 100 {
		return nil, "", badRequest("includes: höchstens 100")
	}
	for _, inc := range t.Includes {
		if inc == "" || len(inc) > 4096 || strings.ContainsFunc(inc, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return nil, "", badRequest("includes: ungültiger Pfad")
		}
	}
	return marshalTarget(t), "volume:" + envID + ":" + t.TargetVolume, nil
}

func (h *handlers) runRestoreJob(ctx context.Context, run *jobs.Run) (any, error) {
	var t restoreTarget
	if err := run.Target(&t); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetBackupRepository(ctx, t.RepositoryID)
	if err != nil {
		return nil, jobs.Permanent(fmt.Errorf("backup-Ziel nicht gefunden: %w", err))
	}
	c, _, err := h.engine(ctx, run.Job.EnvironmentID)
	if err != nil {
		return nil, errors.New(errMessage(err))
	}
	host := h.backupHost(c)
	exists, err := host.VolumeExists(ctx, t.TargetVolume)
	if err != nil {
		return nil, errors.New(cleanDockerMessage(err))
	}
	created := false
	switch {
	case t.InPlace && !exists:
		return nil, jobs.Permanent(fmt.Errorf("volume %s existiert nicht", t.TargetVolume))
	case !t.InPlace && exists:
		return nil, jobs.Permanent(fmt.Errorf("volume %s existiert bereits – bitte einen neuen Namen wählen", t.TargetVolume))
	case !t.InPlace:
		labels := map[string]string{"io.con10er.restored-from": shortSnap(t.SnapshotID), "io.con10er.backup-repository": r.ID}
		if err := host.CreateVolume(ctx, t.TargetVolume, labels); err != nil {
			return nil, errors.New(cleanDockerMessage(err))
		}
		created = true
		run.Logf("Volume %s angelegt", t.TargetVolume)
	}
	rr, err := h.resticOn(ctx, run.Job.EnvironmentID, r, []backup.Mount{{Volume: true, Source: t.TargetVolume, Target: backup.RestoreDir}},
		nil, backup.RestoreCaps)
	if err != nil {
		return nil, jobError(err)
	}
	run.Redact(rr.repo.Secrets()...)
	var hooks []restic.Hook
	if t.InPlace && t.StopContainers {
		names, err := host.ContainersUsing(ctx, t.TargetVolume)
		if err != nil {
			return nil, errors.New(cleanDockerMessage(err))
		}
		for _, n := range names {
			hooks = append(hooks, restic.Hook{When: restic.HookBefore, Kind: restic.HookStop, Container: n})
		}
	}
	run.Logf("Stelle %s aus Snapshot %s in Volume %s wieder her%s", t.SourcePath, shortSnap(t.SnapshotID), t.TargetVolume,
		map[bool]string{true: " (in place)", false: ""}[t.InPlace])
	var sum restic.RestoreSummary
	err = backup.WithHooks(ctx, host, hooks, run.Logf, func(ctx context.Context) error {
		var rerr error
		sum, rerr = rr.runner.Restore(ctx, rr.repo, t.SnapshotID+":"+t.SourcePath, backup.RestoreDir, t.Includes, nil)
		return rerr
	})
	if err != nil {
		if created {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if rerr := host.RemoveVolume(rctx, t.TargetVolume); rerr == nil {
				run.Logf("Volume %s wieder entfernt", t.TargetVolume)
			}
		}
		return nil, resticJobError(err, rr.repo)
	}
	run.Logf("%d Dateien wiederhergestellt (%d Bytes), %d übersprungen", sum.FilesRestored, sum.BytesRestored, sum.FilesSkipped)
	return map[string]any{"volume": t.TargetVolume, "inPlace": t.InPlace, "filesRestored": sum.FilesRestored,
		"bytesRestored": sum.BytesRestored, "filesSkipped": sum.FilesSkipped, "totalFiles": sum.TotalFiles}, nil
}

// backupJobFinished sends the backup notifications.
func (h *handlers) backupJobFinished(ctx context.Context, j store.Job) {
	if j.Type != jobBackup && j.Type != jobBackupCheck {
		return
	}
	name := j.Type
	if j.Type == jobBackup {
		var t backupTarget
		_ = json.Unmarshal([]byte(j.Target), &t)
		if p, err := h.opts.Store.GetBackupPolicy(ctx, t.PolicyID); err == nil {
			name = p.Name
		}
	}
	switch {
	case j.Status == store.JobFailed:
		title := fmt.Sprintf("Sicherung „%s“ fehlgeschlagen", name)
		if j.Type == jobBackupCheck {
			title = "Prüfung eines Backup-Ziels fehlgeschlagen"
		}
		h.notify(ctx, j.EnvironmentID, message{event: eventBackupFailed, severity: sevError, title: title, body: truncate(j.Error, 1000),
			link: "/jobs/" + j.ID})
	case j.Status == store.JobSucceeded && j.Type == jobBackup:
		var res backupResult
		_ = json.Unmarshal([]byte(j.Result), &res)
		h.notify(ctx, j.EnvironmentID, message{event: eventBackupSucceeded, severity: sevInfo, title: fmt.Sprintf("Sicherung „%s“ erfolgreich", name),
			body: fmt.Sprintf("Snapshot %s: %d neue und %d geänderte Dateien, %d Bytes hinzugefügt.", shortSnap(res.SnapshotID), res.FilesNew,
				res.FilesChanged, res.DataAdded), link: "/backups"})
	}
}
