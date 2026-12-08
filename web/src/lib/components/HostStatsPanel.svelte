<script lang="ts">
	import Meter from './Meter.svelte';
	import type { HostStats } from '#lib/api/client.ts';
	import { percentOf } from '#lib/environments.ts';
	import { formatUptime } from '#lib/hoststats.svelte.ts';
	import { formatBytes, formatNumber, m } from '#lib/i18n.ts';

	let { stats, failed }: { stats: HostStats | undefined; failed?: string } = $props();

	const units = $derived({ d: m.unit_days(), h: m.unit_hours(), min: m.unit_minutes() });
</script>

{#if stats}
	<div class="flex flex-col gap-3">
		<Meter label={m.host_stats_cpu()} percent={Math.min(100, Math.max(0, stats.cpuPercent))} />
		<Meter
			label={m.host_stats_memory()}
			percent={percentOf(stats.memoryUsedBytes, stats.memoryTotalBytes)}
			detail="{formatBytes(stats.memoryUsedBytes)} / {formatBytes(stats.memoryTotalBytes)}"
		/>
		<Meter
			label={m.host_stats_disk()}
			percent={percentOf(stats.diskUsedBytes, stats.diskTotalBytes)}
			detail="{formatBytes(stats.diskUsedBytes)} / {formatBytes(stats.diskTotalBytes)}"
		/>
		<p class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-ink-muted">
			<span>{m.host_stats_load({ load: formatNumber(stats.load1, 2) })}</span>
			<span>{m.host_stats_uptime({ uptime: formatUptime(stats.uptimeSeconds, units) })}</span>
		</p>
	</div>
{:else if failed}
	<p class="text-xs text-ink-faint">{m.host_stats_unavailable()}</p>
{:else}
	<p class="text-xs text-ink-faint">{m.host_stats_loading()}</p>
{/if}
