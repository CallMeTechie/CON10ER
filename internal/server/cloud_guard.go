package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

// slotPaths are the requests below /environments/{envId}/ that work on a
// shared host; everything else (also what is added later) is refused there.
// "*" is one segment, a final "**" the rest.
var slotPaths = map[string][]string{
	http.MethodGet: {"", "stacks", "containers", "containers/*", "containers/*/logs", "containers/*/inspect", "containers/*/files",
		"containers/*/files/**", "containers/*/logs/stream", "containers/*/exec", "images", "networks", "volumes", "volumes/*/files",
		"volumes/*/files/**", "image-updates"},
	http.MethodPost: {"stacks", "containers/*/actions/*", "containers/*/files/**", "images/pull", "volumes/*/files/**", "image-updates/check"},
	http.MethodPut:  {"containers/*/files/**", "volumes/*/files/**", "compose-projects/*/group"},
	http.MethodDelete: {"containers/*", "containers/*/files", "networks/*", "volumes/*", "volumes/*/files",
		"compose-projects/*/group"},
}

// slotJobs are the kinds of jobs that work on a shared host.
var slotJobs = map[string]bool{"image_update_check": true, "git_sync": true, "stack_update": true, "container_exec": true}

func slotAllows(method, rest string) bool {
	if method == http.MethodHead {
		method = http.MethodGet
	}
	seg := strings.Split(rest, "/")
next:
	for _, p := range slotPaths[method] {
		want := strings.Split(p, "/")
		for i, w := range want {
			switch {
			case w == "**":
				return true
			case i >= len(seg) || w != "*" && w != seg[i]:
				continue next
			}
		}
		if len(want) == len(seg) {
			return true
		}
	}
	return false
}

// slotRefuses answers requests for functions that a place in CON10ER Cloud
// does not have, whoever asks.
func (h *handlers) slotRefuses(r *http.Request) error {
	rest, ok := strings.CutPrefix(cloudPath(r.URL.Path), "/environments/")
	if !ok || !h.opts.Cloud.Enabled {
		return nil
	}
	id, rest, _ := strings.Cut(rest, "/")
	if h.slotOf(id) == nil || slotAllows(r.Method, rest) {
		return nil
	}
	if p, ok := principalFrom(r.Context()); ok && p.Grants != nil && !p.Grants.AllowsEnv(id) {
		return nil // of somebody else: not found, as always
	}
	return errNotInCloud("Diese Funktion")
}

// describeSlot is a place in CON10ER Cloud for the API: nothing about the
// host, neither its name nor its version nor its size.
func (h *handlers) describeSlot(ctx context.Context, e store.Environment) api.Environment {
	out := api.Environment{Id: e.ID, Name: store.CloudSlotName, Kind: api.EnvironmentKindCloud, Status: api.EnvironmentStatusOnline,
		Primary: ptr(false), TenantId: nonEmpty(e.TenantID), Runtime: ptr(api.EnvironmentRuntimeDocker), Features: ptr(envFeatures(e)),
		Containers: &api.ContainerCounts{}}
	if t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), e.TenantID); err == nil {
		out.TenantName = ptr(t.Name)
	}
	cs, err := h.projectContainers(ctx, e.ID, "")
	if h.slotReady(e.ID) != nil || err != nil {
		out.Status, out.Containers = api.EnvironmentStatusOffline, nil
		out.StatusMessage, out.StatusCode = ptr("gerade nicht erreichbar"), ptr(api.EnvironmentStatusCodeCloudUnreachable)
		return out
	}
	*out.Containers = countStates(cs)
	return out
}

// refuseSlot refuses to change a place as if it were a host of the customer.
func refuseSlot(e store.Environment) error {
	if isSlot(e) {
		return errNotInCloud("Diese Einstellung")
	}
	return nil
}

// reservedName refuses DNS zones and certificates of customers for names
// that belong to the operator.
func (h *handlers) reservedName(ctx context.Context, name string) error {
	return h.reservedNameOf(ctx, tenantOfCtx(ctx), name)
}

func (h *handlers) reservedNameOf(ctx context.Context, tenantID, name string) error {
	if !h.opts.Cloud.Enabled || !h.guardedTenant(ctx, tenantID) {
		return nil
	}
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return err
	}
	if d := set.AppDomain; d != "" && (name == d || strings.HasSuffix(name, "."+d) || strings.HasSuffix(d, "."+name)) {
		return errDomainReserved
	}
	return nil
}

// routableEnvironments are the environments whose routes the caller may see
// with perm: hosts that can have a gateway and places in CON10ER Cloud.
func (h *handlers) routableEnvironments(ctx context.Context, p *principal, perm string) ([]store.Environment, error) {
	envs, err := h.proxyEnvironments(ctx, p, perm)
	if err != nil || !h.opts.Cloud.Enabled {
		return envs, err
	}
	all, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range all {
		if isSlot(e) && p.Grants.HasEnv(perm, e.ID) {
			envs = append(envs, e)
		}
	}
	return envs, nil
}

