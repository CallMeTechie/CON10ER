package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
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
// backup target of the operator (cloud_archive.go says how).
// Customers see when it ran and can put a stack back, never where it lies.

const (
	cloudBackupHost = "con10er-cloud"
	// cloudPauseMax is how long the containers of a stack may stand still
	// for a backup.
	cloudPauseMax   = 5 * time.Minute
	cloudPausedKey  = "cloud.paused."
	cloudBackupText = "Die Sicherung hat nicht geklappt. Wir kümmern uns darum."
	cloudBackupBig  = "Der Stack hat mehr Daten oder Dateien, als CON10ER sichern kann. Räum bitte auf."
	cloudBackupSlow = "Die Sicherung hat zu lange gedauert. Wir versuchen es bald noch einmal."
)

func cloudStackTag(id string) string { return "cloud-stack:" + id }

// cloudBackupWarning says what is wrong with the backup target, "" if nothing.
func (h *handlers) cloudBackupWarning(ctx context.Context, c cloudConfig) *api.CloudMessage {
	if c.BackupRepositoryID == "" {
		return ptr(cloudMessage("backup_no_target", "Die Stacks in der CON10ER Cloud werden nicht gesichert: Wähle ein Backup-Ziel."))
	}
	uctx := store.Unscoped(ctx)
	if _, err := h.opts.Store.GetBackupRepository(uctx, c.BackupRepositoryID); err != nil {
		return ptr(cloudMessage("backup_target_gone", "Das Backup-Ziel der CON10ER Cloud gibt es nicht mehr. Wähle ein anderes."))
	}
	if _, err := h.cloudBackupEnv(uctx); errors.Is(err, errNoBackupHost) {
		return ptr(cloudMessage("backup_no_host", errMessage(err)+"."))
	}
	recent, err := h.opts.Store.CloudBackupsSince(uctx, h.cloudNow().Add(-26*time.Hour))
	if err != nil {
		return nil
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
		return ptr(cloudMessage("backup_failed", fmt.Sprintf("Bei %d Stacks hat die letzte Sicherung nicht geklappt.", failed), "count", strconv.Itoa(failed)))
	}
	return nil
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

// Budgets of a backup: a customer with much data or many files holds up the
// others on the host only for so long.
const (
	cloudStackBudget  = time.Hour
	cloudTenantBudget = 2 * time.Hour // per round
	cloudDockerCall   = 2 * time.Minute
	cloudScanBudget   = 10 * time.Minute
	cloudRestoreMax   = 2 * time.Hour
	cloudForgetBudget = time.Hour
	// After a failure the next try waits an hour, then two; after the third
	// it is the turn of the next day.
	cloudBackupTries = 3
	// More apparent size than this (or twice the disk of a stack) and more
	// files are not backed up; up to cloudPauseBytes the containers pause.
	cloudBackupBytes = 200 << 30
	cloudBackupFiles = 2_000_000
	cloudPauseBytes  = 15 << 30
)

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
	var wg sync.WaitGroup
	if done, ok := h.cloud.keep.rounds.try("forget"); ok {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer done()
			h.forgetCloudBackups(uctx, now.AddDate(0, 0, -set.BackupKeepDays))
		}()
	}
	defer wg.Wait()
	var repo *store.BackupRepository
	if set.BackupRepositoryID != "" {
		r, err := h.opts.Store.GetBackupRepository(uctx, set.BackupRepositoryID)
		if err != nil {
			h.tellOperators(ctx, "backup_failed:target", "CON10ER Cloud ohne Sicherung", "Das Backup-Ziel der CON10ER Cloud gibt es nicht mehr.")
		} else {
			repo = &r
		}
	}
	h.backupRounds(uctx, repo, lastClock(now, set.BackupTime))
}

// backupRounds starts a round on every host that has none running, and waits
// for those it started.
func (h *handlers) backupRounds(ctx context.Context, repo *store.BackupRepository, due time.Time) {
	hosts, err := h.onlineCloudHosts(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "cloud backup", "error", err)
		return
	}
	var wg sync.WaitGroup
	for _, id := range hosts {
		done, ok := h.cloud.keep.rounds.try("backup/" + id)
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer done()
			h.cloudUnpause(ctx, id) // what a stopped server left paused
			if repo == nil {
				return
			}
			if err := h.backupHostRound(ctx, id, *repo, due); err != nil {
				h.log.WarnContext(ctx, "cloud backup", "error", err)
			}
		}()
	}
	wg.Wait()
}

