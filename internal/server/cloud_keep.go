package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/cloudproxy"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/store"
)

// What runs in the background for the stacks in CON10ER Cloud: removing what
// deleted customers and stacks left behind, measuring the upper limits and
// the daily backup (cloud_backup.go).

const (
	cloudKeepEvery    = time.Minute
	cloudMeasureEvery = time.Hour
)

type keepState struct {
	places  keyLocks // work on one place: placeKey
	rounds  keyLocks // one round of removals, backups or measuring per host at a time
	orphans orphanState
	kick    chan struct{}
	cpu     sync.Map // host → map[string]cpuSample by container ID
	// measureSoon asks for a measurement within a minute, fullHosts has the
	// hosts without space, unmeasured how often in a row a host failed.
	measureSoon atomic.Bool
	fullHosts   sync.Map
	fullTenants sync.Map // the customers above the limit, who were told
	unmeasured  sync.Map
}

// someFull reports whether a customer is above the limit.
func (k *keepState) someFull() bool {
	some := false
	k.fullTenants.Range(func(any, any) bool { some = true; return false })
	return some
}

type cpuSample struct {
	at   time.Time
	used uint64 // nanoseconds
}

// placeKey names the objects of a customer on a host in keepState.places. Who
// removes something or gives a name to a new stack holds the lock.
func placeKey(hostEnvID, prefix string) string { return hostEnvID + "/" + prefix }

// cloudKeep is the loop. Every kind of work and every host has its own
// rounds, so that a slow one does not hold up the others.
func (h *handlers) cloudKeep(ctx context.Context) {
	t := time.NewTicker(cloudKeepEvery)
	defer t.Stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	measured, compared := time.Now(), time.Now()
	h.cloud.keep.measureSoon.Store(true) // which hosts are full
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.cloud.keep.kick:
			wg.Add(1)
			go func() {
				defer wg.Done()
				h.cloudCleanups(ctx)
			}()
		case <-t.C:
			wg.Add(2)
			go func() {
				defer wg.Done()
				h.cloudCleanups(ctx)
			}()
			go func() {
				defer wg.Done()
				h.cloudBackups(ctx)
			}()
			if time.Since(compared) >= cloudOrphanEvery {
				compared = time.Now()
				wg.Add(1)
				go func() {
					defer wg.Done()
					h.cloudOrphans(ctx)
				}()
			}
			every := cloudMeasureEvery
			if h.cloud.keep.someFull() {
				every = cloudMeasureFull
			}
			if h.cloud.keep.measureSoon.Swap(false) || time.Since(measured) >= every {
				measured = time.Now()
				wg.Add(1)
				go func() {
					defer wg.Done()
					h.cloudMeasure(ctx)
				}()
			}
		}
	}
}

// kickCloudCleanups starts a round of removals now.
func (h *handlers) kickCloudCleanups() {
	select {
	case h.cloud.keep.kick <- struct{}{}:
	default:
	}
}

// ---- removals ----

// cloudCleaner is a client for CON10ER's own work on a cloud host, limited to
// the objects of one customer. It works without a slot (the customer is gone)
// and never is read-only. Names carry the prefix.
func (h *handlers) cloudCleaner(hostEnvID, tenantID, prefix string) (*client.Client, error) {
	return h.cloudCleanerFor(hostEnvID, cloudproxy.Policy{TenantID: tenantID, Prefix: prefix, System: true})
}

func (h *handlers) cloudCleanerFor(hostEnvID string, pol cloudproxy.Policy) (*client.Client, error) {
	p := cloudproxy.New(func(context.Context) (cloudproxy.Policy, error) { return pol, nil }, noImages{}, h.cloudHostDial(hostEnvID), h.log)
	return docker.NewDialed(p.Dial)
}

type noImages struct{}

func (noImages) Allowed(context.Context, string) (bool, error) { return false, nil }
func (noImages) Pulled(context.Context, string, string) error  { return nil }

