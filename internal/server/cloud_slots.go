package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/cloudproxy"
	"github.com/callmetechie/con10er/internal/cloudview"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/store"
)

// CON10ER Cloud by stacks (0.12.0): a place ("slot") is an environment of a
// customer that shares a host of the operator with others. Everything that
// goes there passes the Docker filter (package cloudproxy). The rest of the
// server uses a slot like any other environment:
//
//	registry client  -> cloudview (names without prefix) -> filter -> agent -> Docker
//	docker compose   -> Unix socket                      -> filter -> agent -> Docker
//	helper containers of CON10ER (backup, file browser)
//	                 -> cloudview -> filter with Policy.System -> agent -> Docker

// slotHelper is the registry ID of the client for CON10ER's own helper
// containers in a slot. Nothing a customer writes may go through it.
func slotHelper(envID string) string { return "helper:" + envID }

type slotState struct {
	mu   sync.Mutex
	open map[string]*slot
	told map[string]time.Time // last notice to the operators by subject
}

// slot holds the one filter of a customer on a host, and the one for helpers.
type slot struct {
	store.CloudSlot
	filter       *cloudproxy.Proxy
	view, helper *cloudview.View
}

// slotImages remembers which images the customer pulled.
type slotImages struct {
	db      *store.DB
	envID   string
	measure *atomic.Bool // a new image takes space
}

func (i slotImages) Allowed(ctx context.Context, ref string) (bool, error) {
	return i.db.CloudImageAllowed(store.Unscoped(ctx), i.envID, ref)
}

func (i slotImages) Pulled(ctx context.Context, ref, id string) error {
	i.measure.Store(true)
	return i.db.AddCloudImage(store.Unscoped(context.WithoutCancel(ctx)), i.envID, ref, id, time.Now())
}

// cloudHostDial opens a connection to the Docker API of a cloud host.
func (h *handlers) cloudHostDial(hostEnvID string) func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		if h.opts.Cloud.Dial != nil {
			return h.opts.Cloud.Dial(ctx, hostEnvID)
		}
		if h.opts.Hub == nil {
			return nil, ErrAgentOffline
		}
		return h.opts.Hub.Dial(ctx, hostEnvID)
	}
}

func (h *handlers) cloudHostOnline(hostEnvID string) bool {
	if h.opts.Cloud.Online != nil {
		return h.opts.Cloud.Online(hostEnvID)
	}
	return h.opts.Hub != nil && h.opts.Hub.Online(hostEnvID)
}

// startCloudSlots connects all slots. Stacks that a stopped server was moving
// are out of reach before anybody can ask for them.
func (h *handlers) startCloudSlots() {
	if h.opts.Cloud.Enabled && h.opts.Store != nil {
		h.opts.Store.NamePolicyOf = h.namePolicy
	}
	if !h.opts.Cloud.Enabled || h.opts.Store == nil || h.opts.Docker == nil {
		return
	}
	if h.opts.Compose != nil {
		h.opts.Compose.Guarded = true
	}
	h.recallMoves()
	list, err := h.opts.Store.ListCloudSlots(store.Unscoped(h.bg), "")
	if err != nil {
		h.log.Error("cloud slots", "error", err)
		return
	}
	for _, s := range list {
		if err := h.openSlot(s); err != nil {
			h.log.Error("cloud slot", "env", s.EnvID, "error", err)
		}
	}
}

// openSlot connects a slot once.
func (h *handlers) openSlot(s store.CloudSlot) error {
	st := &h.cloud.slots
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.open[s.EnvID] != nil {
		return nil
	}
	if h.opts.Docker == nil {
		return docker.ErrUnknownEnvironment
	}
	dial := h.cloudHostDial(s.HostEnvID)
	images := slotImages{h.opts.Store, s.EnvID, &h.cloud.keep.measureSoon}
	sl := &slot{CloudSlot: s}
	sl.filter = cloudproxy.New(func(ctx context.Context) (cloudproxy.Policy, error) { return h.slotPolicy(ctx, s, false) }, images, dial, h.log)
	own := cloudproxy.New(func(ctx context.Context) (cloudproxy.Policy, error) { return h.slotPolicy(ctx, s, true) }, images, dial, h.log)
	sl.view, sl.helper = cloudview.New(s.Prefix, sl.filter), cloudview.New(s.Prefix, own)
	sl.view.Public = true
	if err := h.opts.Docker.AddShared(s.EnvID, sl.view.Dial, sl.filter.Dial); err != nil {
		return err
	}
	if err := h.opts.Docker.AddRemote(slotHelper(s.EnvID), sl.helper.Dial); err != nil {
		return err
	}
	if st.open == nil {
		st.open = map[string]*slot{}
	}
	st.open[s.EnvID] = sl
	return nil
}