type backupTask struct {
	slot  store.CloudSlot
	stack store.Stack
	last  time.Time // the last good backup
}

// backupTasks are the stacks on a host whose backup is due, one of every
// customer in turn, the longest without a backup first.
func (h *handlers) backupTasks(ctx context.Context, hostEnvID string, due time.Time) ([]backupTask, error) {
	made, err := h.opts.Store.CloudBackupsSince(ctx, due)
	if err != nil {
		return nil, err
	}
	good := map[string]bool{}
	tries, tried := map[string]int{}, map[string]time.Time{}
	for _, b := range made { // the newest first
		if b.Status == store.CloudBackupOK {
			good[b.StackID] = true
			continue
		}
		if tries[b.StackID]++; tries[b.StackID] == 1 {
			tried[b.StackID] = b.CreatedAt
		}
	}
	wait := func(id string) bool {
		n := tries[id]
		return good[id] || n >= cloudBackupTries || n > 0 && h.cloudNow().Sub(tried[id]) < time.Duration(n)*time.Hour
	}
	last, err := h.opts.Store.LastCloudBackups(ctx, "")
	if err != nil {
		return nil, err
	}
	slots, err := h.opts.Store.ListCloudSlots(ctx, "")
	if err != nil {
		return nil, err
	}
	var queues [][]backupTask
	for _, sl := range slots {
		if sl.HostEnvID != hostEnvID {
			continue
		}
		stacks, err := h.opts.Store.ListStacks(ctx, sl.EnvID)
		if err != nil {
			return nil, err
		}
		var q []backupTask
		for _, s := range stacks {
			if s.ActiveRevision != nil && !wait(s.ID) && s.CreatedAt.Before(due) {
				q = append(q, backupTask{sl, s, last[s.ID]})
			}
		}
		if len(q) > 0 {
			slices.SortStableFunc(q, func(a, b backupTask) int { return a.last.Compare(b.last) })
			queues = append(queues, q)
		}
	}
	slices.SortStableFunc(queues, func(a, b []backupTask) int { return a[0].last.Compare(b[0].last) })
	var out []backupTask
	for i := 0; ; i++ {
		n := len(out)
		for _, q := range queues {
			if i < len(q) {
				out = append(out, q[i])
			}
		}
		if len(out) == n {
			return out, nil
		}
	}
}

func (h *handlers) backupHostRound(ctx context.Context, hostEnvID string, repo store.BackupRepository, due time.Time) error {
	tasks, err := h.backupTasks(ctx, hostEnvID, due)
	if err != nil {
		return err
	}
	spent := map[string]time.Duration{} // by tenant
	var failed []string
	byReason := map[string][]string{} // stacks for the notice
	for _, t := range tasks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Not while a deploy or a restore works on the volumes. Who has used
		// up the budget goes on in the next round, after everybody else.
		if h.ops.get(t.stack.ID) != nil || spent[t.slot.TenantID] >= cloudTenantBudget {
			continue
		}
		start := time.Now()
		b, err := h.backupCloudStack(ctx, t.slot, t.stack, repo, true)
		spent[t.slot.TenantID] += time.Since(start)
		if err != nil && !errors.Is(err, errCloudBusy) {
			h.log.WarnContext(ctx, "cloud backup failed", "tenant", b.TenantID, "stack", t.stack.Name, "error", err)
			why, code := "Fehler", "failed"
			switch {
			case errors.Is(err, errBackupTooBig):
				why, code = "zu viele Daten oder Dateien", "tooBig"
			case errors.Is(err, context.DeadlineExceeded):
				why, code = "dauerte zu lange", "tooLong"
			}
			failed = append(failed, fmt.Sprintf("%s, Stack „%s“ (%s)", h.cloudTenantName(ctx, t.slot.TenantID), t.stack.Name, why))
			if len(failed) <= 10 {
				byReason[code] = append(byReason[code], h.cloudTenantName(ctx, t.slot.TenantID)+" / "+t.stack.Name)
			}
		}
	}
	if n := len(failed); n > 0 {
		if n > 10 {
			failed = append(failed[:10], "…")
		}
		h.tellOperators(ctx, "backup_failed", "Sicherung der CON10ER Cloud fehlgeschlagen",
			fmt.Sprintf("Bei %d Stacks hat die tägliche Sicherung nicht geklappt: %s. CON10ER versucht es noch einmal, Einzelheiten stehen im Protokoll des Servers.",
				n, strings.Join(failed, "; ")),
			"count", strconv.Itoa(n), "failed", strings.Join(byReason["failed"], ", "), "tooBig", strings.Join(byReason["tooBig"], ", "),
			"tooLong", strings.Join(byReason["tooLong"], ", "))
	}
	return nil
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

