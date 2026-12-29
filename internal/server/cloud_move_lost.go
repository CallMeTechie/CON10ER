package server

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/store"
)

// ---- a host that is gone ----

// rebuildUnit builds stacks anew on another host, with the data of their
// newest backups. The old host is not asked for anything; should it come back,
// a removal takes the containers there, see cleanupMoved.
func (h *handlers) rebuildUnit(ctx context.Context, mv store.CloudMove, a *activeMove, u moveUnit) error {
	if u.noBackup != "" && !mv.NoBackup {
		return moveFails("no_backup", nil, u.noBackup)
	}
	still := func() error {
		if h.cloudHostOnline(u.slot.HostEnvID) {
			return moveFails("source_back", nil)
		}
		return ctx.Err()
	}
	if err := still(); err != nil {
		return err
	}
	// The older backup first: of a volume in two of them the newer one stays.
	var backups []store.CloudBackup
	need := moveNeed{}
	owner := map[string]string{} // volume → stack
	objects := map[string]compose.Objects{}
	for _, s := range u.stacks {
		need.projects = append(need.projects, s.Name)
		if o, err := h.stackObjects(ctx, s); err == nil {
			objects[s.Name] = o
			for _, v := range o.Volumes {
				if !slices.Contains(o.ExternalVolumes, v) {
					owner[v] = s.Name
				}
			}
		}
		b, ok := u.backups[s.ID]
		if !ok || b.SnapshotID == "" {
			continue
		}
		backups = append(backups, b)
		for _, v := range b.Volumes {
			if !slices.Contains(need.volumes, v) {
				need.volumes = append(need.volumes, v)
			}
		}
	}
	slices.SortFunc(backups, func(x, y store.CloudBackup) int { return x.CreatedAt.Compare(y.CreatedAt) })
	opened := map[string]*resticRun{} // by backup target
	for _, b := range backups {
		if opened[b.RepositoryID] == nil {
			r, err := h.opts.Store.GetBackupRepository(ctx, b.RepositoryID)
			if err != nil {
				return moveFails("backup", err)
			}
			if opened[b.RepositoryID], err = h.cloudRepo(ctx, u.slot.TenantID, r, false); err != nil {
				return moveFails("backup", err)
			}
		}
		rr := opened[b.RepositoryID]
		_, nodes, err := rr.runner.Ls(ctx, rr.repo, b.SnapshotID, "/")
		if err != nil {
			return moveFails("backup", rr.redact(err))
		}
		for _, n := range nodes {
			if n.Path == cloudArchive {
				need.bytes += int64(n.Size) //nolint:gosec // size of an archive
			}
		}
	}
	a.d.Projects = need.projects
	a.item.BackupAt = u.backupAt
	to, err := h.startOn(ctx, mv, a, need)
	if err != nil {
		return err
	}
	defer to.close()
	h.kickRoutes(u.slot.EnvID)

	// The images can only come from their registries.
	for _, s := range u.stacks {
		if there, _ := h.stackWas(ctx, u.slot, s); there {
			if err := h.composeOn(ctx, to, s, "image", "pull", "--ignore-buildable", "--policy", "missing"); err != nil {
				return err
			}
		}
	}
	if err := h.makeVolumes(ctx, a, to, need.volumes, owner); err != nil {
		return err
	}
	bctx, cancel := context.WithTimeout(ctx, cloudMovePrepareMax)
	defer cancel()
	for _, b := range backups {
		if err := h.loadVolumesOn(bctx, to.sys, opened[b.RepositoryID], b.SnapshotID, b.Volumes); err != nil {
			return moveFails("backup", err)
		}
	}
	held, err := h.cloudTenantHeld(ctx, u.slot.TenantID)
	if err != nil {
		return err
	}
	var holds []store.CloudHold
	run := func() error {
		for _, s := range orderByOwner(u.stacks, objects) {
			there, runs := h.stackWas(ctx, u.slot, s)
			if !there {
				continue
			}
			args := []string{"up", "--no-start", "--no-build"}
			if runs && !held {
				args = []string{"up", "-d", "--no-build"}
			}
			if err := h.composeOn(bctx, to, s, "not_ready", args...); err != nil {
				return err
			}
		}
		return nil
	}
	if err := still(); err != nil {
		return err
	}
	if err := h.saveMove(ctx, a, func() { a.item.Phase = store.CloudMoveStart }); err != nil {
		return err
	}
	if err := run(); err != nil {
		return err
	}
	have, err := to.objects(ctx)
	if err != nil {
		return moveFails("target_offline", err)
	}
	var list []moveContainer
	names := []string{}
	for _, x := range have.containers {
		i := slices.IndexFunc(u.stacks, func(s store.Stack) bool { return s.Name == x.Labels[docker.ComposeProjectLabel] })
		if i < 0 {
			continue
		}
		names = append(names, docker.ContainerName(x.Names))
		_, runs := h.stackWas(ctx, u.slot, u.stacks[i])
		switch {
		case !runs:
		case held:
			res, err := to.raw.ContainerInspect(ctx, x.ID, client.ContainerInspectOptions{})
			if err != nil || res.Container.HostConfig == nil {
				return moveFails("target_offline", err)
			}
			p := res.Container.HostConfig.RestartPolicy
			if p.IsNone() {
				p = container.RestartPolicy{}
			}
			holds = append(holds, store.CloudHold{EnvID: to.slot.EnvID, ContainerID: x.ID, Project: u.stacks[i].Name, Running: true,
				RestartPolicy: string(p.Name), RestartRetries: p.MaximumRetryCount, HeldAt: time.Now()})
		case x.State != container.StateExited || !strings.HasPrefix(x.Status, "Exited (0)"):
			list = append(list, moveContainer{name: docker.ContainerName(x.Names), twin: x.ID, run: true, steady: true})
		}
	}
	if err := waitReady(ctx, to, list); err != nil {
		return err
	}
	if err := still(); err != nil {
		return err
	}
	if err := h.commitUnit(ctx, a, store.CloudMoveCommit{Item: a.item, ToEnv: to.slot.EnvID, Containers: names, DropSource: !u.rest, Holds: holds, At: time.Now(),
		Cleanup: h.moveCleanup(a, u.slot, store.CloudCleanupLost, nil, u.backupAt)}); err != nil {
		return err
	}
	h.kickCloudCleanups() // the old host may be back by now
	for _, s := range u.stacks {
		// The account in an app may be younger than the backup.
		inst, err := h.opts.Store.GetAppInstall(ctx, s.ID)
		if b, ok := u.backups[s.ID]; err == nil && (!ok || b.CreatedAt.Before(inst.SetupAt)) {
			s.EnvironmentID = to.slot.EnvID
			if err := h.setupAgain(context.WithoutCancel(ctx), s); err != nil {
				h.log.WarnContext(ctx, "cloud move: login of an app", "stack", s.ID, "error", err)
			}
		}
	}
	return nil
}

