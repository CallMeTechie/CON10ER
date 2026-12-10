<script lang="ts">
	import { m } from '#lib/i18n.ts';

	let {
		used,
		limit,
		compact = false,
		barOnly = false
	}: {
		used: number;
		limit: number;
		/** The small meter of the chat header (11 px text, 5 px bar). */
		compact?: boolean;
		/** Only the bar (the numbers are shown by the caller). */
		barOnly?: boolean;
	} = $props();

	const full = $derived(used >= limit);
	const text = $derived(m.asst2_of({ used, limit }));
</script>

<div class="flex flex-col {compact ? 'w-[150px] gap-1' : 'gap-1.5'}" data-testid="action-meter">
	<div
		class="flex justify-between gap-2 {compact ? 'text-[11px] text-ink-muted' : 'text-[13px]'}"
		class:hidden={barOnly}
	>
		<span class={compact ? '' : 'text-ink-muted'}>{m.asst2_actions_today()}</span>
		{#if compact}
			<b class="font-semibold text-ink tabular-nums">{text}</b>
		{:else}
			<span class="tabular-nums">{text}</span>
		{/if}
	</div>
	<!-- A native progress bar: the fill needs no inline style (CSP). -->
	<progress
		class="meter {compact ? 'meter-sm' : ''} {full ? 'meter-full' : ''}"
		max={Math.max(limit, 1)}
		value={Math.min(used, limit)}
		aria-label={m.asst2_actions_today()}
		aria-valuetext={text}
	></progress>
</div>

<style>
	.meter {
		display: block;
		width: 100%;
		height: 6px;
		border: 0;
		border-radius: 3px;
		overflow: hidden;
		appearance: none;
		background: #eef1f6;
		--bar: var(--color-brand-blue);
	}
	.meter-sm {
		height: 5px;
	}
	.meter::-webkit-progress-bar {
		background: #eef1f6;
		border-radius: 3px;
	}
	.meter::-webkit-progress-value {
		background: var(--bar);
		border-radius: 3px;
	}
	.meter::-moz-progress-bar {
		background: var(--bar);
		border-radius: 3px;
	}
	.meter-full {
		--bar: var(--color-status-danger);
	}
</style>
