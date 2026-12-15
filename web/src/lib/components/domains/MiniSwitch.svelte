<script lang="ts">
	/** Switch with a bold title and a muted second line, as in the proxy defaults. */
	let {
		checked,
		title,
		hint,
		disabled = false,
		onchange
	}: {
		checked: boolean;
		title: string;
		hint?: string;
		disabled?: boolean;
		onchange: (on: boolean) => void;
	} = $props();
	const id = $props.id();
</script>

<div class="flex items-start gap-3 text-[13px]">
	<button
		type="button"
		role="switch"
		aria-checked={checked}
		aria-labelledby="{id}-t"
		aria-describedby={hint ? `${id}-h` : undefined}
		{disabled}
		class="relative mt-0.5 inline-block h-[22px] w-10 flex-none rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-60 {checked
			? 'bg-brand-blue'
			: 'bg-line-strong'}"
		onclick={() => onchange(!checked)}
	>
		<span
			class="absolute top-[3px] size-4 rounded-full bg-white transition-all {checked
				? 'left-[21px]'
				: 'left-[3px]'}"
		></span>
	</button>
	<span class="flex flex-col gap-0.5">
		<b id="{id}-t">{title}</b>
		{#if hint}<span id="{id}-h" class="text-ink-muted">{hint}</span>{/if}
	</span>
</div>
