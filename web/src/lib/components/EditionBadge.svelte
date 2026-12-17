<script lang="ts">
	import { editionName, type Edition } from '#lib/license.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Marks something as part of an edition ("PRO", "PROVIDER"): next to a function that needs
	 * a licence, in the plan comparison and on the licence page. Reusable on every page.
	 */
	let {
		edition,
		title
	}: {
		edition: Edition;
		/** Tooltip; default "Gehört zur Edition …". */
		title?: string;
	} = $props();

	const tone: Record<Edition, string> = {
		community: 'bg-[#f1f3f7] text-[#344054]',
		pro: 'bg-[#eef2ff] text-[#3730a3]',
		provider: 'bg-[#fdf2e9] text-[#9a3412]',
		operator: 'bg-chip-ok text-success-ink'
	};
</script>

<span
	class="inline-flex items-center rounded px-[7px] py-0.5 text-[10.5px] font-bold tracking-[.05em] whitespace-nowrap uppercase {tone[
		edition
	]}"
	title={title ?? m.lic_badge_title({ edition: editionName(edition) })}
>
	{editionName(edition)}
</span>
