<script lang="ts">
	import '#lib/runtime-pages.css';
	import type { Snippet } from 'svelte';
	import { m } from '#lib/i18n.ts';

	let { title, subtitle, actions }: { title: string; subtitle?: string; actions?: Snippet } =
		$props();
</script>

<div class="design-lh flex flex-wrap items-end justify-between gap-4">
	<div class="min-w-0">
		<div class="flex items-center gap-2.5">
			<h1 class="font-display text-[28px] leading-tight font-bold break-words">{title}</h1>
			<span class="rounded-md bg-chip-info px-2 py-0.5 text-xs whitespace-nowrap text-[#075985]">
				{m.swarm_badge()}
			</span>
		</div>
		{#if subtitle}<p class="mt-1.5 text-sm text-ink-muted">{subtitle}</p>{/if}
	</div>
	{#if actions}<div class="flex flex-wrap gap-2">{@render actions()}</div>{/if}
</div>
