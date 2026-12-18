package server

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/fullbackup"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/store"
)

// The automatic Komplettsicherung: every night (or once a week) per tenant
// and for the server, encrypted for the backup key, onto a backup target,
// with retention; and the weekly check of the newest file (checksum,
// signature, completeness – without the key).

// fbTick is how often the loop looks for due work.
var fbTick = 30 * time.Second

func (h *handlers) fbLoop(ctx context.Context) {
	defer h.fb.wg.Wait()
	t := time.NewTicker(fbTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		h.fbTickOnce(ctx)
		h.fbCleanup(ctx)
	}
}

func fbLocation(name string) *time.Location {
	if loc, err := time.LoadLocation(name); err == nil && name != "" {
		return loc
	}
	return time.UTC
}

// fbNextRun is the next run of a schedule after t (skipping a
// maintenance window).
func fbNextRun(s store.FullBackupSchedule, t time.Time, win *store.MaintenanceWindow) time.Time {
	loc := fbLocation(s.Timezone)
	lt := t.In(loc)
	next := time.Date(lt.Year(), lt.Month(), lt.Day(), s.MinuteOfDay/60, s.MinuteOfDay%60, 0, 0, loc)
	for !next.After(t) || (s.Frequency == "weekly" && int(next.Weekday()) != s.Weekday) {
		next = next.AddDate(0, 0, 1)
	}
	if win != nil && win.Enabled {
		w := assistant.Window{StartMinute: win.StartMinute, EndMinute: win.EndMinute, Weekdays: win.Weekdays, WeekOfMonth: win.WeekOfMonth}
		if occ, ok := w.Current(next, loc); ok {
			next = occ.End.Add(time.Minute)
		}
	}
	return next.UTC()
}

func (h *handlers) fbScheduleWindow(ctx context.Context, s store.FullBackupSchedule) *store.MaintenanceWindow {
	if s.SkipWindowID == "" {
		return nil
	}
	w, err := h.opts.Store.GetMaintenanceWindow(store.WithTenant(ctx, s.TenantID), s.SkipWindowID)
	if err != nil {
		return nil
	}
	return &w
}

// fbTickOnce starts due backups and checks.
func (h *handlers) fbTickOnce(ctx context.Context) {
	ctx = store.Unscoped(ctx)
	scheds, err := h.opts.Store.ListFullBackupSchedules(ctx)
	if err != nil {
		return
	}
	now := h.fb.now().UTC()
	for _, s := range scheds {
		if !s.Enabled {
			continue
		}
		if s.NextRunAt == nil {
			next := fbNextRun(s, now, h.fbScheduleWindow(ctx, s))
			_ = h.opts.Store.MarkFullBackupScheduleRun(ctx, s.Scope, s.LastRunAt, &next)
			continue
		}
		if !s.NextRunAt.After(now) {
			next := fbNextRun(s, now, h.fbScheduleWindow(ctx, s))
			last := now
			_ = h.opts.Store.MarkFullBackupScheduleRun(ctx, s.Scope, &last, &next)
			h.fb.wg.Add(1)
			go func(s store.FullBackupSchedule) {
				defer h.fb.wg.Done()
				_, _ = h.fbRunScheduled(ctx, s)
			}(s)
			continue
		}
		if h.fbCheckDue(s, now) {
			_ = h.opts.Store.MarkFullBackupScheduleCheck(ctx, s.Scope, now)
			h.fb.wg.Add(1)
			go func(s store.FullBackupSchedule) {
				defer h.fb.wg.Done()
				h.fbWeeklyCheck(ctx, s)
			}(s)
		}
	}
}

// fbCheckDue: once a week on the check day, after the night's backup.
func (h *handlers) fbCheckDue(s store.FullBackupSchedule, now time.Time) bool {
	if s.CheckWeekday < 0 {
		return false
	}
	loc := fbLocation(s.Timezone)
	lt := now.In(loc)
	if int(lt.Weekday()) != s.CheckWeekday || lt.Hour()*60+lt.Minute() < s.MinuteOfDay+60 {
		return false
	}
	return s.LastCheckAt == nil || now.Sub(*s.LastCheckAt) > 24*time.Hour
}

