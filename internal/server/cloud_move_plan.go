package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/cloudproxy"
	"github.com/callmetechie/con10er/internal/cloudview"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/store"
)

// moveSide is one end of a move: the place of a customer on a host, for work
// of CON10ER. Names are without the prefix, but for raw.
type moveSide struct {
	slot store.CloudSlot
	// sys sees everything of the customer, also what is hidden or frozen.
	sys *client.Client
	// raw is the host itself, for images, restart policies and IDs.
	raw *client.Client
	// view and filter are for the start of the stacks: the rules of the
	// customer, but not those that only stop the customer.
	view   *client.Client
	engine string // DOCKER_HOST for compose, "" on the source
	close  func()
}

// openSide connects one end. With compose it also gets a socket.
func (h *handlers) openSide(ctx context.Context, sl store.CloudSlot, withCompose bool) (*moveSide, error) {
	host, err := h.opts.Store.GetCloudHost(ctx, sl.HostEnvID)
	if err != nil {
		return nil, err
	}
	dial := h.cloudHostDial(sl.HostEnvID)
	s := &moveSide{slot: sl}
	var closers []func()
	s.close = func() {
		for _, f := range closers {
			f()
		}
	}
	connect := func(pol func(context.Context) (cloudproxy.Policy, error), images cloudproxy.Images) (*cloudproxy.Proxy, *cloudview.View, *client.Client, error) {
		f := cloudproxy.New(pol, images, dial, h.log)
		v := cloudview.New(sl.Prefix, f)
		c, err := docker.NewDialed(v.Dial)
		if err == nil {
			closers = append(closers, func() { _ = c.Close(); v.CloseAll() })
		}
		return f, v, c, err
	}
	if s.raw, err = docker.NewDialed(dial); err != nil {
		return nil, err
	}
	closers = append(closers, func() { _ = s.raw.Close() })
	images := slotImages{h.opts.Store, sl.EnvID, &h.cloud.keep.measureSoon}
	if _, _, s.sys, err = connect(func(context.Context) (cloudproxy.Policy, error) {
		return helperPolicy(host, sl.TenantID, sl.Prefix), nil
	}, images); err != nil {
		s.close()
		return nil, err
	}
	if !withCompose {
		return s, nil
	}
	f, v, c, err := connect(func(ctx context.Context) (cloudproxy.Policy, error) {
		p, err := h.slotPolicy(ctx, sl, false)
		// The operator is at work, not the customer. All limits stay.
		p.ReadOnly, p.NoPull = false, ""
		p.Hidden, p.Frozen = cloudproxy.Objects{}, cloudproxy.Objects{}
		return p, err
	}, images)
	if err != nil {
		s.close()
		return nil, err
	}
	s.view = c
	id := "mv-" + randomID()
	if err := h.opts.Docker.AddShared(id, v.Dial, f.Dial); err != nil {
		s.close()
		return nil, err
	}
	closers = append(closers, func() { h.opts.Docker.Remove(id) })
	if s.engine, err = h.opts.Docker.SocketFor(id, h.opts.SocketDir); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// placeObjects is everything a customer has in a place.
type placeObjects struct {
	containers []container.Summary
	networks   []network.Summary
	volumes    []volume.Volume
}

func (s *moveSide) objects(ctx context.Context) (placeObjects, error) {
	var out placeObjects
	ctx, cancel := context.WithTimeout(ctx, cloudDockerCall)
	defer cancel()
	cs, err := s.sys.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return out, err
	}
	out.containers = slices.DeleteFunc(cs.Items, func(c container.Summary) bool { return c.Labels[cloudproxy.OwnerLabel] != "" })
	ns, err := s.sys.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return out, err
	}
	vs, err := s.sys.VolumeList(ctx, client.VolumeListOptions{})
	if err != nil {
		return out, err
	}
	out.networks, out.volumes = ns.Items, vs.Items
	return out, nil
}

