<script lang="ts">
	import { BookOpen } from '@lucide/svelte';
	import type { HelpId } from '#lib/help.ts';
	import { helpPanel } from '#lib/helppanel.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/** "Hilfe zu dieser Seite" in a page or dialog header. */
	let { id, compact = false }: { id: HelpId; compact?: boolean } = $props();

	const active = $derived(helpPanel.open && helpPanel.source === id);
</script>

<button
	type="button"
	class="inline-flex shrink-0 items-center gap-1.5 rounded-lg border font-semibold whitespace-nowrap text-brand-blue transition-colors
		{compact ? 'h-8 px-2.5 text-xs' : 'h-9 px-3 text-[13px]'}
		{active ? 'border-brand-blue bg-select' : 'border-line-strong bg-white hover:bg-select'}"
	aria-pressed={active}
	onclick={() => helpPanel.show(id)}
>
	<BookOpen class="size-4" aria-hidden="true" />
	{m.hb_page_help()}
</button>
