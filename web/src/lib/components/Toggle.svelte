<script lang="ts">
	/** On/off switch; the accessible name comes from `label` (visible or screen-reader only). */
	let {
		checked,
		label,
		showLabel = false,
		disabled = false,
		onchange
	}: {
		checked: boolean;
		label: string;
		showLabel?: boolean;
		disabled?: boolean;
		onchange: (on: boolean) => void;
	} = $props();
</script>

<button
	type="button"
	role="switch"
	aria-checked={checked}
	aria-label={showLabel ? undefined : label}
	{disabled}
	class="inline-flex items-center gap-2 rounded-md text-sm disabled:cursor-not-allowed disabled:opacity-50"
	onclick={() => onchange(!checked)}
>
	<span
		class="relative inline-block h-5 w-9 shrink-0 rounded-full transition-colors {checked
			? 'bg-brand-blue'
			: 'bg-dot-neutral'}"
		aria-hidden="true"
	>
		<span
			class="absolute top-0.5 size-4 rounded-full bg-white shadow transition-all {checked
				? 'left-[18px]'
				: 'left-0.5'}"
		></span>
	</span>
	{#if showLabel}<span>{label}</span>{/if}
</button>