// cloudCleanups tries every open removal whose host is online, host by host
// at the same time.
func (h *handlers) cloudCleanups(ctx context.Context) {
	uctx := store.Unscoped(ctx)
	list, err := h.opts.Store.ListCloudCleanups(uctx)
	if err != nil {
		h.log.WarnContext(ctx, "cloud cleanup", "error", err)
		return
	}
	groups := map[string][]store.CloudCleanup{} // by host or backup target
	for _, c := range list {
		if c.Kind == store.CloudCleanupLeft {
			continue // the operator decides
		}
		// Removals wait longer after failures, at most an hour.
		if c.LastTryAt != nil && time.Since(*c.LastTryAt) < min(time.Hour, time.Duration(c.Attempts)*time.Minute) {
			continue
		}
		groups[c.HostEnvID+"/"+c.RepositoryID] = append(groups[c.HostEnvID+"/"+c.RepositoryID], c)
	}
	var wg sync.WaitGroup
	for key, list := range groups {
		done, ok := h.cloud.keep.rounds.try("clean/" + key)
		if !ok {
			continue // the round before is still busy there
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer done()
			for _, c := range list {
				if ctx.Err() == nil {
					_ = h.cloudCleanup(uctx, c)
				}
			}
		}()
	}
	wg.Wait()
}

const cloudCleanupTimeout = 5 * time.Minute

// cloudCleanup does one removal and records how it went. An offline host is
// not a failure: the removal waits.
func (h *handlers) cloudCleanup(ctx context.Context, c store.CloudCleanup) error {
	if c.Kind != store.CloudCleanupBackups {
		done, err := h.cloud.keep.places.lock(ctx, placeKey(c.HostEnvID, c.Prefix))
		if err != nil {
			return errCloudOffline
		}
		defer done()
	}
	// Somebody may have done it meanwhile, and the name may be in use again.
	open, err := h.opts.Store.ListCloudCleanups(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(open, func(x store.CloudCleanup) bool { return x.ID == c.ID }) {
		return nil
	}
	return h.cleanupLocked(ctx, c)
}

// cleanupLocked is cloudCleanup for who has the lock of the place.
func (h *handlers) cleanupLocked(ctx context.Context, c store.CloudCleanup) error {
	var err error
	if c.Kind == store.CloudCleanupBackups {
		err = h.dropCloudBackups(ctx, c)
	} else {
		if !h.cloudHostOnline(c.HostEnvID) {
			return errCloudOffline
		}
		if c.Kind == store.CloudCleanupMoved || c.Kind == store.CloudCleanupLost {
			return h.cleanupMoved(ctx, c)
		}
		var cl *client.Client
		pol := cloudproxy.Policy{TenantID: c.TenantID, Prefix: c.Prefix, System: true, KeepVolumes: c.Kind == store.CloudCleanupOrphan}
		if cl, err = h.cloudCleanerFor(c.HostEnvID, pol); err == nil {
			dctx, cancel := context.WithTimeout(ctx, cloudCleanupTimeout)
			err = removeObjects(dctx, cl, c.Project, c.Kind == store.CloudCleanupObjects)
			cancel()
			_ = cl.Close()
		}
	}
	if errors.Is(err, errCloudOffline) {
		return err
	}
	if err != nil {
		h.log.WarnContext(ctx, "cloud cleanup failed", "what", c.Label, "kind", c.Kind, "error", err)
		if ferr := h.opts.Store.FailCloudCleanup(ctx, c.ID, truncate(err.Error(), 500), time.Now()); ferr != nil {
			h.log.WarnContext(ctx, "cloud cleanup", "error", ferr)
		}
		return err
	}
	if err := h.opts.Store.DeleteCloudCleanup(ctx, c.ID); err != nil {
		return err
	}
	label := c.Label
	if t, err := h.opts.Store.GetCloudTenant(ctx, c.TenantID); err != nil || t.State == store.CloudDeleted {
		label = store.DeletedCloudName(c.TenantID) // the label may contain the customer's name
	}
	h.audit(withActor(store.WithTenant(ctx, store.DefaultTenantID), actor{Type: "system", Name: "cloud"}), auditEntry{Action: "cloud.cleanup",
		ResourceType: "tenant", ResourceID: c.TenantID, ResourceName: label, TenantID: store.DefaultTenantID, EnvironmentID: c.HostEnvID,
		Outcome: outcomeSuccess, Details: map[string]any{"kind": c.Kind, "attempts": c.Attempts + 1}})
	return nil
}

// removeObjects removes the containers, networks and volumes of a Compose
// project; project "" means everything the client can see.
func removeObjects(ctx context.Context, c *client.Client, project string, volumes bool) error {
	f := client.Filters{}
	if project != "" {
		f = f.Add("label", docker.ComposeProjectLabel+"="+project)
	}
	var errs []error
	keep := func(err error) {
		if err != nil && !docker.IsNotFound(err) {
			errs = append(errs, err)
		}
	}
	cs, err := c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f})
	if err != nil {
		return err
	}
	for _, x := range cs.Items {
		_, err := c.ContainerRemove(ctx, x.ID, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
		keep(err)
	}
	nets, err := c.NetworkList(ctx, client.NetworkListOptions{Filters: f})
	if err != nil {
		return err
	}
	for _, n := range nets.Items {
		// The edge proxy (agent or server) may still be connected.
		if res, err := c.NetworkInspect(ctx, n.ID, client.NetworkInspectOptions{}); err == nil {
			for id := range res.Network.Containers {
				_, _ = c.NetworkDisconnect(ctx, n.ID, client.NetworkDisconnectOptions{Container: id, Force: true})
			}
		}
		_, err := c.NetworkRemove(ctx, n.ID, client.NetworkRemoveOptions{})
		keep(err)
	}
	if volumes {
		vols, err := c.VolumeList(ctx, client.VolumeListOptions{Filters: f})
		if err != nil {
			return err
		}
		for _, v := range vols.Items {
			_, err := c.VolumeRemove(ctx, v.Name, client.VolumeRemoveOptions{})
			if docker.IsConflict(err) && project != "" && usedElsewhere(ctx, c, v.Name, project) {
				continue // for good: trying again would take it when that stack stands still
			}
			keep(err)
		}
	}
	return errors.Join(errs...)
}

