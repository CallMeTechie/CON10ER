package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/distribution/reference"
	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/cloudproxy"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/store"
)

const (
	cloudMovePrepareMax = 2 * time.Hour // images
	cloudMoveStallMax   = 5 * time.Minute
	cloudMoveUndoPause  = 15 * time.Second
	cloudMoveStuckAfter = 2 * time.Minute // then the operators hear of it
	moveChunk           = 1 << 20
)

// Changed by tests.
var (
	cloudReadyMax    = 5 * time.Minute
	cloudReadyEvery  = 2 * time.Second
	cloudReadySteady = 3 // looks in a row without a restart
)

func randomID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// moveContainer is a container of the source and its likeness on the target.
type moveContainer struct {
	id, name, project, service, number string
	ref, image                         string
	needs                              map[string]string
	policy                             container.RestartPolicy
	up                                 bool // it runs now
	run                                bool // it runs after the move
	job                                bool // it did its only job
	healthy                            bool
	steady                             bool              // it was not restarting all the time
	anon                               map[string]string // target path → anonymous volume
	twin                               string            // ID on the target
}

func (c moveContainer) key() string { return c.project + "/" + c.service + "/" + c.number }

const composeNumberLabel = "com.docker.compose.container-number"

func (h *handlers) tryMove(ctx context.Context, mv store.CloudMove, a *activeMove, stacks []store.Stack) error {
	src, err := h.opts.Store.GetCloudSlot(ctx, a.item.SourceEnv)
	if err != nil {
		return moveFails("gone", err)
	}
	a.d = moveDetail{Source: src, Lost: mv.Kind == store.CloudMoveLost}
	units, err := h.planPlace(ctx, src, a.d.Lost)
	if err != nil {
		return moveFails("source_offline", err)
	}
	// Since the plan was made stacks may have come to share something.
	i := slices.IndexFunc(units, func(u moveUnit) bool {
		if len(stacks) == 0 {
			return len(u.stacks) == 0
		}
		return slices.ContainsFunc(u.stacks, func(s store.Stack) bool { return s.ID == stacks[0].ID })
	})
	if i < 0 {
		return moveFails("gone", nil)
	}
	u := units[i]
	for _, s := range u.stacks {
		if slices.ContainsFunc(a.item.Stacks, func(r store.CloudMoveStackRef) bool { return r.ID == s.ID }) {
			continue
		}
		if _, ok := h.ops.start(s.ID, "move-"+a.item.ID); !ok {
			return moveFails("busy", nil, s.Name)
		}
		a.item.Stacks = append(a.item.Stacks, store.CloudMoveStackRef{ID: s.ID, Name: s.Name})
		a.item.Label = h.moveLabel(ctx, u)
	}
	if a.d.Lost {
		return h.rebuildUnit(ctx, mv, a, u)
	}
	return h.copyUnit(ctx, mv, a, u)
}

// startOn takes an item into the active ones with its place on the target.
func (h *handlers) startOn(ctx context.Context, mv store.CloudMove, a *activeMove, need moveNeed) (*moveSide, error) {
	target, fresh, err := h.pickTarget(ctx, mv, a, need)
	if err != nil {
		return nil, err
	}
	if err := h.openSlot(target); err != nil {
		return nil, err
	}
	h.holdMove(ctx, a)
	if err := h.saveMove(ctx, a, func() {
		a.d.Target, a.d.NewSlot, a.item.TargetHost, a.item.Phase = target, fresh, target.HostEnvID, store.CloudMovePrepare
	}); err != nil {
		h.moves().mu.Lock()
		a.item.Phase = store.CloudMoveQueued
		h.moves().mu.Unlock()
		return nil, err
	}
	return h.openSide(ctx, target, true)
}

// ---- a host that answers ----

