package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/cloudproxy"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/store"
)

// The containers of a customer in CON10ER Cloud stand still while the
// subscription is cancelled (read_only) or the customer is suspended. The
// state of the tenant says what should be; every round compares each place
// with it, so an offline host, a restart of the server or a change back and
// forth only delay it. What was stopped is on record (cloud_holds), and only
// that starts again. Volumes and the customer's own hosts are never touched.

const (
	cloudHoldParallel  = 6
	cloudHoldAttempts  = 10 // failed starts before the operator is asked
	cloudHoldTellAfter = 3  // failed rounds before the operator is told
	cloudHoldTimeout   = 15 * time.Minute
	cloudHealthWait    = 2 * time.Minute

	composeDependsLabel = "com.docker.compose.depends_on"
)

// holdState is what the rounds remember about places.
type holdState struct {
	kick   chan struct{}
	mu     sync.Mutex
	busy   map[string]bool
	failed map[string]int
}

// cloudHeld reports whether the containers of a cloud tenant stand still.
func cloudHeld(state string) bool {
	return state == store.CloudReadOnly || state == store.CloudSuspended
}

func (h *handlers) cloudTenantHeld(ctx context.Context, tenantID string) (bool, error) {
	st, err := h.opts.Store.CloudState(store.Unscoped(ctx), tenantID)
	return cloudHeld(st), err
}

func (h *handlers) cloudHoldLoop(ctx context.Context) {
	t := time.NewTicker(cloudKeepEvery)
	defer t.Stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		h.cloudHoldRound(ctx, &wg)
		select {
		case <-ctx.Done():
			return
		case <-h.cloud.holds.kick:
		case <-t.C:
		}
	}
}

// kickCloudHolds starts a round now.
func (h *handlers) kickCloudHolds() {
	select {
	case h.cloud.holds.kick <- struct{}{}:
	default:
	}
}

// cloudHoldRound starts the work on every place that is not as it should be.
// Places are independent: a slow host does not hold up the others.
func (h *handlers) cloudHoldRound(ctx context.Context, wg *sync.WaitGroup) {
	uctx := store.Unscoped(ctx)
	slots, err := h.opts.Store.ListCloudSlots(uctx, "")
	if err != nil {
		h.log.WarnContext(ctx, "cloud holds", "error", err)
		return
	}
	tenants, err := h.opts.Store.ListCloudTenants(uctx, store.CloudTenantFilter{})
	if err != nil {
		h.log.WarnContext(ctx, "cloud holds", "error", err)
		return
	}
	records, err := h.opts.Store.ListCloudHolds(uctx, "")
	if err != nil {
		h.log.WarnContext(ctx, "cloud holds", "error", err)
		return
	}
	due := map[string]bool{} // by tenant or place
	for _, c := range tenants {
		due[c.TenantID] = cloudHeld(c.State)
	}
	for _, r := range records {
		due[r.EnvID] = true
	}
	st := &h.cloud.holds
	for _, sl := range slots {
		if !due[sl.TenantID] && !due[sl.EnvID] || !h.cloudHostOnline(sl.HostEnvID) {
			continue
		}
		st.mu.Lock()
		if st.busy[sl.EnvID] { // it looks at the state again before it ends
			st.mu.Unlock()
			continue
		}
		if st.busy == nil {
			st.busy, st.failed = map[string]bool{}, map[string]int{}
		}
		st.busy[sl.EnvID] = true
		st.mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := h.cloudHoldSlot(uctx, sl)
			st.mu.Lock()
			delete(st.busy, sl.EnvID)
			if err == nil {
				delete(st.failed, sl.EnvID)
			} else {
				st.failed[sl.EnvID]++
			}
			n := st.failed[sl.EnvID]
			st.mu.Unlock()
			if err == nil || ctx.Err() != nil || !h.cloudHostOnline(sl.HostEnvID) {
				return // an offline host follows when it is back
			}
			h.log.WarnContext(ctx, "cloud hold, trying again", "tenant", sl.TenantID, "host", sl.HostEnvID, "error", err)
			if n >= cloudHoldTellAfter {
				h.tellOperators(ctx, "hold_failed:"+sl.EnvID, "Stacks eines Kunden lassen sich nicht anhalten oder starten",
					"CON10ER versucht es weiter: "+h.cloudTenantName(uctx, sl.TenantID)+". Einzelheiten stehen im Protokoll des Servers.",
					"tenant", h.cloudTenantName(uctx, sl.TenantID))
			}
		}()
	}
}

