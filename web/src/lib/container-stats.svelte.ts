import {
	MAX_SAMPLES,
	parseStatsMessage,
	statsStreamPath,
	toSample,
	type StatsMessage,
	type StatsSample
} from '#lib/stats.ts';
import { apiSocketUrl } from '#lib/ws.ts';

const MAX_BACKOFF_S = 30;

export type StatsStatus = 'connecting' | 'live' | 'waiting' | 'paused';

/**
 * Live statistics of one container over a WebSocket, shared by the KPI tiles and the
 * statistics tab of the container page. Call `connect` from an effect; it returns the cleanup.
 */
export class ContainerStatsStream {
	samples = $state.raw<StatsSample[]>([]);
	status = $state<StatsStatus>('connecting');
	retryIn = $state(0);
	/** Time of the last message (local clock). */
	updatedAt = $state(0);

	last = $derived(this.samples.at(-1));

	connect(envId: string, containerId: string, visible: boolean): () => void {
		if (!visible) {
			this.status = 'paused';
			return () => {};
		}
		let ws: WebSocket | undefined;
		let stopped = false;
		let attempt = 0;
		let prev: StatsMessage | undefined;
		let retryTimer: ReturnType<typeof setTimeout> | undefined;
		let countdown: ReturnType<typeof setInterval> | undefined;

		const open = () => {
			this.status = 'connecting';
			prev = undefined;
			ws = new WebSocket(apiSocketUrl(statsStreamPath(envId, containerId)));
			ws.onmessage = (ev) => {
				if (typeof ev.data !== 'string') return;
				const msg = parseStatsMessage(ev.data);
				if (!msg) return;
				attempt = 0;
				this.status = 'live';
				this.updatedAt = Date.now();
				const sample = toSample(msg, prev);
				// The first message has no previous one for the rates; keep it only as reference.
				if (prev) this.samples = [...this.samples, sample].slice(-MAX_SAMPLES);
				prev = msg;
			};
			ws.onclose = () => {
				ws = undefined;
				if (stopped) return;
				const delay = Math.min(MAX_BACKOFF_S, 2 ** attempt);
				attempt++;
				this.status = 'waiting';
				this.retryIn = delay;
				clearInterval(countdown);
				countdown = setInterval(() => (this.retryIn = Math.max(0, this.retryIn - 1)), 1000);
				retryTimer = setTimeout(() => {
					clearInterval(countdown);
					open();
				}, delay * 1000);
			};
		};

		open();
		return () => {
			stopped = true;
			clearTimeout(retryTimer);
			clearInterval(countdown);
			ws?.close();
		};
	}

	reset() {
		this.samples = [];
	}
}