// closeSlot forgets a slot and ends what is open in it.
func (h *handlers) closeSlot(envID string) {
	st := &h.cloud.slots
	st.mu.Lock()
	sl := st.open[envID]
	delete(st.open, envID)
	st.mu.Unlock()
	if sl == nil {
		return
	}
	h.opts.Docker.Remove(envID)
	h.opts.Docker.Remove(slotHelper(envID))
	sl.view.CloseAll()
	sl.helper.CloseAll()
}

// slotOf returns a connected slot, nil for other environments.
func (h *handlers) slotOf(envID string) *slot {
	h.cloud.slots.mu.Lock()
	defer h.cloud.slots.mu.Unlock()
	return h.cloud.slots.open[envID]
}

// endCloudStreams ends open terminals and logs of a tenant in the CON10ER
// Cloud (it was suspended, or may only read from now on).
func (h *handlers) endCloudStreams(tenantID string) {
	h.cloud.slots.mu.Lock()
	var list []*slot
	for _, s := range h.cloud.slots.open {
		if s.TenantID == tenantID {
			list = append(list, s)
		}
	}
	h.cloud.slots.mu.Unlock()
	for _, s := range list {
		s.view.CloseAll()
	}
}

// slotPolicy is what a customer may do on the host. The filter asks for every
// request, so changed limits and states apply at once.
func (h *handlers) slotPolicy(ctx context.Context, s store.CloudSlot, system bool) (cloudproxy.Policy, error) {
	ctx = store.Unscoped(ctx)
	host, err := h.opts.Store.GetCloudHost(ctx, s.HostEnvID)
	if err != nil {
		return cloudproxy.Policy{}, err
	}
	hidden, frozen, err := h.upkeepOf(ctx, s)
	if err != nil {
		return cloudproxy.Policy{}, err
	}
	if system {
		p := helperPolicy(host, s.TenantID, s.Prefix)
		p.Hidden, p.Frozen, p.FrozenText = hidden, frozen, cloudUpkeepText
		return p, nil
	}
	c, err := h.opts.Store.GetCloudTenant(ctx, s.TenantID)
	if err != nil {
		return cloudproxy.Policy{}, err
	}
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return cloudproxy.Policy{}, err
	}
	p := cloudproxy.Policy{TenantID: s.TenantID, Prefix: s.Prefix, MemoryBytes: int64(set.MemoryMb) << 20, NanoCPUs: int64(set.Cpus * 1e9),
		Pids: int64(set.Pids), MaxContainers: set.MaxContainers}
	if host.Isolation == store.CloudIsolationRunsc {
		p.Runtime = "runsc"
	}
	p.Hidden, p.Frozen, p.FrozenText = hidden, frozen, cloudUpkeepText
	switch c.State {
	case store.CloudReadOnly, store.CloudSuspended, store.CloudDeleted:
		p.ReadOnly = true
	}
	if _, full, err := h.storageUse(ctx, s.TenantID, set); err != nil {
		return cloudproxy.Policy{}, err
	} else if full {
		p.NoPull = cloudStorageText
	}
	return p, nil
}

// helperPolicy is for CON10ER's own containers: they read data of customers,
// so they are kept away from the host like theirs.
func helperPolicy(host store.CloudHost, tenantID, prefix string) cloudproxy.Policy {
	p := cloudproxy.Policy{TenantID: tenantID, Prefix: prefix, System: true, MemoryBytes: cloudHelperMemory, NanoCPUs: cloudHelperCPUs, Pids: cloudHelperPids}
	if host.Isolation == store.CloudIsolationRunsc {
		p.Runtime = "runsc"
	}
	return p
}

// helperEngine returns the client for helper containers of CON10ER in an
// environment: in a slot one of its own, else the client of the environment.
func (h *handlers) helperEngine(envID string) (*client.Client, error) {
	if h.slotOf(envID) != nil {
		return h.opts.Docker.Get(slotHelper(envID))
	}
	return h.opts.Docker.Get(envID)
}