// fbRunScheduled writes the automatic backup of a schedule.
func (h *handlers) fbRunScheduled(ctx context.Context, s store.FullBackupSchedule) (store.FullBackupFile, error) {
	req := fbExportRequest{Scope: s.Scope, TenantID: s.TenantID, Kind: fullbackup.KindTenant, Origin: "auto", WithData: s.WithData,
		Audit: s.IncludeAudit, Subtenants: s.IncludeSubtenants, Wrap: fullbackup.WrapKey, Destination: "target", RepositoryID: s.RepositoryID,
		SecondRepoID: s.SecondRepositoryID, Folder: s.Folder, CreatedBy: "System (Zeitplan)"}
	if s.Scope == store.FullBackupServerScope {
		req.Kind, req.TenantID = fullbackup.KindServer, ""
	}
	if s.RepositoryID == "" {
		req.Destination = "download"
	}
	if err := h.fbClaim(s.Scope, "Sicherung"); err != nil {
		return store.FullBackupFile{}, err
	}
	defer h.fbRelease(s.Scope)
	rec, err := h.fbNewRecord(ctx, req)
	if err != nil {
		return rec, err
	}
	if _, err := h.fbKey(ctx, s.Scope); err != nil {
		rec.Status, rec.Error = store.FullBackupFailed, errMessage(err)
		fin := time.Now().UTC()
		rec.FinishedAt = &fin
		_ = h.opts.Store.UpdateFullBackupFile(ctx, rec)
		h.fbNotifyFailure(ctx, req, rec)
		return rec, err
	}
	if s.RunPoliciesFirst && !s.WithData && s.Scope != store.FullBackupServerScope {
		h.fbRunPolicies(ctx, s.TenantID)
	}
	return h.fbRunExport(ctx, req, rec)
}

// fbRunPolicies runs every backup policy of a tenant and waits, so the
// snapshot references of the file are fresh.
func (h *handlers) fbRunPolicies(ctx context.Context, tenant string) {
	pols, err := h.opts.Store.ListBackupPolicies(store.WithTenant(ctx, tenant), "")
	if err != nil {
		return
	}
	a := withActor(ctx, actor{Type: "system", Name: "scheduler"})
	var started []store.Job
	for _, p := range pols {
		norm, lock, err := h.kinds[jobBackup].prepare(a, p.EnvironmentID, marshalTarget(backupTarget{PolicyID: p.ID}))
		if err != nil {
			continue
		}
		j, err := h.runner.Enqueue(a, jobs.Spec{Type: jobBackup, EnvironmentID: p.EnvironmentID, Target: norm, LockKey: lock, MaxAttempts: 1,
			CreatedBy: "scheduler", ActorType: "system"})
		if err == nil {
			started = append(started, j)
		}
	}
	deadline := time.Now().Add(6 * time.Hour)
	for _, j := range started {
		for !jobDone(j.Status) && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			if cur, err := h.opts.Store.GetJob(ctx, j.ID); err == nil {
				j = cur
			}
		}
	}
	// Refresh the snapshot cache of the targets used.
	seen := map[string]bool{}
	for _, p := range pols {
		if seen[p.RepositoryID] {
			continue
		}
		seen[p.RepositoryID] = true
		r, err := h.opts.Store.GetBackupRepository(ctx, p.RepositoryID)
		if err != nil {
			continue
		}
		envID, err := h.helperEnv(ctx, "", r.EnvironmentID)
		if err != nil {
			continue
		}
		if rr, err := h.resticOn(ctx, envID, r, nil, nil, nil); err == nil {
			_, _ = h.refreshSnapshots(ctx, rr, r.ID)
		}
	}
}

// fbCheckResult is the outcome of a check without key.
type fbCheckResult struct {
	OK          bool     `json:"ok"`
	ChecksumOK  bool     `json:"checksumOk"`
	SignatureOK bool     `json:"signatureOk"`
	OwnSigner   bool     `json:"ownSigner"`
	Complete    bool     `json:"complete"`
	Parts       int      `json:"parts"`
	Problems    []string `json:"problems,omitempty"`
}

// fbCheckFile verifies a stored file: from its local copy or fetched from
// the target into a temporary file.
func (h *handlers) fbCheckStored(ctx context.Context, f store.FullBackupFile) (fbCheckResult, error) {
	p := f.LocalPath
	if p == "" || !fileExists(p) {
		if f.SnapshotID == "" {
			return fbCheckResult{}, errors.New("die Datei liegt weder hier noch auf einem Backup-Ziel")
		}
		dir, err := h.fbDir("work")
		if err != nil {
			return fbCheckResult{}, err
		}
		p = filepath.Join(dir, uuid.NewString()+fullbackup.Extension)
		defer func() { _ = os.Remove(p) }()
		out, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // path built by the server
		if err != nil {
			return fbCheckResult{}, err
		}
		err = h.fbFetch(ctx, f, out)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fbCheckResult{}, err
		}
	}
	return h.fbCheckPath(ctx, p)
}

