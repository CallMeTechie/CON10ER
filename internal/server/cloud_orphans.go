package server

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/store"
)

const (
	cloudOrphanEvery = 5 * time.Minute
	// cloudOrphanAge is how long a project is without a stack before it goes.
	cloudOrphanAge = 10 * time.Minute
)

var cloudProjectRE = regexp.MustCompile(`^(c[a-z2-7]{10}-)(.+)$`)

// orphanState remembers since when projects are without a stack.
type orphanState struct {
	mu   sync.Mutex
	seen map[string]time.Time // host/project
}

// since returns when a project was first seen without a stack.
func (o *orphanState) since(key string, now time.Time) time.Time {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.seen == nil {
		o.seen = map[string]time.Time{}
	}
	if _, ok := o.seen[key]; !ok {
		o.seen[key] = now
	}
	return o.seen[key]
}

// keep forgets the projects of a host that are not in keys any more.
func (o *orphanState) keep(host string, keys []string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for k := range o.seen {
		if strings.HasPrefix(k, host+"/") && !slices.Contains(keys, k) {
			delete(o.seen, k)
		}
	}
}

// cloudOrphans compares the hosts with the stacks: containers of a customer
// that belong to no stack would run on unseen. Volumes always stay, they may
// be all that is left of somebody's data.
func (h *handlers) cloudOrphans(ctx context.Context) {
	uctx := store.Unscoped(ctx)
	hosts, err := h.onlineCloudHosts(uctx)
	if err != nil {
		h.log.WarnContext(ctx, "cloud orphans", "error", err)
		return
	}
	var wg sync.WaitGroup
	for _, id := range hosts {
		done, ok := h.cloud.keep.rounds.try("orphans/" + id)
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer done()
			octx, cancel := context.WithTimeout(uctx, cloudDockerCall)
			defer cancel()
			if err := h.hostOrphans(octx, id); err != nil {
				h.log.WarnContext(ctx, "cloud orphans", "host", id, "error", err)
			}
		}()
	}
	wg.Wait()
}

func (h *handlers) hostOrphans(ctx context.Context, hostEnvID string) error {
	c, err := docker.NewDialed(h.cloudHostDial(hostEnvID))
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	list, err := c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: client.Filters{}.Add("label", docker.ComposeProjectLabel)})
	if err != nil {
		return err
	}
	var projects []string
	for _, x := range list.Items {
		if p := x.Labels[docker.ComposeProjectLabel]; cloudProjectRE.MatchString(p) && !slices.Contains(projects, p) {
			projects = append(projects, p)
		}
	}
	slots, err := h.opts.Store.ListCloudSlots(ctx, "")
	if err != nil {
		return err
	}
	var seen []string
	for _, p := range projects {
		m := cloudProjectRE.FindStringSubmatch(p)
		var sl *store.CloudSlot
		if i := slices.IndexFunc(slots, func(s store.CloudSlot) bool { return s.HostEnvID == hostEnvID && s.Prefix == m[1] }); i >= 0 {
			sl = &slots[i]
		}
		known, err := h.projectKnown(ctx, hostEnvID, sl, m[1], m[2])
		if err != nil {
			return err
		}
		if known {
			continue
		}
		key := hostEnvID + "/" + p
		seen = append(seen, key)
		now := h.cloudNow()
		if now.Sub(h.cloud.keep.orphans.since(key, now)) < cloudOrphanAge {
			continue
		}
		if err := h.dropOrphan(ctx, hostEnvID, sl, m[1], m[2]); err != nil {
			return err
		}
	}
	h.cloud.keep.orphans.keep(hostEnvID, seen)
	return nil
}

// projectKnown reports whether a project belongs to a stack or is about to be
// removed anyway.
func (h *handlers) projectKnown(ctx context.Context, hostEnvID string, sl *store.CloudSlot, prefix, name string) (bool, error) {
	if sl != nil {
		stacks, err := h.opts.Store.ListStacks(ctx, sl.EnvID)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(stacks, func(s store.Stack) bool { return s.Name == name }) {
			return true, nil
		}
	}
	open, err := h.opts.Store.ListCloudCleanups(ctx)
	if err != nil {
		return false, err
	}
	return h.moves().onHost(hostEnvID, prefix, name) || slices.ContainsFunc(open, func(c store.CloudCleanup) bool {
		return c.HostEnvID == hostEnvID && c.Takes(prefix, prefix+name)
	}), nil
}

// dropOrphan has the containers and networks of a project removed. One of an
// unknown customer is only reported: it may belong to another CON10ER server
// or to customers missing in a restored database.
func (h *handlers) dropOrphan(ctx context.Context, hostEnvID string, sl *store.CloudSlot, prefix, name string) error {
	if sl == nil {
		h.tellOperators(ctx, "orphan_unknown:"+hostEnvID+"/"+prefix, "Container ohne Kunden auf einem Cloud-Host",
			"Das Compose-Projekt „"+prefix+name+"“ gehört zu keinem Kunden dieses CON10ER-Servers. CON10ER lässt es unangetastet.", "project", prefix+name)
		return nil
	}
	done, err := h.cloud.keep.places.lock(ctx, placeKey(hostEnvID, prefix)) // no new stack takes the name now
	if err != nil {
		return err
	}
	defer done()
	if known, err := h.projectKnown(ctx, hostEnvID, sl, prefix, name); err != nil || known {
		return err
	}
	label := h.cloudTenantName(ctx, sl.TenantID) + " / " + name
	if err := h.opts.Store.AddCloudCleanup(ctx, store.CloudCleanup{ID: uuid.NewString(), Kind: store.CloudCleanupOrphan, HostEnvID: hostEnvID,
		TenantID: sl.TenantID, Label: label, Prefix: prefix, Project: prefix + name, CreatedAt: time.Now()}); err != nil {
		return err
	}
	h.log.WarnContext(ctx, "cloud orphan, removing its containers", "tenant", sl.TenantID, "host", hostEnvID, "project", prefix+name)
	h.tellOperators(ctx, "orphan:"+hostEnvID+"/"+prefix+name, "Container ohne Stack auf einem Cloud-Host",
		"Zu „"+label+"“ gibt es keinen Stack mehr. CON10ER entfernt die Container und Netze, alle Volumes bleiben.", "stack", label)
	h.kickCloudCleanups()
	return nil
}