// usedElsewhere reports whether another project of the customer has a volume.
func usedElsewhere(ctx context.Context, c *client.Client, volume, project string) bool {
	res, err := c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: client.Filters{}.Add("volume", volume)})
	return err == nil && slices.ContainsFunc(res.Items, func(x container.Summary) bool {
		p := x.Labels[docker.ComposeProjectLabel]
		return p != "" && p != project && slices.ContainsFunc(x.Mounts, func(m container.MountPoint) bool { return m.Name == volume })
	})
}

// removeProject removes a project without docker compose, for a file that
// compose may not read (any more).
func (h *handlers) removeProject(ctx context.Context, envID, project string, volumes bool) error {
	c, err := h.helperEngine(envID)
	if err != nil {
		return err
	}
	return removeObjects(ctx, c, project, volumes)
}

// removeCloudStack removes a stack from its place, or records that it still
// has to be removed when that does not work now. The caller deletes the
// stack in any case.
func (h *handlers) removeCloudStack(ctx context.Context, s store.Stack, e store.Environment, volumes bool) error {
	if err := h.slotReady(e.ID); err == nil {
		dctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err = h.removeProject(dctx, e.ID, s.Name, volumes); err == nil {
			return nil
		}
		h.log.WarnContext(ctx, "removing a stack from CON10ER Cloud, trying again later", "stack", s.ID, "error", err)
	}
	uctx := store.Unscoped(ctx)
	sl, err := h.opts.Store.GetCloudSlot(uctx, e.ID)
	if err != nil {
		return err
	}
	c, err := h.opts.Store.GetCloudTenant(uctx, sl.TenantID)
	if err != nil {
		return err
	}
	kind := store.CloudCleanupObjects
	if !volumes {
		kind = store.CloudCleanupKeep
	}
	return h.opts.Store.AddCloudCleanup(uctx, store.CloudCleanup{ID: uuid.NewString(), Kind: kind, HostEnvID: sl.HostEnvID, TenantID: sl.TenantID,
		Label: c.Name + " / " + s.Name, Prefix: sl.Prefix, Project: sl.Prefix + s.Name, CreatedAt: time.Now()})
}

// cloudNameTimeout is how long a new stack waits for what is left of an
// earlier one with its name.
const cloudNameTimeout = 45 * time.Second