func (h *handlers) fbCheckPath(ctx context.Context, p string) (fbCheckResult, error) {
	fh, err := os.Open(p) //nolint:gosec // path built by the server
	if err != nil {
		return fbCheckResult{}, err
	}
	defer func() { _ = fh.Close() }()
	st, err := fh.Stat()
	if err != nil {
		return fbCheckResult{}, err
	}
	bf, err := fullbackup.Open(fh, st.Size())
	if err != nil {
		return fbCheckResult{OK: false, Problems: []string{errMessage(err)}}, nil
	}
	v, err := bf.Verify()
	if err != nil {
		return fbCheckResult{}, err
	}
	res := fbCheckResult{OK: v.OK(), ChecksumOK: v.ChecksumOK, SignatureOK: v.SignatureOK, Complete: v.Complete, Parts: len(bf.Header.Parts),
		Problems: v.Problems}
	if key, err := h.fbSigningKey(ctx); err == nil && v.SigningKey != nil {
		res.OwnSigner = string(key.Public().(ed25519.PublicKey)) == string(v.SigningKey)
	}
	return res, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// fbWeeklyCheck checks the newest automatic file of a scope.
func (h *handlers) fbWeeklyCheck(ctx context.Context, s store.FullBackupSchedule) {
	files, err := h.opts.Store.ListFullBackupFiles(ctx, s.Scope, 20)
	if err != nil {
		return
	}
	i := slices.IndexFunc(files, func(f store.FullBackupFile) bool { return f.Status == store.FullBackupOK && f.Kind != "checkpoint" })
	if i < 0 {
		return
	}
	f := files[i]
	res, err := h.fbCheckStored(ctx, f)
	h.fbRecordCheck(ctx, &f, res, err, "weekly")
}

// fbRecordCheck stores the outcome of a check, audits it and reports
// failures.
func (h *handlers) fbRecordCheck(ctx context.Context, f *store.FullBackupFile, res fbCheckResult, err error, kind string) {
	now := time.Now().UTC()
	f.CheckAt = &now
	switch {
	case err != nil:
		f.CheckStatus, f.CheckDetail = "failed", truncate(errMessage(err), 500)
	case !res.OK:
		f.CheckStatus, f.CheckDetail = "failed", truncate(strings.Join(res.Problems, "; "), 500)
	default:
		f.CheckStatus, f.CheckDetail = "ok", fmt.Sprintf("%d Teile, Prüfsumme und Signatur stimmen", res.Parts)
	}
	_ = h.opts.Store.UpdateFullBackupFile(store.Unscoped(ctx), *f)
	outcome := outcomeSuccess
	if f.CheckStatus != "ok" {
		outcome = outcomeFailure
	}
	actx := ctx
	if kind == "weekly" {
		actx = withActor(store.Unscoped(ctx), actor{Type: "system", Name: "scheduler"})
	}
	h.audit(actx, auditEntry{Action: "fullbackup.check", ResourceType: "fullbackup", ResourceID: f.ID, ResourceName: f.Name, Outcome: outcome,
		Details: map[string]any{"kind": f.Kind, "check": kind, "status": f.CheckStatus, "detail": f.CheckDetail, "sha256": f.SHA256}, TenantID: f.TenantID})
	if f.CheckStatus != "ok" {
		tenant := f.TenantID
		if tenant == "" {
			tenant = store.DefaultTenantID
		}
		h.notify(store.WithTenant(ctx, tenant), "", message{event: eventFullBackupCheckFailed, severity: sevError,
			title: "Prüfung der Komplettsicherung fehlgeschlagen", body: f.Name + ": " + f.CheckDetail, link: "/backups?tab=complete"})
	}
}

// fbCleanup removes expired local copies and finished import sessions.
func (h *handlers) fbCleanup(ctx context.Context) {
	ctx = store.Unscoped(ctx)
	now := time.Now()
	files, err := h.opts.Store.ListFullBackupFiles(ctx, "", 0)
	if err == nil {
		for _, f := range files {
			if f.LocalPath != "" && f.LocalExpiresAt != nil && now.After(*f.LocalExpiresAt) {
				_ = os.Remove(f.LocalPath)
				if f.Kind == "checkpoint" {
					_ = h.opts.Store.DeleteFullBackupFile(ctx, f.ID)
					continue
				}
				f.LocalPath, f.LocalExpiresAt = "", nil
				if f.SnapshotID == "" {
					f.Status = "expired"
				}
				_ = h.opts.Store.UpdateFullBackupFile(ctx, f)
			}
		}
	}
	h.fb.mu.Lock()
	for id, s := range h.fb.sessions {
		if now.After(s.expires) && s.run.Status != fbRunApplying {
			s.close()
			delete(h.fb.sessions, id)
		}
	}
	h.fb.mu.Unlock()
	// Uploads nobody opened.
	if dir, err := h.fbDir("uploads"); err == nil {
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > 6*time.Hour {
					_ = os.Remove(filepath.Join(dir, e.Name()))
				}
			}
		}
	}
}
