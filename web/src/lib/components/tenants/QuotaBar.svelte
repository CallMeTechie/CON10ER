<script lang="ts">
	import { formatBytes, formatNumber, m } from '#lib/i18n.ts';
	import { quotaPercent } from '#lib/tenants.ts';

	/**
	 * Usage against a quota: "214 GB von 500 GB" with a bar (amber from 80 %). Without a
	 * quota (0) the bar stays empty and the limit reads "–" or "unbegrenzt".
	 */
	let {
		label,
		used,
		quota,
		bytes = false,
		compact = false
	}: { label?: string; used: number; quota: number; bytes?: boolean; compact?: boolean } = $props();

	const fmt = (n: number) => (bytes ? formatBytes(n) : formatNumber(n));
	const percent = $derived(quotaPercent(used, quota));
	const tone = $derived(percent != null && percent >= 80 ? 'warn' : 'ok');
	const limit = $derived(quota > 0 ? fmt(quota) : compact ? '–' : m.ten_unlimited());
</script>

{#if compact}
	<div class="flex min-w-[110px] flex-col gap-1">
		<span class="text-xs"><b>{fmt(used)}</b> {m.ten_of()} {limit}</span>
		<progress
			class="qbar qbar-{tone}"
			max="100"
			value={percent ?? 0}
			aria-label={label ?? m.ten_storage()}
		></progress>
	</div>
{:else}
	<div class="flex flex-col gap-1.5">
		<div class="flex items-baseline justify-between gap-2 text-[13px]">
			<span class="text-ink-muted">{label}</span>
			<span><b>{fmt(used)}</b> <span class="text-ink-muted">{m.ten_of()} {limit}</span></span>
		</div>
		<progress class="qbar qbar-{tone}" max="100" value={percent ?? 0} aria-label={label}></progress>
	</div>
{/if}

<style>
	.qbar {
		display: block;
		width: 100%;
		height: 6px;
		border: 0;
		border-radius: 3px;
		background: #eef1f6;
		appearance: none;
		overflow: hidden;
	}
	.qbar::-webkit-progress-bar {
		background: #eef1f6;
		border-radius: 3px;
	}
	.qbar-ok::-webkit-progress-value {
		background: #1f4b99;
		border-radius: 3px;
	}
	.qbar-warn::-webkit-progress-value {
		background: #f59e0b;
		border-radius: 3px;
	}
	.qbar-ok::-moz-progress-bar {
		background: #1f4b99;
		border-radius: 3px;
	}
	.qbar-warn::-moz-progress-bar {
		background: #f59e0b;
		border-radius: 3px;
	}
</style>