// takeName removes what an earlier stack with this name left in a slot
// before a new one takes the name: later it would hit the new one. The place
// stays locked until the returned function is called.
func (h *handlers) takeName(ctx context.Context, envID, name string) (_ func(), err error) {
	uctx := store.Unscoped(ctx)
	sl, err := h.opts.Store.GetCloudSlot(uctx, envID)
	if err != nil {
		return nil, err
	}
	uctx, cancel := context.WithTimeout(uctx, cloudNameTimeout)
	defer cancel()
	done, err := h.cloud.keep.places.lock(uctx, placeKey(sl.HostEnvID, sl.Prefix))
	if err != nil {
		return nil, errCloudOffline
	}
	defer func() {
		if err != nil {
			done()
		}
	}()
	list, err := h.opts.Store.ListCloudCleanups(uctx)
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if c.HostEnvID == sl.HostEnvID && c.Takes(sl.Prefix, sl.Prefix+name) && (c.Project != "" || c.Detail != "") {
			if err := h.cleanupLocked(uctx, c); err != nil {
				return nil, errCloudOffline
			}
		}
	}
	return done, nil
}

// ---- upper limits ----

const cloudAtLimit = 0.95 // from here a stack is at its limit

// cloudNoticeText tells customers what a stack has reached, without figures.
func cloudNoticeText(stack, kind string) string {
	what := map[string]string{
		"memory":     "braucht mehr Arbeitsspeicher, als ein Stack in der CON10ER Cloud bekommt. Er kann dadurch langsam werden oder neu starten.",
		"cpu":        "rechnet dauerhaft so viel, wie ein Stack in der CON10ER Cloud darf. Er kann dadurch langsam sein.",
		"disk":       "belegt so viel Speicherplatz, wie ein Stack in der CON10ER Cloud darf. Räum bitte auf.",
		"containers": "hat so viele Container, wie ein Stack in der CON10ER Cloud haben darf.",
	}[kind]
	return "Dein Stack „" + stack + "“ " + what
}

const (
	cloudMeasureMax       = 10 * time.Minute // for the disk use of a host, and for the rest
	cloudMeasureTellAfter = 3                // failures in a row
)

// cloudMeasure compares every stack with the upper limits. Every host is
// measured by itself, one that is still busy is left out.
func (h *handlers) cloudMeasure(ctx context.Context) {
	k := &h.cloud.keep
	uctx := store.Unscoped(ctx)
	set, err := h.cloudSettings(uctx)
	if err != nil {
		h.log.WarnContext(ctx, "cloud measuring", "error", err)
		return
	}
	hosts, err := h.opts.Store.ListCloudHosts(uctx)
	if err != nil {
		h.log.WarnContext(ctx, "cloud measuring", "error", err)
		return
	}
	slots, err := h.opts.Store.ListCloudSlots(uctx, "")
	if err != nil {
		h.log.WarnContext(ctx, "cloud measuring", "error", err)
		return
	}
	k.fullTenants.Range(func(id, _ any) bool {
		if !slices.ContainsFunc(slots, func(s store.CloudSlot) bool { return s.TenantID == id }) {
			k.fullTenants.Delete(id) // is gone
		}
		return true
	})
	var wg sync.WaitGroup
	for _, host := range hosts {
		if !h.cloudHostOnline(host.EnvID) {
			continue
		}
		done, ok := k.rounds.try("measure/" + host.EnvID)
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer done()
			h.checkHostDisk(uctx, host)
			err := h.measureHost(uctx, host, slots, set)
			if err == nil {
				k.unmeasured.Delete(host.EnvID)
				return
			}
			h.log.WarnContext(ctx, "cloud measuring", "host", host.Name, "error", err)
			if ctx.Err() != nil || !h.cloudHostOnline(host.EnvID) {
				return
			}
			n, _ := k.unmeasured.Load(host.EnvID)
			times, _ := n.(int)
			k.unmeasured.Store(host.EnvID, times+1)
			if times+1 >= cloudMeasureTellAfter {
				h.tellOperators(ctx, "measure:"+host.EnvID, "Der Speicherplatz auf einem Cloud-Host lässt sich nicht messen",
					fmt.Sprintf("Auf %s ist das Messen %d-mal hintereinander gescheitert oder dauert zu lange, zum Beispiel wegen sehr vieler kleiner Dateien. "+
						"Die Speichergrenzen der Kunden beruhen dort auf älteren Werten. CON10ER versucht es weiter, Einzelheiten stehen im Protokoll des Servers.", host.Name, times+1),
					"host", host.Name, "count", strconv.Itoa(times+1))
			}
		}()
	}
	wg.Wait()
}

