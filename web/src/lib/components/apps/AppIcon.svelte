<script lang="ts">
	import { iconClass } from '#lib/apps.ts';

	/**
	 * The tile icon of a template: its logo (an SVG of the signed catalog, checked by the
	 * server and shown as an image only, so it runs no script), otherwise up to three
	 * letters on its colour. A logo that fails to load falls back to the letters.
	 */
	let {
		text,
		color,
		logo,
		size = 'md'
	}: { text: string; color: string; logo?: string; size?: 'sm' | 'md' | 'lg' | 'xl' } = $props();
	const sizes = {
		sm: 'size-8 rounded-lg text-xs',
		md: 'size-[42px] rounded-[10px] text-sm',
		lg: 'size-12 rounded-xl text-base',
		xl: 'size-16 rounded-2xl text-xl'
	};
	const pads = { sm: 'p-1', md: 'p-[5px]', lg: 'p-1.5', xl: 'p-2' };
	let failed = $state('');
	const showLogo = $derived(!!logo && failed !== logo);
</script>

{#if showLogo}
	<span
		class="grid shrink-0 place-items-center border border-line bg-white {sizes[size]} {pads[size]}"
		aria-hidden="true"
	>
		<img
			src={logo}
			alt=""
			class="size-full object-contain"
			loading="lazy"
			decoding="async"
			draggable="false"
			onerror={() => (failed = logo ?? '')}
		/>
	</span>
{:else}
	<span
		class="grid shrink-0 place-items-center font-bold text-white {sizes[size]} {iconClass(color)}"
		aria-hidden="true"
	>
		{text}
	</span>
{/if}
