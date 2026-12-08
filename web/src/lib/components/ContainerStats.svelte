<script lang="ts">
	import Sparkline from './Sparkline.svelte';
	import {
		MAX_SAMPLES,
		parseStatsMessage,
		statsStreamPath,
		toSample,
		type StatsMessage,
		type StatsSample
	} from '#lib/stats.ts';
	import { apiSocketUrl } from '#lib/ws.ts';
	import { formatBytes, formatNumber, m } from '#lib/i18n.ts';

	let { envId, containerId, running }: { envId: string; containerId: string; running: boolean } =
		$props();

	const MAX_BACKOFF_S = 30;

	let samples = $state.raw<StatsSample[]>([]);
	let status = $state<'connecting' | 'live' | 'waiting' | 'paused'>('connecting');
	let retryIn = $state(0);
	let visible = $state(typeof document === 'undefined' || document.visibilityState === 'visible');

	$effect(() => {
		const onVisibility = () => (visible = document.visibilityState === 'visible');
		document.addEventListener('visibilitychange', onVisibility);
		return () => document.removeEventListener('visibilitychange', onVisibility);
	});

	// One WebSocket while the tab is visible and the container runs; reconnects with backoff.
	$effect(() => {
		const env = envId;
		const id = containerId;
		if (!running) return;
		if (!visible) {
			status = 'paused';
			return;
		}
		let ws: WebSocket | undefined;
		let stopped = false;
		let attempt = 0;
		let prev: StatsMessage | undefined;
		let retryTimer: ReturnType<typeof setTimeout> | undefined;
		let countdown: ReturnType<typeof setInterval> | undefined;

		const connect = () => {
			status = 'connecting';
			prev = undefined;
			ws = new WebSocket(apiSocketUrl(statsStreamPath(env, id)));
			ws.onmessage = (ev) => {
				if (typeof ev.data !== 'string') return;
				const msg = parseStatsMessage(ev.data);
				if (!msg) return;
				attempt = 0;
				status = 'live';
				const sample = toSample(msg, prev);
				// The first message has no previous one for the rates; keep it only as reference.
				if (prev) samples = [...samples, sample].slice(-MAX_SAMPLES);
				prev = msg;
			};
			ws.onclose = () => {
				ws = undefined;
				if (stopped) return;
				const delay = Math.min(MAX_BACKOFF_S, 2 ** attempt);
				attempt++;
				status = 'waiting';
				retryIn = delay;
				clearInterval(countdown);
				countdown = setInterval(() => (retryIn = Math.max(0, retryIn - 1)), 1000);
				retryTimer = setTimeout(() => {
					clearInterval(countdown);
					connect();
				}, delay * 1000);
			};
		};

		connect();
		return () => {
			stopped = true;
			clearTimeout(retryTimer);
			clearInterval(countdown);
			ws?.close();
		};
	});

	const last = $derived(samples.at(-1));
	const pct = (n: number) => `${formatNumber(n, n < 10 ? 1 : 0)} %`;
	const rate = (n: number) => m.stats_rate({ value: formatBytes(Math.round(n)) });

	const memPct = $derived(
		last && last.memLimit > 0 ? (last.memUsed / last.memLimit) * 100 : undefined
	);
	const memLimit = $derived(last?.memLimit ?? 0);

	interface Card {
		id: string;
		title: string;
		value: string;
		detail?: string;
		legend?: { label: string; dot: string }[];
		series: { values: number[]; stroke: string; fill?: string }[];
		max?: number;
	}

	const cards = $derived.by<Card[]>(() => {
		const s = samples;
		return [
			{
				id: 'cpu',
				title: m.stats_cpu(),
				value: last ? pct(last.cpu) : '–',
				series: [
					{ values: s.map((x) => x.cpu), stroke: 'stroke-brand-blue', fill: 'fill-brand-blue/10' }
				],
				max: 100
			},
			{
				id: 'mem',
				title: m.stats_memory(),
				value: last ? formatBytes(last.memUsed) : '–',
				detail: last
					? m.stats_memory_of({
							limit: formatBytes(last.memLimit),
							percent: memPct != null ? pct(memPct) : '–'
						})
					: undefined,
				series: [
					{
						values: s.map((x) => x.memUsed),
						stroke: 'stroke-brand-mint',
						fill: 'fill-brand-mint/15'
					}
				],
				max: memLimit || undefined
			},
			{
				id: 'net',
				title: m.stats_network(),
				value: last ? `↓ ${rate(last.rxRate)}` : '–',
				detail: last ? `↑ ${rate(last.txRate)}` : undefined,
				legend: [
					{ label: m.stats_rx(), dot: 'bg-brand-cyan' },
					{ label: m.stats_tx(), dot: 'bg-brand-blue' }
				],
				series: [
					{ values: s.map((x) => x.rxRate), stroke: 'stroke-brand-cyan' },
					{ values: s.map((x) => x.txRate), stroke: 'stroke-brand-blue' }
				]
			},
			{
				id: 'io',
				title: m.stats_block_io(),
				value: last ? `${m.stats_read()} ${rate(last.readRate)}` : '–',
				detail: last ? `${m.stats_write()} ${rate(last.writeRate)}` : undefined,
				legend: [
					{ label: m.stats_read(), dot: 'bg-brand-mint' },
					{ label: m.stats_write(), dot: 'bg-status-warning' }
				],
				series: [
					{ values: s.map((x) => x.readRate), stroke: 'stroke-brand-mint' },
					{ values: s.map((x) => x.writeRate), stroke: 'stroke-status-warning' }
				]
			},
			{
				id: 'pids',
				title: m.stats_pids(),
				value: last ? formatNumber(last.pids) : '–',
				series: [{ values: s.map((x) => x.pids), stroke: 'stroke-ink-muted' }]
			}
		];
	});
