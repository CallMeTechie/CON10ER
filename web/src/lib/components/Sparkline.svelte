<script lang="ts" module>
	export interface SparkSeries {
		values: number[];
		/** Tailwind stroke class of the line, e.g. "stroke-brand-blue". */
		stroke: string;
		/** Optional Tailwind fill class of the area below the line. */
		fill?: string;
	}
</script>

<script lang="ts">
	let {
		series,
		max,
		capacity,
		label
	}: {
		series: SparkSeries[];
		/** Top of the scale; defaults to the largest value (at least 1). */
		max?: number;
		/** Number of samples the full width stands for. */
		capacity: number;
		/** Text alternative, e.g. the current value. */
		label: string;
	} = $props();

	const W = 240;
	const H = 56;

	const top = $derived(
		Math.max(max ?? 0, ...series.flatMap((s) => s.values), max == null ? 1 : 0) || 1
	);

	function points(values: number[]): string {
		const step = W / Math.max(1, capacity - 1);
		const offset = (capacity - values.length) * step;
		return values
			.map((v, i) => {
				const x = offset + i * step;
				const y = H - 2 - (Math.max(0, v) / top) * (H - 4);
				return `${x.toFixed(1)},${y.toFixed(1)}`;
			})
			.join(' ');
	}

	function area(values: number[]): string {
		if (values.length < 2) return '';
		const step = W / Math.max(1, capacity - 1);
		const x0 = (capacity - values.length) * step;
		return `${x0.toFixed(1)},${H} ${points(values)} ${W},${H}`;
	}
</script>

<svg
	viewBox="0 0 {W} {H}"
	preserveAspectRatio="none"
	class="block h-14 w-full"
	role="img"
	aria-label={label}
>
	<line x1="0" y1={H - 0.5} x2={W} y2={H - 0.5} class="stroke-line" stroke-width="1" />
	{#each series as s, i (i)}
		{#if s.values.length > 1}
			{#if s.fill}<polygon points={area(s.values)} class={s.fill} />{/if}
			<polyline
				points={points(s.values)}
				class="{s.stroke} fill-none"
				stroke-width="1.5"
				stroke-linejoin="round"
				vector-effect="non-scaling-stroke"
			/>
		{/if}
	{/each}
</svg>