// volumeUsers are the containers of the customer, of whatever stack, that use
// one of the volumes and run or pause.
func volumeUsers(ctx context.Context, c *client.Client, vols []string) ([]container.Summary, error) {
	cs, err := c.ContainerList(ctx, client.ContainerListOptions{})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(cs.Items, func(x container.Summary) bool {
		return x.Labels[backup.HelperLabel] != "" || x.State != container.StateRunning && x.State != container.StatePaused ||
			!slices.ContainsFunc(x.Mounts, func(m container.MountPoint) bool { return slices.Contains(vols, m.Name) })
	}), nil
}

// errCloudBusy: another operation has the stack, the backup follows later.
var errCloudBusy = errors.New("the stack is busy")

// backupCloudStack makes and records a backup. With pause every container
// that uses the volumes pauses meanwhile, so that databases are saved in a
// state they recover from; when that takes too long, the backup is made next
// to the running stack.
func (h *handlers) backupCloudStack(ctx context.Context, sl store.CloudSlot, s store.Stack, r store.BackupRepository, pause bool) (store.CloudBackup, error) {
	b := store.CloudBackup{ID: uuid.NewString(), StackID: s.ID, TenantID: sl.TenantID, RepositoryID: r.ID, CreatedAt: h.cloudNow()}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, cloudStackBudget)
	defer cancel()
	err := func() error {
		c, err := h.helperEngine(sl.EnvID)
		if err != nil {
			return err
		}
		lctx, done := context.WithTimeout(ctx, cloudDockerCall)
		vols, _, err := cloudStackVolumes(lctx, c, s.Name)
		done()
		if err != nil {
			return err
		}
		b.Volumes = vols
		if len(vols) == 0 {
			return nil // the stack itself is in the database
		}
		size, err := h.scanVolumes(ctx, sl, vols)
		if err != nil {
			return err
		}
		rr, err := h.cloudRepo(ctx, sl.TenantID, r, true)
		if err != nil {
			return err
		}
		opts := restic.BackupOptions{Host: cloudBackupHost, Tags: []string{cloudStackTag(s.ID)}}
		if pause && size <= cloudPauseBytes {
			b.SnapshotID, err = h.pausedBackup(ctx, sl, s, c, vols, func(pctx context.Context) (string, error) {
				return h.saveVolumes(pctx, sl, rr, vols, size, opts, false)
			})
			if err == nil || ctx.Err() != nil || errors.Is(err, errCloudBusy) || errors.Is(err, errBackupTooBig) {
				return err
			}
			h.log.WarnContext(ctx, "cloud backup: not while the containers pause", "stack", s.ID, "error", err)
		}
		b.SnapshotID, err = h.saveVolumes(ctx, sl, rr, vols, size, opts, pause)
		return err
	}()
	b.Status = store.CloudBackupOK
	if err != nil {
		b.Status, b.Message, b.SnapshotID = store.CloudBackupFailed, cloudBackupText, ""
		if errors.Is(err, errBackupTooBig) {
			b.Message = cloudBackupBig
		} else if ctx.Err() != nil {
			b.Message, err = cloudBackupSlow, fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
		}
		if parent.Err() != nil || errors.Is(err, errCloudBusy) || h.slotReady(sl.EnvID) != nil {
			return b, err // interrupted: once more later
		}
	}
	if serr := h.opts.Store.AddCloudBackup(context.WithoutCancel(ctx), b); serr != nil {
		return b, errors.Join(err, serr)
	}
	return b, err
}