// makeVolumes creates the volumes of backups.
func (h *handlers) makeVolumes(ctx context.Context, a *activeMove, to *moveSide, names []string, owner map[string]string) error {
	unlock, err := h.cloud.keep.places.lock(ctx, placeKey(to.slot.HostEnvID, to.slot.Prefix))
	if err != nil {
		return err
	}
	defer unlock()
	var vols []store.CloudCleanupVolume
	for _, v := range names {
		if _, err := to.sys.VolumeInspect(ctx, v, client.VolumeInspectOptions{}); !docker.IsNotFound(err) {
			return moveFails("names_taken", err, v)
		}
		vols = append(vols, store.CloudCleanupVolume{Name: v})
	}
	if err := h.saveMove(ctx, a, func() { a.d.Volumes = vols }); err != nil {
		return err
	}
	made := slices.Clone(vols)
	for i, v := range names {
		labels := map[string]string{}
		if p := owner[v]; p != "" {
			labels[docker.ComposeProjectLabel], labels["com.docker.compose.volume"] = p, strings.TrimPrefix(v, p+"_")
		}
		res, err := to.sys.VolumeCreate(ctx, client.VolumeCreateOptions{Name: v, Labels: labels})
		if err != nil {
			return moveFails("create", err)
		}
		made[i].Created = res.Volume.CreatedAt
	}
	return h.saveMove(ctx, a, func() { a.d.Volumes = made })
}

// orderByOwner puts a stack behind those whose volumes and networks it uses.
func orderByOwner(stacks []store.Stack, objects map[string]compose.Objects) []store.Stack {
	rest, out := slices.Clone(stacks), make([]store.Stack, 0, len(stacks))
	for len(rest) > 0 {
		i := slices.IndexFunc(rest, func(s store.Stack) bool {
			o := objects[s.Name]
			return !slices.ContainsFunc(rest, func(t store.Stack) bool {
				p := objects[t.Name]
				return t.ID != s.ID && (makes(p.Networks, p.ExternalNetworks, o.ExternalNetworks) || makes(p.Volumes, p.ExternalVolumes, o.ExternalVolumes))
			})
		})
		i = max(i, 0)
		out = append(out, rest[i])
		rest = slices.Delete(rest, i, i+1)
	}
	return out
}

func makes(all, external, wanted []string) bool {
	return slices.ContainsFunc(wanted, func(n string) bool { return slices.Contains(all, n) && !slices.Contains(external, n) })
}

// stackWas says from the records what a stack on a host that is gone looked
// like: whether it had containers and whether they were to run.
func (h *handlers) stackWas(ctx context.Context, sl store.CloudSlot, s store.Stack) (there, runs bool) {
	if s.ActiveRevision == nil {
		return false, false
	}
	if held, err := h.cloudTenantHeld(ctx, sl.TenantID); err == nil && held {
		if records, err := h.opts.Store.ListCloudHolds(ctx, sl.EnvID); err == nil {
			known, up := false, false
			for _, r := range records {
				if r.Project == s.Name {
					known, up = true, up || r.Running
				}
			}
			if known {
				return true, up
			}
		}
	}
	ops, err := h.opts.Store.ListStackOperations(ctx, s.ID, 50)
	if err != nil {
		return true, true
	}
	for _, o := range ops { // the newest first
		if o.Status != "succeeded" {
			continue
		}
		switch o.Kind {
		case "deploy", "rollback", "start", "restart", "recreate":
			return true, true
		case "stop":
			// Of the whole stack, not of single services.
			if line, _, _ := strings.Cut(o.Log, "\n"); strings.TrimSpace(line) == "$ docker compose stop" {
				return true, false
			}
		case "down":
			return false, false
		}
	}
	return true, true
}
