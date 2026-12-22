<script lang="ts">
	import { cloudHeld } from '#lib/cloud.svelte.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Lock, TerminalSquare } from '@lucide/svelte';
	import ContainerStats from '#lib/components/ContainerStats.svelte';
	import ContainerHistory from '#lib/components/monitoring/ContainerHistory.svelte';
	import ContainerTerminal from '#lib/components/ContainerTerminal.svelte';
	import ContainerActionsMenu from '#lib/components/ContainerActionsMenu.svelte';
	import ContainerInspect from '#lib/components/ContainerInspect.svelte';
	import ContainerOverview from '#lib/components/ContainerOverview.svelte';
	import FileBrowser from '#lib/components/FileBrowser.svelte';
	import LogViewer from '#lib/components/LogViewer.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import RemoveContainerDialog from '#lib/components/RemoveContainerDialog.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import {
		ApiFailure,
		api,
		call,
		errorMessage,
		type ContainerAction,
		type ContainerDetail,
		type Environment
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { ContainerStatsStream } from '#lib/container-stats.svelte.ts';
	import { composeService, recreateServices, runAction } from '#lib/container-ops.ts';
	import {
		actionApplies,
		actionLabel,
		actionPermission,
		healthLabel,
		stateLabel,
		stateTone
	} from '#lib/containers.ts';
	import { offers } from '#lib/cloudenv.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { formatUptime } from '#lib/hoststats.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { stackHref } from '#lib/stacks.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, formatNumber, formatRelative, m } from '#lib/i18n.ts';

	const envId = $derived(page.params.envId ?? '');
	const containerId = $derived(page.params.containerId ?? '');

	let container = $state<ContainerDetail | undefined>();
	let failure = $state('');
	let notFound = $state(false);
	let busy = $state(false);
	let recreating = $state(false);
	let removeOpen = $state(false);
	let host = $state<Environment | undefined>();
	const hostName = $derived(host?.name ?? '');
	/** Usage figures belong to a host; CON10ER Cloud has none to show. */
	const withStats = $derived(!host || offers(host, 'host_stats'));
	let hostAsked = $state(false);

	/** The managed stack the container's Compose project belongs to. */
	let stackId = $state<string | undefined>();
	const stackLink = $derived(stackId ? stackHref(stackId) : undefined);
	let stackLookup = '';
	$effect(() => {
		const name = container?.stack;
		const key = `${envId}/${name ?? ''}`;
		if (!name || !session.can('stack:read') || key === stackLookup) return;
		stackLookup = key;
		call(api.GET('/environments/{envId}/stacks', { params: { path: { envId } } }))
			.then((list) => (stackId = list.find((s) => s.managed && s.name === name)?.id))
			.catch(() => (stackId = undefined));
	});

	$effect(() => {
		const id = envId;
		call(api.GET('/environments/{envId}', { params: { path: { envId: id } } }))
			.then((e) => (host = e))
			.catch(() => (host = undefined))
			.finally(() => (hostAsked = true));
	});

	/** "Explain errors" in the log pane needs a configured assistant the user may use. */
	let assistantReady = $state(false);
	$effect(() => {
		if (!session.can('assistant:use')) return;
		call(api.GET('/assistant/status'))
			.then((st) => (assistantReady = st.enabled && st.chatConfigured))
			.catch(() => (assistantReady = false));
	});

	useBreadcrumbs(() => [
		{ label: m.nav_containers(), href: `/containers?env=${encodeURIComponent(envId)}` },
		...(container?.stack ? [{ label: container.stack, href: stackLink }] : []),
		{ label: container?.name ?? containerId }
	]);

	async function load() {
		try {
			container = await call(
				api.GET('/environments/{envId}/containers/{containerId}', {
					params: { path: { envId, containerId } }
				})
			);
			failure = '';
		} catch (err) {
			notFound = err instanceof ApiFailure && err.status === 404;
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 5_000);

	// Live statistics feed the KPI tiles and the statistics tab.
	const stats = new ContainerStatsStream();
	let pageVisible = $state(typeof document === 'undefined' || !document.hidden);
	const liveId = $derived(container?.id);
	const running = $derived(container?.state === 'running');
	$effect(() => {
		const id = liveId;
		if (!id || !hostAsked || !withStats) return;
		stats.reset();
		return stats.connect(envId, id, pageVisible && running);
	});

	const canLogs = $derived(session.can('container:logs'));
	const canExec = $derived(session.can('container:exec'));
	const canFiles = $derived(session.canEnv('file:read', envId));
	const canHistory = $derived(session.canEnv('container:read', envId));
	const tabs: TabItem[] = $derived([
		{ id: 'overview', label: m.tab_overview() },
		{
			id: 'logs',
			label: canLogs || !canExec ? m.ctr_tab_logs_terminal() : m.tab_terminal(),
			disabled: !canLogs && !canExec,
			note: canLogs || canExec ? undefined : m.tab_no_permission()
		},
		{
			id: 'files',
			label: m.tab_files(),
			disabled: !canFiles,
			note: canFiles ? undefined : m.tab_no_permission()
		},
		...(withStats
			? [
					{
						id: 'history',
						label: m.mon_tab_history(),
						disabled: !canHistory,
						note: canHistory ? undefined : m.tab_no_permission()
					}
				]
			: []),
		{ id: 'env', label: m.ctr_tab_env() },
		{ id: 'network', label: m.ctr_tab_network() },
		...(withStats ? [{ id: 'stats', label: m.tab_stats() }] : []),
		{ id: 'inspect', label: m.ctr_tab_inspect() }
	]);

	const requestedTab = page.url.searchParams.get('tab');
	const initialTab = requestedTab === 'terminal' ? 'logs' : requestedTab;
	let tab = $state(
		(initialTab === 'logs' && (session.can('container:logs') || session.can('container:exec'))) ||
			(initialTab === 'files' && session.canEnv('file:read', page.params.envId ?? '')) ||
			initialTab === 'stats' ||
			initialTab === 'history' ||
			initialTab === 'env' ||
			initialTab === 'network' ||
			initialTab === 'inspect'
			? initialTab
			: 'overview'
	);

	$effect(() => {
		if (!withStats && (tab === 'stats' || tab === 'history')) tab = 'overview';
	});

	function onTab(id: string) {
		const url = new URL(page.url.href);
		if (id === 'overview') url.searchParams.delete('tab');
		else url.searchParams.set('tab', id);
		if (id !== 'files') url.searchParams.delete('path');
		void goto(url, { replace: true, shallow: true });
	}

	/** Keeps the browsed directory in the URL, so reloads and links return to it. */
	function onFilesPath(p: string) {
		const url = new URL(page.url.href);
		url.searchParams.set('path', p);
		void goto(url, { replace: true, shallow: true });
	}

	const primary = $derived(
		container
			? (['start', 'restart', 'stop'] as const).filter(
					(a) => !cloudHeld() && session.can(actionPermission[a]) && actionApplies(a, container!)
				)
			: []
	);

	async function act(action: ContainerAction) {
		if (!container) return;
		busy = true;
		await runAction(envId, container, action);
		busy = false;
		await refresh();
	}

	/** Compose service of a container in a managed stack; recreating goes through Compose. */
	const service = $derived(composeService(container?.labels));
	const canRecreate = $derived(
		!!stackId && !!service && !container?.protected && session.canEnv('stack:deploy', envId)
	);

	async function recreate() {
		if (!container || !stackId || !service) return;
		const { name, stack } = container;
		recreating = true;
		try {
			const ok = await recreateServices(stackId, [service], false);
			if (!ok) {
				toasts.error(m.ctr_recreate_failed({ name }), m.op_failed_detail());
				return;
			}
			toasts.success(m.ctr_recreate_done({ name }));
			// The new container has a new ID: follow it.
			const list = await call(
				api.GET('/environments/{envId}/containers', { params: { path: { envId } } })
			);
			const next = list.find(
				(c) =>
					c.labels['com.docker.compose.project'] === stack &&
					c.labels['com.docker.compose.service'] === service &&
					c.name === name
			);
			if (next && next.id !== container.id) {
				await goto(
					`/containers/${encodeURIComponent(envId)}/${encodeURIComponent(next.id)}${page.url.search}`,
					{ replace: true }
				);
			}
			await refresh();
		} catch (err) {
			toasts.error(m.ctr_recreate_failed({ name }), errorMessage(err));
		} finally {
			recreating = false;
		}
	}

	const uptimeUnits = $derived({ d: m.unit_days(), h: m.unit_hours(), min: m.unit_minutes() });
	const uptime = $derived.by(() => {
		if (!container?.startedAt || container.state !== 'running') return '';
		const secs = (Date.now() - new Date(container.startedAt).getTime()) / 1000;
		return secs > 0 ? formatUptime(secs, uptimeUnits) : '';
	});

	// KPI tiles
	const last = $derived(running ? stats.last : undefined);
	const pct = (n: number) => `${formatNumber(n, n < 10 ? 1 : 0)} %`;
	const healthValue = $derived.by(() => {
		switch (container?.health) {
			case 'healthy':
				return m.ctr_health_ok();
			case 'unhealthy':
				return m.ctr_health_failing();
			case 'starting':
				return m.ctr_health_starting();
			default:
				return '–';
		}
	});
</script>

<svelte:document onvisibilitychange={() => (pageVisible = !document.hidden)} />

<svelte:head><title>{container?.name ?? containerId} · CON10ER</title></svelte:head>

{#snippet kpi(label: string, value: string, sub?: string, tone?: string)}
	<div class="rounded-(--radius-card) border border-line bg-card px-4 py-3.5">
		<div class="text-[11px] font-semibold tracking-[0.08em] text-ink-muted uppercase">{label}</div>
		<div class="mt-1 font-display text-xl font-bold tabular-nums {tone ?? ''}">
			{value}
			{#if sub}<span class="font-sans text-[13px] font-normal text-ink-muted">{sub}</span>{/if}
		</div>
	</div>
{/snippet}

{#snippet terminalPane(c: ContainerDetail)}
	{#if c.state === 'running'}
		<ContainerTerminal {envId} containerId={c.id} name={c.name} defaultUser={c.user ?? ''} />
	{:else}
		<div
			class="on-dark grid min-h-[560px] place-items-center rounded-(--radius-card) bg-term p-8 text-center text-term-ink"
		>
			<div>
				<TerminalSquare class="mx-auto size-8 text-brand-cyan" aria-hidden="true" />
				<p class="mt-3 font-semibold">{m.terminal_not_running()}</p>
				<p class="mt-1 text-sm text-term-muted">{m.terminal_not_running_hint()}</p>
			</div>
		</div>
	{/if}
{/snippet}

{#if !container}
	{#if failure}
		<Notice kind="error" title={notFound ? m.detail_not_found() : m.detail_load_failed()}>
			{failure}
			<a
				href="/containers?env={encodeURIComponent(envId)}"
				class="ml-1 font-semibold text-brand-blue underline"
			>
				{m.detail_back()}
			</a>
		</Notice>
	{:else}
		<Spinner label={m.common_loading()} />
	{/if}
{:else}
	<div class="flex flex-col gap-5">
		<div class="flex flex-wrap items-start justify-between gap-4">
			<div class="flex min-w-0 flex-col gap-2">
				<div class="flex flex-wrap items-center gap-3">
					<h1 class="font-display text-[28px] leading-tight font-bold break-all">
						{container.name}
					</h1>
					<StatusChip
						tone={container.health === 'unhealthy' ? 'warn' : stateTone(container)}
						label={container.health !== 'none'
							? `${stateLabel(container)} · ${healthLabel(container.health)}`
							: stateLabel(container)}
					/>
					{#if container.protected}
						<span
							class="inline-flex items-center gap-1 rounded-full bg-select px-2.5 py-1 text-[11px] font-semibold text-brand-blue"
						>
							<Lock class="size-3" aria-hidden="true" />
							{m.container_protected()}
						</span>
					{/if}
				</div>
				<div class="flex flex-wrap gap-x-[18px] gap-y-1 text-[13px] text-ink-muted">
					{#if container.stack}
						<span>
							{m.detail_stack()}
							{#if stackLink}
								<a href={stackLink} class="font-semibold text-brand-blue hover:underline">
									{container.stack}
								</a>
							{:else}
								<strong class="font-semibold text-ink">{container.stack}</strong>
							{/if}
						</span>
					{/if}
					{#if hostName && !shellData.cloudOnly}<span>{m.stack_host()} {hostName}</span>{/if}
					<span>
						{uptime ? m.ctr_up_since({ uptime }) : container.status}
						· {container.restartCount === 1
							? m.ctr_restarts_one()
							: m.ctr_restarts({ count: container.restartCount })}
					</span>
					<span class="font-mono">{container.image}</span>
				</div>
				{#if container.protected}
					<p class="text-[13px] text-ink-muted">{m.container_protected_hint()}</p>
				{/if}
			</div>
			<div class="flex flex-wrap items-center gap-2">
				{#each primary as a (a)}
					<button
						type="button"
						class="btn btn-secondary h-[38px] text-ink"
						disabled={busy || recreating}
						onclick={() => act(a)}
					>
						{actionLabel(a)}
					</button>
				{/each}
				{#if canRecreate}
					<button
						type="button"
						class="btn btn-secondary h-[38px] text-ink"
						disabled={busy || recreating}
						title={m.ctr_recreate_hint()}
						onclick={recreate}
					>
						{recreating ? m.ctr_recreating() : m.ctr_recreate()}
					</button>
				{/if}
				<ContainerActionsMenu
					{envId}
					{container}
					showDetailLinks={false}
					onaction={act}
					onremove={() => (removeOpen = true)}
				/>
			</div>
		</div>

		{#if failure}
			<Notice kind="warning" title={m.detail_refresh_failed()}>{failure}</Notice>
		{/if}

		<Tabs items={tabs} bind:value={tab} prefix="ct" label={m.detail_sections()} onchange={onTab} />

		{#if withStats && tab !== 'stats' && tab !== 'history'}
			<div class="grid grid-cols-2 gap-3 @main-lg:grid-cols-4">
				{@render kpi(m.stats_cpu(), last ? pct(last.cpu) : '–')}
				{@render kpi(
					m.ctr_kpi_memory(),
					last ? formatBytes(last.memUsed) : '–',
					last && last.memLimit > 0 ? `/ ${formatBytes(last.memLimit)}` : undefined
				)}
				{@render kpi(
					m.ctr_kpi_network(),
					last ? m.stats_rate({ value: formatBytes(Math.round(last.rxRate + last.txRate)) }) : '–'
				)}
				{@render kpi(
					m.ctr_kpi_health(),
					healthValue,
					container.health === 'none'
						? m.ctr_health_none()
						: container.healthCheckedAt
							? formatRelative(container.healthCheckedAt)
							: undefined,
					container.health === 'unhealthy' ? 'text-status-danger' : undefined
				)}
			</div>
		{/if}

		{#if tab === 'overview'}
			{@const ids = tabIds('ct', 'overview')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="0">
				<ContainerOverview {container} />
			</div>
		{:else if tab === 'logs'}
			{@const ids = tabIds('ct', 'logs')}
			<div
				id={ids.panel}
				role="tabpanel"
				aria-labelledby={ids.tab}
				tabindex="-1"
				class="grid grid-cols-[minmax(0,1fr)] gap-4 {canLogs && canExec
					? '@main-xl:grid-cols-2'
					: ''}"
			>
				{#if canLogs}
					<LogViewer
						{envId}
						containerId={container.id}
						name={container.name}
						assistant={assistantReady}
					/>
				{/if}
				{#if canExec}
					{@render terminalPane(container)}
				{/if}
			</div>
		{:else if tab === 'files'}
			{@const ids = tabIds('ct', 'files')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<FileBrowser
					target={{ kind: 'container', envId, id: container.id }}
					initialPath={page.url.searchParams.get('path') ?? '/'}
					onpathchange={onFilesPath}
				/>
			</div>
		{:else if tab === 'history'}
			{@const ids = tabIds('ct', 'history')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="0">
				<ContainerHistory {envId} name={container.name} />
			</div>
		{:else if tab === 'env' || tab === 'network'}
			{@const ids = tabIds('ct', tab)}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="0">
				<ContainerOverview {container} section={tab} />
			</div>
		{:else if tab === 'stats'}
			{@const ids = tabIds('ct', 'stats')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="0">
				<ContainerStats stream={stats} {running} />
			</div>
		{:else}
			{@const ids = tabIds('ct', 'inspect')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<ContainerInspect {envId} containerId={container.id} name={container.name} />
			</div>
		{/if}
	</div>

	<RemoveContainerDialog
		bind:open={removeOpen}
		{envId}
		{container}
		onremoved={() => goto(`/containers?env=${encodeURIComponent(envId)}`)}
	/>
{/if}
