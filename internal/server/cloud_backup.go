package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

// The daily backup of the stacks in CON10ER Cloud: the volumes go to the
// backup target of the operator with the same restic helper as other backups.
// Customers see when it ran and can put a stack back, never where it lies.

const (
	cloudBackupHost    = "con10er-cloud"
	cloudBackupTimeout = 4 * time.Hour
	// cloudPauseMax is how long the containers of a stack may stand still
	// for the second pass.
	cloudPauseMax   = 5 * time.Minute
	cloudPausedKey  = "cloud.paused."
	cloudBackupText = "Die Sicherung hat nicht geklappt. Wir kümmern uns darum."
)

func cloudTenantTag(id string) string { return "cloud-tenant:" + id }
func cloudStackTag(id string) string  { return "cloud-stack:" + id }

// cloudBackupWarning says what is wrong with the backup target, "" if nothing.
func (h *handlers) cloudBackupWarning(ctx context.Context, c cloudConfig) string {
	if c.BackupRepositoryID == "" {
		return "Die Stacks in der CON10ER Cloud werden nicht gesichert: Wähle ein Backup-Ziel."
	}
	uctx := store.Unscoped(ctx)
	if _, err := h.opts.Store.GetBackupRepository(uctx, c.BackupRepositoryID); err != nil {
		return "Das Backup-Ziel der CON10ER Cloud gibt es nicht mehr. Wähle ein anderes."
	}
	recent, err := h.opts.Store.CloudBackupsSince(uctx, h.cloudNow().Add(-26*time.Hour))
	if err != nil {
		return ""
	}
	failed := 0
	seen := map[string]bool{}
	for _, b := range recent { // the newest first
		if !seen[b.StackID] && b.Status == store.CloudBackupFailed {
			failed++
		}
		seen[b.StackID] = true
	}
	if failed > 0 {
		return fmt.Sprintf("Bei %d Stacks hat die letzte Sicherung nicht geklappt.", failed)
	}
	return ""
}

var berlin = sync.OnceValue(func() *time.Location {
	l, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		return time.UTC
	}
	return l
})

// lastClock is the newest moment not after now at which the clock showed hm
// (HH:MM, Europe/Berlin).
func lastClock(now time.Time, hm string) time.Time {
	t, err := time.Parse("15:04", hm)
	if err != nil {
		t = time.Date(0, 1, 1, 3, 10, 0, 0, time.UTC)
	}
	n := now.In(berlin())
	at := time.Date(n.Year(), n.Month(), n.Day(), t.Hour(), t.Minute(), 0, 0, berlin())
	if at.After(now) {
		at = time.Date(n.Year(), n.Month(), n.Day()-1, t.Hour(), t.Minute(), 0, 0, berlin())
	}
	return at
}

// cloudBackups backs up every stack that has no backup since the last
// appointed time, host by host at the same time, and forgets old ones.
// Stacks on an offline host follow when it is back.
func (h *handlers) cloudBackups(ctx context.Context) {
	uctx := store.Unscoped(ctx)
	set, err := h.cloudSettings(uctx)
	if err != nil {
		h.log.WarnContext(ctx, "cloud backup", "error", err)
		return
	}
	now := h.cloudNow()
	if set.BackupRepositoryID != "" {
		repo, err := h.opts.Store.GetBackupRepository(uctx, set.BackupRepositoryID)
		if err != nil {
			h.tellOperators(ctx, "backup_failed:target", "CON10ER Cloud ohne Sicherung", "Das Backup-Ziel der CON10ER Cloud gibt es nicht mehr.")
		} else if err := h.backupDueStacks(uctx, repo, lastClock(now, set.BackupTime)); err != nil {
			h.log.WarnContext(ctx, "cloud backup", "error", err)
		}
	}
	h.forgetCloudBackups(uctx, now.AddDate(0, 0, -set.BackupKeepDays))
}

