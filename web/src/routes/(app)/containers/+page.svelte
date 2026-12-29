<script lang="ts">
	import { cloudHeld } from '#lib/cloud.svelte.ts';
	import { goto } from '$app/navigation';
	import { environmentSelection, shellData } from '#lib/shell.svelte.ts';
	import { page } from '$app/state';
	import { Lock, Search } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import ContainerActionsMenu from '#lib/components/ContainerActionsMenu.svelte';
	import EnvOffline from '#lib/components/EnvOffline.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PruneDialog from '#lib/components/PruneDialog.svelte';
	import RemoveContainerDialog from '#lib/components/RemoveContainerDialog.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import {
		api,
		call,
		errorMessage,
		type ContainerAction,
		type ContainerSummary,
		type ContainerUsage,
		type Environment,
		type StackGroupRef
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { composeService, recreateServices, runAction } from '#lib/container-ops.ts';
	import {
		actionApplies,
		actionLabel,
		actionPermission,
		formatPorts,
		healthLabel,
		matchesState,
		stateLabel,
		stateTone,
		type StateFilter
	} from '#lib/containers.ts';
	import {
		CLOUD_ID,
		isCloud,
		offers,
		ownHosts,
		shownEnvironments,
		shownId
	} from '#lib/cloudenv.ts';
	import { hasFeature } from '#lib/runtimes.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { stackHref } from '#lib/stacks.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, formatNumber, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_containers() }]);

	interface Row {
		/** envId/containerId – unique across hosts. */
		key: string;
		env: Environment;
		c: ContainerSummary;
		/** ID of the managed stack the container belongs to. */
		stackId?: string;
	}
	type Group = 'stack' | 'group' | 'host' | 'none';

	const NO_STACK = '\u0000';

	let environments = $state<Environment[] | undefined>();
	let byEnv = $state<Record<string, ContainerSummary[]>>({});
	let envErrors = $state<Record<string, string>>({});
	/** envId → stack name → managed stack ID. */
	let managed = $state<Record<string, Record<string, string>>>({});
	/** envId → Compose project → stack group (0.8.1). */
	let stackGroups = $state<Record<string, Record<string, StackGroupRef>>>({});
	let usage = $state<Record<string, ContainerUsage>>({});
	let loaded = $state(false);
	let failure = $state('');
	let query = $state('');
	let stateFilter = $state<StateFilter>('all');
	let stackFilter = $state('');
	let group = $state<Group>(readGroup());
	let selected = $state<Set<string>>(new Set());
	let busy = $state(false);
	let removeTarget = $state<Row | undefined>();
	let removeOpen = $state(false);
	let bulkRemoveOpen = $state(false);
	let pruneEnv = $state<Environment | undefined>();
	let pruneOpen = $state(false);

	/** Host filter: ?env= (links from other pages), else the host chosen in the sidebar. */
	const hostFilter = $derived(
		shownId(environments, page.url.searchParams.get('env') ?? environmentSelection.id)
	);
	/** The host of a row as people see it: every place in CON10ER Cloud counts as one. */
	const hostId = (e: Environment) => (isCloud(e) ? CLOUD_ID : e.id);
	// Only hosts with containers (Docker, Podman, Swarm); Kubernetes clusters have their own pages.
	const withContainers = $derived((environments ?? []).filter((e) => hasFeature(e, 'containers')));
	const online = $derived(withContainers.filter((e) => e.status === 'online'));
	const shownEnvs = $derived(shownEnvironments(withContainers));
	const onlineShown = $derived(shownEnvs.filter((e) => e.status === 'online'));
	const offline = $derived(shownEnvs.filter((e) => e.status !== 'online'));
	/** CPU and memory belong to hosts; the columns only show with one. */
	const withStats = $derived(online.some((e) => offers(e, 'host_stats')));
	const cloudOnly = $derived(shellData.cloudOnly);
	const columns = $derived(8 - (withStats ? 0 : 2) - (cloudOnly ? 2 : 0));

	function readGroup(): Group {
		const v =
			typeof localStorage === 'undefined' ? null : localStorage.getItem('c10.containers.group');
		return v === 'host' || v === 'none' || v === 'group' ? v : 'stack';
	}
	$effect(() => {
		try {
			localStorage.setItem('c10.containers.group', group);
		} catch {
			// Private mode.
		}
	});

	let stacksLoadedAt = 0;

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
			return;
		}
		const envs = online;
		const withStacks = session.can('stack:read') && Date.now() - stacksLoadedAt > 30_000;
		const nextErrors: Record<string, string> = {};
		const next: Record<string, ContainerSummary[]> = {};
		const nextManaged: Record<string, Record<string, string>> = withStacks ? {} : { ...managed };
		const nextGroups: Record<string, Record<string, StackGroupRef>> = withStacks
			? {}
			: { ...stackGroups };
		await Promise.all(
			envs.map(async (e) => {
				try {
					const list = await call(
						api.GET('/environments/{envId}/containers', {
							params: { path: { envId: e.id }, query: { all: true } }
						})
					);
					next[e.id] = list;
				} catch (err) {
					nextErrors[e.id] = errorMessage(err);
					next[e.id] = byEnv[e.id] ?? [];
				}
				if (withStacks) {
					try {
						const stacks = await call(
							api.GET('/environments/{envId}/stacks', { params: { path: { envId: e.id } } })
						);
						nextManaged[e.id] = Object.fromEntries(
							stacks.filter((s) => s.managed && s.id).map((s) => [s.name, s.id!])
						);
						nextGroups[e.id] = Object.fromEntries(
							stacks.filter((s) => s.group).map((s) => [s.name, s.group!])
						);
					} catch {
						nextManaged[e.id] = managed[e.id] ?? {};
						nextGroups[e.id] = stackGroups[e.id] ?? {};
					}
				}
			})
		);
		if (withStacks) stacksLoadedAt = Date.now();
		byEnv = next;
		envErrors = nextErrors;
		managed = nextManaged;
		stackGroups = nextGroups;
		loaded = true;
		// Drop selections of containers that are gone.
		const keys = new Set(rows.map((r) => r.key));
		if ([...selected].some((k) => !keys.has(k))) {
			selected = new Set([...selected].filter((k) => keys.has(k)));
		}
	}

	const refresh = usePolling(load, 5_000);

	/** CPU and memory of running containers, sampled by the server. */
	async function loadUsage() {
		const envs = online.filter(
			(e) => offers(e, 'host_stats') && (byEnv[e.id] ?? []).some((c) => c.state === 'running')
		);
		const next: Record<string, ContainerUsage> = {};
		await Promise.all(
			envs.map(async (e) => {
				try {
					const list = await call(
						api.GET('/environments/{envId}/container-stats', { params: { path: { envId: e.id } } })
					);
					for (const u of list) next[`${e.id}/${u.id}`] = u;
				} catch {
					// Keep the table usable without live values.
				}
			})
		);
		usage = next;
	}
	usePolling(loadUsage, 5_000);

	const rows = $derived.by<Row[]>(() => {
		const out: Row[] = [];
		for (const e of online) {
			for (const c of byEnv[e.id] ?? []) {
				out.push({
					key: `${e.id}/${c.id}`,
					env: e,
					c,
					stackId: c.stack ? managed[e.id]?.[c.stack] : undefined
				});
			}
		}
		return out;
	});

	function pickHost(id: string) {
		selected = new Set();
		const url = new URL(page.url.href);
		if (id) url.searchParams.set('env', id);
		else url.searchParams.delete('env');
		void goto(url, { replace: true, reset: false });
	}

	const filters: { id: StateFilter; label: () => string }[] = [
		{ id: 'all', label: m.filter_all },
		{ id: 'running', label: m.filter_running },
		{ id: 'stopped', label: m.filter_stopped },
		{ id: 'paused', label: m.filter_paused },
		{ id: 'problem', label: m.filter_problem }
	];

	/** Rows matching host, stack and search (the status pills count these). */
	const scoped = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return rows.filter(
			({ env, c }) =>
				(!hostFilter || hostId(env) === hostFilter) &&
				(!stackFilter || (stackFilter === NO_STACK ? !c.stack : c.stack === stackFilter)) &&
				(!q ||
					c.name.toLowerCase().includes(q) ||
					c.image.toLowerCase().includes(q) ||
					(c.stack ?? '').toLowerCase().includes(q) ||
					c.id.startsWith(q) ||
					Object.entries(c.labels).some(
						([k, v]) => k.toLowerCase().includes(q) || v.toLowerCase().includes(q)
					))
		);
	});

	const counts = $derived(
		Object.fromEntries(
			filters.map((f) => [f.id, scoped.filter((r) => matchesState(r.c, f.id)).length])
		) as Record<StateFilter, number>
	);

	const visible = $derived(scoped.filter((r) => matchesState(r.c, stateFilter)));

	const stackNames = $derived(
		[
			...new Set(
				rows.filter((r) => !hostFilter || hostId(r.env) === hostFilter).map((r) => r.c.stack)
			)
		]
			.filter((s): s is string => !!s)
			.sort((a, b) => a.localeCompare(b))
	);

	interface RowGroup {
		key: string;
		label: string;
		rows: Row[];
		/** Group by stack group: the stacks inside (group → stack → containers). */
		stacks?: { key: string; label: string; rows: Row[] }[];
	}

	function byKey(rows: Row[], keyOf: (r: Row) => [string, string]) {
		const map = new Map<string, { key: string; label: string; rows: Row[] }>();
		for (const r of rows) {
			const [key, label] = keyOf(r);
			let g = map.get(key);
			if (!g) map.set(key, (g = { key, label, rows: [] }));
			g.rows.push(r);
		}
		return [...map.values()].sort((a, b) =>
			a.key.endsWith(NO_STACK) ? 1 : b.key.endsWith(NO_STACK) ? -1 : a.label.localeCompare(b.label)
		);
	}

	const stackKey = (r: Row): [string, string] => [
		r.c.stack ?? NO_STACK,
		r.c.stack ?? m.ctr_list_no_stack()
	];

	const groups = $derived.by<RowGroup[]>(() => {
		const sorted = [...visible].sort(
			(a, b) => a.c.name.localeCompare(b.c.name) || a.env.name.localeCompare(b.env.name)
		);
		if (group === 'none') return [{ key: '', label: '', rows: sorted }];
		if (group === 'group') {
			return byKey(sorted, (r) => {
				const g = r.c.stack ? stackGroups[r.env.id]?.[r.c.stack] : undefined;
				return g ? [g.id, g.name] : [NO_STACK, m.sg_none()];
			}).map((g) => ({
				...g,
				// Stacks of several hosts can share a name: the host is part of the key.
				stacks: byKey(g.rows, (r) => {
					const [k, l] = stackKey(r);
					return [`${hostId(r.env)}/${k}`, multiHost && r.c.stack ? `${l} · ${r.env.name}` : l];
				})
			}));
		}
		return byKey(sorted, (r) => (group === 'host' ? [hostId(r.env), r.env.name] : stackKey(r)));
	});

	const multiHost = $derived(onlineShown.length > 1);

	// Selection
	const selectedVisible = $derived(visible.filter((r) => selected.has(r.key)));
	const allSelected = $derived(visible.length > 0 && selectedVisible.length === visible.length);

	function toggleAll() {
		selected = allSelected ? new Set() : new Set(visible.map((r) => r.key));
	}

	function toggle(key: string) {
		const next = new Set(selected);
		if (next.has(key)) next.delete(key);
		else next.add(key);
		selected = next;
	}

	const canRemove = $derived(session.can('container:remove') && !cloudHeld());
	const bulkActions = $derived(
		(['start', 'restart', 'stop'] as const).filter(
			(a) => session.can(actionPermission[a]) && !cloudHeld()
		)
	);
	/** Selection only makes sense when the user may run at least one bulk action. */
	const selectable = $derived(bulkActions.length > 0 || canRemove);
	const showStart = $derived(selectedVisible.some((r) => actionApplies('start', r.c)));

	/** Selected containers that "Image aktualisieren" can recreate through their stack. */
	const updatable = $derived(
		selectedVisible.filter(
			(r) =>
				r.stackId &&
				composeService(r.c.labels) &&
				!r.c.protected &&
				session.canEnv('stack:deploy', r.env.id)
		)
	);

	function report(title: string, ok: number, total: number, failed: number, skipped: number) {
		const detail = [
			failed > 0 ? m.bulk_failed_detail({ count: failed }) : '',
			skipped > 0 ? m.bulk_skipped_detail({ count: skipped }) : ''
		]
			.filter(Boolean)
			.join(' · ');
		const text = m.bulk_done({ action: title, ok, total });
		if (failed > 0) toasts.error(text, detail);
		else toasts.success(text, detail || undefined);
	}

	async function bulk(action: ContainerAction) {
		const targets = selectedVisible.filter((r) => actionApplies(action, r.c));
		busy = true;
		const results = await Promise.all(targets.map((r) => runAction(r.env.id, r.c, action, true)));
		busy = false;
		const ok = results.filter(Boolean).length;
		report(
			actionLabel(action),
			ok,
			selectedVisible.length,
			results.length - ok,
			selectedVisible.length - targets.length
		);
		selected = new Set();
		await refresh();
	}

	/** Pulls newer images and recreates the selected services, one Compose run per stack. */
	async function updateImages() {
		const total = selectedVisible.length;
		const byStack = new Map<string, string[]>();
		for (const r of updatable) {
			const list = byStack.get(r.stackId!) ?? [];
			list.push(composeService(r.c.labels)!);
			byStack.set(r.stackId!, list);
		}
		busy = true;
		let ok = 0;
		let failed = 0;
		await Promise.all(
			[...byStack].map(async ([stackId, services]) => {
				const unique = [...new Set(services)];
				try {
					if (await recreateServices(stackId, unique, true)) ok += services.length;
					else failed += services.length;
				} catch {
					failed += services.length;
				}
			})
		);
		busy = false;
		report(m.ctr_list_update_images(), ok, total, failed, total - updatable.length);
		selected = new Set();
		await refresh();
	}

	const removable = $derived(selectedVisible.filter((r) => !r.c.protected));

	async function bulkRemove() {
		const total = selectedVisible.length;
		const targets = removable;
		busy = true;
		const results = await Promise.all(
			targets.map((r) =>
				call(
					api.DELETE('/environments/{envId}/containers/{containerId}', {
						params: {
							path: { envId: r.env.id, containerId: r.c.id },
							query: { force: true, volumes: false }
						}
					})
				).then(
					() => true,
					() => false
				)
			)
		);
		busy = false;
		bulkRemoveOpen = false;
		const ok = results.filter(Boolean).length;
		report(m.action_remove(), ok, total, results.length - ok, total - targets.length);
		selected = new Set();
		await refresh();
	}

	async function single(r: Row, action: ContainerAction) {
		await runAction(r.env.id, r.c, action);
		await refresh();
	}

	function askRemove(r: Row) {
		removeTarget = r;
		removeOpen = true;
	}

	// Header actions
	const canPrune = $derived(
		session.can('image:manage') || session.can('network:manage') || session.can('volume:manage')
	);
	// Nobody cleans up on a host they do not see.
	const pruneHosts = $derived(
		ownHosts(hostFilter ? online.filter((e) => hostId(e) === hostFilter) : online)
	);
	const pruneItems = $derived<MenuEntry[]>(
		pruneHosts.map((e) => ({ label: e.name, onselect: () => openPrune(e) }))
	);
	function openPrune(e: Environment) {
		pruneEnv = e;
		pruneOpen = true;
	}
	const canCreate = $derived(session.can('stack:write'));
	const createHref = $derived(
		cloudOnly
			? '/apps'
			: `/stacks?${new URLSearchParams({ ...(hostFilter ? { env: hostFilter } : {}), new: '1' })}`
	);

	// Cell formatting
	const pct = (n: number) => `${formatNumber(n, n < 10 ? 1 : 0)} %`;
	function rowTone(c: ContainerSummary) {
		return c.health === 'unhealthy' && c.state === 'running' ? 'warn' : stateTone(c);
	}
	function rowLabel(c: ContainerSummary) {
		return c.health === 'unhealthy' && c.state === 'running'
			? healthLabel(c.health)
			: stateLabel(c);
	}

	const selectClass =
		'h-9 cursor-pointer rounded-lg border border-line bg-card px-3 text-[13px] font-medium text-ink [field-sizing:content]';
