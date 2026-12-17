// How an audit entry reads when it was not a success (0.4.0): refused or
// failed attempts must not use the verb of done work ("hat … angelegt").
// Pure functions without imports, so scripts/test-audit-phrases.ts can test them.

/** Outcome of an audit event as stored by the server. */
export type AttemptKind = 'ok' | 'denied' | 'failed';

export function outcomeKind(outcome: string | undefined | null): AttemptKind {
	switch (outcome) {
		case 'denied':
			return 'denied';
		case 'failure':
		case 'failed':
		case 'error':
			return 'failed';
		default:
			return 'ok';
	}
}

/** Known reasons of refused attempts (audit details `reason`), as message ids. */
export type ReasonId =
	'limit' | 'license' | 'quota' | 'daily_limit' | 'internal_target' | 'ingress';

export function reasonId(reason: unknown): ReasonId | undefined {
	switch (reason) {
		case 'tenant_limit':
		case 'license_limit':
			return 'limit';
		case 'license':
		case 'license_required':
			return 'license';
		case 'quota':
		case 'daily_limit':
		case 'internal_target':
		case 'ingress':
			return reason;
		default:
			return undefined;
	}
}

/** Verb of an action in the audit box of the tenant page (`ten_audit_<id>`, `rel040_inf_<id>`). */
export const TENANT_VERBS = [
	'deployed',
	'assigned',
	'unassigned',
	'created',
	'updated',
	'user_created',
	'deleted',
	'approved',
	'rejected',
	'executed',
	'requested',
	'did'
] as const;
export type TenantVerb = (typeof TENANT_VERBS)[number];

export function tenantVerb(action: string): TenantVerb {
	switch (action) {
		case 'stack.deploy':
			return 'deployed';
		case 'tenant.host.assign':
			return 'assigned';
		case 'tenant.host.unassign':
			return 'unassigned';
		case 'tenant.create':
			return 'created';
		case 'tenant.update':
			return 'updated';
		case 'user.create':
			return 'user_created';
	}
	if (action.endsWith('.create')) return 'created';
	if (action.endsWith('.update')) return 'updated';
	if (action.endsWith('.delete')) return 'deleted';
	if (action.endsWith('.approve') || action.endsWith('.approved')) return 'approved';
	if (action.endsWith('.reject')) return 'rejected';
	if (action.endsWith('.execute')) return 'executed';
	if (action.endsWith('.request')) return 'requested';
	return 'did';
}

/**
 * Message key of the dashboard phrase of an action (`dash_act_…`/`k8s_act_…`);
 * the phrase of a refused or failed attempt is `rel040_try_` + this key.
 */
export function activityKey(action: string): string | undefined {
	const [kind, ...rest] = action.split('.');
	const sub = rest.join('.');
	if (kind === 'stack' || kind === 'container') {
		const k: Record<string, string> = {
			deploy: 'dash_act_stack_deploy',
			rollback: 'dash_act_stack_rollback',
			down: 'dash_act_stack_down',
			pull: 'dash_act_stack_pull',
			create: 'dash_act_stack_create',
			delete: 'dash_act_stack_delete',
			'draft.save': 'dash_act_stack_draft',
			start: 'dash_act_start',
			stop: 'dash_act_stop',
			restart: 'dash_act_restart',
			kill: 'dash_act_kill',
			pause: 'dash_act_pause',
			unpause: 'dash_act_unpause',
			remove: 'dash_act_remove'
		};
		return k[sub];
	}
	const k: Record<string, string> = {
		'auth.login': 'dash_act_login',
		'auth.logout': 'dash_act_logout',
		'auth.setup': 'dash_act_setup',
		'system.start': 'dash_act_system_start',
		'git.sync': 'dash_act_git_sync',
		'git.deploy': 'dash_act_git_deploy',
		'image.pull': 'dash_act_image_pull',
		'image.remove': 'dash_act_image_remove',
		'job.create': 'dash_act_job_create',
		'job.finish': 'dash_act_job_finish',
		'schedule.fire': 'dash_act_schedule_fire',
		'approval.request': 'dash_act_approval_request',
		'approval.approved': 'dash_act_approval_approved',
		'approval.approve': 'dash_act_approval_approved',
		'approval.reject': 'dash_act_approval_reject',
		'approval.execute': 'dash_act_approval_execute',
		'environment.create': 'dash_act_env_create',
		'kubernetes.pod.exec': 'k8s_act_exec',
		'kubernetes.workload.restart': 'k8s_act_restart',
		'kubernetes.workload.scale': 'k8s_act_scale',
		'kubernetes.manifest.apply': 'k8s_act_apply',
		'environment.delete': 'dash_act_env_delete',
		'backup.restore': 'dash_act_backup_restore',
		'user.create': 'dash_act_user_create'
	};
	return Object.hasOwn(k, action) ? k[action] : undefined;
}
