<script lang="ts">
	import { goto } from '$app/navigation';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { ownHosts } from '#lib/cloudenv.ts';
	import { ChevronDown } from '@lucide/svelte';
	import { page } from '$app/state';
	import ChartCard from '#lib/components/monitoring/ChartCard.svelte';
	import RangePicker from '#lib/components/monitoring/RangePicker.svelte';
	import Spark from '#lib/components/monitoring/Spark.svelte';
	import TimeChart from '#lib/components/monitoring/TimeChart.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { formatBytes, formatNumber, m } from '#lib/i18n.ts';
	import {
		axisLabels,
		formatClock,
		formatDuration,
		formatMbit,
		formatMemory,
		formatPercent,
		hostRanges,
		type MonitoringQuery,
		type RangeKey
	} from '#lib/monitoring.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { badgeKind, badgeLabel } from '#lib/runtimes.ts';
	import { session } from '#lib/session.svelte.ts';
	import { environmentSelection } from '#lib/shell.svelte.ts';

	useBreadcrumbs(() => [
		{ label: m.mon_title(), href: '/monitoring' },
		{ label: m.mon_tab_hosts() }
	]);

	let envs = $state<Environment[]>([]);
	let envId = $state(page.url.searchParams.get('host') ?? '');
	let range = $state<RangeKey>('24h');
	let data = $state<MonitoringQuery | undefined>();
	let failure = $state('');

	async function loadEnvs() {
		try {
			envs = ownHosts(await call(api.GET('/environments'))).filter((e) =>
				session.canEnv('environment:read', e.id)
			);
			if (!envs.length && meCloud()) {
				// CON10ER Cloud has no host figures; checks and status pages are there.
				await goto('/monitoring/uptime', { replace: true });
				return;
			}
			if (!envId || !envs.some((e) => e.id === envId)) {
				envId =
					envs.find((e) => e.id === environmentSelection.id)?.id ??
					envs.find((e) => e.status === 'online')?.id ??
					envs[0]?.id ??
					'';
			}
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	async function load() {
		if (!envId || !envs.length) {
			await loadEnvs();
			if (!envId) return;
		}
		try {
			data = await call(
				api.GET('/monitoring/query', { params: { query: { environmentId: envId, range } } })
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 60_000);

	// Reload when the host or range changes.
	let lastKey = '';
	$effect(() => {
		const key = `${envId}|${range}`;
		if (!envId || key === lastKey) return;
		const first = lastKey === '';
		lastKey = key;
		if (!first) {
			data = undefined;
			void refresh();
		}
		const url = new URL(page.url.href);
		if (url.searchParams.get('host') !== envId) {
			url.searchParams.set('host', envId);
			void goto(url, { replace: true, shallow: true });
		}
	});

	const env = $derived(envs.find((e) => e.id === envId));
	const envMeta = $derived(
		env ? [badgeLabel(badgeKind(env)), ...(env.labels ?? []).slice(0, 1)].join(' · ') : ''
	);
	const from = $derived(data ? new Date(data.from).getTime() : 0);
	const to = $derived(data ? new Date(data.to).getTime() : 0);
	const stepMs = $derived((data?.stepSeconds ?? 60) * 1000);
	const labels = $derived(data ? axisLabels(data.from, data.to, range) : []);
	const pts = $derived(data?.points ?? []);
	const t = (p: { at: string }) => new Date(p.at).getTime();
	const cur = $derived(data?.current);
	const sum = $derived(data?.summary);

	const memPct = (used: number, total: number) => (total > 0 ? (100 * used) / total : 0);
	const cpuRule = $derived(data?.thresholds.find((r) => r.metric === 'host_cpu'));
	const memRule = $derived(data?.thresholds.find((r) => r.metric === 'host_memory'));
	const diskRule = $derived(data?.thresholds.find((r) => r.metric === 'host_disk'));
	const gbPerDay = $derived(
		sum?.diskGrowthBytesPerDay != null ? sum.diskGrowthBytesPerDay / 1e9 : undefined
	);
	const containers = $derived(data?.containers ?? []);
	const top = $derived(containers[0]);
	const rangeText = $derived(
		range === '1h'
			? m.mon_avg_1h()
			: range === '24h'
				? m.mon_avg_24h()
				: range === '30d'
					? m.mon_avg_30d()
					: m.mon_avg_1y()
	);
</script>

<svelte:head><title>{m.mon_title()} · CON10ER</title></svelte:head>

{#if failure}<Notice kind="error" title={m.mon_load_failed()}>{failure}</Notice>{/if}

<div class="flex flex-wrap items-center justify-between gap-3">
	<label
		class="relative inline-flex h-9 cursor-pointer items-center gap-2 rounded-lg border border-line-strong bg-white px-3 text-sm font-semibold focus-within:outline-2 focus-within:outline-brand-blue"
	>
		<span class="sr-only">{m.mon_host()}</span>
		<span aria-hidden="true">{env?.name ?? '–'}</span>
		{#if envMeta}<span class="font-normal text-ink-muted" aria-hidden="true">{envMeta}</span>{/if}
		<ChevronDown class="size-3 text-ink-muted" strokeWidth={2.4} aria-hidden="true" />
		<select bind:value={envId} class="absolute inset-0 cursor-pointer opacity-0">
			{#each envs as e (e.id)}<option value={e.id}>{e.name}</option>{/each}
		</select>
	</label>
	<span class="flex flex-wrap items-center gap-2.5">
		<span class="text-xs text-ink-muted">{m.mon_data({ text: m.mon_retention() })}</span>
		<RangePicker bind:value={range} ranges={hostRanges} />
	</span>
</div>

<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_300px]">
	<div class="flex min-w-0 flex-col gap-4">
		{#if !data}
			<div class="card p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			{#if !pts.length}
				<Notice kind="info" title={m.mon_no_data_title()}>{m.mon_no_data()}</Notice>
			{/if}
			<div class="grid gap-4 md:grid-cols-2">
				<ChartCard
					title={m.mon_cpu()}
					value={cur ? formatPercent(cur.cpuPercent) : '–'}
					sub={sum && pts.length
						? m.mon_cpu_sub({
								avg: formatPercent(sum.cpuAvgPercent),
								max: formatPercent(sum.cpuMaxPercent),
								at: formatClock(sum.cpuMaxAt)
							})
						: undefined}
				>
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
						max={100}
						threshold={cpuRule?.threshold}
						{labels}
						label={m.mon_cpu()}
					/>
					{#if cpuRule}
						<span class="text-[11.5px] text-danger-ink">
							{m.mon_threshold({
								value: formatPercent(cpuRule.threshold),
								dur: formatDuration(cpuRule.durationSeconds)
							})}
						</span>
					{/if}
				</ChartCard>
				<ChartCard
					title={m.mon_ram()}
					value={cur ? formatPercent(memPct(cur.memoryBytes, cur.memoryLimitBytes)) : '–'}
					sub={sum && pts.length
						? m.mon_ram_sub({
								avg: formatPercent(memPct(sum.memoryAvgBytes, sum.memoryLimitBytes)),
								used: formatMemory(cur?.memoryBytes ?? sum.memoryAvgBytes),
								total: formatMemory(sum.memoryLimitBytes)
							})
						: undefined}
				>
					<TimeChart
						series={[
							{
								points: pts.map((p) => [t(p), memPct(p.memoryBytes, p.memoryLimitBytes)]),
								stroke: 'stroke-[#7c3aed]',
								fill: 'fill-[#7c3aed]/10'
							}
						]}
						{from}
						{to}
						step={stepMs}
						max={100}
						threshold={memRule?.threshold}
						{labels}
						label={m.mon_ram()}
					/>
				</ChartCard>
				<ChartCard
					title={m.mon_disk()}
					value={sum && sum.diskTotalBytes
						? formatPercent(memPct(sum.diskBytes, sum.diskTotalBytes))
						: '–'}
					sub={sum && sum.diskTotalBytes
						? m.mon_disk_sub({
								used: formatBytes(sum.diskBytes),
								total: formatBytes(sum.diskTotalBytes)
							}) +
							(gbPerDay != null && range !== '1h'
								? ' · ' +
									m.mon_disk_growth({
										value: `${gbPerDay >= 0 ? '+' : ''}${formatNumber(gbPerDay, 1)}`
									})
								: '')
						: undefined}
				>
					<TimeChart
						series={[
							{
								points: pts
									.filter((p) => p.diskTotalBytes > 0)
									.map((p) => [t(p), memPct(p.diskBytes, p.diskTotalBytes)]),
								stroke: 'stroke-[#0e7490]',
								fill: 'fill-[#0e7490]/10'
							}
						]}
						{from}
						{to}
						step={stepMs}
						max={100}
						threshold={diskRule?.threshold}
						{labels}
						label={m.mon_disk()}
					/>
				</ChartCard>
				<ChartCard
					title={m.mon_net()}
					value={cur
						? `${formatMbit(cur.netRxBytesPerSecond, false)} / ${formatMbit(cur.netTxBytesPerSecond)}`
						: '–'}
					sub={sum && pts.length
						? m.mon_net_sub({ max: formatMbit(sum.netMaxBytesPerSecond) })
						: undefined}
				>
					<TimeChart
						series={[
							{
								points: pts.map((p) => [t(p), p.netRxBytesPerSecond]),
								stroke: 'stroke-brand-blue'
							},
							{
								points: pts.map((p) => [t(p), p.netTxBytesPerSecond]),
								stroke: 'stroke-[#14b8a6]',
								width: 1.6
							}
						]}
						{from}
						{to}
						step={stepMs}
						{labels}
						label={m.mon_net()}
					/>
					<span class="flex gap-3 text-[11.5px] text-ink-muted">
						<span><b class="text-brand-blue">—</b> {m.mon_net_in()}</span>
						<span><b class="text-[#14b8a6]">—</b> {m.mon_net_out()}</span>
					</span>
				</ChartCard>
			</div>
			{#if session.canEnv('container:read', envId)}
				<section class="card overflow-hidden">
					<div
						class="flex items-center justify-between gap-3 border-b border-line px-[18px] py-3.5"
					>
						<div>
							<h2 class="font-display text-base font-bold">{m.mon_ranking()}</h2>
							<p class="mt-1 text-[13px] text-ink-muted">{env?.name} · {rangeText}</p>
						</div>
						{#if top}
							<a
								href="/containers/{encodeURIComponent(envId)}/{encodeURIComponent(
									top.container
								)}?tab=history"
								class="text-[13px] font-semibold text-brand-blue"
							>
								{m.mon_open({ name: top.container })}
							</a>
						{/if}
					</div>
					{#if containers.length}
						<div class="overflow-x-auto">
							<table class="data-table min-w-[640px]">
								<caption class="sr-only">{m.mon_ranking()}</caption>
								<thead>
									<tr>
										<th scope="col" class="w-[28%]">{m.mon_col_container()}</th>
										<th scope="col" class="w-[26%]">{m.mon_cpu()}</th>
										<th scope="col" class="w-[16%]">{m.mon_ram()}</th>
										<th scope="col" class="w-[16%]">{m.mon_net()}</th>
										<th scope="col" class="w-[14%]">{m.mon_col_restarts()}</th>
									</tr>
								</thead>
								<tbody>
									{#each containers.slice(0, 10) as c (c.container)}
										<tr>
											<th scope="row" class="font-normal tracking-normal normal-case">
												<a
													href="/containers/{encodeURIComponent(envId)}/{encodeURIComponent(
														c.container
													)}?tab=history"
													class="flex flex-col"
												>
													<b class="text-[13px] text-ink">{c.container}</b>
													{#if c.stack}<span class="text-xs text-ink-muted">{c.stack}</span>{/if}
												</a>
											</th>
											<td>
												<span class="flex items-center gap-2">
													<Spark
														values={c.cpuSpark}
														danger={c.restarts > 0 || c.cpuPercent >= 50}
													/>
													<b class="text-[13px]">{formatPercent(c.cpuPercent)}</b>
												</span>
											</td>
											<td class="text-[13px]">{formatMemory(c.memoryBytes)}</td>
											<td class="text-[13px]">{formatMbit(c.netBytesPerSecond)}</td>
											<td class="text-[13px] {c.restarts ? 'font-bold text-danger-ink' : ''}">
												{formatNumber(c.restarts)}
											</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{:else}
						<p class="px-[18px] py-4 text-sm text-ink-muted">{m.mon_ranking_empty()}</p>
					{/if}
				</section>
			{/if}
		{/if}
	</div>
	<LiveHelp
		text={m.mon_help_text()}
		bullets={[m.mon_help_b1(), m.mon_help_b2()]}
		handbook="monitoring/ueberblick"
		handbookLabel={m.mon_help_link()}
		question={m.mon_ai_q({ host: env?.name ?? 'kw-app-01' })}
		answer={m.mon_ai_a()}
		prompt={m.mon_ai_prompt({ host: env?.name ?? '' })}
	/>
</div>
