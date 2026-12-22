package server

import (
	"context"
	"database/sql"
	"slices"

	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// Komplettsicherung and CON10ER Cloud: the target "cloud" gets its place
// when the import starts; what a shared host cannot have stays out, and
// neither the plan nor the names of others can be passed by with a file.

// fbCloudEnv is where the stacks of a file go in CON10ER Cloud by default:
// a place of the tenant with room, else "cloud" (one is made on import).
func (h *handlers) fbCloudEnv(ctx context.Context, tenantID string) string {
	slots, err := h.cloudSlotsOf(ctx, tenantID)
	if err != nil {
		return cloudTarget
	}
	hosts, err := h.opts.Store.ListCloudHosts(store.Unscoped(ctx))
	if err != nil {
		return cloudTarget
	}
	for _, s := range slots {
		if slices.ContainsFunc(hosts, func(c store.CloudHost) bool {
			return c.EnvID == s.HostEnvID && !c.Drain && c.Stacks < c.MaxStacks && h.cloudHostOnline(c.EnvID)
		}) {
			return s.EnvID
		}
	}
	return cloudTarget
}

// fbNewStacks counts the stacks a plan adds to a tenant, all and those that
// still need a place in CON10ER Cloud.
func fbNewStacks(plan *fbPlan, s fbPlanSettings, tenant string) (all, unplaced int) {
	for _, it := range plan.Items {
		if it.Table != "stacks" || it.targetTenant != tenant {
			continue
		}
		switch it.Action {
		case fbActDelete:
			all--
		case fbActNew, fbActCopy:
			all++
			if s.Environments[it.file.Str("environment_id")] == cloudTarget {
				unplaced++
			}
		}
	}
	return all, unplaced
}

// fbPlaceStacks checks the plan of the customers and finds the place for
// their stacks. The settings then name it instead of "cloud".
func (h *handlers) fbPlaceStacks(ctx context.Context, imp *fbImport) error {
	if !h.opts.Cloud.Enabled || imp.server {
		return nil
	}
	placed := false
	for sec, tenant := range imp.settings.Tenants {
		if tenant == "" {
			continue
		}
		all, unplaced := fbNewStacks(imp.plan, imp.settings, tenant)
		if err := h.checkStackPlan(ctx, tenant, all); err != nil {
			return err
		}
		if unplaced > 0 {
			if err := h.checkStorage(ctx, tenant); err != nil {
				return err
			}
			e, err := h.placeStacks(ctx, tenant, unplaced)
			if err != nil {
				return err
			}
			for _, ref := range imp.content.Index.Environments {
				if imp.settings.Environments[ref.ID] == cloudTarget && fbSectionOfTenant(imp.content, ref.TenantID) == sec {
					imp.settings.Environments[ref.ID], placed = e.ID, true
				}
			}
		}
	}
	if placed {
		if err := h.fbPreview(ctx, imp); err != nil {
			return err
		}
	}
	// What was deleted under the same name has to be gone first.
	for _, it := range imp.plan.Items {
		env := imp.settings.Environments[it.file.Str("environment_id")]
		if it.Table != "stacks" || (it.Action != fbActNew && it.Action != fbActCopy) || h.slotOf(env) == nil {
			continue
		}
		name := it.file.Str("name")
		if it.NewName != "" {
			name = it.NewName
		}
		done, err := h.takeName(ctx, env, name)
		if err != nil {
			return err
		}
		done()
	}
	return nil
}

// fbCloudRefuses keeps an item of a file out that its target cannot have.
// The reason is shown in the preview.
func (h *handlers) fbCloudRefuses(ctx context.Context, it *fbItem, env string) string {
	if !h.opts.Cloud.Enabled {
		return ""
	}
	if env == cloudTarget || h.slotOf(env) != nil {
		switch it.Table {
		case "backup_policies":
			return "cloud_not_supported"
		case "schedules":
			if !slotJobs[it.file.Str("job_type")] {
				return "cloud_not_supported"
			}
		case "proxy_routes":
			if it.file.Str("kind") != routes.KindHTTP || it.file.Str("target_kind") != routes.TargetService {
				return "cloud_not_supported"
			}
		}
	}
	if !h.guardedTenant(ctx, it.targetTenant) {
		return ""
	}
	var err error
	switch it.Table {
	case "proxy_routes":
		names := []string{it.file.Str("hostname")}
		if it.NewName != "" {
			names[0] = it.NewName
		}
		names = append(names, toRoute(store.ProxyRoute{Options: it.file.Str("options")}).Options.Aliases...)
		err = h.checkRouteOwner(ctx, it.targetTenant, it.target.Str("id"), names)
	case "dns_zones":
		err = h.checkRouteOwner(ctx, it.targetTenant, "", []string{it.file.Str("name")})
	case "edge_wildcards":
		err = h.checkRouteOwner(ctx, it.targetTenant, "", []string{"*." + it.file.Str("domain")})
	}
	if err != nil {
		return "taken"
	}
	return ""
}

// fbCheckStacks is the limit inside the transaction of an import.
func (h *handlers) fbCheckStacks(ctx context.Context, tx *sql.Tx, plan *fbPlan, settings fbPlanSettings) error {
	tenants, envs := map[string]bool{}, map[string]bool{}
	for _, it := range plan.Items {
		if it.Table == "stacks" && (it.Action == fbActNew || it.Action == fbActCopy) {
			tenants[it.targetTenant] = true
			if env := settings.Environments[it.file.Str("environment_id")]; env != "" {
				envs[env] = true
			}
		}
	}
	for t := range tenants {
		if all, _ := fbNewStacks(plan, settings, t); all > 0 {
			if err := h.opts.Store.CheckTenantStacks(ctx, tx, t, 0); err != nil {
				return h.stackRoomError(ctx, store.Environment{TenantID: t}, err)
			}
		}
	}
	for env := range envs {
		if h.slotOf(env) == nil {
			continue
		}
		if err := h.opts.Store.CheckStackRoom(ctx, tx, env, 0); err != nil {
			return h.stackRoomError(ctx, store.Environment{Kind: store.EnvironmentCloud}, err)
		}
	}
	return nil
}
