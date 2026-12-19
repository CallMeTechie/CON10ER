<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { ChevronRight, Ellipsis, Import, Layers, Plus } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import CreateStackDialog from '#lib/components/CreateStackDialog.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import StackGroupDialog from '#lib/components/StackGroupDialog.svelte';
	import DomainWizard from '#lib/components/domains/DomainWizard.svelte';
	import { canInEnvironment } from '#lib/git.ts';
	import HostPicker from '#lib/components/HostPicker.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type StackGroup,
		type StackGroupRef,
		type StackSummary
	} from '#lib/api/client.ts';
	import {
		groupState,
		NO_GROUP,
		readCollapsed,
		stackCount,
		writeCollapsed
	} from '#lib/stack-groups.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { envStatusReason, selectedEnvId } from '#lib/environments.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import {
		operationKindLabel,
		operationStatusLabel,
		operationStatusTone,
		stackHref,
		stackStatusLabel,
		stackStatusTone
	} from '#lib/stacks.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_stacks() }]);

	let environments = $state<Environment[] | undefined>();
	let stacks = $state<StackSummary[] | undefined>();
	let failure = $state('');
	let query = $state('');
	let createOpen = $state(false);
	let adoptName = $state<string | undefined>();

	const envId = $derived(selectedEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(environments?.find((e) => e.id === envId));
	const canWrite = $derived(session.can('stack:write'));
	const canDomains = $derived(
		!!envId &&
			canInEnvironment('proxy:manage', envId) &&
			canWrite &&
			session.can('stack:deploy') &&
			env?.runtime !== 'swarm' &&
			env?.runtime !== 'kubernetes'
	);
	let wizardOpen = $state(false);
	let wizardStack = $state<StackSummary | undefined>();

	function assignDomain(s: StackSummary) {
		wizardStack = s;
		wizardOpen = true;
	}

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!envId || (env && env.status !== 'online')) {
				stacks = [];
				failure = '';
				return;
			}
			stacks = await call(api.GET('/environments/{envId}/stacks', { params: { path: { envId } } }));
			try {
				groups = await call(api.GET('/stack-groups'));
			} catch {
				// The list works without the group names of other hosts.
			}
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 5_000);

	function pickEnv(id: string) {
		stacks = undefined;
		const url = new URL(page.url.href);
		url.searchParams.set('env', id);
		void goto(url, { replace: true, reset: false }).then(refresh);
	}

	// Stack groups (0.8.1): only how the list is shown.
	let groups = $state<StackGroup[]>([]);
	let groupFilter = $state(page.url.searchParams.get('group') ?? '');
	let collapsed = $state(readCollapsed(session.user?.id));
	let groupDialogOpen = $state(false);
	let groupDialogMode = $state<'assign' | 'rename'>('assign');
	let groupDialogProject = $state('');
	let groupDialogGroup = $state<StackGroupRef | undefined>();
	let dissolveTarget = $state<StackGroupRef | undefined>();
	let dissolveOpen = $state(false);
	let groupBusy = $state(false);

	/** Groups that have stacks on this host (for the filter and the headers). */
	const hostGroups = $derived.by(() => {
		const byId = new Map<string, StackGroupRef>();
		for (const s of stacks ?? []) if (s.group) byId.set(s.group.id, s.group);
		return [...byId.values()].sort((a, b) => a.name.localeCompare(b.name));
	});
	const grouped = $derived(hostGroups.length > 0);

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (stacks ?? []).filter(
			(s) =>
				(!q || s.name.toLowerCase().includes(q)) &&
				(!grouped ||
					!groupFilter ||
					(groupFilter === NO_GROUP ? !s.group : s.group?.id === groupFilter))
		);
	});

	const sections = $derived.by(() => {
		if (!grouped) return [{ key: '', group: undefined, stacks: visible }];
		const map = new Map<string, { key: string; group?: StackGroupRef; stacks: StackSummary[] }>();
		for (const g of hostGroups) map.set(g.id, { key: g.id, group: g, stacks: [] });
		const rest = { key: NO_GROUP, group: undefined, stacks: [] as StackSummary[] };
		for (const s of visible) (s.group ? map.get(s.group.id) : rest)?.stacks.push(s);
		return [...map.values(), rest].filter((sec) => sec.stacks.length > 0);
	});

	/** Members of a group on other hosts. */
	function elsewhere(id: string): number {
		return (
			groups.find((g) => g.id === id)?.members.filter((x) => x.environmentId !== envId).length ?? 0
		);
	}

	function toggleSection(key: string) {
		const next = new Set(collapsed);
		if (next.has(key)) next.delete(key);
		else next.add(key);
		collapsed = next;
		writeCollapsed(session.user?.id, next);
	}

	function assignGroup(s: StackSummary) {
		groupDialogMode = 'assign';
		groupDialogProject = s.name;
		groupDialogGroup = s.group;
		groupDialogOpen = true;
	}

	function renameGroup(g: StackGroupRef) {
		groupDialogMode = 'rename';
		groupDialogGroup = g;
		groupDialogOpen = true;
	}

	async function removeFromGroup(s: StackSummary) {
		if (!envId) return;
		try {
			await call(
				api.DELETE('/environments/{envId}/compose-projects/{project}/group', {
					params: { path: { envId, project: s.name } }
				})
			);
			toasts.success(m.sg_removed({ name: s.name }));
			await refresh();
		} catch (err) {
			toasts.error(m.sg_change_failed(), errorMessage(err));
		}
	}

	async function dissolve() {
		if (!dissolveTarget) return;
		groupBusy = true;
		try {
			await call(
				api.DELETE('/stack-groups/{groupId}', { params: { path: { groupId: dissolveTarget.id } } })
			);
			toasts.success(m.sg_deleted({ name: dissolveTarget.name }));
			if (groupFilter === dissolveTarget.id) groupFilter = '';
			dissolveOpen = false;
			await refresh();
		} catch (err) {
			toasts.error(m.sg_change_failed(), errorMessage(err));
		} finally {
			groupBusy = false;
		}
	}

	function rowGroupItems(s: StackSummary): MenuEntry[] {
		const items: MenuEntry[] = [
			{ label: s.group ? m.sg_move() : m.sg_add(), onselect: () => assignGroup(s) }
		];
		if (s.group) items.push({ label: m.sg_remove(), onselect: () => void removeFromGroup(s) });
		return items;
	}

	function headerItems(g: StackGroupRef): MenuEntry[] {
		return [
			{ label: m.sg_rename(), onselect: () => renameGroup(g) },
			{
				label: m.sg_delete(),
				danger: true,
				onselect: () => {
					dissolveTarget = g;
					dissolveOpen = true;
				}
			}
		];
	}

	const managedCount = $derived((stacks ?? []).filter((s) => s.managed).length);
	const unmanagedCount = $derived((stacks ?? []).length - managedCount);

	function create() {
		adoptName = undefined;
		createOpen = true;
	}

	// ?new=1 (e.g. "Container starten" on the container list) opens the create dialog once.
	let newHandled = false;
	$effect(() => {
		if (newHandled || !env || page.url.searchParams.get('new') !== '1') return;
		newHandled = true;
		if (canWrite && env.status === 'online') create();
		const url = new URL(page.url.href);
		url.searchParams.delete('new');
		void goto(url, { replace: true, reset: false });
	});

	function adopt(s: StackSummary) {
		adoptName = s.name;
		createOpen = true;
	}