// errCloudOffline says nothing about hosts.
var errCloudOffline = errStatus(http.StatusServiceUnavailable, "environment_unavailable",
	"Die CON10ER Cloud ist für diesen Stack gerade nicht erreichbar. Wir kümmern uns darum, bitte versuche es in ein paar Minuten noch einmal.")

// errNotInCloud answers functions that a shared host cannot have.
func errNotInCloud(what string) error {
	return errStatus(http.StatusForbidden, "cloud_not_supported", what+" gibt es in der CON10ER Cloud nicht")
}

// errTargetInCloud keeps the access data of every backup target, also those of
// a customer, off the shared hosts.
var errTargetInCloud = errNotInCloud("Ein eigenes Backup-Ziel")

func isSlot(e store.Environment) bool { return e.Kind == store.EnvironmentCloud }

// slotReady reports whether the host of a slot answers.
func (h *handlers) slotReady(envID string) error {
	s := h.slotOf(envID)
	if s == nil || !h.cloudHostOnline(s.HostEnvID) {
		return errCloudOffline
	}
	return nil
}

// project sets how far the author of a Compose project is trusted: docker
// compose runs on this server, so customers of CON10ER Cloud never are,
// whatever host the stack is for.
func (h *handlers) project(ctx context.Context, envID string, p compose.Project) compose.Project {
	if !h.opts.Cloud.Enabled || h.opts.Store == nil {
		return p
	}
	p.Guard, p.Owner = compose.GuardServer, tenantOfCtx(ctx)
	uctx := store.Unscoped(ctx)
	e, err := h.opts.Store.GetEnvironment(uctx, envID)
	if envID == cloudTarget {
		// A preview before a place was chosen.
		p.Guard = compose.GuardCloud
		if set, err := h.cloudSettings(ctx); err == nil {
			p.MaxContainers = set.MaxContainers
		}
		return p
	}
	if err != nil {
		return p
	}
	p.Owner = e.TenantID
	if isSlot(e) {
		p.Guard = compose.GuardCloud
		if s, err := h.opts.Store.GetCloudSlot(uctx, envID); err == nil {
			p.Prefix = s.Prefix // without it the project is refused
		}
		if set, err := h.cloudSettings(ctx); err == nil {
			p.MaxContainers = set.MaxContainers
		}
		return p
	}
	if !h.guardedTenant(uctx, e.TenantID) {
		p.Guard = compose.GuardOff
	}
	return p
}

// guardedTenant reports whether a tenant is a customer of CON10ER Cloud. When
// the database does not answer it is.
func (h *handlers) guardedTenant(ctx context.Context, tenantID string) bool {
	if !h.opts.Cloud.Enabled || tenantID == "" || tenantID == store.DefaultTenantID {
		return false
	}
	_, err := h.opts.Store.GetCloudTenant(store.Unscoped(ctx), tenantID)
	return !errors.Is(err, store.ErrNotFound)
}

// Settings of the operator.

const cloudSettingsKey = "cloud.settings"

// cloudConfig is api.CloudSettings as it is stored.
type cloudConfig struct {
	MemoryMb           int           `json:"memoryMb"`
	Cpus               float64       `json:"cpus"`
	Pids               int           `json:"pids"`
	MaxContainers      int           `json:"maxContainers"`
	DiskMb             int           `json:"diskMb"`
	TenantDiskMb       int           `json:"tenantDiskMb"`
	AppDomain          string        `json:"appDomain"`
	BackupRepositoryID string        `json:"backupRepositoryId"`
	BackupTime         string        `json:"backupTime"`
	BackupKeepDays     int           `json:"backupKeepDays"`
	DomainGrants       []domainGrant `json:"domainGrants,omitempty"`
}

func defaultCloudConfig() cloudConfig {
	return cloudConfig{MemoryMb: 3072, Cpus: 2, Pids: 512, MaxContainers: 10, DiskMb: 20480, TenantDiskMb: 51200, BackupTime: "03:10", BackupKeepDays: 7}
}

func (h *handlers) cloudSettings(ctx context.Context) (cloudConfig, error) {
	out := defaultCloudConfig()
	raw, ok, err := h.opts.Store.LookupSetting(store.Unscoped(ctx), cloudSettingsKey)
	if err != nil || !ok {
		return out, err
	}
	return out, json.Unmarshal([]byte(raw), &out)
}

func (h *handlers) saveCloudSettings(ctx context.Context, c cloudConfig) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return h.opts.Store.SetSetting(store.Unscoped(ctx), cloudSettingsKey, string(raw))
}