// pausedBackup runs fn while the containers that use the volumes pause, and
// no deploy starts. Which ones is on record, so that they go on even when the
// server stops in between.
func (h *handlers) pausedBackup(ctx context.Context, sl store.CloudSlot, s store.Stack, c *client.Client, vols []string,
	fn func(context.Context) (string, error),
) (string, error) {
	if _, ok := h.ops.start(s.ID, "backup-"+uuid.NewString()); !ok {
		return "", errCloudBusy
	}
	defer h.ops.done(s.ID)
	users, err := volumeUsers(ctx, c, vols)
	if err != nil {
		return "", err
	}
	ids := []string{}
	for _, x := range users {
		if x.State == container.StateRunning {
			ids = append(ids, x.ID)
		}
	}
	bg := store.Unscoped(context.WithoutCancel(ctx))
	raw, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	if err := h.opts.Store.SetSetting(bg, cloudPausedKey+sl.EnvID, string(raw)); err != nil {
		return "", err
	}
	defer h.unpauseIn(bg, sl.EnvID, c, ids)
	pctx, cancel := context.WithTimeout(ctx, cloudPauseMax)
	defer cancel()
	for _, id := range ids {
		if _, err := c.ContainerPause(pctx, id, client.ContainerPauseOptions{}); err != nil && !docker.IsNotFound(err) && !docker.IsConflict(err) {
			return "", err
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
// connection left paused on a host. No backup runs there meanwhile.
func (h *handlers) cloudUnpause(ctx context.Context, hostEnvID string) {
	uctx := store.Unscoped(ctx)
	slots, err := h.opts.Store.ListCloudSlots(uctx, "")
	if err != nil {
		return
	}
	for _, sl := range slots {
		if sl.HostEnvID != hostEnvID {
			continue
		}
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

// forgetCloudBackups removes backups from before t.
func (h *handlers) forgetCloudBackups(ctx context.Context, t time.Time) {
	old, err := h.opts.Store.ListOldCloudBackups(ctx, t)
	if err != nil {
		h.log.WarnContext(ctx, "cloud backup", "error", err)
		return
	}
	type place struct{ tenant, repo string }
	byRepo := map[place][]store.CloudBackup{}
	for _, b := range old {
		p := place{b.TenantID, b.RepositoryID}
		byRepo[p] = append(byRepo[p], b)
	}
	for p, list := range byRepo {
		var snaps []string
		for _, b := range list {
			if b.SnapshotID != "" {
				snaps = append(snaps, b.SnapshotID)
			}
		}
		// A target that was removed took its backups with it.
		if err := h.forgetSnapshots(ctx, p.tenant, p.repo, snaps); err != nil && !isStoreNotFound(err) {
			h.log.WarnContext(ctx, "cloud backup: forgetting old ones", "error", err)
			continue
		}
		for _, b := range list {
			if err := h.opts.Store.DeleteCloudBackup(ctx, b.ID); err != nil {
				h.log.WarnContext(ctx, "cloud backup", "error", err)
			}
		}
	}
}

func (h *handlers) forgetSnapshots(ctx context.Context, tenantID, repoID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	r, err := h.opts.Store.GetBackupRepository(store.WithTenant(ctx, store.DefaultTenantID), repoID)
	if err != nil {
		return err
	}
	rr, err := h.cloudRepo(ctx, tenantID, r, false)
	if err != nil {
		return err
	}
	rr = rr.within(cloudForgetBudget)
	return rr.redact(rr.unlocked(ctx, func() error { return rr.runner.ForgetSnapshots(ctx, rr.repo, ids, true) }))
}

// dropCloudBackups removes the repository of a deleted customer: first all
// data in it, then what restic leaves (its settings), then the password. The
// settings open nothing any more, so a target that keeps them stops nothing.
func (h *handlers) dropCloudBackups(ctx context.Context, c store.CloudCleanup) error {
	err := func() error {
		r, err := h.opts.Store.GetBackupRepository(store.WithTenant(ctx, store.DefaultTenantID), c.RepositoryID)
		if err != nil {
			return err
		}
		rr, err := h.cloudRepo(ctx, c.TenantID, r, false)
		if err != nil {
			return err
		}
		rr = rr.within(cloudForgetBudget)
		return rr.redact(rr.unlocked(ctx, func() error {
			list, err := rr.runner.Snapshots(ctx, rr.repo, restic.SnapshotFilter{})
			if errors.Is(err, restic.ErrRepoNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			ids := []string{}
			for _, s := range list {
				ids = append(ids, s.ID)
			}
			if err := rr.runner.ForgetSnapshots(ctx, rr.repo, ids, false); err != nil {
				return err
			}
			// Also what an interrupted backup left.
			if err := rr.runner.Prune(ctx, rr.repo); err != nil {
				return err
			}
			if err := h.dropRepoRest(ctx, rr, c.TenantID); err != nil {
				h.log.InfoContext(ctx, "cloud backup: the empty repository of a deleted customer stays", "tenant", c.TenantID, "error", rr.redact(err))
			}
			return nil
		}))
	}()
	if err != nil && !isStoreNotFound(err) {
		return err
	}
	return h.opts.Store.DeleteCloudRepo(ctx, c.TenantID, c.RepositoryID)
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
	// The state before is saved first and sparse files come back in full.
	if host, err := h.opts.Store.GetCloudHost(store.Unscoped(ctx), sl.HostEnvID); err == nil {
		h.checkHostDisk(store.Unscoped(ctx), host)
	}
	if h.hostFull(sl.HostEnvID) {
		return nil, errStatus(http.StatusServiceUnavailable, "cloud_disk_low",
			"Zum Zurücksetzen ist in der CON10ER Cloud gerade nicht genug Speicherplatz frei. Wir kümmern uns darum, versuch es bitte später noch einmal.")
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
		// It has its own limit: half restored would be worse than late.
		rctx := store.Unscoped(context.WithoutCancel(bctx))
		if inst, err := h.opts.Store.GetAppInstall(rctx, s.ID); err == nil && b.CreatedAt.Before(inst.SetupAt) {
			// The account may be younger than the backup.
			if err := h.setupAgain(rctx, s); err != nil {
				return nil, err
			}
		}
		return nil, h.restoreCloudStack(rctx, log, sl, s, b, r)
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
	ctx, cancel := context.WithTimeout(ctx, cloudRestoreMax)
	defer cancel()
	c, err := h.helperEngine(sl.EnvID)
	if err != nil {
		return errCloudOffline
	}
	// Every call of Docker has its own time, so that a host that does not
	// answer ends the operation.
	call := func(fn func(context.Context) error) error {
		cctx, done := context.WithTimeout(ctx, cloudDockerCall)
		defer done()
		return fn(cctx)
	}
	rr, err := h.cloudRepo(ctx, sl.TenantID, r, false)
	if err != nil {
		return fail(err)
	}
	var cs, users []container.Summary
	if err := call(func(ctx context.Context) error {
		now, list, err := cloudStackVolumes(ctx, c, s.Name)
		if err != nil {
			return err
		}
		cs = list
		// Other stacks of the customer may use the volumes too.
		users, err = volumeUsers(ctx, c, slices.Concat(now, b.Volumes))
		return err
	}); err != nil {
		return fail(err)
	}
	for _, x := range users {
		if !slices.ContainsFunc(cs, func(y container.Summary) bool { return y.ID == x.ID }) {
			cs = append(cs, x)
		}
	}
	// Networks and containers stay; only what was running starts again.
	stopped := map[string][]string{} // by stack
	defer func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		for stack, ids := range stopped {
			if err := h.startAfterWork(sctx, sl, stack, c, ids); err != nil {
				h.log.WarnContext(ctx, "cloud restore: starting", "stack", s.ID, "error", err)
				say("Ein Container ließ sich nicht starten. Starte den Stack %s von Hand neu.", stack)
			}
		}
	}()
	say("Stack wird angehalten …")
	for _, x := range cs {
		if x.State != container.StateRunning && x.State != container.StatePaused {
			continue
		}
		if err := call(func(ctx context.Context) error {
			return stopFirmly(ctx, c, x.ID)
		}); err != nil {
			return fail(err)
		}
		p := x.Labels[docker.ComposeProjectLabel]
		stopped[p] = append(stopped[p], x.ID)
	}
	say("Der jetzige Stand wird vorher gesichert …")
	if _, err := h.backupCloudStack(ctx, sl, s, r, false); err != nil {
		return fail(err)
	}
	for _, v := range b.Volumes {
		if err := call(func(ctx context.Context) error {
			_, err := c.VolumeInspect(ctx, v, client.VolumeInspectOptions{})
			if docker.IsNotFound(err) {
				_, err = c.VolumeCreate(ctx, client.VolumeCreateOptions{Name: v, Labels: map[string]string{docker.ComposeProjectLabel: s.Name,
					"com.docker.compose.volume": strings.TrimPrefix(v, s.Name+"_")}})
			}
			return err
		}); err != nil {
			return fail(err)
		}
	}
	say("Daten werden zurückgesetzt: %s", strings.Join(b.Volumes, ", "))
	if err := h.loadVolumes(ctx, sl, rr, b.SnapshotID, b.Volumes); err != nil {
		return fail(err)
	}
	say("Fertig. Der Stack startet wieder.")
	return nil
}
