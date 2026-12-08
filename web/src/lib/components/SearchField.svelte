<script lang="ts">
	import { Search } from '@lucide/svelte';

	let {
		value = $bindable(''),
		label,
		placeholder
	}: { value?: string; label: string; placeholder?: string } = $props();
</script>

<label
	class="flex h-10 w-full items-center gap-2 rounded-lg border border-line bg-card px-3 text-ink-faint focus-within:outline-2 focus-within:outline-brand-blue sm:w-72"
>
	<Search class="size-4 shrink-0" aria-hidden="true" />
	<span class="sr-only">{label}</span>
	<input
		type="search"
		class="min-w-0 flex-1 bg-transparent text-sm text-ink outline-none"
		{placeholder}
		bind:value
	/>
</label>
