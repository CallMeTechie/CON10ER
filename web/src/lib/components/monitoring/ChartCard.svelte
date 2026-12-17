<script lang="ts">
	import type { Snippet } from 'svelte';

	/** A chart tile: title, big value on the right, a line of details, the chart. */
	let {
		title,
		value,
		sub,
		children
	}: { title: string; value: string; sub?: string; children: Snippet } = $props();
</script>

<section class="card flex min-w-0 flex-col gap-2 px-[18px] py-4">
	<div class="flex items-baseline justify-between gap-2">
		<h2 class="text-sm font-bold">{title}</h2>
		<span class="font-display text-xl font-bold tabular-nums">{value}</span>
	</div>
	{#if sub}<span class="text-xs text-ink-muted">{sub}</span>{/if}
	{@render children()}
</section>
