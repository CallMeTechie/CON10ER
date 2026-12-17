<script lang="ts">
	import { m } from '#lib/i18n.ts';
	import { rangeLabel, type RangeKey } from '#lib/monitoring.ts';

	let {
		value = $bindable(),
		ranges
	}: {
		value: RangeKey;
		ranges: RangeKey[];
	} = $props();
</script>

<div
	role="radiogroup"
	aria-label={m.mon_range_label()}
	class="inline-flex gap-0.5 rounded-[9px] bg-[#e9edf3] p-[3px]"
>
	{#each ranges as r (r)}
		<button
			type="button"
			role="radio"
			aria-checked={value === r}
			class="h-[30px] rounded-[7px] px-3 text-[13px] {value === r
				? 'bg-white font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]'
				: 'font-medium text-ink-muted hover:text-ink'}"
			onclick={() => (value = r)}
		>
			{rangeLabel(r)}
		</button>
	{/each}
</div>
