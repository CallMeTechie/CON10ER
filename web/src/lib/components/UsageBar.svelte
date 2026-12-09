<script lang="ts">
	import { formatNumber } from '#lib/i18n.ts';

	let {
		label,
		percent
	}: {
		label: string;
		/** 0–100; undefined shows "–" and an empty bar. */
		percent: number | undefined;
	} = $props();

	// Blue while fine, amber from 70 %, red from 85 %.
	const tone = $derived(
		percent == null ? 'ok' : percent >= 85 ? 'error' : percent >= 70 ? 'warn' : 'ok'
	);
	const text = $derived(percent == null ? '–' : `${formatNumber(percent)} %`);
</script>

<div class="flex flex-col gap-1">
	<div class="flex justify-between text-xs">
		<span class="text-ink-muted">{label}</span>
		<span class="font-semibold tabular-nums">{text}</span>
	</div>
	<!-- A native progress bar: the fill needs no inline style (CSP). -->
	<progress
		class="usage usage-{tone}"
		max="100"
		value={percent ?? 0}
		aria-label={label}
		aria-valuetext={text}
	></progress>
</div>

<style>
	.usage {
		display: block;
		width: 100%;
		height: 6px;
		border: 0;
		border-radius: 3px;
		overflow: hidden;
		appearance: none;
		background: var(--color-line-soft);
		--bar: var(--color-brand-blue);
	}
	.usage::-webkit-progress-bar {
		background: var(--color-line-soft);
		border-radius: 3px;
	}
	.usage::-webkit-progress-value {
		background: var(--bar);
		border-radius: 3px;
		transition: width 0.5s;
	}
	.usage::-moz-progress-bar {
		background: var(--bar);
		border-radius: 3px;
	}
	.usage-warn {
		--bar: var(--color-status-warning);
	}
	.usage-error {
		--bar: var(--color-status-danger);
	}
</style>
