import { untrack } from 'svelte';
import { api, call, errorMessage, type HostStats } from '#lib/api/client.ts';
import { usePolling } from '#lib/polling.svelte.ts';

export interface HostStatsState {
	/** Latest sample per environment id. */
	stats: Record<string, HostStats>;
	/** Error text per environment id when the last request failed. */
	failed: Record<string, string>;
}

/**
 * Polls GET /environments/{id}/stats for the given environments (call it with the
 * online ones) while the browser tab is visible. Must be called during component
 * initialisation.
 */
export function useHostStats(
	ids: () => string[],
	intervalMs = 5_000
): { state: HostStatsState; refresh: () => Promise<void> } {
	const state = $state<HostStatsState>({ stats: {}, failed: {} });

	const refresh = usePolling(async () => {
		const list = untrack(ids);
		const results = await Promise.all(
			list.map((envId) =>
				call(api.GET('/environments/{envId}/stats', { params: { path: { envId } } })).then(
					(s) => ({ envId, s, err: '' }),
					(err: unknown) => ({ envId, s: undefined, err: errorMessage(err) })
				)
			)
		);
		const stats: Record<string, HostStats> = {};
		const failed: Record<string, string> = {};
		for (const r of results) {
			if (r.s) stats[r.envId] = r.s;
			else failed[r.envId] = r.err;
		}
		state.stats = stats;
		state.failed = failed;
	}, intervalMs);

	return { state, refresh };
}

/** "3 T 4 h", "5 h 12 min" or "42 min" – compact uptime. */
export function formatUptime(
	seconds: number,
	units: { d: string; h: string; min: string }
): string {
	const d = Math.floor(seconds / 86_400);
	const h = Math.floor((seconds % 86_400) / 3_600);
	const min = Math.floor((seconds % 3_600) / 60);
	if (d > 0) return `${d} ${units.d} ${h} ${units.h}`;
	if (h > 0) return `${h} ${units.h} ${min} ${units.min}`;
	return `${min} ${units.min}`;
}
