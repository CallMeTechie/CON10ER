/**
 * CON10ER Cloud as an environment. On the server a customer has one place per host of the
 * operator, each a hidden environment of kind `cloud`. Nobody should see how many there are,
 * so the interface shows them as one entry "CON10ER Cloud" with the id `cloud`; requests for
 * containers, images, networks and volumes go to every place and come back as one list.
 */
import type { Environment } from '#lib/api/client.ts';
import { meCloud } from '#lib/cloud.svelte.ts';
import { m } from '#lib/i18n.ts';
import { hasFeature, type Feature } from '#lib/runtimes.ts';
import { session } from '#lib/session.svelte.ts';

/** Id of the one entry; the server takes it as target of new stacks, too. */
export const CLOUD_ID = 'cloud';

export const isCloud = (e: Pick<Environment, 'kind'> | undefined): boolean => e?.kind === 'cloud';

/** Hosts somebody manages (everything but CON10ER Cloud). */
export function ownHosts(envs: Environment[] | undefined): Environment[] {
	return (envs ?? []).filter((e) => !isCloud(e));
}

/** The places in CON10ER Cloud as one entry; undefined without a place. */
function oneCloud(places: Environment[]): Environment | undefined {
	const online = places.filter((e) => e.status === 'online');
	const base = online[0] ?? places[0];
	if (!base) return undefined;
	const counts = online.map((e) => e.containers).filter((c) => !!c);
	const sum = (k: 'total' | 'running' | 'paused' | 'stopped') =>
		counts.reduce((n, c) => n + (c[k] ?? 0), 0);
	return {
		...base,
		id: CLOUD_ID,
		containers: counts.length
			? {
					...counts[0]!,
					total: sum('total'),
					running: sum('running'),
					paused: sum('paused'),
					stopped: sum('stopped')
				}
			: undefined
	};
}

/** What a customer without a stack sees: a place is only made with the first one. */
function freshCloud(): Environment {
	return {
		id: CLOUD_ID,
		name: m.cloud_brand(),
		kind: 'cloud',
		status: 'online',
		runtime: 'docker',
		features: ['containers', 'stacks', 'files'],
		containers: { total: 0, running: 0, paused: 0, stopped: 0 }
	};
}

/**
 * The environments as people see them: CON10ER Cloud once and first, then the hosts. Outside
 * CON10ER Cloud the list stays as it is.
 */
export function shownEnvironments(envs: Environment[]): Environment[] {
	const places = envs.filter(isCloud);
	const fresh = !places.length && !!meCloud() && session.can('environment:read');
	if (!places.length && !fresh) return envs;
	return [oneCloud(places) ?? freshCloud(), ...ownHosts(envs)];
}

/** Entry of the merged list for an environment id (also the id of a single place). */
export function shownEnvironment(envs: Environment[], id: string): Environment | undefined {
	const shown = shownEnvironments(envs);
	return shown.find((e) => e.id === shownId(envs, id));
}

/** `cloud` for the id of a place, every other id unchanged. */
export function shownId(envs: Environment[] | undefined, id: string): string {
	return isCloud(envs?.find((e) => e.id === id)) ? CLOUD_ID : id;
}

/** The environments to ask for a chosen entry: every reachable place for `cloud`, else the host. */
export function realEnvironments(envs: Environment[] | undefined, id: string): Environment[] {
	return (envs ?? []).filter(
		(e) => e.status === 'online' && (id === CLOUD_ID ? isCloud(e) : e.id === id)
	);
}

export type OnEnvironment<T> = T & { environmentId: string };

/**
 * One list from all environments behind an entry. Each item keeps the environment it comes
 * from, because actions go there. Fails only when every request fails.
 */
export async function fromEnvironments<T extends object>(
	envs: Environment[] | undefined,
	id: string,
	get: (envId: string) => Promise<T[]>
): Promise<OnEnvironment<T>[]> {
	const targets = realEnvironments(envs, id);
	const results = await Promise.allSettled(targets.map((e) => get(e.id)));
	const failed = results.find((r) => r.status === 'rejected');
	if (failed && results.every((r) => r.status === 'rejected')) throw failed.reason;
	return results.flatMap((r, i) =>
		r.status === 'fulfilled'
			? r.value.map((x) => ({ ...x, environmentId: targets[i]?.id ?? id }))
			: []
	);
}

/**
 * Whether an environment offers a feature. Only places in CON10ER Cloud are asked here: other
 * environments keep the behaviour of each page.
 */
export function offers(e: Environment, f: Feature): boolean {
	return !isCloud(e) || hasFeature(e, f);
}

/**
 * Environments for a choice that stores one id (filters, rules, schedules): the hosts, and
 * CON10ER Cloud when it is a single place. With several places one id would silently mean only
 * a part of it, so the choice is left out then.
 */
export function pickable(envs: Environment[] | undefined): Environment[] {
	const places = (envs ?? []).filter(isCloud);
	return places.length === 1 ? (envs ?? []) : ownHosts(envs);
}
