/**
 * CON10ER Cloud (0.11.0): tenants with a subscription from the shop. The server decides
 * everything (limits, features, state); the interface shows the plan of the active tenant, the
 * first steps, what a reached limit means and, for the operator, the page Cloud-Kunden.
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

/** Whether another host or person does not fit the plan. */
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

/** The dialog "Alle … deines Plans sind belegt" (mounted once in the app layout). */
class PlanLimitStore {
	open = $state(false);
	resource = $state<LimitResource>('stacks');

	show(resource: LimitResource) {
		this.resource = resource;
		void workspace
			.refresh()
			.catch(() => undefined)
			.then(() => (this.open = !!workspace.value));
	}

	/** Shows the dialog when `err` is a reached plan limit; false for everything else. */
	handle(err: unknown): boolean {
		if (!(err instanceof ApiFailure) || err.code !== 'plan_limit' || !meCloud()) return false;
		this.show(err.detail?.resource === 'users' ? 'users' : 'stacks');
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

/** Whether the person hid the first steps of this tenant (kept in this browser). */
const stepsKey = () => `con10er.cloud.steps.${session.me?.tenant?.activeId ?? ''}`;
export function stepsHidden(): boolean {
	try {
		return localStorage.getItem(stepsKey()) === 'hidden';
	} catch {
		return false;
	}
}
export function setStepsHidden(hidden: boolean): void {
	try {
		if (hidden) localStorage.setItem(stepsKey(), 'hidden');
		else localStorage.removeItem(stepsKey());
	} catch {
		// Without storage the list shows again next time.
	}
}
