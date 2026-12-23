/**
 * Labels and grouping for roles and permissions. The server's catalog
 * (GET /permissions) is the source of truth; these only translate known names.
 */
import type { PermissionInfo } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';

const permissionLabels: Record<string, () => string> = {
	'environment:read': m.perm_environment_read,
	'environment:manage': m.perm_environment_manage,
	'container:read': m.perm_container_read,
	'container:logs': m.perm_container_logs,
	'container:start': m.perm_container_start,
	'container:stop': m.perm_container_stop,
	'container:restart': m.perm_container_restart,
	'container:kill': m.perm_container_kill,
	'container:pause': m.perm_container_pause,
	'container:remove': m.perm_container_remove,
	'container:exec': m.perm_container_exec,
	'stack:read': m.perm_stack_read,
	'stack:write': m.perm_stack_write,
	'stack:deploy': m.perm_stack_deploy,
	'stack:secrets.read': m.perm_stack_secrets_read,
	'image:read': m.perm_image_read,
	'image:manage': m.perm_image_manage,
	'network:read': m.perm_network_read,
	'network:manage': m.perm_network_manage,
	'volume:read': m.perm_volume_read,
	'volume:manage': m.perm_volume_manage,
	'file:read': m.perm_file_read,
	'file:write': m.perm_file_write,
	'audit:read': m.perm_audit_read,
	'audit:reveal': m.perm_audit_reveal,
	'user:manage': m.perm_user_manage,
	'role:manage': m.perm_role_manage,
	'token:manage': m.perm_token_manage,
	'settings:manage': m.perm_settings_manage,
	'host:shell': m.perm_host_shell,
	'backup:read': m.backup_perm_read,
	'backup:run': m.backup_perm_run,
	'backup:manage': m.backup_perm_manage,
	'backup:restore': m.backup_perm_restore,
	'backup:full-export': m.fb_perm_export,
	'backup:full-import': m.fb_perm_import,
	'proxy:read': m.gc_perm_read,
	'proxy:manage': m.gc_perm_manage,
	'git:read': m.tok06_perm_git_read,
	'git:manage': m.tok06_perm_git_manage,
	'vault:read': m.tok06_perm_vault_read,
	'vault:manage': m.tok06_perm_vault_manage,
	'job:read': m.tok06_perm_job_read,
	'job:manage': m.tok06_perm_job_manage,
	'scan:read': m.tok06_perm_scan_read,
	'scan:run': m.tok06_perm_scan_run,
	'scan:policy': m.tok06_perm_scan_policy,
	'scan:override': m.tok06_perm_scan_override,
	'scan:book': m.sm_perm_scan_book,
	'registry:manage': m.tok06_perm_registry_manage,
	'swarm:read': m.tok06_perm_swarm_read,
	'swarm:manage': m.tok06_perm_swarm_manage,
	'dns:read': m.tok06_perm_dns_read,
	'dns:manage': m.tok06_perm_dns_manage,
	'notification:read': m.tok06_perm_notification_read,
	'notification:manage': m.tok06_perm_notification_manage,
	'monitoring:read': m.tok06_perm_monitoring_read,
	'monitoring:manage': m.tok06_perm_monitoring_manage,
	'approval:decide': m.tok06_perm_approval_decide,
	'approval:manage': m.tok06_perm_approval_manage,
	'assistant:use': m.tok06_perm_assistant_use,
	'assistant:manage': m.tok06_perm_assistant_manage,
	'system:update': m.tok06_perm_system_update,
	'tenant:manage': m.tok06_perm_tenant_manage,
	'support:viewas': m.tok06_perm_support_viewas,
	'cloud:manage': m.tok06_perm_cloud_manage
};

const groupLabels: Record<string, () => string> = {
	environment: m.perm_group_environment,
	container: m.perm_group_container,
	stack: m.perm_group_stack,
	image: m.perm_group_image,
	network: m.perm_group_network,
	volume: m.perm_group_volume,
	file: m.perm_group_file,
	audit: m.perm_group_audit,
	user: m.perm_group_admin,
	role: m.perm_group_admin,
	token: m.perm_group_admin,
	settings: m.perm_group_admin,
	host: m.perm_group_host,
	backup: m.backup_perm_group,
	proxy: m.gc_perm_group,
	git: m.tok06_group_git,
	vault: m.tok06_group_vault,
	job: m.tok06_group_job,
	scan: m.tok06_group_scan,
	registry: m.perm_group_image,
	swarm: m.tok06_group_swarm,
	dns: m.tok06_group_dns,
	notification: m.tok06_group_notification,
	monitoring: m.tok06_group_monitoring,
	approval: m.tok06_group_approval,
	assistant: m.tok06_group_assistant,
	system: m.perm_group_admin,
	tenant: m.perm_group_admin,
	support: m.perm_group_admin
};

/** Readable description of a permission; falls back to the server's text. */
export function permissionLabel(name: string, fallback?: string): string {
	return permissionLabels[name]?.() ?? fallback ?? name;
}

export function scopeLabel(scope: PermissionInfo['scope']): string {
	switch (scope) {
		case 'global':
			return m.perm_scope_global();
		case 'environment':
			return m.perm_scope_environment();
		case 'environmentOnly':
			return m.perm_scope_environment_only();
		case 'platform':
			return m.ten_perm_scope_platform();
	}
}

export interface PermissionGroup {
	label: string;
	items: PermissionInfo[];
}

/** Groups the catalog by area, keeping the server's order. */
export function groupPermissions(catalog: PermissionInfo[]): PermissionGroup[] {
	const groups = new Map<string, PermissionGroup>();
	for (const p of catalog) {
		const resource = p.name.split(':')[0] ?? p.name;
		const label = groupLabels[resource]?.() ?? resource;
		let g = groups.get(label);
		if (!g) {
			g = { label, items: [] };
			groups.set(label, g);
		}
		g.items.push(p);
	}
	return [...groups.values()];
}

const builtinRoleHints: Record<string, () => string> = {
	administrator: m.role_administrator_hint,
	operator: m.role_operator_hint,
	deployer: m.role_deployer_hint,
	viewer: m.role_viewer_hint,
	auditor: m.role_auditor_hint,
	assistant: m.role_assistant_hint
};

/** Description of a role: translated for built-in roles, as entered for custom roles. */
export function roleDescription(role: { name: string; builtin?: boolean; description?: string }) {
	const hint = builtinRoleHints[role.name];
	if (role.builtin !== false && hint) return hint();
	return role.description ?? '';
}
