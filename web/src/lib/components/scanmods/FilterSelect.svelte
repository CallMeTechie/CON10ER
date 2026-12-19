<script lang="ts">
	import type { Snippet } from 'svelte';
	import { ChevronDown } from '@lucide/svelte';

	/** Compact filter: "Label: value ▾" in one bordered pill (native select). */
	let {
		label,
		value = $bindable(),
		onchange,
		children
	}: {
		label: string;
		value: string;
		onchange?: () => void;
		children: Snippet;
	} = $props();
</script>

<label
	class="relative inline-flex h-[34px] items-center gap-1.5 rounded-lg border border-line-kbd bg-white pl-3 text-[13px] whitespace-nowrap focus-within:border-brand-blue"
>
	<span class="text-ink-muted">{label}:</span>
	<select
		class="h-full cursor-pointer appearance-none bg-transparent pr-8 font-semibold outline-none"
		bind:value
		{onchange}
	>
		{@render children()}
	</select>
	<ChevronDown
		class="pointer-events-none absolute right-2.5 size-3.5 text-ink-faint"
		aria-hidden="true"
	/>
</label>
