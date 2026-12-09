<script lang="ts">
	import StatusChip from './StatusChip.svelte';
	import { scanHref, severityLabel, severityTone, worstSeverity, type ScanRun } from '#lib/jobs.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	/** Compact result of a scan: the most severe level with its count, linked to the scan. */
	let { scan, link = true }: { scan: ScanRun; link?: boolean } = $props();

	const worst = $derived(worstSeverity(scan.summary.bySeverity));
	const label = $derived(
		worst
			? m.scans_badge({ count: scan.summary.bySeverity[worst], severity: severityLabel(worst) })
			: m.scans_badge_clean()
	);
	const title = $derived(
		m.scans_badge_title({
			total: scan.summary.total,
			fixable: scan.summary.fixable,
			when: formatDateTime(scan.finishedAt ?? scan.startedAt)
		})
	);
</script>

{#if link}
	<a href={scanHref(scan.id)} class="inline-flex items-center gap-1.5 hover:underline" {title}>
		<StatusChip small tone={worst ? severityTone(worst) : 'ok'} {label} />
		{#if worst && scan.summary.total > scan.summary.bySeverity[worst]}
			<span class="text-xs text-ink-muted">
				{m.scans_badge_total({ total: scan.summary.total })}
			</span>
		{/if}
		<span class="sr-only">{title}</span>
	</a>
{:else}
	<span class="inline-flex items-center gap-1.5" {title}>
		<StatusChip small tone={worst ? severityTone(worst) : 'ok'} {label} />
		{#if worst && scan.summary.total > scan.summary.bySeverity[worst]}
			<span class="text-xs text-ink-muted">
				{m.scans_badge_total({ total: scan.summary.total })}
			</span>
		{/if}
	</span>
{/if}