func (h *handlers) cloudTenantName(ctx context.Context, id string) string {
	if c, err := h.opts.Store.GetCloudTenant(store.Unscoped(ctx), id); err == nil {
		return c.Name
	}
	return id
}

// errHoldChanged ends work on a place because the tenant's state changed.
var errHoldChanged = errors.New("the state of the tenant changed")

// cloudHoldSlot brings one place in line with the state of its tenant. When
// the state changes meanwhile, it starts over: the last state wins.
func (h *handlers) cloudHoldSlot(ctx context.Context, sl store.CloudSlot) error {
	ctx, cancel := context.WithTimeout(ctx, cloudHoldTimeout)
	defer cancel()
	raw, err := docker.NewDialed(h.cloudHostDial(sl.HostEnvID))
	if err != nil {
		return err
	}
	defer func() { _ = raw.Close() }()
	for {
		held, err := h.cloudTenantHeld(ctx, sl.TenantID)
		if err != nil {
			return err
		}
		// Asked before every single step.
		still := func() error {
			now, err := h.cloudTenantHeld(ctx, sl.TenantID)
			if err == nil && now != held {
				err = errHoldChanged
			}
			return err
		}
		if held {
			err = h.holdSlot(ctx, raw, sl, still)
		} else {
			err = h.resumeSlot(ctx, raw, sl, still)
		}
		if err != nil && !errors.Is(err, errHoldChanged) {
			return err
		}
		if err == nil && still() == nil {
			return nil
		}
	}
}

// each runs fn for all items, a few at a time, and returns all errors.
func each[T any](items []T, fn func(T) error) error {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	free := make(chan struct{}, cloudHoldParallel)
	for _, x := range items {
		free <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-free; wg.Done() }()
			if err := fn(x); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// holdSlot stops what runs in a place and keeps the host from starting it.
func (h *handlers) holdSlot(ctx context.Context, raw *client.Client, sl store.CloudSlot, still func() error) error {
	// The filter says what belongs to the customer; it cannot change restart
	// policies, so the changes go to the host, by ID.
	own, err := h.cloudCleaner(sl.HostEnvID, sl.TenantID, sl.Prefix)
	if err != nil {
		return err
	}
	defer func() { _ = own.Close() }()
	list, err := own.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return err
	}
	// Paused for a backup is running, paused by the customer is not.
	var backup []string
	if v, ok, err := h.opts.Store.LookupSetting(ctx, cloudPausedKey+sl.EnvID); err != nil {
		return err
	} else if ok {
		_ = json.Unmarshal([]byte(v), &backup)
	}
	return each(list.Items, func(x container.Summary) error {
		if x.Labels[cloudproxy.OwnerLabel] != "" {
			return nil // a helper of CON10ER, e.g. a backup
		}
		if h.moves().project(sl.EnvID, strings.TrimPrefix(x.Labels[docker.ComposeProjectLabel], sl.Prefix)) {
			return nil // the move keeps it as it should be
		}
		res, err := raw.ContainerInspect(ctx, x.ID, client.ContainerInspectOptions{})
		if docker.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		st, hc := res.Container.State, res.Container.HostConfig
		if st == nil || hc == nil {
			return errors.New("incomplete answer about a container")
		}
		policy := hc.RestartPolicy
		if policy.IsNone() {
			policy = container.RestartPolicy{}
		}
		up := st.Running || st.Restarting || st.Paused
		if !up && policy.Name == "" {
			return nil
		}
		if err := still(); err != nil {
			return err
		}
		if err := h.opts.Store.HoldCloudContainer(ctx, store.CloudHold{EnvID: sl.EnvID, ContainerID: x.ID,
			Project: strings.TrimPrefix(x.Labels[docker.ComposeProjectLabel], sl.Prefix), Running: up && (!st.Paused || slices.Contains(backup, x.ID)),
			RestartPolicy: string(policy.Name), RestartRetries: policy.MaximumRetryCount, HeldAt: time.Now()}); err != nil {
			return err
		}
		if policy.Name != "" {
			if err := setRestart(ctx, raw, x.ID, container.RestartPolicy{Name: container.RestartPolicyDisabled}); err != nil {
				return err
			}
		}
		if !up {
			return nil
		}
		if st.Paused {
			// A paused container could not end by itself.
			if _, err := raw.ContainerUnpause(ctx, x.ID, client.ContainerUnpauseOptions{}); err != nil && !docker.IsNotFound(err) && !docker.IsConflict(err) {
				h.log.WarnContext(ctx, "cloud hold: unpausing", "error", err)
			}
		}
		return stopFirmly(ctx, raw, x.ID)
	})
}

