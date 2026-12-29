<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { ChevronRight, Ellipsis, Import, Layers, Plus } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import CreateStackDialog from '#lib/components/CreateStackDialog.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import StackGroupDialog from '#lib/components/StackGroupDialog.svelte';
	import BackupCard from '#lib/components/cloud/BackupCard.svelte';
	import CloudNotices from '#lib/components/cloud/CloudNotices.svelte';
	import CloudStackRow from '#lib/components/cloud/CloudStackRow.svelte';
	import PlanCard from '#lib/components/cloud/PlanCard.svelte';
	import ResetStackDialog from '#lib/components/cloud/ResetStackDialog.svelte';
	import DeleteStackDialog from '#lib/components/DeleteStackDialog.svelte';
	import {
		cloudHeld,
		limitReached,
		mayStart,
		meCloud,
		planLimit,
		workspace
	} from '#lib/cloud.svelte.ts';
	import { CLOUD_ID, fromEnvironments, shownEnvironment, shownId } from '#lib/cloudenv.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import DomainWizard from '#lib/components/domains/DomainWizard.svelte';
	import { canInEnvironment } from '#lib/git.ts';
	import EnvOffline from '#lib/components/EnvOffline.svelte';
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
	import { selectedEnvId } from '#lib/environments.ts';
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
	const env = $derived(shownEnvironment(environments ?? [], envId));
	/** The stacks in CON10ER Cloud, from all places. */
	const cloud = $derived(envId === CLOUD_ID);
	const ws = $derived(workspace.value);
	const canWrite = $derived(session.can('stack:write') && !cloudHeld());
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
			stacks =
				envId === CLOUD_ID && !meCloud()
					? // All tenants together (operator): there is no workspace to ask.
						await fromEnvironments(environments, envId, (id) =>
							call(api.GET('/environments/{envId}/stacks', { params: { path: { envId: id } } }))
						)
					: await call(api.GET('/environments/{envId}/stacks', { params: { path: { envId } } }));
			if (meCloud()) void workspace.refresh().catch(() => undefined);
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
	let groupDialogEnv = $state('');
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
		if (!grouped) return visible.length ? [{ key: '', group: undefined, stacks: visible }] : [];
		const map = new Map<string, { key: string; group?: StackGroupRef; stacks: StackSummary[] }>();
		for (const g of hostGroups) map.set(g.id, { key: g.id, group: g, stacks: [] });
		const rest = { key: NO_GROUP, group: undefined, stacks: [] as StackSummary[] };
		for (const s of visible) (s.group ? map.get(s.group.id) : rest)?.stacks.push(s);
		return [...map.values(), rest].filter((sec) => sec.stacks.length > 0);
	});

	/** Members of a group on other hosts. */
	function elsewhere(id: string): number {
		return (
			groups
				.find((g) => g.id === id)
				?.members.filter((x) => shownId(environments, x.environmentId) !== envId).length ?? 0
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
		groupDialogEnv = s.environmentId;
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
					params: { path: { envId: s.environmentId, project: s.name } }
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

	function create(tab?: string) {
		if (ws && meCloud() && limitReached(ws, 'stacks')) {
			planLimit.show('stacks');
			return;
		}
		adoptName = undefined;
		createTab = tab;
		createOpen = true;
	}
	let createTab = $state<string | undefined>();

	// CON10ER Cloud: reset from the daily backup and delete, right from the list.
	let resetOpen = $state(false);
	let resetId = $state('');
	let deleteOpen = $state(false);
	let deleteTarget = $state<StackSummary | undefined>();

	function cloudItems(s: StackSummary): MenuEntry[] {
		const id = s.id;
		if (!id) return [];
		const items: MenuEntry[] = [{ label: m.app_open_stack(), href: stackHref(id) }];
		if (canWrite) items.push(...rowGroupItems(s));
		if (session.can('stack:deploy') && !cloudHeld()) {
			items.push('separator');
			if (ws?.backupEnabled)
				items.push({
					label: m.cloud_reset_open(),
					disabled: !s.lastBackupAt,
					hint: s.lastBackupAt ? undefined : m.cloud_reset_none(),
					onselect: () => {
						resetId = id;
						resetOpen = true;
					}
				});
			items.push({
				label: m.stack_delete_ellipsis(),
				danger: true,
				onselect: () => {
					deleteTarget = s;
					deleteOpen = true;
				}
			});
		}
		return items;
	}
	/** Out of reach nothing is known about the stacks; "none yet" would be wrong and frighten. */
	const cloudAway = $derived(cloud && !!env && env.status !== 'online');
	const cloudLine = $derived.by(() => {
		const list = stacks ?? [];
		if (cloudAway) return '';
		if (!list.length) return m.cloud_stacks_none();
		if (list.some((s) => s.hold === 'maintenance')) return m.cloud_stacks_upkeep();
		if (list.some((s) => s.hold === 'resuming')) return m.cloud_stacks_resuming();
		if (list.some((s) => s.hold)) return m.cloud_stacks_held();
		const running = list.filter((s) => s.status === 'running').length;
		const line = m.cloud_stacks_running({ running, total: list.length });
		return running === list.length && !ws?.notices.length
			? `${line}, ${m.cloud_all_fine()}`
			: `${line}.`;
	});
	/** With few stacks there is nothing to search. */
	const showTools = $derived(
		!cloud || grouped || (stacks?.length ?? 0) > 6 || !shellData.cloudOnly
	);

	// ?new=1 (e.g. "Container starten" on the container list) opens the create dialog once.
	let newHandled = false;
	$effect(() => {
		if (newHandled || !env || (meCloud() && !ws) || page.url.searchParams.get('new') !== '1')
			return;
		newHandled = true;
		if (canWrite && env.status === 'online')
			create(page.url.searchParams.get('source') === 'git' ? 'git' : undefined);
		const url = new URL(page.url.href);
		url.searchParams.delete('new');
		url.searchParams.delete('source');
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
		subtitle={cloud && stacks && meCloud()
			? cloudLine
			: stacks
				? m.stacks_subtitle({ count: managedCount, host: env?.name ?? '' }) +
					(unmanagedCount ? ` · ${m.v041_unmanaged_more({ count: unmanagedCount })}` : '')
				: undefined}
	>
		{#snippet actions()}
			{#if cloud && meCloud()}
				{#if mayStart()}
					<a href="/apps" class="btn btn-primary">
						<Plus class="size-4" aria-hidden="true" />{m.cloud_new()}
					</a>
				{/if}
			{:else if canWrite && !cloud}
				<button
					type="button"
					class="btn btn-primary"
					disabled={!env || env.status !== 'online'}
					onclick={() => create()}
				>
					<Plus class="size-4" aria-hidden="true" />{m.stack_new()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	{#if showTools}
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
	{/if}

	{#if cloud}<CloudNotices {ws} />{/if}

	{#if env && env.status !== 'online'}
		<EnvOffline {env} />
	{/if}

	{#if failure}
		<Notice kind="error" title={m.stacks_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card relative overflow-x-auto" class:hidden={cloudAway}>
		{#if !stacks}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table {cloud ? 'sm:min-w-[720px]' : 'min-w-[900px]'}">
				<caption class="sr-only">{cloud ? m.nav_stacks() : m.stacks_table_caption()}</caption>
				<thead>
					<tr>
						{#if cloud}
							<th scope="col">{m.col_stack()}</th>
							<th scope="col" class="max-sm:hidden">{m.cloud_address()}</th>
							<th scope="col">{m.col_state()}</th>
							<th scope="col" class="max-sm:hidden">{m.nav_containers()}</th>
							<th scope="col" class="max-sm:hidden">{m.cloud_col_backup()}</th>
						{:else}
							<th scope="col">{m.col_name()}</th>
							<th scope="col">{m.col_state()}</th>
							<th scope="col">{m.stacks_col_containers()}</th>
							<th scope="col" class="hidden 2xl:table-cell">{m.stacks_col_revision()}</th>
							<th scope="col">{m.stacks_col_deployed()}</th>
							<th scope="col">{m.stacks_col_last_operation()}</th>
							<th scope="col">{m.dom_col_domain()}</th>
						{/if}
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
									colspan={cloud ? 6 : 8}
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
								{#if cloud}
									<CloudStackRow stack={s} items={cloudItems(s)} />
								{:else}
									{@render row(s)}
								{/if}
							{/each}
						{/if}
					</tbody>
				{:else}
					<tbody>
						<tr>
							<td colspan={cloud ? 6 : 8} class="py-10 text-center text-ink-muted">
								{stacks.length > 0
									? m.stacks_no_match()
									: cloud
										? m.cloud_stacks_none()
										: m.stacks_empty()}
							</td>
						</tr>
					</tbody>
				{/each}
			</table>
			{#if !cloud}
				<div
					class="flex flex-wrap justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
				>
					<span>{m.containers_shown({ shown: visible.length, total: stacks.length })}</span>
					<span>{m.containers_auto_refresh()}</span>
				</div>
			{/if}
		{/if}
	</div>

	{#if cloud && ws}
		<div class="grid gap-4 @main-lg:grid-cols-2">
			<PlanCard {ws} />
			<BackupCard {ws} stacks={stacks ?? []} />
		</div>
	{/if}
</div>

<ResetStackDialog
	bind:open={resetOpen}
	stacks={(stacks ?? []).flatMap((s) => (s.id === resetId ? [{ id: s.id, name: s.name }] : []))}
	stackId={resetId}
/>
{#if deleteTarget?.id}
	<DeleteStackDialog
		bind:open={deleteOpen}
		stackId={deleteTarget.id}
		name={deleteTarget.name}
		deployed={deleteTarget.services.total > 0}
		cloud
		ondeleted={refresh}
	/>
{/if}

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
	envId={groupDialogEnv || envId}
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
	<CreateStackDialog
		bind:open={createOpen}
		{envId}
		hostName={env.name}
		{adoptName}
		openTab={createTab}
	/>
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
