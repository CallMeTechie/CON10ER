/** One message of the container stats WebSocket. */
export interface StatsMessage {
	at: string;
	cpuPercent: number;
	memoryUsedBytes: number;
	memoryLimitBytes: number;
	netRxBytes: number;
	netTxBytes: number;
	blockReadBytes: number;
	blockWriteBytes: number;
	pids: number;
}

/** A sample with the cumulative counters turned into rates (bytes per second). */
export interface StatsSample {
	t: number;
	cpu: number;
	memUsed: number;
	memLimit: number;
	rxRate: number;
	txRate: number;
	readRate: number;
	writeRate: number;
	pids: number;
}

export const MAX_SAMPLES = 120;

function num(v: unknown): number {
	return typeof v === 'number' && Number.isFinite(v) ? v : 0;
}

export function parseStatsMessage(data: string): StatsMessage | undefined {
	let raw: Record<string, unknown>;
	try {
		raw = JSON.parse(data);
	} catch {
		return undefined;
	}
	if (typeof raw !== 'object' || raw === null) return undefined;
	return {
		at: typeof raw.at === 'string' ? raw.at : '',
		cpuPercent: num(raw.cpuPercent),
		memoryUsedBytes: num(raw.memoryUsedBytes),
		memoryLimitBytes: num(raw.memoryLimitBytes),
		netRxBytes: num(raw.netRxBytes),
		netTxBytes: num(raw.netTxBytes),
		blockReadBytes: num(raw.blockReadBytes),
		blockWriteBytes: num(raw.blockWriteBytes),
		pids: num(raw.pids)
	};
}

/** Rate of a cumulative counter; a counter reset (container restart) counts as 0. */
function rate(cur: number, prev: number, seconds: number): number {
	if (seconds <= 0 || cur < prev) return 0;
	return (cur - prev) / seconds;
}

/**
 * Turns a message into a sample, using the previous message for the rates.
 * Docker sends a zero timestamp for some samples; then the local clock is used.
 */
export function toSample(msg: StatsMessage, prev: StatsMessage | undefined): StatsSample {
	const parsed = Date.parse(msg.at);
	const t = Number.isNaN(parsed) || parsed < 86_400_000 ? Date.now() : parsed;
	let seconds = 0;
	if (prev) {
		const p = Date.parse(prev.at);
		seconds = Number.isNaN(p) || p < 86_400_000 ? 1 : (t - p) / 1000;
	}
	return {
		t,
		cpu: Math.max(0, msg.cpuPercent),
		memUsed: msg.memoryUsedBytes,
		memLimit: msg.memoryLimitBytes,
		rxRate: prev ? rate(msg.netRxBytes, prev.netRxBytes, seconds) : 0,
		txRate: prev ? rate(msg.netTxBytes, prev.netTxBytes, seconds) : 0,
		readRate: prev ? rate(msg.blockReadBytes, prev.blockReadBytes, seconds) : 0,
		writeRate: prev ? rate(msg.blockWriteBytes, prev.blockWriteBytes, seconds) : 0,
		pids: msg.pids
	};
}

export function statsStreamPath(envId: string, containerId: string): string {
	return `/environments/${encodeURIComponent(envId)}/containers/${encodeURIComponent(containerId)}/stats/stream`;
}
