<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		ALARM_PERCENT,
		smoothPath,
		type HostLoadHistory,
		type HostLoadRange
	} from '#lib/dashboard.ts';
	import { formatNumber, getLocale, m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';

	let range = $state<HostLoadRange>('24h');
	let history = $state<HostLoadHistory | undefined>();
	let failure = $state('');
	let hover = $state<number | undefined>();

	const ranges: { id: HostLoadRange; label: () => string }[] = [
		{ id: '24h', label: m.dash_range_24h },
		{ id: '7d', label: m.dash_range_7d },
		{ id: '30d', label: m.dash_range_30d }
	];

	async function load() {
		const want = range;
		try {
			const h = await call(api.GET('/dashboard/host-load', { params: { query: { range: want } } }));
			if (want === range) {
				history = h;
				failure = '';
			}
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 60_000);

	function pick(id: HostLoadRange) {
		if (id === range) return;
		range = id;
		hover = undefined;
		void refresh();
	}

	// Geometry in pixels: as wide as the card, 220 high. The plot spans x 40 to the right edge and
	// y 20 (100 %) to 195 (0 %).
	let width = $state(0);
	const W = $derived(Math.max(width || 640, 240));
	const H = 220;
	const X0 = 40;
	const X1 = $derived(W - 1);
	const Y0 = 20;
	const Y1 = 195;
	const y = (pct: number) => Y1 - (Math.min(100, Math.max(0, pct)) / 100) * (Y1 - Y0);

	const span = $derived.by(() => {
		if (!history) return undefined;
		return { from: new Date(history.from).getTime(), to: new Date(history.to).getTime() };
	});
	const x = (t: number) => (span ? X0 + ((t - span.from) / (span.to - span.from)) * (X1 - X0) : X0);

	/** Points with their position, the time in the middle of the bucket. */
	const points = $derived.by(() => {
		if (!history || !span) return [];
		const half = (history.bucketSeconds * 1000) / 2;
		return history.points.map((p) => {
			const t = Math.min(span.to, new Date(p.at).getTime() + half);
			return { t, x: x(t), cpu: p.cpuPercent, ram: p.memoryPercent };
		});
	});

	/** Runs of points without gaps (a gap is more than 2.5 buckets without data). */
	const segments = $derived.by(() => {
		if (!history) return [];
		const gap = history.bucketSeconds * 1000 * 2.5;
		const out: (typeof points)[] = [];
		let cur: typeof points = [];
		for (const p of points) {
			const prev = cur.at(-1);
			if (prev && p.t - prev.t > gap) {
				out.push(cur);
				cur = [];
			}
			cur.push(p);
		}
		if (cur.length) out.push(cur);
		return out;
	});

	const lines = $derived(
		segments.map((s) => {
			const cpu = smoothPath(s.map((p) => [p.x, y(p.cpu)]));
			const ram = smoothPath(s.map((p) => [p.x, y(p.ram)]));
			const area =
				s.length > 1
					? `${cpu} L${(s.at(-1)?.x ?? X1).toFixed(1)} ${Y1} L${(s[0]?.x ?? X0).toFixed(1)} ${Y1}Z`
					: '';
			return { cpu, ram, area, single: s.length === 1 ? s[0] : undefined };
		})
	);

	function tag() {
		return getLocale() === 'en' ? 'en-GB' : 'de-DE';
	}

	/** Axis labels at round times; the right end says "now". */
	const ticks = $derived.by(() => {
		if (!span) return [];
		const out: { x: number; label: string }[] = [];
		const fmtTime = new Intl.DateTimeFormat(tag(), { hour: '2-digit', minute: '2-digit' });
		const fmtDay = new Intl.DateTimeFormat(tag(), { weekday: 'short' });
		const fmtDate = new Intl.DateTimeFormat(tag(), { day: '2-digit', month: '2-digit' });
		const start = new Date(span.from);
		let step: number;
		let fmt: (d: Date) => string;
		if (range === '24h') {
			start.setMinutes(0, 0, 0);
			while (start.getTime() < span.from || start.getHours() % 6 !== 0)
				start.setHours(start.getHours() + 1);
			step = 6 * 3600_000;
			fmt = (d) => fmtTime.format(d);
		} else {
			start.setHours(0, 0, 0, 0);
			if (start.getTime() < span.from) start.setDate(start.getDate() + 1);
			step = (range === '7d' ? 1 : 7) * 86_400_000;
			fmt = (d) => (range === '7d' ? fmtDay.format(d) : fmtDate.format(d));
		}
		const minGap = Math.max((X1 - X0) * 0.05, 48);
		for (let t = start.getTime(); t < span.to; t += step) {
			const px = x(t);
			if (X1 - px < minGap) break;
			out.push({ x: px, label: fmt(new Date(t)) });
		}
		out.push({ x: X1, label: m.dash_now() });
		return out;
	});

	const latest = $derived(points.at(-1));
	const rangeLabel = $derived(ranges.find((r) => r.id === range)?.label() ?? '');
	const pct = (v: number) => formatNumber(v, v < 10 ? 1 : 0);
	const aria = $derived(
		latest
			? m.dash_load_aria({ range: rangeLabel, cpu: pct(latest.cpu), ram: pct(latest.ram) })
			: m.dash_load_empty()
	);

	let svg: SVGSVGElement | undefined = $state();

	function onMove(e: PointerEvent) {
		if (!svg || points.length === 0) return;
		const ctm = svg.getScreenCTM();
		if (!ctm) return;
		const px = (e.clientX - ctm.e) / ctm.a;
		let best = 0;
		let dist = Infinity;
		points.forEach((p, i) => {
			const d = Math.abs(p.x - px);
			if (d < dist) {
				dist = d;
				best = i;
			}
		});
		hover = best;
	}

	const tip = $derived.by(() => {
		if (hover == null) return undefined;
		const p = points[hover];
		if (!p) return undefined;
		const d = new Date(p.t);
		const when =
			range === '24h'
				? new Intl.DateTimeFormat(tag(), { hour: '2-digit', minute: '2-digit' }).format(d)
				: new Intl.DateTimeFormat(tag(), {
						weekday: 'short',
						day: '2-digit',
						month: '2-digit',
						hour: '2-digit',
						minute: '2-digit'
					}).format(d);
		const w = 132;
		const left = p.x + 10 + w > X1 ? p.x - 10 - w : p.x + 10;
		return { p, when, left, w };
	});
</script>

<div class="card card-host-load flex flex-col gap-4 p-6">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<h2 class="font-display text-lg font-semibold">{m.dash_load_title()}</h2>
		<div
			class="flex overflow-hidden rounded-lg border border-line text-[13px]"
			role="group"
			aria-label={m.dash_range_label()}
		>
			{#each ranges as r (r.id)}
				<button
					type="button"
					class="px-3 py-1.5 {range === r.id
						? 'bg-select font-semibold text-brand-blue'
						: 'bg-white font-medium text-ink-muted hover:bg-line-soft'}"
					aria-pressed={range === r.id}
					onclick={() => pick(r.id)}
				>
					{r.label()}
				</button>
			{/each}
		</div>
	</div>

	{#if failure}
		<Notice kind="error">{m.dash_load_failed()} {failure}</Notice>
	{/if}

	<div class="relative" bind:clientWidth={width}>
		<svg
			bind:this={svg}
			viewBox="0 0 {W} {H}"
			class="block h-[220px] w-full touch-pan-y select-none"
			role="img"
			aria-label={aria}
			onpointermove={onMove}
			onpointerleave={() => (hover = undefined)}
		>
			<g class="stroke-line-soft" stroke-width="1">
				{#each [100, 75, 50, 25] as g (g)}
					<line x1={X0} x2={X1} y1={y(g)} y2={y(g)} />
				{/each}
				<line x1={X0} x2={X1} y1={Y1} y2={Y1} />
			</g>
			<g class="axis-labels fill-ink-muted text-[11px]">
				{#each [100, 75, 50, 25] as g (g)}
					<text x={X0 - 6} y={y(g) + 4} text-anchor="end">{g} %</text>
				{/each}
				{#each ticks as t, i (i)}
					<text
						x={t.x}
						y={H - 8}
						text-anchor={i === ticks.length - 1
							? 'end'
							: i === 0 && t.x - X0 < 20
								? 'start'
								: 'middle'}
					>
						{t.label}
					</text>
				{/each}
			</g>
			{#each lines as l, i (i)}
				{#if l.area}<path d={l.area} class="fill-brand-blue" fill-opacity="0.08" />{/if}
				<path
					d={l.cpu}
					class="fill-none stroke-brand-blue"
					stroke-width="2.5"
					stroke-linejoin="round"
				/>
				<path
					d={l.ram}
					class="fill-none stroke-brand-cyan"
					stroke-width="2.5"
					stroke-dasharray="6 4"
					stroke-linejoin="round"
				/>
				{#if l.single}
					<circle cx={l.single.x} cy={y(l.single.cpu)} r="3" class="fill-brand-blue" />
					<circle cx={l.single.x} cy={y(l.single.ram)} r="3" class="fill-brand-cyan" />
				{/if}
			{/each}
			<line
				x1={X0}
				x2={X1}
				y1={y(ALARM_PERCENT)}
				y2={y(ALARM_PERCENT)}
				class="stroke-status-danger"
				stroke-width="1.5"
			/>
			{#if tip}
				<g class="pointer-events-none">
					<line
						x1={tip.p.x}
						x2={tip.p.x}
						y1={Y0}
						y2={Y1}
						class="stroke-line-strong"
						stroke-width="1"
					/>
					<circle
						cx={tip.p.x}
						cy={y(tip.p.cpu)}
						r="4"
						class="fill-white stroke-brand-blue"
						stroke-width="2"
					/>
					<circle
						cx={tip.p.x}
						cy={y(tip.p.ram)}
						r="4"
						class="fill-white stroke-brand-cyan"
						stroke-width="2"
					/>
					<rect
						x={tip.left}
						y={Y0 + 4}
						width={tip.w}
						height="58"
						rx="6"
						class="fill-white stroke-line"
					/>
					<text x={tip.left + 10} y={Y0 + 22} class="fill-ink-muted text-[11px]">{tip.when}</text>
					<text x={tip.left + 10} y={Y0 + 38} class="fill-ink text-[12px] font-semibold">
						{m.dash_load_point_cpu({ value: pct(tip.p.cpu) })}
					</text>
					<text x={tip.left + 10} y={Y0 + 54} class="fill-ink text-[12px] font-semibold">
						{m.dash_load_point_ram({ value: pct(tip.p.ram) })}
					</text>
				</g>
			{/if}
		</svg>
		{#if history && points.length === 0}
			<p
				class="absolute top-1/2 right-6 left-16 -translate-y-1/2 rounded-lg bg-white/70 px-4 py-3 text-center text-sm text-ink-muted"
			>
				{m.dash_load_empty()}
			</p>
		{/if}
	</div>

	<div class="flex flex-wrap gap-5 text-[13px] text-ink-muted">
		<span class="inline-flex items-center gap-2">
			<span class="h-[3px] w-3.5 bg-brand-blue" aria-hidden="true"></span>{m.dash_cpu()}
		</span>
		<span class="inline-flex items-center gap-2">
			<span class="h-[3px] w-3.5 bg-brand-cyan" aria-hidden="true"></span>{m.dash_ram()}
		</span>
		<span class="inline-flex items-center gap-2">
			<span class="h-0.5 w-3.5 bg-status-danger" aria-hidden="true"></span>{m.dash_alarm({
				value: ALARM_PERCENT
			})}
		</span>
	</div>
</div>
