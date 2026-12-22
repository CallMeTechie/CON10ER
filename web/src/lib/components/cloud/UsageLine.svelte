<script lang="ts">
	import { usageText } from '#lib/cloud.svelte.ts';

	/** "Hosts   0 von 3" with a bar; orange when the limit is reached. */
	let { label, used, limit }: { label: string; used: number; limit: number } = $props();

	const full = $derived(limit >= 0 && used >= limit);
	const share = $derived(
		used <= 0 ? 0 : limit > 0 ? Math.min(100, Math.max(2, (used / limit) * 100)) : 100
	);
</script>

<div class="flex flex-col gap-1.5">
	<span class="flex items-baseline justify-between gap-3 text-[13px]">
		<span class="text-ink-muted">{label}</span>
		<b class="tabular-nums">{usageText(used, limit)}</b>
	</span>
	{#if limit >= 0}
		<div
			class="h-[7px] overflow-hidden rounded-full bg-line-soft"
			role="meter"
			aria-label={label}
			aria-valuemin={0}
			aria-valuemax={limit}
			aria-valuenow={Math.min(used, limit)}
			aria-valuetext={usageText(used, limit)}
		>
			<div
				class="h-full rounded-full {full ? 'bg-warning-ink' : 'bg-brand-blue'}"
				style="width:{share}%"
			></div>
		</div>
	{/if}
</div>
