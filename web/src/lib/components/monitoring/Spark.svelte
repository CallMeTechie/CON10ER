<script lang="ts">
	/** Small line of the tables (90 × 24), e.g. CPU of a container or response times. */
	let {
		values,
		danger = false,
		width = 90
	}: { values: number[]; danger?: boolean; width?: number } = $props();

	const H = 24;
	const pts = $derived.by(() => {
		const vals = values.length ? values : [0];
		const hi = Math.max(...vals);
		const lo = Math.min(...vals);
		const span = hi - lo || 1;
		const stepX = width / Math.max(1, vals.length - 1);
		return vals
			.map(
				(v, i) => `${(i * stepX).toFixed(1)},${(H - 2 - ((v - lo) / span) * (H - 4)).toFixed(1)}`
			)
			.join(' ');
	});
</script>

<svg {width} height={H} viewBox="0 0 {width} {H}" aria-hidden="true" class="shrink-0">
	<polyline
		points={pts}
		class="fill-none {danger ? 'stroke-status-danger' : 'stroke-brand-blue'}"
		stroke-width="1.5"
	/>
</svg>
