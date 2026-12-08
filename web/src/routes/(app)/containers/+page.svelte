<script lang="ts">
	import { envStatusReason } from '#lib/environments.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Lock, Play, RotateCw, Search, Square } from '@lucide/svelte';
	import ContainerActionsMenu from '#lib/components/ContainerActionsMenu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import RemoveContainerDialog from '#lib/components/RemoveContainerDialog.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import {
		api,
		call,
		errorMessage,
		type ContainerAction,
		type ContainerSummary,
		type Environment
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { runAction, runBulkAction } from '#lib/container-ops.ts';
	import {
		actionApplies,
		actionPermission,
		formatPorts,
		healthLabel,
		healthTone,
		matchesState,
		stateLabel,
		stateTone,
		type StateFilter
	} from '#lib/containers.ts';
	import { envStatusLabel } from '#lib/environments.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_containers() }]);

	let environments = $state<Environment[] | undefined>();
	let containers = $state<ContainerSummary[] | undefined>();
	let failure = $state('');
	let query = $state('');
	let stateFilter = $state<StateFilter>('all');
	let selected = $state<Set<string>>(new Set());
	let busy = $state(false);
	let removeTarget = $state<ContainerSummary | undefined>();
	let removeOpen = $state(false);

	const envId = $derived(
		page.url.searchParams.get('env') ??
			(environments?.find((e) => e.status === 'online') ?? environments?.[0])?.id ??
			''
	);
	const env = $derived(environments?.find((e) => e.id === envId));

	async function load() {
		try {
			// The host list is refreshed too, so that hosts coming online become selectable.
			environments = await call(api.GET('/environments'));
			if (!envId || (env && env.status !== 'online')) {
				containers = [];
				failure = '';
				return;
			}
			const list = await call(
				api.GET('/environments/{envId}/containers', {
					params: { path: { envId }, query: { all: true } }
				})
			);
			containers = list.sort((a, b) => a.name.localeCompare(b.name));
			// Drop selections of containers that are gone.
			const ids = new Set(list.map((c) => c.id));
			if ([...selected].some((id) => !ids.has(id))) {
				selected = new Set([...selected].filter((id) => ids.has(id)));
			}
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 5_000);

	function pickEnv(id: string) {
		containers = undefined;
		selected = new Set();
		const url = new URL(page.url.href);
		url.searchParams.set('env', id);
		void goto(url, { replace: true, reset: false }).then(refresh);
	}

	const filters: { id: StateFilter; label: () => string }[] = [
		{ id: 'all', label: m.filter_all },
		{ id: 'running', label: m.filter_running },
		{ id: 'stopped', label: m.filter_stopped },
		{ id: 'paused', label: m.filter_paused },
		{ id: 'problem', label: m.filter_problem }
	];

	const counts = $derived(
		Object.fromEntries(
			filters.map((f) => [f.id, (containers ?? []).filter((c) => matchesState(c, f.id)).length])
		) as Record<StateFilter, number>
	);

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (containers ?? []).filter(
			(c) =>
				matchesState(c, stateFilter) &&
				(!q ||
					c.name.toLowerCase().includes(q) ||
					c.image.toLowerCase().includes(q) ||
					(c.stack ?? '').toLowerCase().includes(q) ||
					c.id.startsWith(q))
		);
	});

	const selectedVisible = $derived(visible.filter((c) => selected.has(c.id)));
	const allSelected = $derived(visible.length > 0 && selectedVisible.length === visible.length);

	function toggleAll() {
		selected = allSelected ? new Set() : new Set(visible.map((c) => c.id));
	}

	function toggle(id: string) {
		const next = new Set(selected);
		if (next.has(id)) next.delete(id);
		else next.add(id);
		selected = next;
	}

	const bulkActions = $derived(
		(['start', 'restart', 'stop'] as const).filter((a) => session.can(actionPermission[a]))
	);
	/** Selection only makes sense when the user may run at least one bulk action. */
	const selectable = $derived(bulkActions.length > 0);
	const bulkIcons = { start: Play, restart: RotateCw, stop: Square };
	const bulkLabels = { start: m.action_start, restart: m.action_restart, stop: m.action_stop };

	async function bulk(action: ContainerAction) {
		const targets = selectedVisible.filter((c) => actionApplies(action, c));
		busy = true;
		await runBulkAction(envId, targets, action, selectedVisible.length - targets.length);
		busy = false;
		selected = new Set();
		await refresh();
	}

	async function single(c: ContainerSummary, action: ContainerAction) {
		await runAction(envId, c, action);
		await refresh();
	}

	function askRemove(c: ContainerSummary) {
		removeTarget = c;
		removeOpen = true;
	}