// copyUnit moves stacks with their data from a running host.
func (h *handlers) copyUnit(ctx context.Context, mv store.CloudMove, a *activeMove, u moveUnit) error {
	if len(u.strangers) > 0 {
		return moveFails("names_taken", nil, "Container ohne Stack: "+strings.Join(u.strangers, ", "))
	}
	from, err := h.openSide(ctx, u.slot, false)
	if err != nil {
		return moveFails("source_offline", err)
	}
	defer from.close()
	h.cloudUnpause(ctx, u.slot.HostEnvID) // left by a backup of a stopped server
	list, err := h.moveContainers(ctx, from, u)
	if err != nil {
		return moveFails("source_offline", err)
	}
	need := moveNeed{}
	dirs := map[string]string{} // volume of the source → folder in the helpers
	var gone []store.CloudCleanupVolume
	for _, v := range u.volumes {
		dirs[v.Name] = "v" + strconv.Itoa(len(dirs))
		need.volumes = append(need.volumes, v.Name)
		gone = append(gone, store.CloudCleanupVolume{Name: v.Name, Created: v.CreatedAt})
	}
	names := []string{}
	for _, c := range list {
		names = append(names, c.name)
		for _, v := range c.anon {
			dirs[v] = "v" + strconv.Itoa(len(dirs))
		}
	}
	for _, s := range u.stacks {
		need.projects = append(need.projects, s.Name)
	}
	size, err := h.sizeOf(ctx, from, dirs)
	if err != nil {
		return moveFails("copy", err)
	}
	imgs, bytes, err := imagesOf(ctx, from, list)
	if err != nil {
		return moveFails("source_offline", err)
	}
	info, err := from.raw.Info(ctx, client.InfoOptions{})
	if err != nil {
		return moveFails("source_offline", err)
	}
	need.bytes, need.arch = size+size/20+bytes, info.Info.Architecture
	a.d.SourceVolumes, a.d.Containers, a.d.Projects = gone, names, need.projects
	to, err := h.startOn(ctx, mv, a, need)
	if err != nil {
		return err
	}
	defer to.close()

	// Everything that takes time while the source still runs.
	pctx, cancel := context.WithTimeout(ctx, cloudMovePrepareMax)
	defer cancel()
	for _, ref := range sortedKeys(imgs) {
		if err := h.moveImages(pctx, from, to, ref, imgs[ref]); err != nil {
			return moveFails("image", err, ref)
		}
	}
	if err := h.makeObjects(pctx, a, to, u); err != nil {
		return err
	}
	for _, s := range u.stacks {
		if err := h.createStackOn(pctx, to, s, list); err != nil {
			return err
		}
	}
	twins, err := h.findTwins(pctx, to, list, imgs)
	if err != nil {
		return err
	}
	into := map[string]string{} // volume of the target → folder
	for _, v := range u.volumes {
		into[v.Name] = dirs[v.Name]
	}
	for i, c := range list {
		list[i].twin = twins[c.key()].ID
		for path, v := range c.anon {
			j := slices.IndexFunc(twins[c.key()].Mounts, func(m container.MountPoint) bool { return m.Type == "volume" && m.Destination == path })
			if j < 0 {
				return moveFails("create", nil, c.name+": "+path)
			}
			into[twins[c.key()].Mounts[j].Name] = dirs[v]
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// From here on the stacks stand still.
	if err := h.saveMove(ctx, a, func() { a.item.Phase = store.CloudMoveStop }); err != nil {
		return err
	}
	h.kickRoutes(u.slot.EnvID)
	if err := h.holdsIdle(ctx, u.slot.EnvID); err != nil {
		return err
	}
	if err := h.stopSource(ctx, from, list); err != nil {
		return moveFails("stop", err)
	}
	if len(dirs) > 0 {
		a.size.Store(size)
		if err := h.copyVolumes(ctx, from, to, dirs, into, &a.bytes); err != nil {
			return moveFails("copy", err)
		}
		if err := h.compareVolumes(ctx, from, to, dirs, into); err != nil {
			return err
		}
	}
	if err := sourceStands(ctx, from, list); err != nil {
		return err
	}

	held, err := h.cloudTenantHeld(ctx, u.slot.TenantID)
	if err != nil {
		return err
	}
	if err := h.saveMove(ctx, a, func() { a.item.Phase = store.CloudMoveStart }); err != nil {
		return err
	}
	if !held {
		for _, s := range u.stacks {
			if err := h.startStackOn(ctx, to, s, list); err != nil {
				return err
			}
		}
		if err := waitReady(ctx, to, list); err != nil {
			return err
		}
	}
	if err := sourceStands(ctx, from, list); err != nil {
		return err
	}
	// What stands still for a suspended customer goes on when they are back.
	var holds []store.CloudHold
	for _, c := range list {
		if c.twin == "" || !held && (c.run || c.job || c.policy.Name == "") {
			continue
		}
		if held {
			holds = append(holds, store.CloudHold{EnvID: to.slot.EnvID, ContainerID: c.twin, Project: c.project, Running: c.run || c.job,
				RestartPolicy: string(c.policy.Name), RestartRetries: c.policy.MaximumRetryCount, HeldAt: time.Now()})
		}
	}
	refs := []string{}
	for ref := range imgs {
		refs = append(refs, ref)
	}
	return h.commitUnit(ctx, a, store.CloudMoveCommit{Item: a.item, ToEnv: to.slot.EnvID, Containers: names, Images: refs, DropSource: !u.rest, Holds: holds,
		At: time.Now(), Cleanup: h.moveCleanup(a, u.slot, store.CloudCleanupMoved, gone, u.backupAt)})
}

func (h *handlers) moveCleanup(a *activeMove, sl store.CloudSlot, kind string, vols []store.CloudCleanupVolume, at *time.Time) store.CloudCleanup {
	d := store.CloudCleanupDetail{BackupAt: at}
	for _, p := range a.d.Projects {
		d.Projects = append(d.Projects, sl.Prefix+p)
	}
	for _, n := range a.d.Networks {
		d.Networks = append(d.Networks, sl.Prefix+n)
	}
	for _, v := range vols {
		d.Volumes = append(d.Volumes, store.CloudCleanupVolume{Name: sl.Prefix + v.Name, Created: v.Created})
	}
	raw, _ := json.Marshal(d)
	return store.CloudCleanup{ID: uuid.NewString(), Kind: kind, HostEnvID: sl.HostEnvID, TenantID: sl.TenantID, Label: a.item.Label, Prefix: sl.Prefix,
		CreatedAt: time.Now(), Detail: string(raw)}
}

// commitUnit hands the stacks over. After it there is no way back.
func (h *handlers) commitUnit(ctx context.Context, a *activeMove, c store.CloudMoveCommit) error {
	uctx := store.Unscoped(context.WithoutCancel(ctx))
	if err := ctx.Err(); err != nil {
		return err
	}
	err := h.opts.Store.CommitCloudMove(uctx, c)
	if errors.Is(err, store.ErrCloudHostInUse) { // a new stack came to the old place
		c.DropSource = false
		err = h.opts.Store.CommitCloudMove(uctx, c)
	}
	if err != nil {
		return moveFails("changed", err)
	}
	h.moves().mu.Lock()
	a.item.Phase = store.CloudMoveMoved
	h.moves().mu.Unlock()
	h.dropMove(a)
	if c.DropSource {
		h.closeSlot(c.Item.SourceEnv)
	} else {
		h.kickRoutes(c.Item.SourceEnv)
	}
	h.kickRoutes(c.ToEnv)
	h.kickCloudHolds()
	h.cloud.keep.measureSoon.Store(true)
	if c.Cleanup.Kind == store.CloudCleanupMoved {
		_ = h.cloudCleanup(uctx, c.Cleanup) // else later
	}
	return nil
}

// moveContainers reads what the containers of a unit are and do.
func (h *handlers) moveContainers(ctx context.Context, from *moveSide, u moveUnit) ([]moveContainer, error) {
	ctx, cancel := context.WithTimeout(ctx, cloudDockerCall)
	defer cancel()
	done := finishedJobs(u.containers)
	records, err := h.opts.Store.ListCloudHolds(ctx, u.slot.EnvID)
	if err != nil {
		return nil, err
	}
	out := []moveContainer{}
	for _, x := range u.containers {
		if x.Labels["com.docker.compose.oneoff"] == "True" {
			continue // of a single command, nobody starts it again
		}
		res, err := from.raw.ContainerInspect(ctx, x.ID, client.ContainerInspectOptions{})
		if docker.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		ct := res.Container
		if ct.State == nil || ct.HostConfig == nil || ct.Config == nil {
			return nil, errors.New("incomplete answer about a container")
		}
		c := moveContainer{id: x.ID, name: docker.ContainerName(x.Names), project: x.Labels[docker.ComposeProjectLabel], service: x.Labels[composeServiceLabel],
			number: x.Labels[composeNumberLabel], ref: ct.Config.Image, image: ct.Image, needs: composeNeeds(x.Labels[composeDependsLabel]),
			policy: ct.HostConfig.RestartPolicy, up: (ct.State.Running || ct.State.Restarting) && !ct.State.Paused, job: done[x.ID], steady: !ct.State.Restarting,
			healthy: ct.State.Health != nil && ct.State.Health.Status == container.Healthy, anon: map[string]string{}}
		if c.policy.IsNone() {
			c.policy = container.RestartPolicy{}
		}
		c.run = c.up
		for _, r := range records {
			if r.ContainerID == x.ID {
				c.run = c.run || r.Running
				if c.policy.Name == "" && r.RestartPolicy != "" {
					c.policy = container.RestartPolicy{Name: container.RestartPolicyMode(r.RestartPolicy), MaximumRetryCount: r.RestartRetries}
				}
			}
		}
		for _, m := range x.Mounts {
			if m.Type == "volume" && anonymousVolume(m.Name) {
				c.anon[m.Destination] = m.Name
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// sizeOf is the apparent size of volumes, without the limits of a backup.
func (h *handlers) sizeOf(ctx context.Context, s *moveSide, dirs map[string]string) (int64, error) {
	if len(dirs) == 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, cloudMovePrepareMax)
	defer cancel()
	var out strings.Builder
	if err := h.runCloudHelper(ctx, s.sys, dirs, false, []string{"sh", "-c", cloudScan}, nil, &out); err != nil {
		return 0, err
	}
	var files, size int64
	if _, err := fmt.Sscan(out.String(), &files, &size); err != nil {
		return 0, fmt.Errorf("size of the volumes: %w", err)
	}
	return size, nil
}

// ---- images ----

// imagesOf returns the images of containers by name (name → IDs) and how much
// they take.
func imagesOf(ctx context.Context, s *moveSide, list []moveContainer) (map[string][]string, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, cloudDockerCall)
	defer cancel()
	out, seen := map[string][]string{}, map[string]bool{}
	var size int64
	for _, c := range list {
		if !slices.Contains(out[c.ref], c.image) {
			out[c.ref] = append(out[c.ref], c.image)
		}
		if seen[c.image] {
			continue
		}
		seen[c.image] = true
		img, err := s.raw.ImageInspect(ctx, c.image)
		if err != nil {
			return nil, 0, err
		}
		size += img.Size
	}
	return out, size, nil
}

// longRef is the long form of an image name, as the filter asks for it.
func longRef(ref string) (reference.Named, error) {
	n, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return nil, err
	}
	if d, ok := n.(reference.Digested); ok {
		return reference.WithDigest(reference.TrimNamed(n), d.Digest())
	}
	return reference.TagNameOnly(n), nil
}

// moveImages brings exactly the images the containers use to the target, under
// their name: from the registry by digest, else (private, gone or only there)
// from host to host. ids are the images behind the name on the source; after
// an update that nobody deployed there may be several.
func (h *handlers) moveImages(ctx context.Context, from, to *moveSide, ref string, ids []string) error {
	if len(ids) > 1 {
		return errors.New("containers of one name use different images")
	}
	name, err := longRef(ref)
	if err != nil {
		return err
	}
	id := ids[0]
	img, err := from.raw.ImageInspect(ctx, id)
	if err != nil {
		return err
	}
	have := func(ref string) (string, bool) {
		got, err := to.raw.ImageInspect(ctx, ref)
		return got.ID, err == nil
	}
	here, ok := have(id)
	digest := ""
	for _, d := range img.RepoDigests {
		if n, err := reference.ParseNormalizedNamed(d); err == nil && n.Name() == name.Name() {
			digest = d
		}
	}
	if digest != "" && (!ok || !hasDigest(ctx, to.raw, here, digest)) {
		if err := h.pullOn(ctx, to, digest); err != nil {
			h.log.InfoContext(ctx, "cloud move: image goes from host to host", "image", ref, "error", err)
		} else {
			here, ok = have(digest)
		}
	}
	if !ok {
		if here, err = copyImage(ctx, from.raw, to.raw, id); err != nil {
			return err
		}
	}
	if _, isDigest := name.(reference.Digested); !isDigest {
		if _, err := to.raw.ImageTag(ctx, client.ImageTagOptions{Source: here, Target: name.String()}); err != nil {
			return err
		}
	}
	return h.opts.Store.AddCloudImage(ctx, to.slot.EnvID, name.String(), here, time.Now())
}

func hasDigest(ctx context.Context, c *client.Client, id, digest string) bool {
	img, err := c.ImageInspect(ctx, id)
	return err == nil && slices.Contains(img.RepoDigests, digest)
}

func (h *handlers) pullOn(ctx context.Context, to *moveSide, ref string) error {
	auth := h.pullAuthFor(store.WithTenant(ctx, to.slot.TenantID), to.slot.EnvID, ref)
	rc, err := to.view.ImagePull(ctx, ref, client.ImagePullOptions{RegistryAuth: auth})
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	return docker.WaitPull(ctx, rc)
}

func copyImage(ctx context.Context, from, to *client.Client, id string) (string, error) {
	rc, err := from.ImageSave(ctx, []string{id})
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	res, err := to.ImageLoad(ctx, rc)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Close() }()
	loaded := ""
	lines := bufio.NewScanner(io.LimitReader(res, 4<<20))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var m struct {
			Stream string `json:"stream"`
			Error  string `json:"error"`
		}
		if json.Unmarshal(lines.Bytes(), &m) != nil {
			continue
		}
		if m.Error != "" {
			return "", errors.New(m.Error)
		}
		if v, ok := strings.CutPrefix(strings.TrimSpace(m.Stream), "Loaded image ID: "); ok {
			loaded = v
		}
	}
	for _, x := range []string{id, loaded} {
		if x == "" {
			continue
		}
		if img, err := to.ImageInspect(ctx, x); err == nil {
			return img.ID, nil
		}
	}
	return "", errors.New("the image did not arrive")
}

// ---- creating ----

// makeObjects creates the networks and volumes of a unit on the target as
// they are on the source, so that it does not matter which stack comes first.
func (h *handlers) makeObjects(ctx context.Context, a *activeMove, to *moveSide, u moveUnit) error {
	unlock, err := h.cloud.keep.places.lock(ctx, placeKey(to.slot.HostEnvID, to.slot.Prefix))
	if err != nil {
		return err
	}
	defer unlock()
	// Written down first: what is on the list and exists was made here.
	var vols []store.CloudCleanupVolume
	var nets []string
	for _, v := range u.volumes {
		if _, err := to.sys.VolumeInspect(ctx, v.Name, client.VolumeInspectOptions{}); !docker.IsNotFound(err) {
			return moveFails("names_taken", err, v.Name)
		}
		vols = append(vols, store.CloudCleanupVolume{Name: v.Name})
	}
	for _, n := range u.networks {
		nets = append(nets, n.Name)
	}
	if err := h.saveMove(ctx, a, func() { a.d.Volumes, a.d.Networks = vols, nets }); err != nil {
		return err
	}
	made := slices.Clone(vols)
	for i, v := range u.volumes {
		res, err := to.sys.VolumeCreate(ctx, client.VolumeCreateOptions{Name: v.Name, Labels: ownLabels(v.Labels)})
		if err != nil {
			return moveFails("create", err)
		}
		made[i].Created = res.Volume.CreatedAt
	}
	if err := h.saveMove(ctx, a, func() { a.d.Volumes = made }); err != nil {
		return err
	}
	for _, n := range u.networks {
		if _, err := to.sys.NetworkCreate(ctx, n.Name, client.NetworkCreateOptions{Driver: "bridge", Internal: n.Internal, Attachable: n.Attachable,
			Labels: ownLabels(n.Labels)}); err != nil {
			return moveFails("create", err)
		}
	}
	return nil
}

// ownLabels are the labels that a customer or compose gave.
func ownLabels(l map[string]string) map[string]string {
	out := maps.Clone(l)
	maps.DeleteFunc(out, func(k, _ string) bool {
		k = strings.ToLower(k)
		return strings.HasPrefix(k, "com.docker.") && !strings.HasPrefix(k, "com.docker.compose.") || strings.HasPrefix(k, "io.con10er.")
	})
	return out
}

func (h *handlers) composeOn(ctx context.Context, to *moveSide, s store.Stack, code string, args ...string) error {
	p, err := h.activeProject(store.Unscoped(ctx), s)
	if err != nil {
		return moveFails("file", err)
	}
	p.Prefix = to.slot.Prefix
	log := &liveOp{}
	run := h.opts.Cloud.Compose
	if run == nil {
		if h.opts.Compose == nil {
			return errComposeMissing
		}
		run = func(ctx context.Context, _ string, engine string, p compose.Project, args ...string) error {
			return h.opts.Compose.Run(ctx, engine, p, log, args...)
		}
	}
	err = run(ctx, to.slot.HostEnvID, to.engine, p, args...)
	if refusedCompose(err) {
		return moveFails("file", err, s.Name)
	}
	if err != nil {
		return moveFails(code, err, s.Name+": "+lastLines(log.String(), 3))
	}
	return nil
}

// services lists the services of a project that have a container which is
// wanted, and whether these are all.
func servicesOf(list []moveContainer, project string, want func(moveContainer) bool) (names []string, all bool) {
	all = true
	for _, c := range list {
		if c.project != project {
			continue
		}
		if !want(c) {
			all = false
		} else if !slices.Contains(names, c.service) {
			names = append(names, c.service)
		}
	}
	slices.Sort(names)
	return names, all
}

// createStackOn creates the containers of a stack without starting them.
func (h *handlers) createStackOn(ctx context.Context, to *moveSide, s store.Stack, list []moveContainer) error {
	names, _ := servicesOf(list, s.Name, func(moveContainer) bool { return true })
	if len(names) == 0 {
		return nil // removed by the customer, or never deployed
	}
	return h.composeOn(ctx, to, s, "create", append([]string{"up", "--no-start", "--no-build", "--pull", "never", "--no-deps"}, names...)...)
}

func (h *handlers) startStackOn(ctx context.Context, to *moveSide, s store.Stack, list []moveContainer) error {
	names, _ := servicesOf(list, s.Name, func(c moveContainer) bool { return c.run || c.job })
	if run, _ := servicesOf(list, s.Name, func(c moveContainer) bool { return c.run }); len(run) == 0 {
		return nil
	}
	return h.composeOn(ctx, to, s, "not_ready", append([]string{"up", "-d", "--no-build", "--no-recreate", "--pull", "never", "--no-deps"}, names...)...)
}

// findTwins finds the container on the target for each on the source, with
// the same image.
func (h *handlers) findTwins(ctx context.Context, to *moveSide, list []moveContainer, imgs map[string][]string) (map[string]container.Summary, error) {
	have, err := to.objects(ctx)
	if err != nil {
		return nil, moveFails("target_offline", err)
	}
	out := map[string]container.Summary{}
	for _, x := range have.containers {
		out[x.Labels[docker.ComposeProjectLabel]+"/"+x.Labels[composeServiceLabel]+"/"+x.Labels[composeNumberLabel]] = x
	}
	want := map[string]string{}
	for ref := range imgs {
		n, err := longRef(ref)
		if err != nil {
			return nil, moveFails("image", err, ref)
		}
		img, err := to.raw.ImageInspect(ctx, n.String())
		if err != nil {
			return nil, moveFails("image", err, ref)
		}
		want[ref] = img.ID
	}
	for _, c := range list {
		x, ok := out[c.key()]
		if !ok {
			return nil, moveFails("create", nil, c.name)
		}
		if x.ImageID != want[c.ref] {
			return nil, moveFails("image", errors.New("another image took the name"), c.ref)
		}
	}
	return out, nil
}

// ---- stopping ----

// stopSource stops the containers of the unit like a hold does: what ran and
// its restart policy are on record first, so that the hold can put it back.
func (h *handlers) stopSource(ctx context.Context, from *moveSide, list []moveContainer) error {
	order := map[string][]heldContainer{}
	byID := map[string]moveContainer{}
	for _, c := range list {
		byID[c.id] = c
		order[c.project] = append(order[c.project], heldContainer{CloudHold: store.CloudHold{ContainerID: c.id}, service: c.service, needs: c.needs})
	}
	return each(slices.Collect(maps.Values(order)), func(cs []heldContainer) error {
		for _, x := range slices.Backward(startOrder(cs)) {
			c := byID[x.ContainerID]
			if err := h.opts.Store.HoldCloudContainer(context.WithoutCancel(ctx), store.CloudHold{EnvID: from.slot.EnvID, ContainerID: c.id, Project: c.project,
				Running: c.up, RestartPolicy: string(c.policy.Name), RestartRetries: c.policy.MaximumRetryCount, HeldAt: time.Now()}); err != nil {
				return err
			}
			if c.policy.Name != "" {
				if err := setRestart(ctx, from.raw, c.id, container.RestartPolicy{Name: container.RestartPolicyDisabled}); err != nil {
					return err
				}
			}
			if _, err := from.raw.ContainerUnpause(ctx, c.id, client.ContainerUnpauseOptions{}); err != nil && ctx.Err() != nil {
				return err
			}
			if err := stopFirmly(ctx, from.raw, c.id); err != nil {
				return err
			}
		}
		return nil
	})
}

// sourceStands makes sure that nothing of the source runs again.
func sourceStands(ctx context.Context, from *moveSide, list []moveContainer) error {
	ctx, cancel := context.WithTimeout(ctx, cloudDockerCall)
	defer cancel()
	for _, c := range list {
		res, err := from.raw.ContainerInspect(ctx, c.id, client.ContainerInspectOptions{})
		if docker.IsNotFound(err) {
			continue
		}
		if err != nil {
			return moveFails("source_offline", err)
		}
		if st := res.Container.State; st == nil || st.Running || st.Restarting {
			return moveFails("changed", nil, c.name)
		}
	}
	return nil
}

// ---- data ----

// The data goes as tar from a helper on the source through this server into a
// helper on the target, like a backup (cloud_archive.go). The end of the input
// does not get through to an agent, so the archive goes in pieces with their
// length in front.
const (
	cloudMovePack   = "tar -C " + cloudDataDir + " -cf - ."
	cloudMoveUnpack = "set -o pipefail; find " + cloudDataDir + " -mindepth 2 -delete && " +
		`while read -r n && [ "$n" -gt 0 ]; do dd bs="$n" count=1 iflag=fullblock 2>/dev/null || exit 1; done | tar -xf - -C ` + cloudDataDir
	// cloudMoveList describes every entry and the content of every file.
	// Sockets are left out: no archive has them.
	cloudMoveList = "set -e; export LC_ALL=C; cd " + cloudDataDir + "; { " +
		"find . -mindepth 1 -type d -exec stat -c 'd %f %u %g %n' {} +; " +
		"find . -type f -exec stat -c 'f %f %u %g %s %Y %h %n' {} +; " +
		"find . ! -type d ! -type f ! -type s -exec stat -c 'o %f %u %g %t %T %N' {} +; " +
		"find . -type f -exec sha256sum {} +; } | sort | sha256sum"
)

// framer writes pieces with their length in front.
type framer struct {
	w    io.Writer
	done *atomic.Int64
}

func (f framer) copy(r io.Reader) error {
	buf := make([]byte, moveChunk)
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			if _, werr := fmt.Fprintf(f.w, "%d\n", n); werr != nil {
				return werr
			}
			if _, werr := f.w.Write(buf[:n]); werr != nil {
				return werr
			}
			f.done.Add(int64(n))
		}
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			_, werr := io.WriteString(f.w, "0\n")
			return werr
		case err != nil:
			return err
		}
	}
}