</script>

{#if !running}
	<div class="card p-6 text-sm text-ink-muted">{m.stats_not_running()}</div>
{:else}
	<section class="flex flex-col gap-4" aria-label={m.stats_region()}>
		<div class="flex flex-wrap items-center justify-between gap-2 text-[13px] text-ink-muted">
			<span role="status" class="flex items-center gap-2">
				<span
					class="size-2 rounded-full {status === 'live'
						? 'bg-dot-ok'
						: status === 'waiting'
							? 'bg-status-warning'
							: status === 'paused'
								? 'bg-dot-neutral'
								: 'bg-brand-cyan'}"
					aria-hidden="true"
				></span>
				{#if status === 'live'}
					{m.stats_status_live()}
				{:else if status === 'waiting'}
					{m.logs_status_retry({ seconds: retryIn })}
				{:else if status === 'paused'}
					{m.stats_status_paused()}
				{:else}
					{m.logs_connecting()}
				{/if}
			</span>
			<span>{m.stats_window({ seconds: MAX_SAMPLES })}</span>
		</div>
		<div class="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
			{#each cards as c (c.id)}
				<article class="card flex flex-col gap-3 p-5" aria-labelledby="stats-{c.id}">
					<div class="flex items-start justify-between gap-3">
						<div class="min-w-0">
							<h3 id="stats-{c.id}" class="label-caps">{c.title}</h3>
							<p class="mt-1 font-display text-xl font-semibold tabular-nums">{c.value}</p>
							{#if c.detail}
								<p class="text-xs text-ink-muted tabular-nums">{c.detail}</p>
							{/if}
						</div>
						{#if c.legend}
							<ul class="flex flex-col gap-1 text-[11px] text-ink-muted">
								{#each c.legend as l (l.label)}
									<li class="flex items-center gap-1.5">
										<span class="size-2 rounded-full {l.dot}" aria-hidden="true"></span>{l.label}
									</li>
								{/each}
							</ul>
						{/if}
					</div>
					<Sparkline
						series={c.series}
						max={c.max}
						capacity={MAX_SAMPLES}
						label={m.stats_chart_label({
							title: c.title,
							value: c.detail ? `${c.value}, ${c.detail}` : c.value
						})}
					/>
				</article>
			{/each}
		</div>
	</section>
{/if}