</script>

<svelte:head><title>{m.nav_containers()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader
		title={m.nav_containers()}
		subtitle={containers
			? m.containers_subtitle({ count: containers.length, host: env?.name ?? '' })
			: undefined}
	/>

	<div class="flex flex-wrap items-center gap-3">
		{#if environments && environments.length > 1}
			<label class="flex items-center gap-2 text-sm">
				<span class="font-medium">{m.containers_host()}</span>
				<select
					class="input h-9 w-auto"
					value={envId}
					onchange={(e) => pickEnv(e.currentTarget.value)}
				>
					{#each environments as e (e.id)}
						<option value={e.id} disabled={e.status !== 'online' && e.id !== envId}>
							{e.name}{e.status !== 'online' ? ` (${envStatusLabel(e)})` : ''}
						</option>
					{/each}
				</select>
			</label>
			{#if environments.some((e) => e.status !== 'online')}
				<span class="text-xs text-ink-faint">{m.containers_host_unavailable_hint()}</span>
			{/if}
		{/if}
		<label
			class="flex h-10 w-full items-center gap-2 rounded-lg border border-line bg-card px-3 text-ink-faint focus-within:outline-2 focus-within:outline-brand-blue sm:w-72"
		>
			<Search class="size-4 shrink-0" aria-hidden="true" />
			<span class="sr-only">{m.containers_filter_label()}</span>
			<input
				type="search"
				class="min-w-0 flex-1 bg-transparent text-sm text-ink outline-none"
				placeholder={m.containers_filter_placeholder()}
				bind:value={query}
			/>
		</label>
		<div role="group" aria-label={m.containers_state_filter()} class="flex flex-wrap gap-1.5">
			{#each filters as f (f.id)}
				<button
					type="button"
					class="h-9 rounded-full border px-3 text-[13px] font-semibold transition-colors
						{stateFilter === f.id
						? 'border-select-line bg-select text-brand-blue'
						: 'border-line bg-card text-ink-muted hover:text-ink'}"
					aria-pressed={stateFilter === f.id}
					onclick={() => (stateFilter = f.id)}
				>
					{f.label()}
					{#if containers}<span class="ml-1 font-medium tabular-nums">{counts[f.id]}</span>{/if}
				</button>
			{/each}
		</div>
	</div>

	{#if selectedVisible.length > 0 && selectable}
		<div
			class="on-dark flex flex-wrap items-center gap-3 rounded-[10px] bg-brand-anthracite px-4 py-2.5 text-sm text-brand-light"
			role="region"
			aria-label={m.bulk_region()}
		>
			<span class="font-semibold" aria-live="polite">
				{m.bulk_selected({ count: selectedVisible.length })}
			</span>
			<span class="flex-1"></span>
			{#each bulkActions as a (a)}
				{@const Icon = bulkIcons[a]}
				<button
					type="button"
					class="btn btn-sm border border-nav-accent-line bg-transparent font-medium text-brand-light hover:bg-nav-raised"
					disabled={busy}
					onclick={() => bulk(a)}
				>
					<Icon class="size-3.5" aria-hidden="true" />
					{bulkLabels[a]()}
				</button>
			{/each}
			<button
				type="button"
				class="btn btn-sm font-medium text-nav-ink hover:text-white"
				onclick={() => (selected = new Set())}
			>
				{m.bulk_clear()}
			</button>
		</div>
	{/if}

	{#if env && env.status !== 'online'}
		<Notice kind="warning" title={m.containers_host_not_online({ name: env.name })}>
			{envStatusReason(env)}
			<a href="/hosts" class="ml-1 font-semibold text-brand-blue underline">
				{m.containers_to_hosts()}
			</a>
		</Notice>
	{/if}

	{#if failure}
		<Notice kind="error" title={m.containers_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card overflow-x-auto">
		{#if !containers}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[960px]">
				<caption class="sr-only">{m.containers_table_caption()}</caption>
				<thead>
					<tr>
						{#if selectable}
							<th scope="col" class="w-11">
								<input
									type="checkbox"
									class="size-4 accent-brand-blue"
									checked={allSelected}
									indeterminate={selectedVisible.length > 0 && !allSelected}
									disabled={visible.length === 0}
									aria-label={m.containers_select_all()}
									onchange={toggleAll}
								/>
							</th>
						{/if}
						<th scope="col">{m.col_name()}</th>
						<th scope="col">{m.col_stack()}</th>
						<th scope="col">{m.col_image()}</th>
						<th scope="col">{m.col_state()}</th>
						<th scope="col">{m.col_health()}</th>
						<th scope="col">{m.col_ports()}</th>
						<th scope="col">{m.col_created()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each visible as c (c.id)}
						{@const ports = formatPorts(c.ports)}
						<tr class={selected.has(c.id) ? 'bg-[#f3f7fe]' : ''}>
							{#if selectable}
								<td>
									<input
										type="checkbox"
										class="size-4 accent-brand-blue"
										checked={selected.has(c.id)}
										aria-label={m.containers_select_one({ name: c.name })}
										onchange={() => toggle(c.id)}
									/>
								</td>
							{/if}
							<td class="max-w-72">
								<div class="flex items-center gap-2">
									<a
										href="/containers/{encodeURIComponent(envId)}/{encodeURIComponent(c.id)}"
										class="truncate font-semibold text-ink hover:text-brand-blue hover:underline"
									>
										{c.name}
									</a>
									{#if c.protected}
										<span
											class="inline-flex shrink-0 items-center gap-1 rounded-full bg-select px-2 py-0.5 text-[11px] font-semibold text-brand-blue"
											title={m.container_protected_hint()}
										>
											<Lock class="size-3" aria-hidden="true" />
											{m.container_protected()}
										</span>
									{/if}
								</div>
								<div class="font-mono text-xs text-ink-faint">{c.id.slice(0, 12)}</div>
							</td>
							<td>{c.stack ?? '–'}</td>
							<td class="max-w-64 truncate font-mono text-xs text-ink-muted" title={c.image}>
								{c.image}
							</td>
							<td title={c.status}>
								<StatusChip tone={stateTone(c)} label={stateLabel(c)} />
							</td>
							<td>
								{#if c.health === 'none'}
									<span class="text-ink-faint">
										–<span class="sr-only">{healthLabel(c.health)}</span>
									</span>
								{:else}
									<StatusChip small tone={healthTone(c.health)} label={healthLabel(c.health)} />
								{/if}
							</td>
							<td class="font-mono text-xs text-ink-muted">
								{#if ports.length === 0}–{:else}
									{ports.slice(0, 3).join(', ')}{#if ports.length > 3}
										<span title={ports.join(', ')}> +{ports.length - 3}</span>{/if}
								{/if}
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								<time datetime={c.createdAt} title={formatDateTime(c.createdAt)}>
									{formatRelative(c.createdAt)}
								</time>
							</td>
							<td class="w-12 text-right">
								<ContainerActionsMenu
									{envId}
									container={c}
									onaction={(a) => single(c, a)}
									onremove={() => askRemove(c)}
								/>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan={selectable ? 9 : 8} class="py-10 text-center text-ink-muted">
								{containers.length === 0 ? m.containers_empty() : m.containers_no_match()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
			<div
				class="flex flex-wrap justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
			>
				<span>{m.containers_shown({ shown: visible.length, total: containers.length })}</span>
				<span>{m.containers_auto_refresh()}</span>
			</div>
		{/if}
	</div>
</div>

<RemoveContainerDialog
	bind:open={removeOpen}
	{envId}
	container={removeTarget}
	onremoved={() => refresh()}
/>
