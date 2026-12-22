/**
 * Shared state of the app shell: the host chosen in the sidebar's environment switcher and
 * the counters next to the navigation entries.
 */
import { api, call, type Environment } from '#lib/api/client.ts';
import type { AssistantStatus } from '#lib/approvals.svelte.ts';
import { meCloud, workspace } from '#lib/cloud.svelte.ts';
import { CLOUD_ID, isCloud, offers, ownHosts, shownEnvironments } from '#lib/cloudenv.ts';
import { envMatchesFilter, type HostFilterValue } from '#lib/hostlabels.ts';
import { session } from '#lib/session.svelte.ts';

const STORAGE_KEY = 'con10er.environment';
const FILTER_KEY = 'con10er.hostFilter';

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
 * Label filter of the hosts page. With `sidebar` the environment switcher in the sidebar
 * lists only the matching hosts. Kept in localStorage (without the free text).
 */
class HostFilter implements HostFilterValue {
	labels = $state<string[]>([]);
	location = $state('');
	runtime = $state('');
	text = $state('');
	sidebar = $state(false);

	constructor() {
		if (typeof localStorage === 'undefined') return;
		try {
			const raw = JSON.parse(localStorage.getItem(FILTER_KEY) ?? '{}') as Partial<HostFilter>;
			this.labels = Array.isArray(raw.labels)
				? raw.labels.filter((l) => typeof l === 'string')
				: [];
			this.location = typeof raw.location === 'string' ? raw.location : '';
			this.runtime = typeof raw.runtime === 'string' ? raw.runtime : '';
			this.sidebar = raw.sidebar === true;
		} catch {
			// Unreadable: start without a filter.
		}
	}

	/** Whether any criterion is set. */
	get active(): boolean {
		return !!(this.labels.length || this.location || this.runtime || this.text.trim());
	}

	/** Whether the sidebar switcher is filtered (the free text does not apply there). */
	get sidebarActive(): boolean {
		return this.sidebar && !!(this.labels.length || this.location || this.runtime);
	}

	matches(env: Environment): boolean {
		return envMatchesFilter(env, this);
	}

	/** The part of the filter that the sidebar uses. */
	matchesSidebar(env: Environment): boolean {
		return envMatchesFilter(env, { ...this.value(), text: '' });
	}

	value(): HostFilterValue {
		return { labels: this.labels, location: this.location, runtime: this.runtime, text: this.text };
	}

	reset() {
		this.labels = [];
		this.location = '';
		this.runtime = '';
		this.text = '';
		this.save();
	}

	save() {
		try {
			localStorage.setItem(
				FILTER_KEY,
				JSON.stringify({
					labels: this.labels,
					location: this.location,
					runtime: this.runtime,
					sidebar: this.sidebar
				})
			);
		} catch {
			// Private browsing: the filter lasts for this page only.
		}
	}
}

export const hostFilter = new HostFilter();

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
	'/schedules',
	'/swarm/services',
	'/swarm/stacks',
	'/swarm/nodes',
	'/swarm/networks',
	'/swarm/configs',
	'/kubernetes/workloads',
	'/kubernetes/pods',
	'/kubernetes/services',
	'/kubernetes/config',
	'/kubernetes/nodes'
];

/** Whether `pathname` is one of the list pages that take `?env=`. */
export function isEnvPage(pathname: string): boolean {
	return ENV_PAGES.includes(pathname);
}

/** Counters of the Swarm set for the chosen environment. */
export interface SwarmCounts {
	services?: number;
	stacks?: number;
	nodes?: number;
}

export interface ShellCounts {
	containers?: number;
	/** Managed stacks (as on the dashboard and the stack list). */
	stacks?: number;
	/** Compose projects on the hosts that CON10ER does not manage (e.g. CON10ER itself). */
	unmanagedStacks?: number;
	hosts?: number;
	critical?: number;
	/** Hostnames of the proxy routes (M25). */
	domains?: number;
}

/** Hosts plus counters for the sidebar; refreshed by the sidebar while it is shown. */
class ShellData {
	environments = $state<Environment[] | undefined>();
	/** Managed stacks per host id. */
	stacksByEnv = $state<Record<string, number>>({});
	/** Unmanaged Compose projects per host id. */
	unmanagedByEnv = $state<Record<string, number>>({});
	/** Critical findings of the newest scan per image, per host id. */
	criticalByEnv = $state<Record<string, number>>({});
	/** Services and stacks per Swarm environment id. */
	swarmByEnv = $state<Record<string, { services: number; stacks: number }>>({});
	/** Hostnames of proxy routes per host id. */
	domainsByEnv = $state<Record<string, number>>({});
	/** Alert rules that fire now (M32; red dot on "Monitoring"). */
	firingAlerts = $state<number | undefined>();
	/** Vault entries that expire soon or expired (dot at Tresor). */
	vaultAttention = $state<number | undefined>();

