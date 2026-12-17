<script lang="ts" module>
	export interface ChartSeries {
		/** Points as [time in ms, value]; gaps longer than three steps break the line. */
		points: [number, number][];
		/** Tailwind stroke class, e.g. "stroke-brand-blue". */
		stroke: string;
		/** Optional Tailwind fill class of the area below the line. */
		fill?: string;
		width?: number;
	}
</script>

<script lang="ts">
	/**
	 * Time chart of the monitoring pages: lines (optionally filled) or bars over a fixed
	 * window, with an optional dashed threshold. Plain SVG, no chart library.
	 */
	let {
		series = [],
		bars,
		from,
		to,
		step,
		max,
		threshold,
		thresholdTone = 'danger',
		labels = [],
		height = 120,
		label
	}: {
		series?: ChartSeries[];
		/** Bars instead of lines, e.g. restarts: [time in ms, count]. */
		bars?: [number, number][];
		from: number;
		to: number;
		/** Width of one point in ms (for gaps and bar width). */
		step: number;
		/** Top of the scale; default the largest value plus 10 % (at least 1). */
		max?: number;
		threshold?: number;
		thresholdTone?: 'danger' | 'warning';
		labels?: string[];
		height?: number;
		/** Text alternative. */
		label: string;
	} = $props();

	const W = 520;
	const H = $derived(height);

	const top = $derived.by(() => {
		if (max != null) return max;
		const vals = [
			...series.flatMap((s) => s.points.map((p) => p[1])),
			...(bars ?? []).map((b) => b[1]),
			threshold ?? 0
		];
		const hi = Math.max(0, ...vals);
		return hi > 0 ? hi * 1.1 : 1;
	});

	function x(t: number): number {
		return to > from ? ((t - from) / (to - from)) * W : 0;
	}
	function y(v: number): number {
		return H - (Math.min(Math.max(v, 0), top) / top) * (H - 6);
	}

	/** Splits points into runs without long gaps. */
	function runs(points: [number, number][]): [number, number][][] {
		const out: [number, number][][] = [];
		let cur: [number, number][] = [];
		for (const p of points) {
			const prev = cur[cur.length - 1];
			if (prev && p[0] - prev[0] > step * 3) {
				out.push(cur);
				cur = [];
			}
			cur.push(p);
		}
		if (cur.length) out.push(cur);
		return out;
	}

	function line(run: [number, number][]): string {
		return run.map((p) => `${x(p[0]).toFixed(1)},${y(p[1]).toFixed(1)}`).join(' ');
	}
	function area(run: [number, number][]): string {
		if (run.length < 2) return '';
		return `${x(run[0]![0]).toFixed(1)},${H} ${line(run)} ${x(run[run.length - 1]![0]).toFixed(1)},${H}`;
	}
	const barWidth = $derived(Math.max(2, Math.min(8, (step / Math.max(1, to - from)) * W * 0.8)));
</script>

<svg
	viewBox="0 0 {W} {H}"
	preserveAspectRatio="none"
	class="block w-full {height === 120 ? 'h-[120px]' : height === 90 ? 'h-[90px]' : 'h-[60px]'}"
	role="img"
	aria-label={label}
>
	{#each [0.25, 0.5, 0.75] as g (g)}
		<line x1="0" x2={W} y1={H * g} y2={H * g} class="stroke-line-soft" stroke-width="1" />
	{/each}
	{#each series as s, i (i)}
		{#each runs(s.points) as run, j (j)}
			{#if s.fill && run.length > 1}<polygon points={area(run)} class={s.fill} />{/if}
			{#if run.length === 1}
				<circle cx={x(run[0]![0])} cy={y(run[0]![1])} r="1.8" class="{s.stroke} fill-none" />
			{:else}
				<polyline
					points={line(run)}
					class="{s.stroke} fill-none"
					stroke-width={s.width ?? 1.8}
					stroke-linejoin="round"
					vector-effect="non-scaling-stroke"
				/>
			{/if}
		{/each}
	{/each}
	{#if bars}
		{#each bars.filter((b) => b[1] > 0) as b (b[0])}
			<rect
				x={x(b[0]) - barWidth / 2}
				y={y(b[1])}
				width={barWidth}
				height={H - y(b[1])}
				class="fill-status-danger"
			/>
		{/each}
	{/if}
	{#if threshold != null}
		<line
			x1="0"
			x2={W}
			y1={y(threshold)}
			y2={y(threshold)}
			class={thresholdTone === 'danger' ? 'stroke-status-danger' : 'stroke-status-warning'}
			stroke-width="1.2"
			stroke-dasharray="4 3"
			vector-effect="non-scaling-stroke"
		/>
	{/if}
</svg>
{#if labels.length}
	<div class="flex justify-between text-[11px] text-ink-faint" aria-hidden="true">
		{#each labels as l, i (i)}<span>{l}</span>{/each}
	</div>
{/if}
