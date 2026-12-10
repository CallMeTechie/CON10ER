<script lang="ts">
	import type { HelpId } from '#lib/help.ts';
	import { helpPanel } from '#lib/helppanel.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/** The "?" next to a field label: opens the matching handbook section in the help panel. */
	let { id, label }: { id: HelpId; label: string } = $props();

	const active = $derived(helpPanel.open && helpPanel.source === id);
</script>

<button
	type="button"
	class="inline-grid size-[18px] shrink-0 place-items-center rounded-full border p-0 align-middle text-[11px] leading-none font-bold transition-colors
		{active
		? 'border-brand-blue bg-brand-blue text-white'
		: 'border-line-strong bg-white text-brand-blue hover:bg-select'}"
	aria-label={m.hb_help_for({ label })}
	aria-expanded={active}
	data-help={id}
	onclick={(e) => {
		e.preventDefault();
		e.stopPropagation();
		helpPanel.show(id);
	}}
>
	?
</button>
