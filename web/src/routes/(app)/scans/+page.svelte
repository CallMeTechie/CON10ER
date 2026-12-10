<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { ChevronLeft, ChevronRight } from '@lucide/svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ScanPoliciesPanel from '#lib/components/ScanPoliciesPanel.svelte';
	import ScanBadge from '#lib/components/ScanBadge.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		jobHref,
		runDuration,
		scanHref,
		scannerLabel,
		scanStatusLabel,
		scanStatusTone,
		type ScanRun
	} from '#lib/jobs.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	// Tabs: results (default) and policies with exceptions (?tab=policies).
	const tab = $derived(page.url.searchParams.get('tab') === 'policies' ? 'policies' : 'results');
	const critical = $derived(shellData.counts.critical ?? 0);
	let createPolicy = $state(0);

	useBreadcrumbs(() =>
		tab === 'policies'
			? [{ label: m.scan2_crumb(), href: '/scans' }, { label: m.scan2_tab_policies_short() }]
			: [{ label: m.scans_title() }]
	);

	function tabHref(t: 'results' | 'policies'): string {
		const url = new URL(page.url.href);
		if (t === 'policies') url.searchParams.set('tab', 'policies');
		else url.searchParams.delete('tab');
		return url.pathname + url.search;
	}

	const PAGE_SIZE = 50;
	type Status = ScanRun['status'];

	let environments = $state<Environment[] | undefined>();
	let items = $state<ScanRun[] | undefined>();
	let total = $state(0);
	let failure = $state('');
	let imageQuery = $state(page.url.searchParams.get('image') ?? '');

	const envFilter = $derived(page.url.searchParams.get('env') ?? '');
	const statusFilter = $derived((page.url.searchParams.get('status') ?? '') as Status | '');
	const imageFilter = $derived(page.url.searchParams.get('image') ?? '');
	const offset = $derived(Math.max(0, Number(page.url.searchParams.get('offset') ?? 0) || 0));
	const envName = (id: string) => environments?.find((e) => e.id === id)?.name ?? id;

	async function load() {
		try {
			const [envs, p] = await Promise.all([
				environments ? Promise.resolve(environments) : call(api.GET('/environments')),
				call(
					api.GET('/scans', {
						params: {
							query: {
								environmentId: envFilter || undefined,
								status: statusFilter || undefined,
								image: imageFilter || undefined,
								limit: PAGE_SIZE,
								offset
							}
						}
					})
				)
			]);
			environments = envs;
			items = p.items;
			total = p.total;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 10_000);

	function setParams(next: Record<string, string>) {
		const url = new URL(page.url.href);
		for (const [k, v] of Object.entries(next)) {
			if (v) url.searchParams.set(k, v);
			else url.searchParams.delete(k);
		}
		if (!('offset' in next)) url.searchParams.delete('offset');
		items = undefined;
		void goto(url, { replace: true, reset: false }).then(refresh);
	}

	// Apply the image filter shortly after typing stops.
	$effect(() => {
		const q = imageQuery.trim();
		if (q === imageFilter) return;
		const t = setTimeout(() => setParams({ image: q }), 400);
		return () => clearTimeout(t);
	});

	const filtered = $derived(!!(envFilter || statusFilter || imageFilter));
</script>

<svelte:head><title>{m.scans_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.scans_title()} subtitle={m.scan2_subtitle()}>
		{#snippet actions()}
			{#if tab === 'policies' && session.can('scan:policy')}
				<button type="button" class="btn btn-primary" onclick={() => createPolicy++}>
					+ {m.scan2_policy_add()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>
	<nav aria-label={m.scan2_tabs_label()} class="-mt-1 flex gap-1 border-b border-line">
		<a
			href={tabHref('results')}
			aria-current={tab === 'results' ? 'page' : undefined}
			class="px-3.5 py-2.5 text-sm {tab === 'results'
				? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
				: 'font-medium text-ink-muted hover:text-ink'}"
		>
			{m.scan2_tab_results()}
			{#if critical > 0}
				<span
					class="ml-1 rounded-full bg-danger-strong px-[7px] py-px text-[11px] font-semibold text-white"
					title={m.scan2_critical_badge({ count: critical })}
				>
					{critical}
				</span>
			{/if}
		</a>
		<a
			href={tabHref('policies')}
			aria-current={tab === 'policies' ? 'page' : undefined}
			class="px-3.5 py-2.5 text-sm {tab === 'policies'
				? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
				: 'font-medium text-ink-muted hover:text-ink'}"
		>
			{m.scan2_tab_policies()}
		</a>
	</nav>

	{#if tab === 'policies'}
		<ScanPoliciesPanel createRequest={createPolicy} />
	{:else}
		<div class="flex flex-wrap items-end gap-3" role="group" aria-label={m.jobs_filters()}>
			<label class="flex flex-col gap-1.5 text-sm">
				<span class="font-medium">{m.jobs_col_host()}</span>
				<select
					class="input h-9 w-auto"
					value={envFilter}
					onchange={(e) => setParams({ env: e.currentTarget.value })}
				>
					<option value="">{m.jobs_filter_all_hosts()}</option>
					{#each environments ?? [] as e (e.id)}
						<option value={e.id}>{e.name}</option>
					{/each}
				</select>
			</label>
			<label class="flex flex-col gap-1.5 text-sm">
				<span class="font-medium">{m.jobs_col_status()}</span>
				<select
					class="input h-9 w-auto"
					value={statusFilter}
					onchange={(e) => setParams({ status: e.currentTarget.value })}
				>
					<option value="">{m.jobs_filter_all_statuses()}</option>
					{#each ['running', 'succeeded', 'failed'] as const as s (s)}
						<option value={s}>{scanStatusLabel(s)}</option>
					{/each}
				</select>
			</label>
			<SearchField
				bind:value={imageQuery}
				label={m.scans_filter_image()}
				placeholder={m.scans_filter_image_placeholder()}
			/>
			{#if filtered}
				<button
					type="button"
					class="btn btn-ghost h-9"
					onclick={() => {
						imageQuery = '';
						setParams({ env: '', status: '', image: '' });
					}}
				>
					{m.common_reset_filter()}
				</button>
			{/if}
		</div>

		{#if failure}
			<Notice kind="error" title={m.scans_load_failed()}>{failure}</Notice>
		{/if}

		<div class="card overflow-x-auto">
			{#if !items}
				{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
			{:else}
				<table class="data-table min-w-[1000px]">
					<caption class="sr-only">{m.scans_caption()}</caption>
					<thead>
						<tr>
							<th scope="col">{m.col_image()}</th>
							<th scope="col">{m.jobs_col_host()}</th>
							<th scope="col">{m.jobs_col_status()}</th>
							<th scope="col">{m.scans_col_findings()}</th>
							<th scope="col" class="text-right">{m.scans_col_fixable()}</th>
							<th scope="col">{m.scans_field_scanner()}</th>
							<th scope="col">{m.jobs_col_created()}</th>
							<th scope="col" class="text-right">{m.jobs_col_duration()}</th>
						</tr>
					</thead>
					<tbody>
						{#each items as s (s.id)}
							<tr>
								<td class="max-w-80">
									<a
										href={scanHref(s.id)}
										class="block truncate font-mono text-[13px] font-semibold text-ink hover:text-brand-blue hover:underline"
										title={s.image}
									>
										{s.image}
									</a>
								</td>
								<td class="whitespace-nowrap">{envName(s.environmentId)}</td>
								<td>
									<span title={s.error}>
										<StatusChip
											small
											tone={scanStatusTone(s.status)}
											label={scanStatusLabel(s.status)}
										/>
									</span>
								</td>
								<td>
									{#if s.status === 'succeeded'}
										<ScanBadge scan={s} />
									{:else if s.status === 'failed'}
										<span class="line-clamp-2 max-w-72 text-xs text-danger-ink" title={s.error}>
											{s.error ?? '–'}
										</span>
									{:else if s.jobId}
										<a href={jobHref(s.jobId)} class="text-xs text-brand-blue hover:underline">
											{m.scans_view_job()}
										</a>
									{/if}
								</td>
								<td class="text-right tabular-nums">
									{s.status === 'succeeded' ? s.summary.fixable : '–'}
								</td>
								<td class="whitespace-nowrap">{scannerLabel(s.scanner)}</td>
								<td class="whitespace-nowrap text-ink-muted">
									<time datetime={s.startedAt} title={formatDateTime(s.startedAt)}>
										{formatRelative(s.startedAt)}
									</time>
								</td>
								<td class="text-right whitespace-nowrap tabular-nums">{runDuration(s)}</td>
							</tr>
						{:else}
							<tr>
								<td colspan="8" class="py-10 text-center text-ink-muted">
									{filtered ? m.scans_no_match() : m.scans_empty()}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
				<div
					class="flex flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
				>
					<span>
						{m.scans_range({
							from: items.length ? offset + 1 : 0,
							to: offset + items.length,
							total
						})}
					</span>
					<div class="flex gap-2">
						<button
							type="button"
							class="btn btn-secondary btn-sm"
							disabled={offset === 0}
							onclick={() => setParams({ offset: String(Math.max(0, offset - PAGE_SIZE)) })}
						>
							<ChevronLeft class="size-3.5" aria-hidden="true" />{m.scans_prev()}
						</button>
						<button
							type="button"
							class="btn btn-secondary btn-sm"
							disabled={offset + items.length >= total}
							onclick={() => setParams({ offset: String(offset + PAGE_SIZE) })}
						>
							{m.scans_next()}<ChevronRight class="size-3.5" aria-hidden="true" />
						</button>
					</div>
				</div>
			{/if}
		</div>
	{/if}
</div>
