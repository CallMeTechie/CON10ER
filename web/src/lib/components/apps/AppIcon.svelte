<script lang="ts">
	import { iconClass } from '#lib/apps.ts';

	/** The tile icon of a template: up to three letters on its colour. */
	let {
		text,
		color,
		size = 'md'
	}: { text: string; color: string; size?: 'sm' | 'md' | 'lg' } = $props();
	const sizes = {
		sm: 'size-8 rounded-lg text-xs',
		md: 'size-[42px] rounded-[10px] text-sm',
		lg: 'size-12 rounded-xl text-base'
	};
</script>

<span
	class="grid shrink-0 place-items-center font-bold text-white {sizes[size]} {iconClass(color)}"
	aria-hidden="true"
>
	{text}
</span>