// copyVolumes replaces the content of the volumes into by that of dirs; both
// name the same folders.
func (h *handlers) copyVolumes(ctx context.Context, from, to *moveSide, dirs, into map[string]string, done *atomic.Int64) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() { // however long it takes, as long as something arrives
		last, since := int64(-1), time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			if n := done.Load(); n != last {
				last, since = n, time.Now()
			} else if time.Since(since) > cloudMoveStallMax {
				cancel(errors.New("no data for minutes"))
				return
			}
		}
	}()
	pr, pw := io.Pipe() // from the source
	qr, qw := io.Pipe() // to the target
	packed, framed := make(chan error, 1), make(chan error, 1)
	go func() {
		err := h.runCloudHelper(ctx, from.sys, dirs, false, []string{"sh", "-c", cloudMovePack}, nil, pw)
		_ = pw.CloseWithError(err)
		packed <- err
	}()
	go func() {
		err := framer{qw, done}.copy(pr)
		_ = pr.CloseWithError(err)
		if err != nil {
			cancel(err) // the target would wait for the rest
		}
		_ = qw.CloseWithError(err)
		framed <- err
	}()
	err := h.runCloudHelper(ctx, to.sys, into, true, []string{"sh", "-c", cloudMoveUnpack}, qr, io.Discard)
	if err != nil {
		cancel(err)
	}
	_ = qr.CloseWithError(errors.New("unpacking ended"))
	ferr, perr := <-framed, <-packed
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		err = errors.Join(cause, err)
	}
	return errors.Join(err, perr, ferr)
}

