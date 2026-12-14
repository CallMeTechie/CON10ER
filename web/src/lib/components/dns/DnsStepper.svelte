<script lang="ts">
	import { Check } from '@lucide/svelte';
	import { m } from '#lib/i18n.ts';

	/** Steps of the DNS wizard: done ones get a check mark, the current one is blue. */
	let { current, labels }: { current: number; labels: string[] } = $props();
</script>

<ol
	aria-label={m.dns_steps_label()}
	class="flex items-center gap-2 overflow-x-auto rounded-xl border border-line bg-white px-[18px] py-3.5"
>
	{#each labels as label, i (i)}
		{@const n = i + 1}
		{#if i > 0}<li aria-hidden="true" class="h-px min-w-2.5 flex-1 bg-line-strong"></li>{/if}
		<li
			aria-current={n === current ? 'step' : undefined}
			class="flex items-center gap-2 text-[13px] whitespace-nowrap {n === current
				? 'font-bold text-brand-blue'
				: n < current
					? 'font-medium text-ink'
					: 'font-medium text-ink-muted'}"
		>
			<span
				class="grid size-6 flex-none place-items-center rounded-full text-xs font-bold {n ===
				current
					? 'bg-brand-blue text-white'
					: n < current
						? 'bg-chip-ok text-success-ink'
						: 'bg-[#f1f3f7] text-ink-muted'}"
			>
				{#if n < current}<Check class="size-3.5" strokeWidth={3} aria-hidden="true" /><span
						class="sr-only"
					>
						{m.dns_step_done()}
					</span>{:else}{n}{/if}
			</span>
			{label}
		</li>
	{/each}
</ol>