</script>

<svelte:head><title>{m.nav_stacks()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader
		title={m.nav_stacks()}
		subtitle={stacks
			? m.stacks_subtitle({ count: managedCount, host: env?.name ?? '' }) +
				(unmanagedCount ? ` · ${m.v041_unmanaged_more({ count: unmanagedCount })}` : '')
			: undefined}
	>
		{#snippet actions()}
			{#if canWrite}
				<button
					type="button"
					class="btn btn-primary"
					disabled={!env || env.status !== 'online'}
					onclick={create}
				>
					<Plus class="size-4" aria-hidden="true" />{m.stack_new()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	<div class="flex flex-wrap items-center gap-3">
		<HostPicker {environments} value={envId} onpick={pickEnv} />
		<SearchField
			bind:value={query}
			label={m.stacks_filter_label()}
			placeholder={m.stacks_filter_placeholder()}
		/>
		{#if grouped}
			<select
				class="h-10 cursor-pointer rounded-lg border border-line bg-card px-3 text-[13px] font-medium text-ink [field-sizing:content]"
				aria-label={m.sg_filter_label()}
				bind:value={groupFilter}
			>
				<option value="">{m.sg_filter_all()}</option>
				{#each hostGroups as g (g.id)}
					<option value={g.id}>{m.sg_filter({ name: g.name })}</option>
				{/each}
				<option value={NO_GROUP}>{m.sg_filter({ name: m.sg_none() })}</option>
			</select>
		{/if}
	</div>

	{#if env && env.status !== 'online'}
		<Notice kind="warning" title={m.containers_host_not_online({ name: env.name })}>
			{envStatusReason(env)}
			<a href="/hosts" class="ml-1 font-semibold text-brand-blue underline">
				{m.containers_to_hosts()}
			</a>
		</Notice>
	{/if}

	{#if failure}
		<Notice kind="error" title={m.stacks_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card overflow-x-auto">
		{#if !stacks}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[900px]">
				<caption class="sr-only">{m.stacks_table_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.col_name()}</th>
						<th scope="col">{m.col_state()}</th>
						<th scope="col">{m.stacks_col_containers()}</th>
						<th scope="col" class="hidden 2xl:table-cell">{m.stacks_col_revision()}</th>
						<th scope="col">{m.stacks_col_deployed()}</th>
						<th scope="col">{m.stacks_col_last_operation()}</th>
						<th scope="col">{m.dom_col_domain()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				{#each sections as sec (sec.key)}
					{@const open = !sec.key || !collapsed.has(sec.key)}
					<tbody>
						{#if grouped}
							{@const state = groupState(sec.stacks)}
							{@const more = sec.group ? elsewhere(sec.group.id) : 0}
							<tr class="bg-page">
								<th
									scope="colgroup"
									colspan="8"
									class="py-2 text-left text-xs font-semibold text-ink-muted"
								>
									<div class="flex items-center gap-2">
										<button
											type="button"
											class="flex items-center gap-1.5 rounded text-ink uppercase hover:text-brand-blue"
											aria-expanded={open}
											onclick={() => toggleSection(sec.key)}
										>
											<ChevronRight
												class="size-3.5 transition-transform {open ? 'rotate-90' : ''}"
												aria-hidden="true"
											/>
											{sec.group?.name ?? m.sg_none()}
										</button>
										<span class="font-normal tabular-nums">· {stackCount(sec.stacks.length)}</span>
										{#if more > 0}
											<span class="font-normal">· {m.sg_other_hosts({ count: more })}</span>
										{/if}
										{#if sec.group}
											<StatusChip small tone={state.tone} label={state.label} />
										{/if}
										<span class="flex-1"></span>
										{#if sec.group && canWrite}
											<span class="font-normal tracking-normal normal-case">
												<Menu
													label={m.sg_header_menu({ name: sec.group.name })}
													items={headerItems(sec.group)}
												>
													{#snippet trigger()}<Ellipsis
															class="size-4"
															aria-hidden="true"
														/>{/snippet}
												</Menu>
											</span>
										{/if}
									</div>
								</th>
							</tr>
						{/if}
						{#if open}
							{#each sec.stacks as s (s.id ?? `unmanaged:${s.name}`)}
								{@render row(s)}
							{/each}
						{/if}
					</tbody>
				{:else}
					<tbody>
						<tr>
							<td colspan="8" class="py-10 text-center text-ink-muted">
								{stacks.length === 0 ? m.stacks_empty() : m.stacks_no_match()}
							</td>
						</tr>
					</tbody>
				{/each}
			</table>
			<div
				class="flex flex-wrap justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
			>
				<span>{m.containers_shown({ shown: visible.length, total: stacks.length })}</span>
				<span>{m.containers_auto_refresh()}</span>
			</div>
		{/if}
	</div>
</div>

{#if env && wizardStack?.id}
	<DomainWizard
		bind:open={wizardOpen}
		stackId={wizardStack.id}
		stackName={wizardStack.name}
		hostName={env.name}
		onapplied={refresh}
	/>
{/if}

<StackGroupDialog
	bind:open={groupDialogOpen}
	mode={groupDialogMode}
	envId={envId ?? ''}
	project={groupDialogProject}
	group={groupDialogGroup}
	{groups}
	ondone={refresh}
/>

<ConfirmDialog
	bind:open={dissolveOpen}
	title={m.sg_delete_title({ name: dissolveTarget?.name ?? '' })}
	description={m.sg_delete_text()}
	confirmLabel={m.sg_delete_confirm()}
	danger
	busy={groupBusy}
	onconfirm={dissolve}
/>

{#if env}
	<CreateStackDialog bind:open={createOpen} {envId} hostName={env.name} {adoptName} />
{/if}

{#snippet row(s: StackSummary)}
	<tr>
		<td class="max-w-72">
			{#if s.id}
				<a
					href={stackHref(s.id)}
					class="truncate font-semibold text-ink hover:text-brand-blue hover:underline"
				>
					{s.name}
				</a>
			{:else}
				<span class="font-semibold">{s.name}</span>
				{#if s.self}
					<span
						class="ml-1.5 rounded bg-chip-info px-1.5 py-0.5 text-[11px] font-semibold text-brand-blue"
					>
						{m.v041_self_badge()}
					</span>
					<span class="block text-xs text-ink-faint">{m.v041_self_hint()}</span>
				{:else}
					<span class="block text-xs text-ink-faint">{m.stacks_unmanaged_hint()}</span>
				{/if}
			{/if}
		</td>
		<td>
			<StatusChip tone={stackStatusTone(s.status)} label={stackStatusLabel(s.status)} />
		</td>
		<td class="whitespace-nowrap tabular-nums">
			{#if s.services.total === 0}
				<span class="text-ink-faint">–</span>
			{:else}
				<span title={m.stacks_counts_title(s.services)}>
					{m.stacks_counts({ running: s.services.running, total: s.services.total })}
				</span>
			{/if}
		</td>
		<td class="hidden tabular-nums 2xl:table-cell">
			{s.activeRevision != null ? `#${s.activeRevision}` : '–'}
		</td>
		<td class="whitespace-nowrap text-ink-muted">
			{#if s.deployedAt}
				<time datetime={s.deployedAt} title={formatDateTime(s.deployedAt)}>
					{formatRelative(s.deployedAt)}
				</time>
			{:else}–{/if}
			<!-- Below 1536 px the revision column gives way to the group menu and domains. -->
			{#if s.activeRevision != null}
				<span class="block text-xs text-ink-faint tabular-nums 2xl:hidden">
					{m.history_rev_label({ rev: s.activeRevision })}
				</span>
			{/if}
		</td>
		<td>
			{#if s.lastOperation}
				<div class="flex flex-wrap items-center gap-2">
					<span class="text-sm">{operationKindLabel(s.lastOperation.kind)}</span>
					<StatusChip
						small
						tone={operationStatusTone(s.lastOperation.status)}
						label={operationStatusLabel(s.lastOperation.status)}
					/>
					<time
						class="text-xs text-ink-faint"
						datetime={s.lastOperation.startedAt}
						title={formatDateTime(s.lastOperation.startedAt)}
					>
						{formatRelative(s.lastOperation.startedAt)}
					</time>
				</div>
			{:else}<span class="text-ink-faint">–</span>{/if}
		</td>
		<td>
			{#if s.domain}
				{#if s.id}
					<a
						href="{stackHref(s.id)}?tab=domains"
						class="inline-block max-w-44 truncate align-bottom font-mono text-[13px] text-ink hover:text-brand-blue hover:underline"
						title={s.domain}
					>
						{s.domain}
					</a>
				{:else}
					<span
						class="inline-block max-w-44 truncate align-bottom font-mono text-[13px]"
						title={s.domain}
					>
						{s.domain}
					</span>
				{/if}
				{#if s.domainMore}
					<span
						class="text-[13px] text-ink-faint tabular-nums"
						title={m.stacks_domain_more_title({ count: s.domainMore })}
					>
						+{s.domainMore}
					</span>
				{/if}
			{:else if s.id && canDomains}
				<button
					type="button"
					class="text-[13px] font-semibold whitespace-nowrap text-brand-blue hover:underline"
					onclick={() => assignDomain(s)}
				>
					{m.dom_assign()}<span class="sr-only">: {s.name}</span>
				</button>
			{:else}<span class="text-ink-faint">–</span>{/if}
		</td>
		<td class="text-right">
			<!-- Group menu and action wrap onto two lines when the table is narrow. -->
			<div class="flex flex-wrap items-center justify-end gap-1 [&_.btn]:whitespace-nowrap">
				{#if canWrite}
					<Menu
						label={m.sg_menu_label({ name: s.name })}
						items={rowGroupItems(s)}
						triggerClass="btn-ghost inline-grid size-8 place-items-center rounded-md align-middle text-ink-muted hover:text-ink"
					>
						{#snippet trigger()}<Layers class="size-4" aria-hidden="true" />{/snippet}
					</Menu>
				{/if}
				{#if s.id}
					<a href={stackHref(s.id)} class="btn btn-secondary btn-sm">{m.stack_open()}</a>
				{:else if s.self}
					{#if session.can('system:update')}
						<a href="/settings/server/updates" class="btn btn-ghost btn-sm">
							{m.v041_self_updates()}
						</a>
					{/if}
				{:else if canWrite}
					<button type="button" class="btn btn-secondary btn-sm" onclick={() => adopt(s)}>
						<Import class="size-3.5" aria-hidden="true" />{m.stack_adopt()}
						<span class="sr-only">: {s.name}</span>
					</button>
				{/if}
			</div>
		</td>
	</tr>
{/snippet}