// compareVolumes makes sure that everything arrived: names, owners, modes,
// times and the content of every file.
func (h *handlers) compareVolumes(ctx context.Context, from, to *moveSide, dirs, into map[string]string) error {
	type result struct {
		sum string
		err error
	}
	list := func(s *moveSide, vols map[string]string) <-chan result {
		out := make(chan result, 1)
		go func() {
			var b strings.Builder
			err := h.runCloudHelper(ctx, s.sys, vols, false, []string{"sh", "-c", cloudMoveList}, nil, &b)
			out <- result{strings.TrimSpace(b.String()), err}
		}()
		return out
	}
	x, y := list(from, dirs), list(to, into)
	a, b := <-x, <-y
	if err := errors.Join(a.err, b.err); err != nil {
		return moveFails("copy", err)
	}
	if a.sum == "" || a.sum != b.sum {
		return moveFails("compare", nil)
	}
	return nil
}

// ---- ready ----

// waitReady waits until the containers on the target are as they were on the
// source: running for a while, and healthy if they were.
func waitReady(ctx context.Context, to *moveSide, list []moveContainer) error {
	ctx, cancel := context.WithTimeout(ctx, cloudReadyMax)
	defer cancel()
	starts, steady := map[string]string{}, 0
	for {
		wait, ok := "", true
		for _, c := range list {
			if !c.run || !c.steady || c.twin == "" {
				continue
			}
			res, err := to.raw.ContainerInspect(ctx, c.twin, client.ContainerInspectOptions{})
			if err != nil || res.Container.State == nil {
				wait, ok = c.name, false
				break
			}
			st := res.Container.State
			if at := st.StartedAt + "/" + strconv.Itoa(res.Container.RestartCount); starts[c.twin] != at {
				starts[c.twin], steady = at, 0
			}
			if !st.Running || st.Restarting || c.healthy && (st.Health == nil || st.Health.Status != container.Healthy) {
				wait, ok = c.name, false
				break
			}
		}
		if ok {
			steady++
		} else {
			steady = 0
		}
		if steady >= cloudReadySteady {
			return nil
		}
		select {
		case <-ctx.Done():
			return moveFails("not_ready", nil, wait)
		case <-time.After(cloudReadyEvery):
		}
	}
}