</script>

<svelte:head><title>{m.nav_containers()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<div class="flex flex-wrap items-end justify-between gap-4">
		<div>
			<h1 class="font-display text-[30px] leading-tight font-bold">{m.nav_containers()}</h1>
			{#if loaded}
				<p class="mt-1.5 text-[15px] text-ink-muted">
					{onlineShown.length > 1 && onlineShown.some((e) => e.kind === 'cloud')
						? m.cloud_containers_subtitle({ count: rows.length })
						: onlineShown.length === 1
							? m.containers_subtitle({ count: rows.length, host: onlineShown[0]?.name ?? '' })
							: m.ctr_list_subtitle({ count: rows.length, hosts: onlineShown.length })}
				</p>
			{/if}
		</div>
		<div class="flex flex-wrap gap-2.5">
			{#if canPrune && pruneHosts.length === 1}
				<button
					type="button"
					class="btn btn-secondary h-10 text-brand-blue"
					onclick={() => openPrune(pruneHosts[0]!)}
				>
					{m.ctr_list_prune()}
				</button>
			{:else if canPrune && pruneHosts.length > 1}
				<Menu
					label={m.ctr_list_prune_pick()}
					items={pruneItems}
					triggerClass="btn btn-secondary h-10 text-brand-blue"
				>
					{#snippet trigger()}{m.ctr_list_prune()}{/snippet}
				</Menu>
			{/if}
			{#if canCreate && onlineShown.length > 0}
				<a href={createHref} class="btn btn-primary h-10">
					{cloudOnly ? m.cloud_new() : m.ctr_list_create()}
				</a>
			{/if}
		</div>
	</div>

	<div class="flex flex-wrap items-center gap-3">
		<label
			class="flex h-10 w-full items-center gap-2 rounded-lg border border-line bg-card px-3 text-ink-faint focus-within:outline-2 focus-within:outline-brand-blue sm:w-[280px]"
		>
			<Search class="size-4 shrink-0" aria-hidden="true" />
			<span class="sr-only">{m.containers_filter_label()}</span>
			<input
				type="search"
				class="min-w-0 flex-1 bg-transparent text-sm text-ink outline-none"
				placeholder={m.ctr_list_search_placeholder()}
				bind:value={query}
			/>
		</label>
		<div role="group" aria-label={m.containers_state_filter()} class="flex flex-wrap gap-1.5">
			{#each filters as f (f.id)}
				{#if f.id === 'all' || f.id === stateFilter || counts[f.id] > 0}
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
						{#if loaded}<span class="ml-0.5 tabular-nums">{counts[f.id]}</span>{/if}
					</button>
				{/if}
			{/each}
		</div>
		{#if shownEnvs.length > 1}
			<select
				class={selectClass}
				aria-label={m.containers_host()}
				value={hostFilter}
				onchange={(e) => pickHost(e.currentTarget.value)}
			>
				<option value="">{m.ctr_list_host_all()}</option>
				{#each onlineShown as e (e.id)}
					<option value={e.id}>{m.ctr_list_host({ name: e.name })}</option>
				{/each}
			</select>
		{/if}
		<select class={selectClass} aria-label={m.col_stack()} bind:value={stackFilter}>
			<option value="">{m.ctr_list_stack_all()}</option>
			{#each stackNames as s (s)}
				<option value={s}>{m.ctr_list_stack({ name: s })}</option>
			{/each}
			<option value={NO_STACK}>{m.ctr_list_stack({ name: m.ctr_list_no_stack() })}</option>
		</select>
		<select class={selectClass} aria-label={m.ctr_list_group_label()} bind:value={group}>
			<option value="stack">{m.ctr_list_group({ by: m.col_stack() })}</option>
			<option value="group">{m.ctr_list_group({ by: m.sg_dialog_field() })}</option>
			{#if !cloudOnly}
				<option value="host">{m.ctr_list_group({ by: m.containers_host() })}</option>
			{/if}
			<option value="none">{m.ctr_list_group({ by: m.ctr_list_group_none() })}</option>
		</select>
	</div>

	{#if selectedVisible.length > 0 && selectable}
		<div
			class="on-dark flex flex-wrap items-center gap-3 rounded-[10px] bg-brand-anthracite px-3.5 py-2.5 text-sm text-brand-light"
			role="region"
			aria-label={m.bulk_region()}
		>
			<span class="font-semibold" aria-live="polite">
				{m.ctr_list_selected({ count: selectedVisible.length })}
			</span>
			<button
				type="button"
				class="text-[13px] text-nav-muted hover:text-white"
				onclick={() => (selected = new Set())}
			>
				{m.bulk_clear()}
			</button>
			<span class="flex-1"></span>
			{#each bulkActions as a (a)}
				{#if a !== 'start' || showStart}
					<button
						type="button"
						class="h-8 rounded-md border border-nav-accent-line px-3 text-[13px] font-medium text-brand-light hover:bg-nav-raised disabled:opacity-50"
						disabled={busy}
						onclick={() => bulk(a)}
					>
						{actionLabel(a)}
					</button>
				{/if}
			{/each}
			{#if session.can('stack:deploy')}
				<button
					type="button"
					class="h-8 rounded-md border border-nav-accent-line px-3 text-[13px] font-medium text-brand-light hover:bg-nav-raised disabled:opacity-50"
					disabled={busy || updatable.length === 0}
					title={updatable.length === 0
						? m.ctr_list_update_images_none()
						: m.ctr_list_update_images_hint()}
					onclick={updateImages}
				>
					{m.ctr_list_update_images()}
				</button>
			{/if}
			{#if canRemove}
				<button
					type="button"
					class="h-8 rounded-md bg-status-danger px-3 text-[13px] font-semibold text-white hover:brightness-110 disabled:opacity-50"
					disabled={busy || removable.length === 0}
					onclick={() => (bulkRemoveOpen = true)}
				>
					{m.action_remove()}
				</button>
			{/if}
		</div>
	{/if}

	{#each offline as e (e.id)}
		{#if !hostFilter || hostFilter === e.id}
			<EnvOffline env={e} />
		{/if}
	{/each}

	{#if failure}
		<Notice kind="error" title={m.containers_load_failed()}>{failure}</Notice>
	{/if}
	{#each Object.entries(envErrors) as [id, err] (id)}
		<Notice
			kind="error"
			title={m.ctr_list_host_failed({ name: online.find((e) => e.id === id)?.name ?? id })}
		>
			{err}
		</Notice>
	{/each}

	<div class="card relative overflow-x-auto">
		{#if !loaded}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table {cloudOnly ? 'min-w-[640px]' : 'min-w-[980px]'}">
				<caption class="sr-only">{cloudOnly ? m.nav_containers() : m.ctr_list_caption()}</caption>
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
						{#if !cloudOnly}<th scope="col">{m.containers_host()}</th>{/if}
						<th scope="col" class="w-[130px]">{m.col_state()}</th>
						{#if withStats}
							<th scope="col" class="w-[90px]">{m.stats_cpu()}</th>
							<th scope="col" class="w-[110px]">{m.ctr_kpi_memory()}</th>
						{/if}
						{#if !cloudOnly}<th scope="col">{m.col_ports()}</th>{/if}
						<th scope="col" class="w-12"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				{#each groups as g (g.key)}
					<tbody>
						{#if group === 'group'}
							<tr class="bg-page">
								<th
									scope="colgroup"
									colspan={selectable ? columns + 1 : columns}
									class="py-2 text-left text-xs font-semibold text-ink"
								>
									{g.label}
									<span class="ml-1 font-normal text-ink-muted tabular-nums">
										· {g.rows.length}
									</span>
								</th>
							</tr>
							{#each g.stacks ?? [] as st (st.key)}
								<tr class="bg-page/60">
									<th
										scope="colgroup"
										colspan={selectable ? columns + 1 : columns}
										class="py-1.5 pl-8 text-left text-xs font-semibold text-ink-muted"
									>
										{st.label}
										<span class="ml-1 font-normal tabular-nums">· {st.rows.length}</span>
									</th>
								</tr>
								{#each st.rows as r (r.key)}
									{@render containerRow(r)}
								{/each}
							{/each}
						{:else if group !== 'none'}
							<tr class="bg-page">
								<th
									scope="colgroup"
									colspan={selectable ? columns + 1 : columns}
									class="py-2 text-left text-xs font-semibold text-ink-muted"
								>
									{g.label}
									<span class="ml-1 font-normal tabular-nums">· {g.rows.length}</span>
								</th>
							</tr>
						{/if}
						{#if group !== 'group'}
							{#each g.rows as r (r.key)}
								{@render containerRow(r)}
							{/each}
						{/if}
					</tbody>
				{:else}
					<tbody>
						<tr>
							<td
								colspan={selectable ? columns + 1 : columns}
								class="py-10 text-center text-ink-muted"
							>
								{rows.length === 0
									? multiHost || online.length === 0
										? m.ctr_list_empty()
										: m.containers_empty()
									: m.containers_no_match()}
							</td>
						</tr>
					</tbody>
				{/each}
			</table>
			<div
				class="flex flex-wrap justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
			>
				<span>{m.containers_shown({ shown: visible.length, total: rows.length })}</span>
				<span>{m.ctr_list_live()}</span>
			</div>
		{/if}
	</div>
</div>

<RemoveContainerDialog
	bind:open={removeOpen}
	envId={removeTarget?.env.id ?? ''}
	container={removeTarget?.c}
	onremoved={() => refresh()}
/>

<ConfirmDialog
	bind:open={bulkRemoveOpen}
	title={m.ctr_list_remove_title({ count: removable.length })}
	description={m.ctr_list_remove_text()}
	confirmLabel={m.action_remove()}
	danger
	{busy}
	onconfirm={bulkRemove}
/>

{#if pruneEnv}
	<PruneDialog
		bind:open={pruneOpen}
		envId={pruneEnv.id}
		hostName={pruneEnv.name}
		ondone={() => refresh()}
	/>
{/if}

{#snippet containerRow(r: Row)}
	{@const c = r.c}
	{@const ports = formatPorts(c.ports)}
	{@const u = c.state === 'running' ? usage[r.key] : undefined}
	{@const href = `/containers/${encodeURIComponent(r.env.id)}/${encodeURIComponent(c.id)}`}
	<tr class={selected.has(r.key) ? 'bg-[#f3f7fe]' : ''}>
		{#if selectable}
			<td>
				<input
					type="checkbox"
					class="size-4 accent-brand-blue"
					checked={selected.has(r.key)}
					aria-label={m.containers_select_one({ name: c.name })}
					onchange={() => toggle(r.key)}
				/>
			</td>
		{/if}
		<td class="max-w-80">
			<div class="flex items-center gap-2">
				<a {href} class="truncate font-semibold text-ink hover:text-brand-blue hover:underline">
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
			<div class="truncate font-mono text-xs text-ink-faint" title={c.image}>
				{c.image}
			</div>
		</td>
		<td>
			{#if c.stack && r.stackId && session.can('stack:read')}
				<a href={stackHref(r.stackId)} class="text-ink hover:text-brand-blue hover:underline">
					{c.stack}
				</a>
			{:else}
				{c.stack ?? '–'}
			{/if}
		</td>
		{#if !cloudOnly}<td class="whitespace-nowrap text-ink-muted">{r.env.name}</td>{/if}
		<td title={c.status}>
			<StatusChip tone={rowTone(c)} label={rowLabel(c)} />
		</td>
		{#if withStats}
			<td class="tabular-nums">{u ? pct(u.cpuPercent) : '–'}</td>
			<td class="tabular-nums">{u ? formatBytes(u.memoryUsedBytes) : '–'}</td>
		{/if}
		{#if !cloudOnly}
			<td class="font-mono text-xs text-ink-muted">
				{#if ports.length === 0}–{:else}
					{ports.slice(0, 2).join(', ')}{#if ports.length > 2}
						<span title={ports.join(', ')}> +{ports.length - 2}</span>{/if}
				{/if}
			</td>
		{/if}
		<td class="text-right">
			<ContainerActionsMenu
				envId={r.env.id}
				container={c}
				onaction={(a) => single(r, a)}
				onremove={() => askRemove(r)}
			/>
		</td>
	</tr>
{/snippet}
