<script lang="ts">
	import ChartCard from './ChartCard.svelte';
	import RangePicker from './RangePicker.svelte';
	import TimeChart from './TimeChart.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { formatBytes, formatNumber, m } from '#lib/i18n.ts';
	import {
		axisLabels,
		containerRanges,
		formatDayClock,
		formatMbit,
		formatMemory,
		formatPercent,
		rangeInLabel,
		type MonitoringEvent,
		type MonitoringQuery,
		type RangeKey
	} from '#lib/monitoring.ts';
	import { usePolling } from '#lib/polling.svelte.ts';

	/** Tab "Verlauf" of a container: resources and restarts over time with events (M32). */
	let { envId, name }: { envId: string; name: string } = $props();

	let range = $state<RangeKey>('7d');
	let data = $state<MonitoringQuery | undefined>();
	let failure = $state('');

	async function load() {
		try {
			data = await call(
				api.GET('/monitoring/query', {
					params: { query: { environmentId: envId, container: name, range } }
				})
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 60_000);
	let last = '';
	$effect(() => {
		const key = `${envId}|${name}|${range}`;
		if (key === last) return;
		const first = last === '';
		last = key;
		if (!first) {
			data = undefined;
			void refresh();
		}
	});

	const from = $derived(data ? new Date(data.from).getTime() : 0);
	const to = $derived(data ? new Date(data.to).getTime() : 0);
	const stepMs = $derived((data?.stepSeconds ?? 60) * 1000);
	const labels = $derived(data ? axisLabels(data.from, data.to, range) : []);
	const pts = $derived(data?.points ?? []);
	const t = (p: { at: string }) => new Date(p.at).getTime();
	const cur = $derived(data?.current);
	const limit = $derived(
		[...pts].reverse().find((p) => p.memoryLimitBytes > 0)?.memoryLimitBytes ?? 0
	);
	const restarts = $derived(data?.summary.restarts ?? 0);
	const cpuRule = $derived(data?.thresholds.find((r) => r.metric === 'container_cpu'));

	function eventDot(e: MonitoringEvent): string {
		switch (e.kind) {
			case 'restart':
			case 'oom':
				return 'bg-status-danger';
			case 'deploy':
				return 'bg-brand-blue';
			default:
				return 'bg-status-warning';
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="flex justify-end"><RangePicker bind:value={range} ranges={containerRanges} /></div>
	{#if failure}<Notice kind="error" title={m.mon_load_failed()}>{failure}</Notice>{/if}
	<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_300px]">
		<div class="flex min-w-0 flex-col gap-4">
			{#if !data}
				<div class="card p-6"><Spinner label={m.common_loading()} /></div>
			{:else}
				{#if !pts.length}
					<Notice kind="info" title={m.mon_no_data_title()}>{m.mon_no_data_container()}</Notice>
				{/if}
				<div class="grid gap-4 md:grid-cols-2">
					<ChartCard title={m.mon_cpu()} value={cur ? formatPercent(cur.cpuPercent) : '–'}>
						<TimeChart
							series={[
								{
									points: pts.map((p) => [t(p), p.cpuPercent]),
									stroke: 'stroke-brand-blue',
									fill: 'fill-brand-blue/10'
								}
							]}
							{from}
							{to}
							step={stepMs}
							threshold={cpuRule?.threshold}
							{labels}
							label={m.mon_cpu()}
						/>
					</ChartCard>
					<ChartCard title={m.mon_ram()} value={cur ? formatMemory(cur.memoryBytes) : '–'}>
						<TimeChart
							series={[
								{
									points: pts.map((p) => [t(p), p.memoryBytes]),
									stroke: 'stroke-[#7c3aed]',
									fill: 'fill-[#7c3aed]/10'
								}
							]}
							{from}
							{to}
							step={stepMs}
							max={limit ? limit * 1.15 : undefined}
							threshold={limit || undefined}
							thresholdTone="warning"
							{labels}
							label={m.mon_ram()}
						/>
						{#if limit}
							<span class="text-[11.5px] text-warning-ink">
								{m.mon_limit({ value: formatBytes(limit) })}
							</span>
						{/if}
					</ChartCard>
					<ChartCard
						title={m.mon_net()}
						value={cur ? formatMbit(cur.netRxBytesPerSecond + cur.netTxBytesPerSecond) : '–'}
					>
						<TimeChart
							series={[
								{
									points: pts.map((p) => [t(p), p.netRxBytesPerSecond + p.netTxBytesPerSecond]),
									stroke: 'stroke-brand-blue'
								}
							]}
							{from}
							{to}
							step={stepMs}
							{labels}
							label={m.mon_net()}
						/>
					</ChartCard>
					<ChartCard
						title={m.mon_restarts()}
						value={m.mon_restarts_in({ n: formatNumber(restarts), range: rangeInLabel(range) })}
					>
						<TimeChart
							bars={pts.map((p) => [t(p), p.restarts])}
							{from}
							{to}
							step={stepMs}
							height={60}
							{labels}
							label={m.mon_restarts()}
						/>
					</ChartCard>
				</div>
				<section class="card flex flex-col px-[18px] py-4">
					<h2 class="font-display text-lg font-bold">{m.mon_events()}</h2>
					{#each data.events as e, i (i)}
						<div
							class="flex items-center gap-4 border-b border-line-soft py-2 text-[13px] last:border-0"
						>
							<span class="w-[100px] shrink-0 font-mono text-xs text-ink-muted">
								{formatDayClock(e.at)}
							</span>
							<span class="size-[7px] shrink-0 rounded-full {eventDot(e)}" aria-hidden="true"
							></span>
							<span>{e.message}</span>
						</div>
					{:else}
						<p class="mt-2 text-sm text-ink-muted">{m.mon_events_none()}</p>
					{/each}
				</section>
			{/if}
		</div>
		<LiveHelp
			text={m.mon_ct_help_text()}
			bullets={[m.mon_ct_help_b1(), m.mon_ct_help_b2()]}
			handbook="monitoring/ueberblick#container"
			handbookLabel={m.mon_ct_help_link()}
			question={m.mon_ct_ai_q()}
			answer={m.mon_ct_ai_a()}
			prompt={m.mon_ct_ai_prompt({ name })}
		/>
	</div>
</div>
