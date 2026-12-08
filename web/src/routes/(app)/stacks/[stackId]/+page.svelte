<script lang="ts">
	import { beforeNavigate, goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		ArrowDownToLine,
		EllipsisVertical,
		GitBranch,
		Play,
		PowerOff,
		Rocket,
		RotateCw,
		Square,
		Trash2
	} from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import DeleteStackDialog from '#lib/components/DeleteStackDialog.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import OperationView from '#lib/components/OperationView.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StackDeployPanel from '#lib/components/StackDeployPanel.svelte';
	import StackEditorPanel from '#lib/components/StackEditorPanel.svelte';
	import StackGitPanel from '#lib/components/StackGitPanel.svelte';
	import StackHistoryPanel from '#lib/components/StackHistoryPanel.svelte';
	import StackSecretsPanel from '#lib/components/StackSecretsPanel.svelte';
	import StackServicesPanel from '#lib/components/StackServicesPanel.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import {
		ApiFailure,
		api,
		call,
		errorMessage,
		type Environment,
		type StackAction,
		type StackDetail,
		type StackOperation
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canInEnvironment, type StackGit } from '#lib/git.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { operationKindLabel, stackStatusLabel, stackStatusTone } from '#lib/stacks.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	const stackId = $derived(page.params.stackId ?? '');

	let stack = $state<StackDetail | undefined>();
	let environment = $state<Environment | undefined>();
	let failure = $state('');
	let notFound = $state(false);
	let activeOp = $state<StackOperation | undefined>();
	let historyKey = $state(0);
	let dirty = $state(false);
	let acting = $state(false);
	let editorPanel: StackEditorPanel | undefined = $state();
	/** Git source: null when not connected, undefined until loaded (or without git:read). */
	let git = $state<StackGit | null | undefined>();
	let gitFailure = $state('');

	const listHref = $derived(
		stack ? `/stacks?env=${encodeURIComponent(stack.environmentId)}` : '/stacks'
	);

	useBreadcrumbs(() => [
		{ label: m.nav_stacks(), href: listHref },
		{ label: stack?.name ?? stackId }
	]);

	async function load() {
		try {
			const s = await call(api.GET('/stacks/{stackId}', { params: { path: { stackId } } }));
			stack = s;
			failure = '';
			// Pick up an operation started elsewhere (another tab, another user).
			if (!activeOp && s.busy && s.lastOperation?.status === 'running') {
				activeOp = s.lastOperation;
			}
			await loadGit(s.environmentId);
			if (!environment || environment.id !== s.environmentId) {
				environment = (await call(api.GET('/environments')).catch(() => [])).find(
					(e) => e.id === s.environmentId
				);
			}
		} catch (err) {
			notFound = err instanceof ApiFailure && err.status === 404;
			failure = errorMessage(err);
		}
	}

	async function loadGit(envId: string) {
		if (!canInEnvironment('git:read', envId)) return;
		// Not connected stacks are only re-checked while the Git tab is open.
		if (git === null && tab !== 'git') return;
		try {
			git = await call(api.GET('/stacks/{stackId}/git', { params: { path: { stackId } } }));
			gitFailure = '';
		} catch (err) {
			if (err instanceof ApiFailure && err.code === 'not_connected') {
				git = null;
				gitFailure = '';
			} else gitFailure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 5_000);

	const canWrite = $derived(session.can('stack:write'));
	const canDeploy = $derived(session.can('stack:deploy'));
	const canReveal = $derived(session.can('stack:secrets.read'));
	const running = $derived(activeOp?.status === 'running');
	const busy = $derived(!!stack?.busy || running || acting);
	const envId = $derived(stack?.environmentId ?? '');
	const canGitRead = $derived(!!envId && canInEnvironment('git:read', envId));
	const canGitManage = $derived(!!envId && canInEnvironment('git:manage', envId));

	// Tabs
	const tabs: TabItem[] = $derived([
		{ id: 'editor', label: m.stack_tab_editor() },
		{ id: 'deploy', label: m.stack_tab_deploy() },
		...(canGitRead ? [{ id: 'git', label: m.git_tab() }] : []),
		{ id: 'services', label: m.stack_tab_services() },
		{ id: 'secrets', label: m.stack_tab_secrets() },
		{ id: 'history', label: m.stack_tab_history() }
	]);
	const tabIdsList = ['editor', 'deploy', 'git', 'services', 'secrets', 'history'];
	const requestedTab = page.url.searchParams.get('tab');
	let tab = $state(requestedTab && tabIdsList.includes(requestedTab) ? requestedTab : 'editor');

	const editorIds = tabIds('st', 'editor');

	function onTab(id: string) {
		const url = new URL(page.url.href);
		if (id === 'editor') url.searchParams.delete('tab');
		else url.searchParams.set('tab', id);
		void goto(url, { replace: true, shallow: true });
	}

	function showTab(id: string) {
		tab = id;
		onTab(id);
	}

	// Operations
	function started(op: StackOperation) {
		activeOp = op;
		if (stack) stack = { ...stack, busy: true };
	}

	function finished(op: StackOperation) {
		activeOp = op;
		const kind = operationKindLabel(op.kind);
		if (op.status === 'succeeded')
			toasts.success(m.op_succeeded({ kind, name: stack?.name ?? '' }));
		else toasts.error(m.op_failed({ kind, name: stack?.name ?? '' }), m.op_failed_detail());
		historyKey++;
		void refresh();
	}

	async function action(a: StackAction, body?: { volumes?: boolean }) {
		acting = true;
		try {
			const op = await call(
				api.POST('/stacks/{stackId}/actions/{action}', {
					params: { path: { stackId, action: a } },
					body
				})
			);
			started(op);
		} catch (err) {
			toasts.error(m.stack_action_failed({ action: actionLabels[a]() }), errorMessage(err));
		} finally {
			acting = false;
		}
	}

	const actionLabels: Record<StackAction, () => string> = {
		start: m.action_start,
		stop: m.action_stop,
		restart: m.action_restart,
		pull: m.stack_action_pull,
		down: m.stack_action_down
	};

	const status = $derived(stack?.status);
	const deployed = $derived((stack?.services.total ?? 0) > 0);
	const primary = $derived.by(() => {
		if (!canDeploy || !stack || stack.activeRevision == null) return [] as StackAction[];
		const out: StackAction[] = [];
		if (status === 'stopped' || status === 'partial') out.push('start');
		if (status === 'running' || status === 'partial') out.push('restart', 'stop');
		return out;
	});
	const primaryIcons = { start: Play, restart: RotateCw, stop: Square, pull: Play, down: Play };

	let downOpen = $state(false);
	let downVolumes = $state(false);
	let deleteOpen = $state(false);

	const menuItems = $derived.by(() => {
		const list: MenuEntry[] = [];
		if (!canDeploy || !stack) return list;
		const deployedOnce = stack.activeRevision != null;
		list.push({
			label: m.stack_action_pull(),
			icon: ArrowDownToLine,
			disabled: busy || !deployedOnce,
			onselect: () => void action('pull')
		});
		list.push({
			label: m.stack_action_down_ellipsis(),
			icon: PowerOff,
			disabled: busy || !deployed,
			onselect: () => {
				downVolumes = false;
				downOpen = true;
			}
		});
		list.push('separator');
		list.push({
			label: m.stack_delete_ellipsis(),
			icon: Trash2,
			danger: true,
			disabled: busy,
			hint: busy ? m.stack_busy_short() : undefined,
			onselect: () => (deleteOpen = true)
		});
		return list;
	});

	async function confirmDown() {
		downOpen = false;
		await action('down', { volumes: downVolumes });
	}

	// Unsaved editor changes: ask before leaving the page.
	let leaveOpen = $state(false);
	let leaveTarget: URL | undefined;
	let leaveConfirmed = false;

	beforeNavigate((nav) => {
		if (!dirty || leaveConfirmed) return;
		if (nav.type === 'leave') {
			// Closing or reloading the tab: the browser shows its own prompt.
			nav.cancel();
			return;
		}
		if (!nav.to || nav.to.url.pathname === page.url.pathname) return;
		nav.cancel();
		leaveTarget = nav.to.url;
		leaveOpen = true;
	});

	function leave() {
		leaveConfirmed = true;
		leaveOpen = false;
		if (leaveTarget) void goto(leaveTarget);
	}
</script>

<svelte:head><title>{stack?.name ?? m.nav_stacks()} · CON10ER</title></svelte:head>

{#if !stack}
	{#if failure}
		<Notice kind="error" title={notFound ? m.stack_not_found() : m.stack_load_failed()}>
			{failure}
			<a href="/stacks" class="ml-1 font-semibold text-brand-blue underline">{m.stack_back()}</a>
		</Notice>
	{:else}
		<Spinner label={m.common_loading()} />
	{/if}
{:else}
	<div class="flex flex-col gap-5">
		<div class="flex flex-wrap items-start justify-between gap-4">
			<div class="flex min-w-0 flex-col gap-2">
				<div class="flex flex-wrap items-center gap-3">
					<h1 class="font-display text-[28px] leading-tight font-bold break-all">{stack.name}</h1>
					<StatusChip tone={stackStatusTone(stack.status)} label={stackStatusLabel(stack.status)} />
					{#if git}
						<button
							type="button"
							class="inline-flex items-center gap-1.5 rounded-full bg-chip-info px-2.5 py-1 text-[11px] font-semibold tracking-wide uppercase"
							title={git.repoUrl}
							onclick={() => showTab('git')}
						>
							<GitBranch class="size-3.5" aria-hidden="true" />{m.git_badge()}
							<span class="sr-only">: {git.repoUrl}</span>
						</button>
					{/if}
					{#if stack.draft.differsFromActive && stack.activeRevision != null}
						<span
							class="rounded-full bg-chip-warn px-2.5 py-1 text-[11px] font-semibold tracking-wide uppercase"
						>
							{m.stack_draft_differs()}
						</span>
					{/if}
				</div>
				<div class="flex flex-wrap gap-x-5 gap-y-1 text-[13px] text-ink-muted">
					<span>
						{m.stack_host()}
						<strong class="font-semibold text-ink">
							{environment?.name ?? stack.environmentId}
						</strong>
					</span>
					<span>
						{m.stack_revision()}
						<strong class="font-semibold text-ink">
							{stack.activeRevision != null ? `#${stack.activeRevision}` : '–'}
						</strong>
					</span>
					{#if stack.deployedAt}
						<span title={formatDateTime(stack.deployedAt)}>
							{m.stack_deployed_when({ when: formatRelative(stack.deployedAt) })}
						</span>
					{/if}
					<span>
						{m.stacks_counts({ running: stack.services.running, total: stack.services.total })}
					</span>
				</div>
			</div>
			<div class="flex flex-wrap items-center gap-2">
				{#each primary as a (a)}
					{@const Icon = primaryIcons[a]}
					<button
						type="button"
						class="btn btn-secondary h-[38px] text-ink"
						disabled={busy}
						onclick={() => action(a)}
					>
						<Icon class="size-4" aria-hidden="true" />{actionLabels[a]()}
					</button>
				{/each}
				{#if canDeploy}
					<button
						type="button"
						class="btn btn-primary h-[38px]"
						disabled={busy}
						onclick={() => showTab('deploy')}
					>
						<Rocket class="size-4" aria-hidden="true" />{m.deploy_button()}
					</button>
				{/if}
				{#if menuItems.length}
					<Menu label={m.stack_more_actions({ name: stack.name })} items={menuItems}>
						{#snippet trigger()}
							<EllipsisVertical class="size-[18px]" aria-hidden="true" />
						{/snippet}
					</Menu>
				{/if}
			</div>
		</div>

		{#if failure}
			<Notice kind="warning" title={m.detail_refresh_failed()}>{failure}</Notice>
		{/if}

		{#if busy && !activeOp}
			<Notice kind="info">{m.stack_busy()}</Notice>
		{/if}

		{#if activeOp}
			<OperationView
				{stackId}
				operation={activeOp}
				onfinished={finished}
				onclose={() => (activeOp = undefined)}
			/>
		{/if}

		<Tabs items={tabs} bind:value={tab} prefix="st" label={m.stack_sections()} onchange={onTab} />

		<!-- The editor stays mounted so unsaved text, undo history and cursor survive tab changes. -->
		<div
			id={editorIds.panel}
			role="tabpanel"
			aria-labelledby={editorIds.tab}
			class={tab === 'editor' ? '' : 'hidden'}
		>
			<StackEditorPanel
				bind:this={editorPanel}
				{stack}
				{canWrite}
				visible={tab === 'editor'}
				bind:dirty
				{git}
				onshowgit={() => showTab('git')}
				onsaved={(draft) => {
					if (stack) stack = { ...stack, draft };
				}}
				onshowsecrets={() => showTab('secrets')}
			/>
		</div>
		{#if tab === 'deploy'}
			{@const ids = tabIds('st', 'deploy')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<StackDeployPanel
					{stack}
					{canDeploy}
					{busy}
					{dirty}
					onsave={() => editorPanel?.save()}
					onstarted={started}
				/>
			</div>
		{:else if tab === 'git' && canGitRead}
			{@const ids = tabIds('st', 'git')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<StackGitPanel
					{stack}
					{git}
					failure={gitFailure}
					canManage={canGitManage}
					canManageGlobal={session.can('git:manage')}
					{canDeploy}
					{busy}
					{dirty}
					onchanged={refresh}
					onstarted={started}
				/>
			</div>
		{:else if tab === 'services'}
			{@const ids = tabIds('st', 'services')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<StackServicesPanel {stack} {canDeploy} {busy} onstarted={started} />
			</div>
		{:else if tab === 'secrets'}
			{@const ids = tabIds('st', 'secrets')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<StackSecretsPanel {stackId} {canWrite} {canReveal} />
			</div>
		{:else if tab === 'history'}
			{@const ids = tabIds('st', 'history')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<StackHistoryPanel
					{stack}
					{canDeploy}
					{busy}
					reloadKey={historyKey}
					onstarted={(op) => {
						started(op);
						historyKey++;
					}}
				/>
			</div>
		{/if}
	</div>

	<ConfirmDialog
		bind:open={downOpen}
		title={m.stack_down_title({ name: stack.name })}
		description={m.stack_down_description()}
		confirmLabel={m.stack_action_down()}
		danger
		onconfirm={confirmDown}
	>
		<label class="flex items-start gap-3 text-sm">
			<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={downVolumes} />
			<span>
				<span class="font-medium">{m.stack_remove_volumes()}</span>
				<span class="block text-ink-muted">{m.stack_remove_volumes_hint()}</span>
			</span>
		</label>
	</ConfirmDialog>

	<DeleteStackDialog
		bind:open={deleteOpen}
		{stackId}
		name={stack.name}
		{deployed}
		ondeleted={() => {
			leaveConfirmed = true;
			void goto(listHref);
		}}
	/>

	<Modal bind:open={leaveOpen} size="sm" title={m.editor_leave_title()}>
		<p class="text-sm text-ink-muted">{m.editor_leave_description()}</p>
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (leaveOpen = false)}>
				{m.editor_leave_stay()}
			</button>
			<button type="button" class="btn btn-danger" onclick={leave}>
				{m.editor_leave_discard()}
			</button>
		{/snippet}
	</Modal>
{/if}
