<script lang="ts">
	import type { Snippet } from 'svelte';

	let {
		title,
		subtitle,
		actions,
		children
	}: { title: string; subtitle?: string; actions?: Snippet; children?: Snippet } = $props();
</script>

<div class="flex flex-wrap items-end justify-between gap-4">
	<div class="min-w-0">
		<h1 class="font-display text-[28px] leading-tight font-bold break-words">{title}</h1>
		{#if subtitle}<p class="mt-1.5 text-[15px] text-ink-muted">{subtitle}</p>{/if}
		{#if children}{@render children()}{/if}
	</div>
	{#if actions}<div class="flex flex-wrap gap-2.5">{@render actions()}</div>{/if}
</div>