// measureFails reports whether the use of the disk is out of date on a host.
func (h *handlers) measureFails(hostEnvID string) bool {
	n, _ := h.cloud.keep.unmeasured.Load(hostEnvID)
	times, _ := n.(int)
	return times >= cloudMeasureTellAfter
}

// stackUse is the use of a stack: the highest of its containers, disk and
// containers together.
type stackUse struct {
	memory, cpu, disk float64
	containers        int
	oom               bool
}

func (h *handlers) measureHost(ctx context.Context, host store.CloudHost, slots []store.CloudSlot, set cloudConfig) error {
	c, err := docker.NewDialed(h.cloudHostDial(host.EnvID))
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	slots = slices.DeleteFunc(slices.Clone(slots), func(s store.CloudSlot) bool { return s.HostEnvID != host.EnvID })
	mctx, cancel := context.WithTimeout(ctx, cloudMeasureMax)
	defer cancel()
	list, err := c.ContainerList(mctx, client.ContainerListOptions{All: true, Filters: client.Filters{}.Add("label", docker.ComposeProjectLabel)})
	if err != nil {
		return err
	}
	// Before the disk use: that may take long or fail.
	if err := h.cleanCloudImages(mctx, c, host, slots, list.Items, set); err != nil {
		h.log.WarnContext(ctx, "cloud images", "host", host.Name, "error", err)
	}
	// So may the containers, which have nothing to do with it either.
	limits := make(chan map[string]*stackUse, 1)
	go func() { limits <- h.useOfStacks(mctx, c, host, slots, list.Items) }()
	df, dfErr := h.diskUse(ctx, c, host, slots, list.Items, set)
	use := <-limits
	of := func(project string) *stackUse {
		if use[project] == nil {
			use[project] = &stackUse{}
		}
		return use[project]
	}
	if dfErr == nil {
		for _, x := range df.Containers.Items {
			of(x.Labels[docker.ComposeProjectLabel]).disk += float64(x.SizeRw) / (1 << 20)
		}
		for _, v := range df.Volumes.Items {
			if v.UsageData != nil && v.UsageData.Size > 0 {
				of(v.Labels[docker.ComposeProjectLabel]).disk += float64(v.UsageData.Size) / (1 << 20)
			}
		}
	}
	for _, s := range slots {
		stacks, err := h.opts.Store.ListStacks(ctx, s.EnvID)
		if err != nil {
			return errors.Join(dfErr, err)
		}
		for _, st := range stacks {
			u := of(s.Prefix + st.Name)
			if u.oom && set.MemoryMb > 0 {
				u.memory = max(u.memory, float64(set.MemoryMb))
			}
			h.atLimit(ctx, s, st, "memory", u.memory, float64(set.MemoryMb), cloudAtLimit)
			h.atLimit(ctx, s, st, "cpu", u.cpu, set.Cpus, cloudAtLimit)
			if dfErr == nil { // else what is on record stays
				h.atLimit(ctx, s, st, "disk", u.disk, float64(set.DiskMb), 1)
			}
			h.atLimit(ctx, s, st, "containers", float64(u.containers), float64(set.MaxContainers), 1)
		}
	}
	return dfErr
}

// diskUse asks for the disk use of a host and stores that of the customers.
func (h *handlers) diskUse(ctx context.Context, c *client.Client, host store.CloudHost, slots []store.CloudSlot, containers []container.Summary, set cloudConfig) (client.DiskUsageResult, error) {
	dctx, cancel := context.WithTimeout(ctx, cloudMeasureMax)
	defer cancel()
	df, err := c.DiskUsage(dctx, client.DiskUsageOptions{Containers: true, Volumes: true, Images: true, Verbose: true})
	if err != nil {
		return df, err
	}
	pulled, err := h.opts.Store.ListCloudImages(ctx, host.EnvID)
	if err != nil {
		return df, err
	}
	return df, h.measureTenants(ctx, slots, containers, df, pulled, set)
}

