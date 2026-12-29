package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/callmetechie/con10er/internal/store"
)

// The assistant in CON10ER Cloud. A customer has stacks and addresses, no
// server: tools for the server of the operator do not exist there, those for
// own hosts come with the plan, and the instructions say how the cloud
// differs. The handlers behind the tools check all of it again.

// cloudServerTools tell something about the server of CON10ER.
var cloudServerTools = map[string]bool{"dns_server_status": true, "get_support_status": true}

// cloudHostTools work on hosts, Swarm and Kubernetes only.
var cloudHostTools = map[string]bool{
	"environment_create": true, "environment_update": true, "environment_delete": true, "test_environment_connection": true,
	"list_host_labels": true, "get_host_stats": true, "get_dashboard_load": true, "list_container_stats": true, "host_ports_check": true,
	"host_platforms": true, "prune_resources": true, "scan_host": true, "monitoring_query": true,

	"backup_run": true, "list_backup_policies": true, "get_backup_policy": true, "backup_policy_create": true, "backup_policy_update": true,
	"backup_policy_delete": true, "list_backup_targets": true, "get_backup_target": true, "backup_target_create": true, "backup_target_update": true,
	"backup_target_delete": true, "backup_target_init": true, "backup_target_test": true, "get_backup_target_stats": true, "backup_target_check": true,
	"backup_target_prune": true, "backup_target_usage": true, "scan_backup_host_key": true, "list_backup_snapshots": true,
	"refresh_backup_snapshots": true, "browse_backup_snapshot": true, "backup_restore": true, "get_database_restore_instructions": true,
	"list_backup_bind_mounts": true,

	"gatecontrol_status": true, "gatecontrol_connect": true, "gatecontrol_disconnect": true, "gatecontrol_test": true, "gatecontrol_sync": true,
	"gatecontrol_conflicts": true, "gateway_status": true, "gateway_get": true, "gateway_check": true, "gateway_suggest": true, "gateway_setup": true,
	"gateway_remove": true,

	"k8s_list_workloads": true, "k8s_get_workload": true, "k8s_list_pods": true, "k8s_get_pod_logs": true, "k8s_list_services": true,
	"k8s_list_nodes": true, "k8s_restart_workload": true, "k8s_scale_workload": true, "k8s_apply_manifest": true, "k8s_fix_suggestion": true,
	"scan_k8s": true,

	"swarm_list_nodes": true, "swarm_list_services": true, "swarm_get_service": true, "swarm_service_logs": true, "swarm_list_stacks": true,
	"swarm_get_stack": true, "swarm_service_scale": true, "swarm_service_update_image": true, "swarm_service_rollback": true,
	"swarm_service_restart": true, "swarm_service_remove": true, "swarm_node_availability": true, "swarm_stack_deploy": true,
	"swarm_stack_remove": true,
}

// cloudClient returns the cloud row for people of a customer, ok false for
// everybody else, also for the operator who looks into a customer's tenant.
func (h *handlers) cloudClient(ctx context.Context) (store.CloudTenant, bool) {
	if !h.opts.Cloud.Enabled {
		return store.CloudTenant{}, false
	}
	if p, ok := principalFrom(ctx); ok && p.Grants.PlatformAdmin() {
		return store.CloudTenant{}, false
	}
	return h.activeCloud(ctx)
}

// toolHidden returns which tools do not exist for the caller.
func (h *handlers) toolHidden(ctx context.Context) func(name string) bool {
	c, ok := h.cloudClient(ctx)
	if !ok {
		return func(string) bool { return false }
	}
	hosts := cloudFeatures(c.Plan).OwnHosts
	if !hosts {
		// A host from a larger plan stays connected.
		u, err := h.opts.Store.CloudUsageOf(store.Unscoped(ctx), c.TenantID)
		hosts = err == nil && u.Hosts > 0
	}
	return func(name string) bool { return cloudServerTools[name] || !hosts && cloudHostTools[name] }
}

// cloudInstructions tell the model how CON10ER Cloud differs, "" elsewhere.
func (h *handlers) cloudInstructions(ctx context.Context) string {
	c, ok := h.activeCloud(ctx)
	if !ok || !h.opts.Cloud.Enabled {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, `
CON10ER Cloud (geht den allgemeinen Regeln oben vor):
- Du hilfst einem Kunden der CON10ER Cloud im Plan %s. Der Plan enthält %d Stacks; es zählt nur ihre Zahl,
  nie ihre Größe. Bei "plan_limit" nenn die Grenze und den Weg zum größeren Plan (%s). Schlag nie von dir aus vor, dafür etwas zu
  löschen.
- Der Kunde hat hier keinen Server und keinen Host. Sprich nicht von Servern, Hosts, CPU, RAM oder Speicherplatz, frag nicht
  danach und biete keine an. Wo etwas läuft, entscheidet CON10ER; das Ziel heißt "cloud" (envId und environmentId).
`, cloudPlanName(c.Plan), c.LimitStacks, h.cloudUpgradeURL())
	if set, err := h.cloudSettings(ctx); err == nil && set.AppDomain != "" {
		fmt.Fprintf(&b, `- Jede App mit Weboberfläche bekommt von selbst eine Adresse mit HTTPS: <name>-%s.%s. Nennt der Mensch keine Adresse,
  nimm app_install ohne domain. DNS ist dafür nie nötig. Für eine eigene Domain des Kunden nimm app_publish oder domains_apply.
`, c.Slug, set.AppDomain)
	}
	b.WriteString(`- Compose-Dateien laufen hier ohne ports, build, privileged, Ordner des Hosts, Docker-Socket und network_mode: host. Nutze
  benannte Volumes und expose. Bei "cloud_compose" nennt die Meldung jede Stelle; behebe sie alle.
- CON10ER sichert die Stacks in der Cloud jeden Tag selbst. Zurücksetzen kann der Mensch auf der Seite des Stacks.
`)
	if cloudFeatures(c.Plan).OwnHosts {
		b.WriteString(`- Zusätzlich kann der Kunde eigene Hosts verbinden; Stacks darauf zählen mit. Nur für sie gelten die Regeln zu Hosts, Agent und
  Backup-Zielen. Ohne ausdrücklichen Wunsch ist das Ziel die CON10ER Cloud.
`)
	}
	return b.String()
}

// planRoom refuses another stack that the plan of a cloud customer has no
// room for, before a person is asked to approve it.
func planRoom(ctx context.Context, h *handlers, _ map[string]any) error {
	return h.checkStackPlan(ctx, tenantOfCtx(ctx), 1)
}