// ---- the way back ----

// undoMove clears the target and lets the source go on. Where a host does not
// answer it waits, however long: nothing starts while the same may run
// elsewhere. next is the phase the item ends in.
func (h *handlers) undoMove(a *activeMove, next string, why error) {
	ctx := store.Unscoped(h.bg)
	ran := a.item.Phase == store.CloudMoveStart || a.item.Phase == store.CloudMoveUndo
	var me *moveError
	code, detail := "failed", ""
	if errors.As(why, &me) {
		code, detail = me.code, me.detail
	}
	if err := h.saveMove(ctx, a, func() {
		if ran {
			a.item.Phase = store.CloudMoveUndo
		}
		if a.item.Code == "" {
			a.item.Code, a.item.Message = code, detail
		}
	}); isStoreNotFound(err) {
		h.dropMove(a) // the customer is gone, and with them all of it
		return
	}
	if a.item.Code != code { // the first reason counts, also after a restart
		why = moveFails(a.item.Code, nil, a.item.Message)
	}
	began := time.Now()
	for {
		err := h.clearTarget(ctx, a, ran)
		if err == nil {
			break
		}
		h.log.WarnContext(ctx, "cloud move: clearing the target, trying again", "item", a.item.ID, "error", err)
		if time.Since(began) > cloudMoveStuckAfter {
			host := h.envName(ctx, a.d.Target.HostEnvID)
			h.tellOperators(ctx, "move_stuck:"+a.item.ID, "Ein Umzug wartet auf einen Host",
				a.item.Label+" steht still: Der Umzug hat nicht geklappt, und "+host+" antwortet nicht. CON10ER startet den Stack erst wieder, wenn dort sicher nichts mehr läuft. "+
					"Kommt der Host nicht wieder, wähle bei ihm „Host verloren“.", "what", a.item.Label, "host", host)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(cloudMoveUndoPause):
		}
	}
	src, lost := a.d.Source, a.d.Lost
	// The holds put the source back: they have on record what ran.
	h.dropMove(a)
	h.kickRoutes(src.EnvID)
	if !lost {
		h.holdNow(ctx, src)
	}
	h.endMove(ctx, a, next, why)
}