	/** The environments as people choose them: CON10ER Cloud is one entry. */
	get shown(): Environment[] {
		return shownEnvironments(this.environments ?? []);
	}

	/**
	 * Whether there is nothing to choose between: a customer of CON10ER Cloud without own
	 * hosts sees neither the switcher nor the hosts.
	 */
	get cloudOnly(): boolean {
		return !!meCloud() && !ownHosts(this.environments).length;
	}

	/** Whether "Hosts" belongs into the navigation. */
	get showHosts(): boolean {
		return !this.cloudOnly || (workspace.value?.features.ownHosts ?? false);
	}

	/** Hosts the current selection covers. */
	scope(): Environment[] {
		const envs = this.environments ?? [];
		const id = environmentSelection.id;
		const one = id ? envs.filter((e) => (id === CLOUD_ID ? isCloud(e) : e.id === id)) : [];
		return one.length ? one : envs;
	}

	get counts(): ShellCounts {
		if (!this.environments) return {};
		const scope = this.scope();
		const sum = (f: (e: Environment) => number | undefined) =>
			scope.reduce((n, e) => n + (f(e) ?? 0), 0);
		return {
			hosts: ownHosts(this.environments).length,
			containers: sum((e) => e.containers?.total),
			stacks: sum((e) => this.stacksByEnv[e.id]),
			unmanagedStacks: sum((e) => this.unmanagedByEnv[e.id]),
			critical: sum((e) => this.criticalByEnv[e.id]),
			domains: sum((e) => this.domainsByEnv[e.id])
		};
	}

	/** Counters of the chosen Swarm environment (empty for other choices). */
	get swarmCounts(): SwarmCounts {
		const env = this.environments?.find((e) => e.id === environmentSelection.id);
		if (!env || env.runtime !== 'swarm') return {};
		return { ...this.swarmByEnv[env.id], nodes: env.swarm?.nodes };
	}

	async refresh(): Promise<void> {
		if (!session.me) return;
		if (meCloud()) void workspace.refresh().catch(() => undefined);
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
		const unmanaged: Record<string, number> = {};
		const critical: Record<string, number> = {};
		const swarm: Record<string, { services: number; stacks: number }> = {};
		const domains: Record<string, number> = {};
		const proxyRead =
			session.can('proxy:read') ||
			Object.values(session.me.environmentPermissions ?? {}).some((p) => p.includes('proxy:read'));
		await Promise.all([
			(async () => {
				if (!session.can('vault:read')) return;
				try {
					this.vaultAttention = (await call(api.GET('/vault'))).expiringCount;
				} catch {
					// The dot is optional.
				}
			})(),
			(async () => {
				if (!session.can('monitoring:read')) return;
				try {
					this.firingAlerts = (await call(api.GET('/monitoring/overview'))).firingAlerts;
				} catch {
					// The dot is optional.
				}
			})(),
			(async () => {
				if (!proxyRead) return;
				try {
					const routes = await call(api.GET('/proxy/routes'));
					const seen = new Set<string>();
					for (const r of routes) {
						const key = r.environmentId + ' ' + r.hostname;
						if (seen.has(key)) continue;
						seen.add(key);
						domains[r.environmentId] = (domains[r.environmentId] ?? 0) + 1;
					}
				} catch {
					// The counter is optional.
				}
			})(),
			...online
				.filter((e) => e.runtime === 'swarm' && session.canEnv('swarm:read', e.id))
				.map(async (e) => {
					try {
						const path = { params: { path: { envId: e.id } } };
						const [services, stacks] = await Promise.all([
							call(api.GET('/environments/{envId}/swarm/services', path)),
							call(api.GET('/environments/{envId}/swarm/stacks', path))
						]);
						swarm[e.id] = { services: services.length, stacks: stacks.length };
					} catch {
						// Leave the swarm out of the counters.
					}
				}),
			...online
				.filter((e) => e.runtime !== 'swarm' && session.canEnv('stack:read', e.id))
				.map(async (e) => {
					try {
						const list = await call(
							api.GET('/environments/{envId}/stacks', { params: { path: { envId: e.id } } })
						);
						const managed = list.filter((s) => s.managed).length;
						stacks[e.id] = managed;
						unmanaged[e.id] = list.length - managed;
					} catch {
						// Leave the host out of the counter.
					}
				}),
			...envs
				.filter((e) => offers(e, 'scans') && session.canEnv('scan:read', e.id))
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
		this.unmanagedByEnv = unmanaged;
		this.criticalByEnv = critical;
		this.swarmByEnv = swarm;
		this.domainsByEnv = domains;
	}
}

export const shellData = new ShellData();

/** State of the AI assistant for the sidebar card; only loaded with `assistant:use`. */
class AssistantState {
	status = $state<AssistantStatus | undefined>();

	async refresh(): Promise<void> {
		// The assistant is off in a borrowed view (0.6.0), except for the vendor's own
		// assistant in remote support (0.8.0).
		if (!session.canAssistant) {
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
