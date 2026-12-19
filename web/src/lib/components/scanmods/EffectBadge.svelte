<script lang="ts">
	import { OctagonX } from '@lucide/svelte';
	import { effectLabel } from '#lib/scanmods.ts';
	import { m } from '#lib/i18n.ts';

	let { action, long = false }: { action: string | undefined; long?: boolean } = $props();
</script>

{#if action === 'block'}
	<span
		class="inline-flex items-center gap-1 rounded-full bg-chip-error px-2 py-0.5 text-[10px] font-bold tracking-[.04em] whitespace-nowrap text-danger-ink uppercase"
	>
		<OctagonX class="size-2.5" strokeWidth={2.6} aria-hidden="true" />{long
			? m.sm_blocks_deploy()
			: effectLabel('block')}
	</span>
{:else if action === 'warn'}
	<span
		class="inline-flex rounded-full bg-chip-warn px-2 py-0.5 text-[10px] font-bold tracking-[.04em] whitespace-nowrap text-[#92400e] uppercase"
	>
		{effectLabel('warn')}
	</span>
{:else}
	<span
		class="inline-flex rounded-full bg-chip-neutral px-2 py-0.5 text-[10px] font-bold tracking-[.04em] whitespace-nowrap text-ink-muted uppercase"
	>
		{effectLabel('show')}
	</span>
{/if}