// useOfStacks measures the containers of the customers, by project with
// prefix.
func (h *handlers) useOfStacks(ctx context.Context, c *client.Client, host store.CloudHost, slots []store.CloudSlot, containers []container.Summary) map[string]*stackUse {
	before, _ := h.cloud.keep.cpu.Load(host.EnvID)
	cpu, _ := before.(map[string]cpuSample)
	samples := map[string]cpuSample{}
	defer func() { h.cloud.keep.cpu.Store(host.EnvID, samples) }()
	use := map[string]*stackUse{}
	for _, x := range containers {
		p := x.Labels[docker.ComposeProjectLabel]
		if !slices.ContainsFunc(slots, func(s store.CloudSlot) bool { return strings.HasPrefix(p, s.Prefix) }) {
			continue
		}
		u := use[p]
		if u == nil {
			u = &stackUse{}
			use[p] = u
		}
		u.containers++
		if in, err := c.ContainerInspect(ctx, x.ID, client.ContainerInspectOptions{}); err == nil && in.Container.State != nil && in.Container.State.OOMKilled {
			u.oom = true
		}
		if x.State != container.StateRunning {
			continue
		}
		st, ok := oneStats(ctx, c, x.ID)
		if !ok {
			continue
		}
		u.memory = max(u.memory, float64(toContainerStats(&st).MemoryUsed)/(1<<20))
		// The mean since the last measurement: a short peak is no limit.
		now := cpuSample{at: time.Now(), used: st.CPUStats.CPUUsage.TotalUsage}
		if old, ok := cpu[x.ID]; ok && now.used >= old.used && now.at.After(old.at) {
			u.cpu = max(u.cpu, float64(now.used-old.used)/float64(now.at.Sub(old.at)))
		}
		samples[x.ID] = now
	}
	return use
}

func oneStats(ctx context.Context, c *client.Client, id string) (container.StatsResponse, bool) {
	var st container.StatsResponse
	res, err := c.ContainerStats(ctx, id, client.ContainerStatsOptions{})
	if err != nil {
		return st, false
	}
	defer func() { _ = res.Body.Close() }()
	return st, json.NewDecoder(res.Body).Decode(&st) == nil
}

// atLimit records or clears a hint and tells people the first time.
func (h *handlers) atLimit(ctx context.Context, sl store.CloudSlot, s store.Stack, kind string, value, limit, share float64) {
	if limit <= 0 || value < limit*share {
		if err := h.opts.Store.ClearCloudNotice(ctx, s.ID, kind); err != nil {
			h.log.WarnContext(ctx, "cloud limit", "error", err)
		}
		return
	}
	first, err := h.opts.Store.SetCloudNotice(ctx, s.ID, kind, value, limit, time.Now())
	if err != nil {
		h.log.WarnContext(ctx, "cloud limit", "error", err)
		return
	}
	if !first {
		return
	}
	admins, err := h.tenantAdminUsers(ctx, sl.TenantID)
	if err != nil {
		h.log.WarnContext(ctx, "cloud limit", "error", err)
	}
	text := cloudNoticeText(s.Name, kind)
	for _, u := range admins {
		h.notice(ctx, u, sl.TenantID, noticeCloud, s.ID, map[string]any{"event": "stack_limit", "kind": kind, "stackId": s.ID, "stackName": s.Name, "message": text})
	}
	name := sl.TenantID
	if c, err := h.opts.Store.GetCloudTenant(ctx, sl.TenantID); err == nil {
		name = c.Name
	}
	h.tellOperators(ctx, "stack_limit:"+s.ID+":"+kind, "Ein Stack hat die Obergrenze erreicht",
		fmt.Sprintf("%s, Stack „%s“: %s %.1f von %.1f (MB, Kerne oder Container).", name, s.Name, kind, value, limit),
		"tenant", name, "stack", s.Name, "kind", kind, "value", fmt.Sprintf("%.1f", value), "limit", fmt.Sprintf("%.1f", limit))
}
