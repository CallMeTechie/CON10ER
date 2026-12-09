<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Lock, Play, RotateCw, Square, TerminalSquare } from '@lucide/svelte';
	import ContainerStats from '#lib/components/ContainerStats.svelte';
	import ContainerTerminal from '#lib/components/ContainerTerminal.svelte';
	import ContainerActionsMenu from '#lib/components/ContainerActionsMenu.svelte';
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
		type ContainerDetail
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { runAction } from '#lib/container-ops.ts';
	import {
		actionApplies,
		actionLabel,
		actionPermission,
		healthLabel,
		stateLabel,
		stateTone
	} from '#lib/containers.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { stackHref } from '#lib/stacks.ts';
	import { formatRelative, m } from '#lib/i18n.ts';

	const envId = $derived(page.params.envId ?? '');
	const containerId = $derived(page.params.containerId ?? '');

	let container = $state<ContainerDetail | undefined>();
	let failure = $state('');
	let notFound = $state(false);
	let busy = $state(false);
	let removeOpen = $state(false);

	/** Link to the stack page when the container's Compose project is a managed stack. */
	let stackLink = $state<string | undefined>();
	let stackLookup = '';
	$effect(() => {
		const name = container?.stack;
		const key = `${envId}/${name ?? ''}`;
		if (!name || !session.can('stack:read') || key === stackLookup) return;
		stackLookup = key;
		call(api.GET('/environments/{envId}/stacks', { params: { path: { envId } } }))
			.then((list) => {
				const id = list.find((s) => s.managed && s.name === name)?.id;
				stackLink = id ? stackHref(id) : undefined;
			})
			.catch(() => (stackLink = undefined));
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

	const canLogs = $derived(session.can('container:logs'));
	const canExec = $derived(session.can('container:exec'));
	const canFiles = $derived(session.canEnv('file:read', envId));
	const tabs: TabItem[] = $derived([
		{ id: 'overview', label: m.tab_overview() },
		{
			id: 'logs',
			label: m.tab_logs(),
			disabled: !canLogs,
			note: canLogs ? undefined : m.tab_no_permission()
		},
		{ id: 'stats', label: m.tab_stats() },
		{
			id: 'terminal',
			label: m.tab_terminal(),
			disabled: !canExec,
			note: canExec ? undefined : m.tab_no_permission()
		},
		{
			id: 'files',
			label: m.tab_files(),
			disabled: !canFiles,
			note: canFiles ? undefined : m.tab_no_permission()
		}
	]);

	const requestedTab = page.url.searchParams.get('tab');
	let tab = $state(
		(requestedTab === 'logs' && session.can('container:logs')) ||
			(requestedTab === 'terminal' && session.can('container:exec')) ||
			(requestedTab === 'files' && session.canEnv('file:read', page.params.envId ?? '')) ||
			requestedTab === 'stats'
			? requestedTab
			: 'overview'
	);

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
					(a) => session.can(actionPermission[a]) && actionApplies(a, container!)
				)
			: []
	);
	const primaryIcons = { start: Play, restart: RotateCw, stop: Square };

	async function act(action: ContainerAction) {
		if (!container) return;
		busy = true;
		await runAction(envId, container, action);
		busy = false;
		await refresh();
	}
</script>

<svelte:head><title>{container?.name ?? containerId} · CON10ER</title></svelte:head>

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
				<div class="flex flex-wrap gap-x-5 gap-y-1 text-[13px] text-ink-muted">
					{#if container.stack}<span>
							{m.detail_stack()}
							{#if stackLink}
								<a href={stackLink} class="font-semibold text-brand-blue hover:underline">
									{container.stack}
								</a>
							{:else}
								<strong class="font-semibold text-ink">{container.stack}</strong>
							{/if}
						</span>{/if}
					{#if container.status !== container.state}<span>{container.status}</span>{/if}
					{#if container.state === 'running' && container.startedAt}
						<span>{m.detail_started({ when: formatRelative(container.startedAt) })}</span>
					{/if}
					<span>{m.detail_restarts({ count: container.restartCount })}</span>
					<span class="font-mono">{container.image}</span>
				</div>
				{#if container.protected}
					<p class="text-[13px] text-ink-muted">{m.container_protected_hint()}</p>
				{/if}
			</div>
			<div class="flex flex-wrap items-center gap-2">
				{#each primary as a (a)}
					{@const Icon = primaryIcons[a]}
					<button
						type="button"
						class="btn btn-secondary h-[38px] text-ink"
						disabled={busy}
						onclick={() => act(a)}
					>
						<Icon class="size-4" aria-hidden="true" />
						{actionLabel(a)}
					</button>
				{/each}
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

		{#if tab === 'overview'}
			{@const ids = tabIds('ct', 'overview')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="0">
				<ContainerOverview {container} />
			</div>
		{:else if tab === 'logs'}
			{@const ids = tabIds('ct', 'logs')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="0">
				<LogViewer {envId} containerId={container.id} name={container.name} />
			</div>
		{:else if tab === 'stats'}
			{@const ids = tabIds('ct', 'stats')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="0">
				<ContainerStats
					{envId}
					containerId={container.id}
					running={container.state === 'running'}
				/>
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
		{:else}
			{@const ids = tabIds('ct', 'terminal')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				{#if container.state === 'running'}
					<ContainerTerminal {envId} containerId={container.id} name={container.name} />
				{:else}
					<div
						class="on-dark grid min-h-60 place-items-center rounded-(--radius-card) bg-term p-8 text-center text-term-ink"
					>
						<div>
							<TerminalSquare class="mx-auto size-8 text-brand-cyan" aria-hidden="true" />
							<p class="mt-3 font-semibold">{m.terminal_not_running()}</p>
							<p class="mt-1 text-sm text-term-muted">{m.terminal_not_running_hint()}</p>
						</div>
					</div>
				{/if}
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