// holdsIdle waits until no hold works on a place; the next one leaves stacks
// on their way alone.
func (h *handlers) holdsIdle(ctx context.Context, envID string) error {
	st := &h.cloud.holds
	for {
		st.mu.Lock()
		busy := st.busy[envID]
		st.mu.Unlock()
		if !busy {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// holdNow brings a place in line with the state of its tenant, now.
func (h *handlers) holdNow(ctx context.Context, sl store.CloudSlot) {
	st := &h.cloud.holds
	for {
		st.mu.Lock()
		if st.busy == nil {
			st.busy, st.failed = map[string]bool{}, map[string]int{}
		}
		if !st.busy[sl.EnvID] {
			st.busy[sl.EnvID] = true
			st.mu.Unlock()
			break
		}
		st.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
	err := h.cloudHoldSlot(ctx, sl)
	st.mu.Lock()
	delete(st.busy, sl.EnvID)
	st.mu.Unlock()
	if err != nil {
		h.log.WarnContext(ctx, "cloud move: the source follows later", "env", sl.EnvID, "error", err)
	}
	h.kickRoutes(sl.EnvID)
	h.kickCloudHolds()
}

// clearTarget removes what an item made on the target. If nothing ran there it
// may also happen later.
func (h *handlers) clearTarget(ctx context.Context, a *activeMove, ran bool) error {
	t := a.d.Target
	if t.EnvID == "" {
		return nil
	}
	c := h.moveCleanup(a, t, store.CloudCleanupMoved, a.d.Volumes, nil)
	d := c.Objects()
	d.Whole = true
	raw, _ := json.Marshal(d)
	c.Detail = string(raw)
	dctx, cancel := context.WithTimeout(ctx, cloudCleanupTimeout)
	defer cancel()
	unlock, err := h.cloud.keep.places.lock(dctx, placeKey(t.HostEnvID, t.Prefix))
	if err != nil {
		return err
	}
	defer unlock()
	if !h.cloudHostOnline(t.HostEnvID) {
		err = errCloudOffline
	} else {
		err = h.removeExact(dctx, c, true)
	}
	if err != nil {
		h.moves().mu.Lock()
		gone := a.d.TargetGone
		h.moves().mu.Unlock()
		if ran && !gone {
			return err
		}
		if err := h.opts.Store.AddCloudCleanup(ctx, c); err != nil {
			return err
		}
		h.kickCloudCleanups()
	}
	if a.d.NewSlot && err == nil {
		if gone, err := h.opts.Store.DropEmptySlot(ctx, t.EnvID); err != nil {
			h.log.WarnContext(ctx, "cloud move", "item", a.item.ID, "error", err)
		} else if gone {
			h.closeSlot(t.EnvID)
		}
	}
	return nil
}

// removeExact removes the projects, networks and volumes a removal names. A
// volume that was made later than on record stays. With volumes false they all
// stay.
func (h *handlers) removeExact(ctx context.Context, c store.CloudCleanup, volumes bool) error {
	d := c.Objects()
	own, err := h.cloudCleanerFor(c.HostEnvID, cloudproxy.Policy{TenantID: c.TenantID, Prefix: c.Prefix, System: true, KeepVolumes: !volumes})
	if err != nil {
		return err
	}
	defer func() { _ = own.Close() }()
	for _, p := range d.Projects {
		if err := removeObjects(ctx, own, p, volumes && d.Whole); err != nil {
			return err
		}
	}
	for _, n := range d.Networks {
		if _, err := own.NetworkRemove(ctx, n, client.NetworkRemoveOptions{}); err != nil && !docker.IsNotFound(err) && !docker.IsConflict(err) {
			return err
		}
	}
	if !volumes || len(d.Volumes) == 0 {
		return nil
	}
	// By name on the host: those without a name of the customer's belong to
	// nobody else either, they were found at the containers of the customer.
	raw, err := docker.NewDialed(h.cloudHostDial(c.HostEnvID))
	if err != nil {
		return err
	}
	defer func() { _ = raw.Close() }()
	for _, v := range d.Volumes {
		if !strings.HasPrefix(v.Name, c.Prefix) && !anonymousVolume(v.Name) {
			continue
		}
		res, err := raw.VolumeInspect(ctx, v.Name, client.VolumeInspectOptions{})
		if docker.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		if v.Created != "" && res.Volume.CreatedAt != v.Created {
			continue
		}
		if _, err := raw.VolumeRemove(ctx, v.Name, client.VolumeRemoveOptions{}); err != nil && !docker.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// cleanupMoved does a removal that a move left behind. The caller has the lock
// of the place.
func (h *handlers) cleanupMoved(ctx context.Context, c store.CloudCleanup) error {
	dctx, cancel := context.WithTimeout(ctx, cloudCleanupTimeout)
	defer cancel()
	err := func() error {
		if c.Kind == store.CloudCleanupMoved {
			if err := h.removeExact(dctx, c, true); err != nil {
				return err
			}
			return h.opts.Store.DeleteCloudCleanup(ctx, c.ID)
		}
		// The host that was given up is back. Its volumes may be newer than the
		// backup the stacks went on with: that is for the operator to decide.
		own, err := h.cloudCleaner(c.HostEnvID, c.TenantID, c.Prefix)
		if err != nil {
			return err
		}
		defer func() { _ = own.Close() }()
		d := c.Objects()
		if len(d.Volumes) == 0 {
			if d.Volumes, err = volumesOfProjects(dctx, own, d.Projects); err != nil {
				return err
			}
			raw, _ := json.Marshal(d)
			c.Detail = string(raw)
			// On record before the containers go: they show which are theirs.
			if err := h.opts.Store.SetCloudCleanup(ctx, c.ID, c.Kind, c.Detail); err != nil {
				return err
			}
		}
		if err := h.removeExact(dctx, c, false); err != nil {
			return err
		}
		if len(d.Volumes) == 0 {
			return h.opts.Store.DeleteCloudCleanup(ctx, c.ID)
		}
		if err := h.opts.Store.SetCloudCleanup(ctx, c.ID, store.CloudCleanupLeft, c.Detail); err != nil {
			return err
		}
		host := h.envName(ctx, c.HostEnvID)
		h.tellOperators(ctx, "move_leftover:"+c.HostEnvID, "Ein verlorener Host ist wieder da",
			"Auf "+host+" liegen noch alte Daten von Stacks, die inzwischen auf einem anderen Host laufen. Sie können neuer sein als die Sicherung. "+
				"Unter Cloud-Hosts entscheidest du, wann CON10ER sie löscht.", "host", host)
		return nil
	}()
	if err == nil {
		return nil
	}
	h.log.WarnContext(ctx, "cloud cleanup failed", "what", c.Label, "kind", c.Kind, "error", err)
	if ferr := h.opts.Store.FailCloudCleanup(ctx, c.ID, truncate(err.Error(), 500), time.Now()); ferr != nil {
		h.log.WarnContext(ctx, "cloud cleanup", "error", ferr)
	}
	return err
}

// volumesOfProjects are the volumes projects made or use, also those without
// a name.
func volumesOfProjects(ctx context.Context, c *client.Client, projects []string) ([]store.CloudCleanupVolume, error) {
	names := map[string]bool{}
	for _, p := range projects {
		f := client.Filters{}.Add("label", docker.ComposeProjectLabel+"="+p)
		vs, err := c.VolumeList(ctx, client.VolumeListOptions{Filters: f})
		if err != nil {
			return nil, err
		}
		for _, v := range vs.Items {
			names[v.Name] = true
		}
		cs, err := c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f})
		if err != nil {
			return nil, err
		}
		for _, x := range cs.Items {
			for _, m := range x.Mounts {
				if m.Type == "volume" && m.Name != "" {
					names[m.Name] = true
				}
			}
		}
	}
	var out []store.CloudCleanupVolume
	for _, n := range sortedKeys(names) {
		res, err := c.VolumeInspect(ctx, n, client.VolumeInspectOptions{})
		if docker.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, store.CloudCleanupVolume{Name: n, Created: res.Volume.CreatedAt})
	}
	return out, nil
}