// moveUnit is what has to move together: stacks of a customer that share
// volumes or networks, and everything they have.
type moveUnit struct {
	slot   store.CloudSlot
	stacks []store.Stack
	// containers, networks and volumes are theirs; empty for a lost host.
	containers []container.Summary
	networks   []network.Summary
	volumes    []volume.Volume
	// strangers are projects without a stack that use their volumes.
	strangers []string
	// rest: the customer has more in the place.
	rest bool
	// backups are the newest that can be restored, by stack; noBackup names
	// the stacks that would need one, backupAt is the oldest.
	backups  map[string]store.CloudBackup
	noBackup string
	backupAt *time.Time
}

// planMove looks at everything on a cloud host. A lost one is planned with
// the backups and the files of the stacks.
func (h *handlers) planMove(ctx context.Context, host store.CloudHost, lost bool) ([]moveUnit, error) {
	slots, err := h.opts.Store.ListCloudSlots(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []moveUnit
	for _, sl := range slots {
		if sl.HostEnvID != host.EnvID {
			continue
		}
		units, err := h.planPlace(ctx, sl, lost)
		if err != nil {
			return nil, err
		}
		out = append(out, units...)
	}
	return out, nil
}

func (h *handlers) planPlace(ctx context.Context, sl store.CloudSlot, lost bool) ([]moveUnit, error) {
	stacks, err := h.opts.Store.ListStacks(ctx, sl.EnvID)
	if err != nil {
		return nil, err
	}
	backups := map[string]store.CloudBackup{}
	for _, s := range stacks {
		list, err := h.opts.Store.ListCloudBackups(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range list { // the newest first
			if b.Status == store.CloudBackupOK && (b.SnapshotID != "" || len(b.Volumes) == 0) {
				backups[s.ID] = b
				break
			}
		}
	}
	var have placeObjects
	if !lost {
		side, err := h.openSide(ctx, sl, false)
		if err != nil {
			return nil, err
		}
		defer side.close()
		if have, err = side.objects(ctx); err != nil {
			return nil, errCloudHostSilent
		}
	}
	// What a stack has or names: "v:<volume>" and "n:<network>".
	uses := make([]map[string]bool, len(stacks))
	for i, s := range stacks {
		uses[i] = map[string]bool{}
		own := false
		for _, c := range have.containers {
			if c.Labels[docker.ComposeProjectLabel] == s.Name {
				own = true
				for _, k := range containerUses(c) {
					uses[i][k] = true
				}
			}
		}
		for _, v := range have.volumes {
			if v.Labels[docker.ComposeProjectLabel] == s.Name {
				uses[i]["v:"+v.Name] = true
			}
		}
		for _, n := range have.networks {
			if n.Labels[docker.ComposeProjectLabel] == s.Name {
				uses[i]["n:"+n.Name] = true
			}
		}
		for _, v := range backups[s.ID].Volumes {
			if lost {
				uses[i]["v:"+v] = true
			}
		}
		// What its file names counts where Docker does not show it.
		if !own || strings.Contains(s.DraftCompose, "external") {
			if o, err := h.stackObjects(ctx, s); err == nil {
				for _, v := range o.Volumes {
					uses[i]["v:"+v] = true
				}
				for _, n := range o.Networks {
					uses[i]["n:"+n] = true
				}
			}
		}
	}
	group := make([]int, len(stacks))
	for i := range group {
		group[i] = i
	}
	for i := range stacks {
		for j := range i {
			if group[i] != group[j] && shareKey(uses[i], uses[j]) {
				old, now := group[i], group[j]
				for k := range group {
					if group[k] == old {
						group[k] = now
					}
				}
			}
		}
	}
	var out []moveUnit
	taken := map[string]bool{}
	for g := range stacks {
		u := moveUnit{slot: sl, backups: backups}
		mine := map[string]bool{}
		for i, s := range stacks {
			if group[i] == g {
				u.stacks = append(u.stacks, s)
				for k := range uses[i] {
					mine[k] = true
				}
			}
		}
		if len(u.stacks) == 0 {
			continue
		}
		var without []string
		for _, s := range u.stacks {
			b, ok := backups[s.ID]
			switch {
			case s.ActiveRevision == nil:
			case !ok:
				without = append(without, s.Name)
			case u.backupAt == nil || b.CreatedAt.Before(*u.backupAt):
				u.backupAt = &b.CreatedAt
			}
		}
		if !lost {
			u.backupAt = nil
		}
		u.noBackup = strings.Join(without, ", ")
		in := func(project string) bool {
			return slices.ContainsFunc(u.stacks, func(s store.Stack) bool { return s.Name == project })
		}
		for _, c := range have.containers {
			switch p := c.Labels[docker.ComposeProjectLabel]; {
			case in(p):
				u.containers = append(u.containers, c)
			case slices.ContainsFunc(containerUses(c), func(k string) bool { return mine[k] }) && !slices.Contains(u.strangers, p):
				u.strangers = append(u.strangers, p)
			}
		}
		for _, v := range have.volumes {
			if mine["v:"+v.Name] {
				u.volumes = append(u.volumes, v)
				taken[v.Name] = true
			}
		}
		for _, n := range have.networks {
			if mine["n:"+n.Name] {
				u.networks = append(u.networks, n)
			}
		}
		out = append(out, u)
	}
	// Volumes that belong to no stack any more move too, last.
	loose := moveUnit{slot: sl}
	for _, v := range have.volumes {
		if !taken[v.Name] {
			loose.volumes = append(loose.volumes, v)
		}
	}
	if len(loose.volumes) > 0 {
		out = append(out, loose)
	}
	for i := range out {
		out[i].rest = len(out) > 1 || len(out[i].containers) < len(have.containers)
	}
	return out, nil
}

var errCloudHostSilent = errStatus(503, "host_offline", "Docker auf dem Host antwortet nicht")

// containerUses are the named volumes and the networks of a container.
func containerUses(c container.Summary) []string {
	var out []string
	for _, m := range c.Mounts {
		if m.Type == "volume" && m.Name != "" && !anonymousVolume(m.Name) {
			out = append(out, "v:"+m.Name)
		}
	}
	if c.NetworkSettings != nil {
		for n := range c.NetworkSettings.Networks {
			if n != "none" {
				out = append(out, "n:"+n)
			}
		}
	}
	return out
}

func shareKey(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

// stackObjects are the volumes and networks the running version of a stack
// names, without the prefix.
func (h *handlers) stackObjects(ctx context.Context, s store.Stack) (compose.Objects, error) {
	if h.opts.Compose == nil {
		return compose.Objects{}, errComposeMissing
	}
	p, err := h.activeProject(ctx, s)
	if err != nil {
		return compose.Objects{}, err
	}
	return h.opts.Compose.Objects(ctx, p)
}

// moveNeed is what a target must offer.
type moveNeed struct {
	bytes    int64
	arch     string // "" = whatever
	projects []string
	volumes  []string // the names must be free
}

// pickTarget finds the host for an item like for new stacks: the one with the
// smallest share of used places, among those that have what it needs.
func (h *handlers) pickTarget(ctx context.Context, mv store.CloudMove, a *activeMove, need moveNeed) (store.CloudSlot, bool, error) {
	var none store.CloudSlot
	hosts, err := h.opts.Store.ListCloudHosts(ctx)
	if err != nil {
		return none, false, err
	}
	src := a.d.Source
	why := "no_place"
	var fit []string
	for _, c := range hosts {
		if c.EnvID == src.HostEnvID || mv.TargetID != "" && c.EnvID != mv.TargetID || c.Drain || !h.cloudHostOnline(c.EnvID) {
			continue
		}
		if code := h.targetFits(ctx, c, src, need); code != "" {
			why = code
			continue
		}
		fit = append(fit, c.EnvID)
	}
	slots, err := h.opts.Store.ListCloudSlots(ctx, src.TenantID)
	if err != nil {
		return none, false, err
	}
	known := func(host string) bool {
		return slices.ContainsFunc(slots, func(s store.CloudSlot) bool { return s.HostEnvID == host })
	}
	tries := [][]string{fit}
	if len(a.item.Stacks) == 0 { // volumes alone go to where the customer already is
		tries = [][]string{slices.DeleteFunc(slices.Clone(fit), func(id string) bool { return !known(id) }), fit}
	}
	for _, online := range tries {
		sl, err := h.opts.Store.PlaceCloudStack(ctx, src.TenantID, online, len(a.item.Stacks), time.Now())
		if err == nil {
			return sl, !known(sl.HostEnvID), nil
		}
		if err != store.ErrCloudFull { //nolint:errorlint // returned as it is
			return none, false, err
		}
	}
	if len(fit) > 0 {
		why = "no_place"
	}
	return none, false, moveFails(why, nil)
}

// targetFits returns why a host cannot take an item, "" if it can.
func (h *handlers) targetFits(ctx context.Context, c store.CloudHost, src store.CloudSlot, need moveNeed) string {
	ctx, cancel := context.WithTimeout(ctx, cloudDockerCall)
	defer cancel()
	if free, total, ok := h.cloudHostDisk(ctx, c.EnvID); ok {
		if keep := min(total/10, cloudMinFreeDisk); free < keep || int64(free-keep) < need.bytes { //nolint:gosec // sizes of disks
			return "no_disk"
		}
	}
	raw, err := docker.NewDialed(h.cloudHostDial(c.EnvID))
	if err != nil {
		return "target_offline"
	}
	defer func() { _ = raw.Close() }()
	if need.arch != "" {
		i, err := raw.Info(ctx, client.InfoOptions{})
		if err != nil {
			return "target_offline"
		}
		if i.Info.Architecture != need.arch {
			return "other_cpu"
		}
	}
	own, err := h.cloudCleaner(c.EnvID, src.TenantID, src.Prefix)
	if err != nil {
		return "target_offline"
	}
	defer func() { _ = own.Close() }()
	if !h.clearNames(ctx, c.EnvID, src, need.projects) {
		return "names_taken"
	}
	free, err := namesFree(ctx, own, src.Prefix, need)
	if err != nil {
		return "target_offline"
	}
	if !free {
		return "names_taken"
	}
	return ""
}

// clearNames does the removals on a host that are still open for projects.
func (h *handlers) clearNames(ctx context.Context, hostEnvID string, sl store.CloudSlot, projects []string) bool {
	list, err := h.opts.Store.ListCloudCleanups(ctx)
	if err != nil {
		return false
	}
	for _, c := range list {
		if c.HostEnvID == hostEnvID && slices.ContainsFunc(projects, func(p string) bool { return c.Takes(sl.Prefix, sl.Prefix+p) }) {
			if err := h.cloudCleanup(ctx, c); err != nil {
				return false
			}
		}
	}
	return true
}

// namesFree reports whether nothing on a host has the names of a move. c
// works with full names.
func namesFree(ctx context.Context, c *client.Client, prefix string, need moveNeed) (bool, error) {
	for _, v := range need.volumes {
		if _, err := c.VolumeInspect(ctx, prefix+v, client.VolumeInspectOptions{}); err == nil {
			return false, nil
		} else if !docker.IsNotFound(err) {
			return false, err
		}
	}
	for _, p := range need.projects {
		f := client.Filters{}.Add("label", docker.ComposeProjectLabel+"="+prefix+p)
		cs, err := c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f})
		if err != nil {
			return false, err
		}
		vs, err := c.VolumeList(ctx, client.VolumeListOptions{Filters: f})
		if err != nil {
			return false, err
		}
		if len(cs.Items)+len(vs.Items) > 0 {
			return false, nil
		}
		ns, err := c.NetworkList(ctx, client.NetworkListOptions{Filters: f})
		if err != nil {
			return false, err
		}
		for _, n := range ns.Items { // a network holds no data
			if _, err := c.NetworkRemove(ctx, n.ID, client.NetworkRemoveOptions{}); err != nil && !docker.IsNotFound(err) {
				return false, fmt.Errorf("network of an earlier stack: %w", err)
			}
		}
	}
	return true, nil
}
