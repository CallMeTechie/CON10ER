/**
 * CON10ER Cloud (0.11.0): tenants with a subscription from the shop. The server decides
 * everything (limits, features, state); the interface shows the plan of the active tenant, what
 * a reached limit means and, for the operator, the pages Cloud-Kunden and Cloud-Hosts. Only the
 * number of stacks counts; customers never hear of the operator's hosts.
 */
import { api, ApiFailure, call } from '#lib/api/client.ts';
import type { components } from '#lib/api/schema.d.ts';
import type { Tone } from '#lib/containers.ts';
import { m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';

type S = components['schemas'];
export type CloudWorkspace = S['CloudWorkspace'];
export type CloudTenant = S['CloudTenant'];
export type CloudPlan = S['CloudPlan'];
export type CloudPlanInfo = S['CloudPlanInfo'];
export type CloudState = S['CloudTenantState'];
export type CloudShopLink = S['CloudShopLink'];
export type CloudStackNotice = S['CloudStackNotice'];
export type CloudStackBackup = S['CloudStackBackup'];
export type CloudHostOverview = S['CloudHostOverview'];
export type CloudHostCheck = S['CloudHostCheck'];
export type CloudOperatorNotice = S['CloudOperatorNotice'];
export type CloudHost = S['CloudHost'];
export type CloudSettings = S['CloudSettings'];
export type LimitResource = 'stacks' | 'users';

export const CLOUD_PLANS: CloudPlan[] = ['start', 'team', 'business'];

/** Plan and state when the active tenant is a cloud tenant. */
export function meCloud() {
	return session.me?.tenant?.cloud;
}

/**
 * Whether the person may set up the company sign-in (SSO) of the active cloud tenant: who does
 * that decides about people and their roles.
 */
export function companyLoginAdmin(): boolean {
	return !!meCloud() && session.can('user:manage') && session.can('role:manage');
}

/** Whether CON10ER Cloud is on and the person administers the server. */
export function cloudOperator(): boolean {
	return session.me?.tenant?.cloudEnabled ?? false;
}

const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** "Start" */
export function planShort(plan: string): string {
	return capital(plan);
}

/** "Cloud Start" */
export function planName(plan: string): string {
	return m.cloud_plan_name({ plan: capital(plan) });
}

export function stateLabel(state: CloudState): string {
	switch (state) {
		case 'trial':
			return m.cloud_state_trial();
		case 'active':
			return m.cloud_state_active();
		case 'past_due':
			return m.cloud_state_past_due();
		case 'suspended':
			return m.cloud_state_suspended();
		case 'read_only':
			return m.cloud_state_read_only();
		case 'deleted':
			return m.cloud_state_deleted();
	}
}

export const STATE_TONE: Record<CloudState, Tone> = {
	trial: 'info',
	active: 'ok',
	past_due: 'warn',
	suspended: 'error',
	read_only: 'neutral',
	deleted: 'neutral'
};

/** "0 von 3", "17 · unbegrenzt" */
export function usageText(used: number, limit: number): string {
	return limit < 0 ? m.cloud_used_unlimited({ used }) : m.cloud_used_of({ used, limit });
}

/** Whether another stack or person does not fit the plan. */
export function limitReached(ws: CloudWorkspace | undefined, resource: LimitResource): boolean {
	return !!ws && ws.limits[resource] >= 0 && ws.usage[resource] >= ws.limits[resource];
}

/** The smallest larger plan that has room for one more. */
export function nextPlan(ws: CloudWorkspace, resource: LimitResource): CloudPlanInfo | undefined {
	const at = ws.plans.findIndex((p) => p.plan === ws.plan);
	return ws.plans
		.slice(at + 1)
		.find((p) => p.limits[resource] < 0 || p.limits[resource] > ws.usage[resource]);
}

/**
 * After the subscription ended (read_only) or while the workspace is locked (suspended) the
 * stacks in the cloud are held and nothing can be started or changed.
 */
export function cloudHeld(): 'read_only' | 'suspended' | undefined {
	const state = meCloud()?.state;
	return state === 'read_only' || state === 'suspended' ? state : undefined;
}

/** Whether the person may start stacks in the workspace (the server asks for all of it). */
export function mayStart(): boolean {
	return (
		['trial', 'active', 'past_due'].includes(meCloud()?.state ?? '') &&
		session.can('stack:write') &&
		session.can('stack:deploy')
	);
}

/** "3 Stacks · 3 Benutzer · eigene Hosts" */
export function planLine(p: Pick<CloudPlanInfo, 'limits' | 'features'>): string {
	const n = (v: number) => (v < 0 ? m.cloud_unlimited() : String(v));
	const parts: string[] = [
		m.cloud_lim_plan_line({ stacks: n(p.limits.stacks), users: n(p.limits.users) })
	];
	if (p.features.ownHosts) parts.push(m.cloud_lim_own_hosts());
	return parts.join(' · ');
}

/** What a stack at its upper limit means for the customer, without figures. */
export function noticeText(n: CloudStackNotice): string {
	switch (n.kind) {
		case 'memory':
			return m.cloud_notice_memory({ name: n.stackName });
		case 'cpu':
			return m.cloud_notice_cpu({ name: n.stackName });
		case 'disk':
			return m.cloud_notice_disk({ name: n.stackName });
		case 'containers':
			return m.cloud_notice_containers({ name: n.stackName });
	}
}

/** Plan, limits and usage of the active cloud tenant, shared by the pages that show them. */
class WorkspaceStore {
	value = $state<CloudWorkspace | undefined>();
	#tenant = '';

	/** Loads the workspace; does nothing outside a cloud tenant. */
	async refresh(): Promise<void> {
		const id = meCloud() ? (session.me?.tenant?.activeId ?? '') : '';
		if (id !== this.#tenant) this.value = undefined;
		this.#tenant = id;
		if (!id) return;
		const ws = await call(api.GET('/cloud/workspace'));
		if (this.#tenant === id) this.value = ws;
	}
}
export const workspace = new WorkspaceStore();

/** The dialog "Du nutzt schon alle … Stacks" (mounted once in the app layout). */
class PlanLimitStore {
	open = $state(false);
	resource = $state<LimitResource>('stacks');
	/** What the person wanted to start, e.g. "Paperless". */
	what = $state('');

	show(resource: LimitResource, what = '') {
		this.resource = resource;
		this.what = what;
		void workspace
			.refresh()
			.catch(() => undefined)
			.then(() => (this.open = !!workspace.value));
	}

	/** Shows the dialog when `err` is a reached plan limit; false for everything else. */
	handle(err: unknown, what = ''): boolean {
		if (!(err instanceof ApiFailure) || err.code !== 'plan_limit' || !meCloud()) return false;
		this.show(err.detail?.resource === 'users' ? 'users' : 'stacks', what);
		return true;
	}
}
export const planLimit = new PlanLimitStore();

/** Number of cloud customers next to the entry in the settings. */
class CustomersStore {
	count = $state<number | undefined>();
	#loading = false;

	set(list: CloudTenant[]) {
		this.count = list.filter((t) => t.state !== 'deleted').length;
	}

	ensure() {
		if (this.count != null || this.#loading || !cloudOperator()) return;
		this.#loading = true;
		call(api.GET('/cloud/tenants'))
			.then((l) => this.set(l))
			.catch(() => undefined)
			.finally(() => (this.#loading = false));
	}
}
export const customers = new CustomersStore();

/** Number of cloud hosts next to the entry in the settings; set by the page, too. */
class CloudHostsStore {
	count = $state<number | undefined>();
	#loading = false;

	ensure() {
		if (this.count != null || this.#loading || !cloudOperator()) return;
		this.#loading = true;
		call(api.GET('/cloud/hosts'))
			.then((l) => (this.count = l.hosts.length))
			.catch(() => undefined)
			.finally(() => (this.#loading = false));
	}
}
export const cloudHosts = new CloudHostsStore();
