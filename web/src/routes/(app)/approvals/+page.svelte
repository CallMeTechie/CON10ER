<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import FourEyesPanel from '#lib/components/tenants/FourEyesPanel.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		actorKindLabel,
		approvalHref,
		approvalStatusLabel,
		approvalStatusTone,
		approvalSummary,
		connectionLabel,
		countdown,
		levelLabel,
		type ApprovalRequest
	} from '#lib/approvals.svelte.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	type View = 'open' | 'mine' | 'history' | 'rules';
	const tabs: TabItem[] = $derived([
		{ id: 'open', label: m.approval_tab_open() },
		{ id: 'mine', label: m.approval_tab_mine() },
		{ id: 'history', label: m.approval_tab_history() },
		// Four-eyes rules of the tenant (0.4.3, formerly Einstellungen › Freigaben).
		{ id: 'rules', label: m.v043_approval_tab_rules() }
	]);
	const requested = page.url.searchParams.get('view');
	let view = $state<View>(
		requested === 'mine' || requested === 'history' || requested === 'rules' ? requested : 'open'
	);
	let items = $state<ApprovalRequest[] | undefined>();
	let failure = $state('');
	let now = $state(Date.now());
	const ids = $derived(tabIds('approvals', view));

	useBreadcrumbs(() =>
		view === 'rules'
			? [{ label: m.approval_title(), href: '/approvals' }, { label: m.v043_approval_tab_rules() }]
			: [{ label: m.approval_title() }]
	);

	async function load() {
		if (view === 'rules') return;
		try {
			const query =
				view === 'open'
					? { status: 'open' as const }
					: view === 'mine'
						? { mine: true, limit: 200 }
						: { limit: 200 };
			const list = await call(api.GET('/approvals', { params: { query } }));
			items = view === 'history' ? list.filter((a) => a.status !== 'pending') : list;
			failure = '';
			void approvalSummary.refresh();
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 10000);

	$effect(() => {
		const t = setInterval(() => (now = Date.now()), 1000);
		return () => clearInterval(t);
	});

	function onTab(id: string) {
		items = undefined;
		const url = new URL(page.url.href);
		url.searchParams.set('view', id);
		void goto(url, { replace: true, shallow: true });
		void refresh();
	}
</script>

<svelte:head><title>{m.approval_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.approval_title()} subtitle={m.approval_subtitle()} />

	<Tabs
		items={tabs}
		bind:value={view}
		prefix="approvals"
		label={m.approval_views()}
		onchange={onTab}
	/>

	<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} class="flex flex-col gap-4">
		{#if view === 'rules'}
			<FourEyesPanel />
		{:else}
			{#if failure}
				<Notice kind="error" title={m.approval_load_failed()}>{failure}</Notice>
			{/if}
			<div class="card overflow-x-auto">
				{#if !items}
					{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
				{:else if items.length === 0}
					<p class="p-6 text-sm text-ink-muted">
						{view === 'open' ? m.approval_empty_open() : m.approval_empty()}
					</p>
				{:else}
					<table class="data-table min-w-[900px]">
						<caption class="sr-only">{m.approval_title()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.approval_col_title()}</th>
								<th scope="col">{m.approval_col_requested_by()}</th>
								<th scope="col">{m.approval_col_level()}</th>
								<th scope="col">{m.approval_col_status()}</th>
								<th scope="col">{m.approval_col_created()}</th>
								<th scope="col">{m.approval_col_expires()}</th>
							</tr>
						</thead>
						<tbody>
							{#each items as a (a.id)}
								<tr>
									<td>
										<a
											href={approvalHref(a.id)}
											class="font-semibold text-ink hover:text-brand-blue hover:underline"
										>
											{a.title}
										</a>
										<div class="text-xs text-ink-muted">
											{a.steps.map((s) => s.summary).join(' · ')}
										</div>
									</td>
									<td class="whitespace-nowrap">
										{a.requestedBy}
										<div class="text-xs text-ink-muted">
											{actorKindLabel(a.actorKind)} · {connectionLabel(a.connection)}
										</div>
									</td>
									<td class="whitespace-nowrap">
										{levelLabel(a.level)}
										<div class="text-xs text-ink-muted">
											{m.approval_progress({
												count: a.approvalCount,
												required: a.requiredApprovals
											})}
										</div>
									</td>
									<td>
										<span class="inline-flex flex-wrap items-center gap-2">
											<StatusChip
												small
												tone={approvalStatusTone(a.status)}
												label={approvalStatusLabel(a.status)}
											/>
											{#if a.canDecide}
												<StatusChip small tone="info" label={m.approval_your_turn()} />
											{/if}
										</span>
									</td>
									<td class="whitespace-nowrap">
										<time datetime={a.createdAt}>{formatDateTime(a.createdAt)}</time>
									</td>
									<td class="whitespace-nowrap tabular-nums">
										{#if a.status === 'pending'}
											<span title={formatDateTime(a.expiresAt)}>{countdown(a.expiresAt, now)}</span>
										{:else}–{/if}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				{/if}
			</div>
		{/if}
	</div>
</div>