func (h *handlers) backupDueStacks(ctx context.Context, repo store.BackupRepository, due time.Time) error {
	made, err := h.opts.Store.CloudBackupsSince(ctx, due)
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, b := range made {
		done[b.StackID] = true
	}
	slots, err := h.opts.Store.ListCloudSlots(ctx, "")
	if err != nil {
		return err
	}
	type task struct {
		slot  store.CloudSlot
		stack store.Stack
	}
	byHost := map[string][]task{}
	for _, sl := range slots {
		if !h.cloudHostOnline(sl.HostEnvID) {
			continue
		}
		stacks, err := h.opts.Store.ListStacks(ctx, sl.EnvID)
		if err != nil {
			return err
		}
		for _, s := range stacks {
			if s.ActiveRevision != nil && !done[s.ID] && s.CreatedAt.Before(due) {
				byHost[sl.HostEnvID] = append(byHost[sl.HostEnvID], task{sl, s})
			}
		}
	}
	if len(byHost) > 0 && repo.InitializedAt == nil {
		if err := h.initCloudRepo(ctx, repo); err != nil {
			h.tellOperators(ctx, "backup_failed:init", "CON10ER Cloud ohne Sicherung",
				"Das Backup-Ziel „"+repo.Name+"“ ließ sich nicht einrichten. Einzelheiten stehen im Protokoll des Servers.")
			return err
		}
	}
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		failed int
	)
	for _, list := range byHost {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, t := range list {
				if ctx.Err() != nil {
					return
				}
				// Not while a deploy or a restore works on the volumes.
				if h.ops.get(t.stack.ID) != nil {
					continue
				}
				if b, err := h.backupCloudStack(ctx, t.slot, t.stack, repo, true); err != nil {
					h.log.WarnContext(ctx, "cloud backup failed", "tenant", b.TenantID, "stack", t.stack.Name, "error", err)
					mu.Lock()
					failed++
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if failed > 0 {
		h.tellOperators(ctx, "backup_failed", "Sicherung der CON10ER Cloud fehlgeschlagen",
			fmt.Sprintf("Bei %d Stacks hat die tägliche Sicherung nicht geklappt. Einzelheiten stehen im Protokoll des Servers.", failed))
	}
	return nil
}

// initCloudRepo makes the target usable, if nobody did it yet.
func (h *handlers) initCloudRepo(ctx context.Context, r store.BackupRepository) error {
	rr, err := h.operatorRestic(ctx, r.ID)
	if err != nil {
		return err
	}
	ictx, cancel := context.WithTimeout(ctx, backupSyncTimeout)
	defer cancel()
	id, err := rr.runner.Init(ictx, rr.repo)
	if err != nil && !errors.Is(err, restic.ErrRepoExists) {
		return errors.New(rr.repo.Redactor().Redact(err.Error()))
	}
	return h.opts.Store.MarkBackupRepositoryInitialized(ctx, r.ID, id, time.Now().UTC())
}

// cloudRestic prepares restic in a slot. It runs in a helper container that
// the customer does not see.
func (h *handlers) cloudRestic(sl store.CloudSlot, r store.BackupRepository, mounts []backup.Mount, caps []string) (*restic.Runner, restic.Repository, error) {
	repo, err := h.openBackupRepo(r)
	if err != nil {
		return nil, repo, err
	}
	if repo.Kind == restic.KindLocal {
		return nil, repo, errors.New("das Backup-Ziel ist ein Ordner auf einem Host")
	}
	c, err := h.helperEngine(sl.EnvID)
	if err != nil {
		return nil, repo, err
	}
	// Without the cache volume: it would be shared between customers.
	ex := &backup.ContainerExecutor{Client: c, Image: h.backupImage(), Mounts: mounts, Files: backup.SFTPFiles(repo), CapAdd: caps}
	var exec restic.Executor = ex
	if h.opts.BackupExecutor != nil {
		exec = h.opts.BackupExecutor(c, ex)
	}
	return &restic.Runner{Executor: exec, Timeout: cloudBackupTimeout}, repo, nil
}

// cloudStackVolumes are the named volumes of a stack: created by it or used
// by its containers.
func cloudStackVolumes(ctx context.Context, c *client.Client, project string) ([]string, []container.Summary, error) {
	f := client.Filters{}.Add("label", docker.ComposeProjectLabel+"="+project)
	vols, err := c.VolumeList(ctx, client.VolumeListOptions{Filters: f})
	if err != nil {
		return nil, nil, err
	}
	cs, err := c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f})
	if err != nil {
		return nil, nil, err
	}
	out := []string{}
	for _, v := range vols.Items {
		out = append(out, v.Name)
	}
	for _, x := range cs.Items {
		for _, m := range x.Mounts {
			if m.Type == "volume" && m.Name != "" && !anonymousVolume(m.Name) {
				out = append(out, m.Name)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out), cs.Items, nil
}

func anonymousVolume(name string) bool {
	return len(name) == 64 && strings.Trim(name, "0123456789abcdef") == ""
}

// backupCloudStack makes and records a backup. The first pass runs next to
// the running stack; for the second, which only adds what changed meanwhile,
// the containers pause, so that databases are saved in a state they recover
// from.
func (h *handlers) backupCloudStack(ctx context.Context, sl store.CloudSlot, s store.Stack, r store.BackupRepository, pause bool) (store.CloudBackup, error) {
	b := store.CloudBackup{ID: uuid.NewString(), StackID: s.ID, TenantID: sl.TenantID, RepositoryID: r.ID, CreatedAt: h.cloudNow()}
	err := func() error {
		c, err := h.helperEngine(sl.EnvID)
		if err != nil {
			return err
		}
		vols, cs, err := cloudStackVolumes(ctx, c, s.Name)
		if err != nil {
			return err
		}
		b.Volumes = vols
		if len(vols) == 0 {
			return nil // the stack itself is in the database
		}
		mounts, paths := make([]backup.Mount, len(vols)), make([]string, len(vols))
		for i, v := range vols {
			mounts[i], paths[i] = backup.Mount{Volume: true, Source: v, Target: backup.VolumePath(v), ReadOnly: true}, backup.VolumePath(v)
		}
		run, repo, err := h.cloudRestic(sl, r, mounts, nil)
		if err != nil {
			return err
		}
		opts := restic.BackupOptions{Host: cloudBackupHost, Tags: []string{cloudTenantTag(sl.TenantID), cloudStackTag(s.ID)}}
		sum, err := run.Backup(ctx, repo, paths, opts)
		if err != nil {
			return errors.New(repo.Redactor().Redact(err.Error()))
		}
		b.SnapshotID = sum.SnapshotID
		running := []string{}
		for _, x := range cs {
			if x.State == container.StateRunning && slices.ContainsFunc(x.Mounts, func(m container.MountPoint) bool { return slices.Contains(vols, m.Name) }) {
				running = append(running, x.ID)
			}
		}
		if !pause || len(running) == 0 {
			return nil
		}
		second, err := h.pausedBackup(ctx, sl, c, running, func(pctx context.Context) (restic.BackupSummary, error) { return run.Backup(pctx, repo, paths, opts) })
		if err != nil || second.SnapshotID == "" {
			// The first pass is a backup all the same.
			h.log.WarnContext(ctx, "cloud backup: second pass", "stack", s.ID, "error", err)
			return nil
		}
		b.SnapshotID = second.SnapshotID
		if err := run.ForgetSnapshots(ctx, repo, []string{sum.SnapshotID}, false); err != nil {
			h.log.WarnContext(ctx, "cloud backup: forgetting the first pass", "stack", s.ID, "error", repo.Redactor().Redact(err.Error()))
		}
		return nil
	}()
	b.Status = store.CloudBackupOK
	if err != nil {
		b.Status, b.Message, b.SnapshotID = store.CloudBackupFailed, cloudBackupText, ""
		if ctx.Err() != nil || h.slotReady(sl.EnvID) != nil {
			return b, err // interrupted: once more later
		}
	}
	if serr := h.opts.Store.AddCloudBackup(context.WithoutCancel(ctx), b); serr != nil {
		return b, errors.Join(err, serr)
	}
	return b, err
}

// pausedBackup runs fn while containers pause. Which ones is on record, so
// that they go on even when the server stops in between.
func (h *handlers) pausedBackup(ctx context.Context, sl store.CloudSlot, c *client.Client, ids []string,
	fn func(context.Context) (restic.BackupSummary, error),
) (restic.BackupSummary, error) {
	bg := store.Unscoped(context.WithoutCancel(ctx))
	raw, err := json.Marshal(ids)
	if err != nil {
		return restic.BackupSummary{}, err
	}
	key := cloudPausedKey + sl.EnvID
	if err := h.opts.Store.SetSetting(bg, key, string(raw)); err != nil {
		return restic.BackupSummary{}, err
	}
	defer h.unpauseIn(bg, sl.EnvID, c, ids)
	pctx, cancel := context.WithTimeout(ctx, cloudPauseMax)
	defer cancel()
	for _, id := range ids {
		if _, err := c.ContainerPause(pctx, id, client.ContainerPauseOptions{}); err != nil && !docker.IsNotFound(err) && !docker.IsConflict(err) {
			return restic.BackupSummary{}, err
		}
	}
	return fn(pctx)
}

func (h *handlers) unpauseIn(ctx context.Context, envID string, c *client.Client, ids []string) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ok := true
	for _, id := range ids {
		if _, err := c.ContainerUnpause(ctx, id, client.ContainerUnpauseOptions{}); err != nil && !docker.IsNotFound(err) && !docker.IsConflict(err) &&
			!strings.Contains(err.Error(), "not paused") {
			ok = false
			h.log.WarnContext(ctx, "cloud backup: container stays paused, trying again", "error", err)
		}
	}
	if ok {
		if err := h.opts.Store.SetSetting(ctx, cloudPausedKey+envID, "[]"); err != nil {
			h.log.WarnContext(ctx, "cloud backup", "error", err)
		}
	}
}

// cloudUnpause lets containers go on that a stopped server or a lost
// connection left paused. No backup runs meanwhile.
func (h *handlers) cloudUnpause(ctx context.Context) {
	uctx := store.Unscoped(ctx)
	slots, err := h.opts.Store.ListCloudSlots(uctx, "")
	if err != nil {
		return
	}
	for _, sl := range slots {
		raw, ok, err := h.opts.Store.LookupSetting(uctx, cloudPausedKey+sl.EnvID)
		var ids []string
		if err != nil || !ok || json.Unmarshal([]byte(raw), &ids) != nil || len(ids) == 0 || h.slotReady(sl.EnvID) != nil {
			continue
		}
		if c, err := h.helperEngine(sl.EnvID); err == nil {
			h.unpauseIn(uctx, sl.EnvID, c, ids)
		}
	}
}

// operatorRestic runs restic for the whole repository on a cloud host that is
// online, as the operator.
func (h *handlers) operatorRestic(ctx context.Context, repoID string) (*resticRun, error) {
	octx := store.WithTenant(ctx, store.DefaultTenantID)
	r, err := h.opts.Store.GetBackupRepository(octx, repoID)
	if err != nil {
		return nil, err
	}
	hosts, err := h.onlineCloudHosts(store.Unscoped(ctx))
	if err != nil {
		return nil, err
	}
	for _, id := range hosts {
		rr, err := h.resticOn(octx, id, r, nil, nil, nil)
		if err == nil {
			return rr, nil
		}
		h.log.WarnContext(ctx, "cloud backup: restic", "host", id, "error", err)
	}
	return nil, errCloudOffline
}

// forgetCloudBackups removes backups from before t.
func (h *handlers) forgetCloudBackups(ctx context.Context, t time.Time) {
	old, err := h.opts.Store.ListOldCloudBackups(ctx, t)
	if err != nil {
		h.log.WarnContext(ctx, "cloud backup", "error", err)
		return
	}
	byRepo := map[string][]store.CloudBackup{}
	for _, b := range old {
		byRepo[b.RepositoryID] = append(byRepo[b.RepositoryID], b)
	}
	for id, list := range byRepo {
		var snaps []string
		for _, b := range list {
			if b.SnapshotID != "" {
				snaps = append(snaps, b.SnapshotID)
			}
		}
		if len(snaps) > 0 {
			rr, err := h.operatorRestic(ctx, id)
			if err == nil {
				err = rr.runner.ForgetSnapshots(ctx, rr.repo, snaps, true)
				if err != nil {
					err = errors.New(rr.repo.Redactor().Redact(err.Error()))
				}
			}
			// A target that was removed took its backups with it.
			if err != nil && !isStoreNotFound(err) {
				h.log.WarnContext(ctx, "cloud backup: forgetting old ones", "error", err)
				continue
			}
		}
		for _, b := range list {
			if err := h.opts.Store.DeleteCloudBackup(ctx, b.ID); err != nil {
				h.log.WarnContext(ctx, "cloud backup", "error", err)
			}
		}
	}
}

// dropCloudBackups removes every backup of a deleted customer from a target.
func (h *handlers) dropCloudBackups(ctx context.Context, c store.CloudCleanup) error {
	rr, err := h.operatorRestic(ctx, c.RepositoryID)
	if isStoreNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	list, err := rr.runner.Snapshots(ctx, rr.repo, restic.SnapshotFilter{Tags: []string{cloudTenantTag(c.TenantID)}})
	if err != nil {
		return errors.New(rr.repo.Redactor().Redact(err.Error()))
	}
	ids := []string{}
	for _, s := range list {
		if slices.Contains(s.Tags, cloudTenantTag(c.TenantID)) {
			ids = append(ids, s.ID)
		}
	}
	if err := rr.runner.ForgetSnapshots(ctx, rr.repo, ids, true); err != nil {
		return errors.New(rr.repo.Redactor().Redact(err.Error()))
	}
	return nil
}

// ---- customers ----

func (h *handlers) loadCloudStack(ctx context.Context, perm, id string) (store.Stack, store.CloudSlot, error) {
	if _, err := require(ctx, ""); err != nil {
		return store.Stack{}, store.CloudSlot{}, err
	}
	s, e, err := h.loadStack(ctx, perm, id)
	if err != nil {
		return s, store.CloudSlot{}, err
	}
	if !h.opts.Cloud.Enabled || !isSlot(e) {
		return s, store.CloudSlot{}, errStatus(http.StatusNotFound, "not_cloud", "Der Stack läuft nicht in der CON10ER Cloud")
	}
	sl, err := h.opts.Store.GetCloudSlot(store.Unscoped(ctx), e.ID)
	return s, sl, err
}

func (h *handlers) ListCloudStackBackups(ctx context.Context, req api.ListCloudStackBackupsRequestObject) (api.ListCloudStackBackupsResponseObject, error) {
	s, _, err := h.loadCloudStack(ctx, auth.PermStackRead, req.StackId)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListCloudBackups(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	out := api.ListCloudStackBackups200JSONResponse{}
	for _, b := range list {
		out = append(out, api.CloudStackBackup{Id: b.ID, CreatedAt: b.CreatedAt.UTC(), Status: api.CloudStackBackupStatus(b.Status),
			Volumes: len(b.Volumes), Message: nonEmpty(b.Message)})
	}
	return out, nil
}

func (h *handlers) RestoreCloudStackBackup(ctx context.Context, req api.RestoreCloudStackBackupRequestObject) (api.RestoreCloudStackBackupResponseObject, error) {
	s, sl, err := h.loadCloudStack(ctx, auth.PermStackDeploy, req.StackId)
	if err != nil {
		return nil, err
	}
	b, err := h.opts.Store.GetCloudBackup(ctx, s.ID, req.BackupId)
	if isStoreNotFound(err) || err == nil && b.Status != store.CloudBackupOK {
		return nil, errStatus(http.StatusGone, "backup_gone", "Diese Sicherung gibt es nicht mehr")
	}
	if err != nil {
		return nil, err
	}
	if b.SnapshotID == "" {
		return nil, errStatus(http.StatusConflict, "backup_empty", "In dieser Sicherung sind keine Daten: Der Stack hatte keine Volumes")
	}
	if err := h.slotReady(sl.EnvID); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetBackupRepository(store.Unscoped(ctx), b.RepositoryID)
	if err != nil {
		return nil, errStatus(http.StatusGone, "backup_gone", "Diese Sicherung gibt es nicht mehr")
	}
	if _, on := h.fourEyesRule(ctx, store.RuleBackupRestore, sl.EnvID); on && !approvedByFourEyes(ctx) {
		return nil, h.fileFourEyes(ctx, "Daten von "+s.Name+" aus einer Sicherung zurücksetzen", toolFourEyesRestore,
			fourEyesRestoreArgs{SnapshotID: b.ID, EnvironmentID: sl.EnvID, StackID: s.ID})
	}
	op, _, err := h.startOperation(ctx, s, "restore", nil, func(bctx context.Context, log *liveOp) (*int64, error) {
		return nil, h.restoreCloudStack(store.Unscoped(bctx), log, sl, s, b, r)
	})
	if err != nil {
		return nil, err
	}
	return api.RestoreCloudStackBackup202JSONResponse(op), nil
}

var errCloudRestore = errors.New("die Daten ließen sich nicht zurücksetzen; der Stand davor steht in der Liste der Sicherungen")

// restoreCloudStack puts the volumes of a stack back.
func (h *handlers) restoreCloudStack(ctx context.Context, log io.Writer, sl store.CloudSlot, s store.Stack, b store.CloudBackup, r store.BackupRepository) error {
	say := func(f string, a ...any) { _, _ = fmt.Fprintf(log, f+"\n", a...) }
	fail := func(err error) error {
		h.log.WarnContext(ctx, "cloud restore failed", "stack", s.ID, "error", err)
		return errCloudRestore
	}
	c, err := h.helperEngine(sl.EnvID)
	if err != nil {
		return errCloudOffline
	}
	_, cs, err := cloudStackVolumes(ctx, c, s.Name)
	if err != nil {
		return fail(err)
	}
	// Networks and containers stay; only what was running starts again.
	var stopped []string
	defer func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		for _, id := range slices.Backward(stopped) {
			if _, err := c.ContainerStart(sctx, id, client.ContainerStartOptions{}); err != nil && !docker.IsNotFound(err) {
				h.log.WarnContext(ctx, "cloud restore: starting", "stack", s.ID, "error", err)
				say("Ein Container ließ sich nicht starten. Starte den Stack von Hand neu.")
			}
		}
	}()
	say("Stack wird angehalten …")
	for _, x := range cs {
		if x.State != container.StateRunning && x.State != container.StatePaused {
			continue
		}
		if _, err := c.ContainerStop(ctx, x.ID, client.ContainerStopOptions{}); err != nil && !docker.IsNotFound(err) {
			return fail(err)
		}
		stopped = append(stopped, x.ID)
	}
	say("Der jetzige Stand wird vorher gesichert …")
	if _, err := h.backupCloudStack(ctx, sl, s, r, false); err != nil {
		return fail(err)
	}
	for i, v := range b.Volumes {
		say("Daten %d von %d werden zurückgesetzt: %s", i+1, len(b.Volumes), v)
		if _, err := c.VolumeInspect(ctx, v, client.VolumeInspectOptions{}); docker.IsNotFound(err) {
			_, err := c.VolumeCreate(ctx, client.VolumeCreateOptions{Name: v, Labels: map[string]string{docker.ComposeProjectLabel: s.Name,
				"com.docker.compose.volume": strings.TrimPrefix(v, s.Name+"_")}})
			if err != nil {
				return fail(err)
			}
		} else if err != nil {
			return fail(err)
		}
		run, repo, err := h.cloudRestic(sl, r, []backup.Mount{{Volume: true, Source: v, Target: backup.RestoreDir}}, backup.RestoreCaps)
		if err != nil {
			return fail(err)
		}
		if _, err := run.RestoreExact(ctx, repo, b.SnapshotID+":"+backup.VolumePath(v), backup.RestoreDir); err != nil {
			return fail(errors.New(repo.Redactor().Redact(err.Error())))
		}
	}
	say("Fertig. Der Stack startet wieder.")
	return nil
}
