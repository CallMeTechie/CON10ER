<script lang="ts">
	import { Plus } from '@lucide/svelte';
	import Spark from '#lib/components/monitoring/Spark.svelte';
	import StatusDot from '#lib/components/monitoring/StatusDot.svelte';
	import UptimeCheckDialog from '#lib/components/monitoring/UptimeCheckDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { formatNumber, formatRelative, m } from '#lib/i18n.ts';
	import {
		formatAvailability,
		formatClock,
		formatDuration,
		formatShortDate,
		kindChip,
		uptimeStatusLabel,
		uptimeTone,
		type MonitoringIncident,
		type UptimeCheck
	} from '#lib/monitoring.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	useBreadcrumbs(() => [
		{ label: m.mon_title(), href: '/monitoring' },
		{ label: m.mon_tab_uptime() }
	]);

	let checks = $state<UptimeCheck[] | undefined>();
	let incidents = $state<MonitoringIncident[]>([]);
	let failure = $state('');
	let dialogOpen = $state(false);
	let editing = $state<UptimeCheck | undefined>();

	async function load() {
		try {
			[checks, incidents] = await Promise.all([
				call(api.GET('/monitoring/uptime-checks')),
				call(api.GET('/monitoring/incidents', { params: { query: { limit: 20 } } }))
			]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 30_000);
	const canManage = $derived(session.can('monitoring:manage'));

	const seconds = (from: string, to?: string) =>
		((to ? new Date(to).getTime() : Date.now()) - new Date(from).getTime()) / 1000;

	const second = $derived(
		[...new Set((checks ?? []).map((c) => c.secondEnvironmentName).filter(Boolean))].join(', ')
	);
	const shownIncidents = $derived(incidents.filter((i) => i.checkId).slice(0, 5));

	function probesText(c: UptimeCheck): string {
		return c.secondEnvironmentName ? `CON10ER + ${c.secondEnvironmentName}` : 'CON10ER';
	}

	function lastIncident(c: UptimeCheck): string {
		if (c.status === 'expiring') return m.mon_up_alarm_from({ days: c.tlsWarnDays });
		const i = c.lastIncident;
		if (!i) return '–';
		if (!i.endedAt) {
			return c.status === 'down'
				? m.mon_up_since_at({
						at: formatClock(i.startedAt),
						dur: formatDuration(seconds(i.startedAt))
					})
				: m.mon_up_running_since({ dur: formatDuration(seconds(i.startedAt)) });
		}
		return `${formatRelative(i.endedAt)}, ${formatDuration(seconds(i.startedAt, i.endedAt))}`;
	}

	function incidentDot(i: MonitoringIncident): string {
		if (i.endedAt) return 'bg-dot-neutral';
		return i.kind === 'down' ? 'bg-status-danger' : 'bg-status-warning';
	}

	function incidentLine(i: MonitoringIncident): string {
		if (!i.endedAt) {
			return [m.mon_since({ at: formatClock(i.startedAt) }), i.detail].filter(Boolean).join(' · ');
		}
		return [formatShortDate(i.startedAt), i.detail, m.mon_resolved()].filter(Boolean).join(' · ');
	}

	async function acknowledge(i: MonitoringIncident) {
		try {
			await call(
				api.POST('/monitoring/incidents/{incidentId}/acknowledge', {
					params: { path: { incidentId: i.id } }
				})
			);
			toasts.success(m.mon_ack_done());
			await refresh();
		} catch (err) {
			toasts.error(m.mon_ack_failed(), errorMessage(err));
		}
	}

	function edit(c?: UptimeCheck) {
		editing = c;
		dialogOpen = true;
	}
</script>

<svelte:head><title>{m.mon_tab_uptime()} · {m.mon_title()} · CON10ER</title></svelte:head>

{#if failure}<Notice kind="error" title={m.mon_load_failed()}>{failure}</Notice>{/if}

<section class="card overflow-hidden">
	<div
		class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-[18px] py-3.5"
	>
		<div>
			<h2 class="font-display text-lg font-bold">{m.mon_up_title()}</h2>
			<p class="mt-1 text-[13px] text-ink-muted">
				{second ? m.mon_up_desc_second({ hosts: second }) : m.mon_up_desc()}
			</p>
		</div>
		{#if canManage}
			<button type="button" class="btn btn-primary" onclick={() => edit()}>
				<Plus class="size-4" aria-hidden="true" />{m.mon_up_add()}
			</button>
		{/if}
	</div>
	{#if !checks}
		<div class="p-6"><Spinner label={m.common_loading()} /></div>
	{:else if !checks.length}
		<p class="px-[18px] py-5 text-sm text-ink-muted">{m.mon_up_empty()}</p>
	{:else}
		<div class="overflow-x-auto">
			<table class="data-table min-w-[1040px]">
				<caption class="sr-only">{m.mon_up_title()}</caption>
				<thead>
					<tr>
						<th scope="col" class="w-[22%]">{m.mon_up_col_check()}</th>
						<th scope="col">{m.mon_up_col_kind()}</th>
						<th scope="col">{m.mon_up_col_from()}</th>
						<th scope="col">{m.mon_up_col_latency()}</th>
						<th scope="col">{m.mon_up_col_30d()}</th>
						<th scope="col">{m.mon_up_col_status()}</th>
						<th scope="col">{m.mon_up_col_incident()}</th>
					</tr>
				</thead>
				<tbody>
					{#each checks as c (c.id)}
						<tr>
							<th scope="row" class="font-normal tracking-normal normal-case">
								<span class="flex flex-col">
									{#if canManage}
										<button
											type="button"
											class="text-left text-[13px] font-bold text-ink hover:underline"
											onclick={() => edit(c)}
										>
											{c.name}
										</button>
									{:else}
										<b class="text-[13px] text-ink">{c.name}</b>
									{/if}
									<span class="font-mono text-[11.5px] break-all text-ink">{c.target}</span>
								</span>
							</th>
							<td>
								<span
									class="rounded px-2 py-0.5 text-[11.5px] font-semibold uppercase {kindChip[
										c.kind
									]}"
								>
									{c.kind}
								</span>
							</td>
							<td class="text-[13px] whitespace-nowrap">{probesText(c)}</td>
							<td class="text-[13px]">
								{#if c.kind === 'tls'}
									{c.tlsDaysLeft != null ? m.mon_up_expires_in({ days: c.tlsDaysLeft }) : '–'}
								{:else if c.lastLatencyMs != null && c.status !== 'down'}
									<span class="flex items-center gap-2 whitespace-nowrap">
										<Spark values={c.latency24h} />
										{formatNumber(c.lastLatencyMs)} ms
									</span>
								{:else}
									–
								{/if}
							</td>
							<td class="text-[13px] font-semibold">
								{c.kind === 'tls' ? '–' : formatAvailability(c.availability30d)}
							</td>
							<td class="whitespace-nowrap">
								<StatusDot tone={uptimeTone(c.status)} label={uptimeStatusLabel(c.status)} />
							</td>
							<td class="text-[12.5px] whitespace-nowrap text-ink-muted">{lastIncident(c)}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</section>

<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_360px]">
	<section class="card flex flex-col px-[18px] py-4">
		<h2 class="font-display text-lg font-bold">{m.mon_incidents()}</h2>
		{#if !shownIncidents.length}
			<p class="mt-3 border-t border-line-soft pt-3 text-sm text-ink-muted">
				{m.mon_incidents_none()}
			</p>
		{/if}
		{#each shownIncidents as i (i.id)}
			<div class="mt-3 flex items-start gap-3 border-t border-line-soft pt-3">
				<span class="mt-1.5 size-[7px] shrink-0 rounded-full {incidentDot(i)}" aria-hidden="true"
				></span>
				<div class="flex min-w-0 flex-1 flex-col">
					<b class="text-[13px]">{i.title}</b>
					<span class="text-[13px] text-ink-muted">{incidentLine(i)}</span>
				</div>
				{#if !i.endedAt && canManage}
					{#if i.acknowledgedBy}
						<span class="text-xs text-ink-muted">{m.mon_acked_by({ name: i.acknowledgedBy })}</span>
					{:else}
						<button type="button" class="btn btn-neutral btn-sm" onclick={() => acknowledge(i)}>
							{m.mon_ack()}
						</button>
					{/if}
				{/if}
			</div>
		{/each}
	</section>
	<LiveHelp
		text={m.mon_up_help_text()}
		bullets={[m.mon_up_help_b1(), m.mon_up_help_b2()]}
		handbook="monitoring/uptime"
		handbookLabel={m.mon_up_help_link()}
		question={m.mon_up_ai_q()}
		answer={m.mon_up_ai_a()}
		prompt={m.mon_up_ai_q()}
	/>
</div>

<UptimeCheckDialog bind:open={dialogOpen} check={editing} onsaved={refresh} />