// cloudStopWait is how long a container may take to end when CON10ER stops it.
const cloudStopWait = 30 * time.Second

// stopFirmly stops a container on a cloud host. How long that takes is not up
// to its owner: after cloudStopWait it is killed.
func stopFirmly(ctx context.Context, c *client.Client, id string) error {
	sctx, cancel := context.WithTimeout(ctx, cloudStopWait+15*time.Second)
	defer cancel()
	wait := int(cloudStopWait / time.Second)
	_, err := c.ContainerStop(sctx, id, client.ContainerStopOptions{Timeout: &wait})
	if err == nil || docker.IsNotFound(err) {
		return nil
	}
	if ctx.Err() != nil {
		return err
	}
	// On a conflict it has ended meanwhile.
	if _, kerr := c.ContainerKill(ctx, id, client.ContainerKillOptions{Signal: "SIGKILL"}); kerr != nil && !docker.IsNotFound(kerr) && !docker.IsConflict(kerr) {
		return errors.Join(err, kerr)
	}
	for range 20 {
		res, ierr := c.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		if docker.IsNotFound(ierr) {
			return nil
		}
		if ierr != nil {
			return errors.Join(err, ierr)
		}
		if st := res.Container.State; st != nil && !st.Running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return err
}

func setRestart(ctx context.Context, c *client.Client, id string, p container.RestartPolicy) error {
	_, err := c.ContainerUpdate(ctx, id, client.ContainerUpdateOptions{RestartPolicy: &p})
	return ignoreMissing(err)
}

func ignoreMissing(err error) error {
	if docker.IsNotFound(err) {
		return nil
	}
	return err
}

// heldContainer is a container that starts again.
type heldContainer struct {
	store.CloudHold
	service string
	needs   map[string]string // service → condition
}

// resumeSlot gives the containers of a place their restart policy back and
// starts those that CON10ER stopped.
func (h *handlers) resumeSlot(ctx context.Context, raw *client.Client, sl store.CloudSlot, still func() error) error {
	records, err := h.opts.Store.ListCloudHolds(ctx, sl.EnvID)
	if err != nil {
		return err
	}
	have, err := h.opts.Store.ListStacks(ctx, sl.EnvID)
	if err != nil {
		return err
	}
	var (
		mu     sync.Mutex
		stacks = map[string][]heldContainer{}
	)
	err = each(records, func(r store.CloudHold) error {
		if err := still(); err != nil {
			return err
		}
		if h.moves().project(sl.EnvID, r.Project) {
			return nil
		}
		// Of a deleted stack only the removal is still to come.
		if !slices.ContainsFunc(have, func(s store.Stack) bool { return s.Name == r.Project }) {
			return h.opts.Store.DeleteCloudHold(ctx, r.EnvID, r.ContainerID)
		}
		res, err := raw.ContainerInspect(ctx, r.ContainerID, client.ContainerInspectOptions{})
		if docker.IsNotFound(err) {
			return h.opts.Store.DeleteCloudHold(ctx, r.EnvID, r.ContainerID)
		}
		if err != nil {
			return err
		}
		ct := res.Container
		if ct.State == nil || ct.HostConfig == nil || ct.Config == nil {
			return errors.New("incomplete answer about a container")
		}
		if r.RestartPolicy != "" && ct.HostConfig.RestartPolicy.IsNone() {
			if err := setRestart(ctx, raw, r.ContainerID, container.RestartPolicy{Name: container.RestartPolicyMode(r.RestartPolicy),
				MaximumRetryCount: r.RestartRetries}); err != nil {
				return err
			}
		}
		if !r.Running || ct.State.Running {
			return h.opts.Store.DeleteCloudHold(ctx, r.EnvID, r.ContainerID)
		}
		mu.Lock()
		defer mu.Unlock()
		stacks[r.Project] = append(stacks[r.Project], heldContainer{CloudHold: r, service: ct.Config.Labels[composeServiceLabel],
			needs: composeNeeds(ct.Config.Labels[composeDependsLabel])})
		return nil
	})
	if err != nil {
		return err
	}
	names := make([]string, 0, len(stacks))
	for n := range stacks {
		names = append(names, n)
	}
	return each(names, func(n string) error {
		var errs []error
		for _, x := range startOrder(stacks[n]) {
			waitHealthy(ctx, raw, stacks[n], x)
			if err := still(); err != nil {
				return err
			}
			if _, err := raw.ContainerStart(ctx, x.ContainerID, client.ContainerStartOptions{}); ignoreMissing(err) != nil {
				if ctx.Err() != nil || !h.cloudHostOnline(sl.HostEnvID) {
					return err
				}
				errs = append(errs, err)
				if x.Attempts+1 < cloudHoldAttempts {
					if err := h.opts.Store.FailCloudHold(ctx, x.EnvID, x.ContainerID); err != nil {
						errs = append(errs, err)
					}
					continue
				}
				// It cannot start any more, e.g. because its network is gone.
				h.tellOperators(ctx, "resume_failed:"+sl.EnvID, "Stack eines Kunden startet nicht wieder",
					"Der Stack „"+n+"“ von "+h.cloudTenantName(ctx, sl.TenantID)+" war angehalten und lässt sich nicht mehr starten. "+
						"Der Kunde kann ihn neu bereitstellen. Einzelheiten stehen im Protokoll des Servers.",
					"stack", n, "tenant", h.cloudTenantName(ctx, sl.TenantID))
			}
			if err := h.opts.Store.DeleteCloudHold(ctx, x.EnvID, x.ContainerID); err != nil {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	})
}

// composeNeeds reads the label "db:service_healthy:false,cache:…".
func composeNeeds(label string) map[string]string {
	out := map[string]string{}
	for d := range strings.SplitSeq(label, ",") {
		if p := strings.Split(d, ":"); len(p) >= 2 {
			out[p[0]] = p[1]
		}
	}
	return out
}

// startOrder puts containers behind those they depend on.
func startOrder(list []heldContainer) []heldContainer {
	rest, out := slices.Clone(list), make([]heldContainer, 0, len(list))
	for len(rest) > 0 {
		i := slices.IndexFunc(rest, func(x heldContainer) bool {
			return !slices.ContainsFunc(rest, func(y heldContainer) bool { return y.service != x.service && x.needs[y.service] != "" })
		})
		i = max(i, 0) // a circle cannot come from compose
		out = append(out, rest[i])
		rest = slices.Delete(rest, i, i+1)
	}
	return out
}

// waitHealthy waits a while for the services a container wants healthy.
func waitHealthy(ctx context.Context, raw *client.Client, all []heldContainer, x heldContainer) {
	ctx, cancel := context.WithTimeout(ctx, cloudHealthWait)
	defer cancel()
	for _, y := range all {
		if x.needs[y.service] != "service_healthy" {
			continue
		}
		for {
			res, err := raw.ContainerInspect(ctx, y.ContainerID, client.ContainerInspectOptions{})
			if err != nil || res.Container.State == nil || !res.Container.State.Running || res.Container.State.Health == nil ||
				res.Container.State.Health.Status != container.Starting {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

// startAfterWork starts containers that CON10ER stopped for a moment, or
// leaves that to the end of the hold when one began meanwhile.
func (h *handlers) startAfterWork(ctx context.Context, sl store.CloudSlot, stack string, c *client.Client, ids []string) error {
	held, err := h.cloudTenantHeld(ctx, sl.TenantID)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range slices.Backward(ids) {
		if held {
			errs = append(errs, h.opts.Store.HoldCloudContainer(store.Unscoped(ctx),
				store.CloudHold{EnvID: sl.EnvID, ContainerID: id, Project: stack, Running: true, HeldAt: time.Now()}))
			continue
		}
		_, err := c.ContainerStart(ctx, id, client.ContainerStartOptions{})
		errs = append(errs, ignoreMissing(err))
	}
	h.kickCloudHolds() // the state may have changed just now
	return errors.Join(errs...)
}

// stackHolds says for the stacks of a place, by name, why CON10ER keeps them
// stopped.
func (h *handlers) stackHolds(ctx context.Context, envID string) map[string]api.StackHold {
	s := h.slotOf(envID)
	if s == nil {
		return nil
	}
	ctx = store.Unscoped(ctx)
	records, err := h.opts.Store.ListCloudHolds(ctx, envID)
	if err != nil || len(records) == 0 {
		return nil
	}
	st, err := h.opts.Store.CloudState(ctx, s.TenantID)
	if err != nil {
		return nil
	}
	why := api.StackHoldResuming
	switch st {
	case store.CloudReadOnly:
		why = api.StackHoldCancelled
	case store.CloudSuspended:
		why = api.StackHoldSuspended
	}
	out := map[string]api.StackHold{}
	for _, r := range records {
		if r.Running {
			out[r.Project] = why
		}
	}
	return out
}
