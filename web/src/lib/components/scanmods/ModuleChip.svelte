<script lang="ts">
	import { MODULE_ICONS, moduleShort } from '#lib/scanmods.ts';

	let { module }: { module: string } = $props();
	const Icon = $derived(MODULE_ICONS[module] ?? MODULE_ICONS.images!);
</script>

<span
	class="inline-flex items-center gap-[5px] rounded-md border border-line bg-[#f4f6fa] py-0.5 pr-2 pl-1.5 text-[11.5px] font-semibold whitespace-nowrap text-[#344054]"
>
	<Icon class="size-3 text-brand-blue" strokeWidth={2.2} aria-hidden="true" />{moduleShort(module)}
</span>
