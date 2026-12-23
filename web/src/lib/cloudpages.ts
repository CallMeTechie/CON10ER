/**
 * Pages that make no sense for a customer of CON10ER Cloud, reached by an old link or a typed
 * address: they lead on to a page that does. Who runs own hosts keeps what those need.
 */
import type { Environment } from '#lib/api/client.ts';

const under = (path: string, base: string) => path === base || path.startsWith(base + '/');

/** Whether the answer of `cloudDetour` depends on the hosts of the tenant. */
export const cloudDetourNeedsHosts = (path: string): boolean =>
	['/domains/gatecontrol', '/swarm', '/kubernetes', '/scans'].some((b) => under(path, b));

/** Where a cloud customer goes instead of `path`; undefined when the page is theirs. */
export function cloudDetour(
	path: string,
	own: Pick<Environment, 'runtime'>[] = []
): string | undefined {
	// Version, database and disk belong to the operator.
	if (under(path, '/help/status')) return '/help';
	if (under(path, '/domains/gatecontrol') || under(path, '/scans'))
		return own.length ? undefined : '/';
	for (const [base, runtime] of [
		['/swarm', 'swarm'],
		['/kubernetes', 'kubernetes']
	] as const)
		if (under(path, base)) return own.some((e) => e.runtime === runtime) ? undefined : '/';
	return undefined;
}
