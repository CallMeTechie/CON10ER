<script lang="ts">
	import { usageTone } from '#lib/environments.ts';
	import { formatNumber } from '#lib/i18n.ts';

	let {
		label,
		percent,
		detail,
		dark = false
	}: {
		label: string;
		/** 0–100; undefined shows an empty bar. */
		percent: number | undefined;
		/** Text next to the percentage, e.g. "3.1 GB / 8 GB". */
		detail?: string;
		dark?: boolean;
	} = $props();

	const bar: Record<string, string> = {
		ok: 'bg-dot-ok',
		warn: 'bg-status-warning',
		error: 'bg-status-danger'
	};
	const tone = $derived(usageTone(percent));
	const text = $derived(percent == null ? '–' : `${formatNumber(percent, percent < 10 ? 1 : 0)} %`);
</script>

<div class="flex flex-col gap-1.5">
	<div class="flex items-baseline justify-between gap-2 text-xs">
		<span class="label-caps">{label}</span>
		<span class="tabular-nums {dark ? 'text-term-ink' : 'text-ink'}">
			<span class="font-semibold">{text}</span>
			{#if detail}<span class={dark ? 'text-term-muted' : 'text-ink-faint'}> · {detail}</span>{/if}
		</span>
	</div>
	<div
		class="h-1.5 overflow-hidden rounded-full {dark ? 'bg-term-line' : 'bg-line-soft'}"
		role="meter"
		aria-label={label}
		aria-valuemin={0}
		aria-valuemax={100}
		aria-valuenow={percent == null ? undefined : Math.round(percent)}
		aria-valuetext={detail ? `${text}, ${detail}` : text}
	>
		{#if percent != null}
			<div
				class="h-full rounded-full transition-[width] duration-500 {bar[tone] ?? 'bg-dot-neutral'}"
				style="width:{percent}%"
			></div>
		{/if}
	</div>
</div>
