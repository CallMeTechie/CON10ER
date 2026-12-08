<script lang="ts">
	import type { Component } from 'svelte';

	let {
		label,
		value,
		icon,
		hint
	}: { label: string; value: string | number; icon: Component; hint?: string } = $props();
	const Icon = $derived(icon);
</script>

<div
	class="flex items-center gap-4 rounded-(--radius-card) border border-line bg-surface-raised p-4"
>
	<div class="grid size-11 place-items-center rounded-lg bg-brand-blue/30 text-brand-cyan">
		<Icon class="size-5" aria-hidden="true" />
	</div>
	<div>
		<div class="font-display text-2xl font-bold leading-tight">{value}</div>
		<div class="text-sm text-ink-muted">{label}</div>
		{#if hint}<div class="text-xs text-ink-muted/70">{hint}</div>{/if}
	</div>
</div>
