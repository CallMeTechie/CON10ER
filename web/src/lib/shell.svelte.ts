/**
 * Shared state of the app shell: the host chosen in the sidebar's environment switcher and
 * the counters next to the navigation entries.
 */
import { api, call, type Environment } from '#lib/api/client.ts';
import type { AssistantStatus } from '#lib/approvals.svelte.ts';
import { session } from '#lib/session.svelte.ts';

const STORAGE_KEY = 'con10er.environment';

/** Host chosen in the sidebar; an empty id means "all hosts". */
class EnvironmentSelection {
	id = $state('');
	/** Bumped by the sidebar switcher only, so that host-bound pages start over. */
	version = $state(0);

	constructor() {
		if (typeof localStorage !== 'undefined') {
			this.id = localStorage.getItem(STORAGE_KEY) ?? '';
		}
	}

	set(id: string) {
		this.id = id;
		try {
			if (id) localStorage.setItem(STORAGE_KEY, id);
			else localStorage.removeItem(STORAGE_KEY);
		} catch {
			// Private browsing: the choice lasts for this page only.
		}
	}
}

export const environmentSelection = new EnvironmentSelection();

/**
 * Pages whose content belongs to one host and that read `?env=`. When the sidebar switcher
 * changes, the parameter of these pages follows it.
 */
export const ENV_PAGES = [
	'/containers',
	'/stacks',
	'/images',
	'/networks',
	'/volumes',
	'/scans',
	'/jobs',
	'/schedules'
];

/** Whether `pathname` is one of the list pages that take `?env=`. */
export function isEnvPage(pathname: string): boolean {
	return ENV_PAGES.includes(pathname);
}

export interface ShellCounts {
	containers?: number;
	stacks?: number;
	hosts?: number;
	critical?: number;
}

/** Hosts plus counters for the sidebar; refreshed by the sidebar while it is shown. */
class ShellData {
	environments = $state<Environment[] | undefined>();
	/** Stacks per host id (managed and discovered). */
	stacksByEnv = $state<Record<string, number>>({});
	/** Critical findings of the newest scan per image, per host id. */
	criticalByEnv = $state<Record<string, number>>({});

	/** Hosts the current selection covers. */
	scope(): Environment[] {
		const envs = this.environments ?? [];
		const id = environmentSelection.id;
		const one = id ? envs.filter((e) => e.id === id) : [];
		return one.length ? one : envs;
	}

	get counts(): ShellCounts {
		if (!this.environments) return {};
		const scope = this.scope();
		const sum = (f: (e: Environment) => number | undefined) =>
			scope.reduce((n, e) => n + (f(e) ?? 0), 0);
		return {
			hosts: this.environments.length,
			containers: sum((e) => e.containers?.total),
			stacks: sum((e) => this.stacksByEnv[e.id]),
			critical: sum((e) => this.criticalByEnv[e.id])
		};
	}

	async refresh(): Promise<void> {
		if (!session.me) return;
		let envs: Environment[];
		try {
			envs = await call(api.GET('/environments'));
		} catch {
			// The counters are optional; errors show on the pages themselves.
			return;
		}
		this.environments = envs;
		const online = envs.filter((e) => e.status === 'online');
		const stacks: Record<string, number> = {};
		const critical: Record<string, number> = {};
		await Promise.all([
			...online
				.filter((e) => session.canEnv('stack:read', e.id))
				.map(async (e) => {
					try {
						const list = await call(
							api.GET('/environments/{envId}/stacks', { params: { path: { envId: e.id } } })
						);
						stacks[e.id] = list.length;
					} catch {
						// Leave the host out of the counter.
					}
				}),
			...envs
				.filter((e) => session.canEnv('scan:read', e.id))
				.map(async (e) => {
					try {
						const list = await call(
							api.GET('/environments/{envId}/scans/latest', {
								params: { path: { envId: e.id } }
							})
						);
						critical[e.id] = list.reduce((n, s) => n + s.summary.bySeverity.critical, 0);
					} catch {
						// Leave the host out of the counter.
					}
				})
		]);
		this.stacksByEnv = stacks;
		this.criticalByEnv = critical;
	}
}

export const shellData = new ShellData();

/** State of the AI assistant for the sidebar card; only loaded with `assistant:use`. */
class AssistantState {
	status = $state<AssistantStatus | undefined>();

	async refresh(): Promise<void> {
		if (!session.can('assistant:use')) {
			this.status = undefined;
			return;
		}
		try {
			this.status = await call(api.GET('/assistant/status'));
		} catch {
			// The card then shows no state; the assistant page reports the error.
		}
	}
}

export const assistantState = new AssistantState();
