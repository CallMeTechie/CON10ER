<script lang="ts">
	import { MODULE_ICONS } from '#lib/scanmods.ts';

	let {
		module,
		size = 30,
		locked = false
	}: { module: string; size?: number; locked?: boolean } = $props();
	const Icon = $derived(MODULE_ICONS[module] ?? MODULE_ICONS.images!);
</script>

<span
	class="grid shrink-0 place-items-center rounded-[9px] {locked ? 'bg-chip-neutral' : 'bg-select'}"
	style="width:{size}px;height:{size}px"
	aria-hidden="true"
>
	<Icon
		class={locked ? 'text-[#98a2b3]' : 'text-brand-blue'}
		style="width:{Math.round(size * 0.52)}px;height:{Math.round(size * 0.52)}px"
		strokeWidth={2}
	/>
</span>
