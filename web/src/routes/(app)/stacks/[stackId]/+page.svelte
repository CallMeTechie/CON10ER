<script lang="ts">
	import { beforeNavigate, goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		ArrowDownToLine,
		EllipsisVertical,
		Layers,
		Play,
		PowerOff,
		RotateCcw,
		RotateCw,
		Square,
		Trash2
	} from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import DeleteStackDialog from '#lib/components/DeleteStackDialog.svelte';
	import StackAppNotice from '#lib/components/apps/StackAppNotice.svelte';
	import StackDomainsPanel from '#lib/components/domains/StackDomainsPanel.svelte';
	import DomainWizard from '#lib/components/domains/DomainWizard.svelte';
	import GitWritebackDialog from '#lib/components/GitWritebackDialog.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import OperationView from '#lib/components/OperationView.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StackDeployDialog from '#lib/components/StackDeployDialog.svelte';
	import StackEditorPanel from '#lib/components/StackEditorPanel.svelte';
	import StackExpectedVars from '#lib/components/StackExpectedVars.svelte';
	import StackGitPanel from '#lib/components/StackGitPanel.svelte';
	import StackGraphPanel from '#lib/components/StackGraphPanel.svelte';
	import StackHistoryPanel from '#lib/components/StackHistoryPanel.svelte';
	import StackSecretsPanel from '#lib/components/StackSecretsPanel.svelte';
	import StackCheckPanel from '#lib/components/scanmods/StackCheckPanel.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import AssistantIcon from '#lib/components/icons/AssistantIcon.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import {
		ApiFailure,
		api,
		call,
		errorMessage,
		type Environment,
		type StackAction,
		type StackDetail,
		type StackOperation,
		type StackPlan,
		type StackRevision,
		type ValidationResult
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { assistantChanges, changedLines, touchesStack } from '#lib/assistantdock.svelte.ts';
	import { dockChat } from '#lib/assistantdockchat.svelte.ts';
	import { clockTime } from '#lib/approvals.svelte.ts';
	import { composeChanges } from '#lib/compose-edit.ts';
	import { envNames } from '#lib/compose-outline.ts';
	import {
		envUpsert,
		missingVariables,
		placeOf,
		varInputId,
		type VarPlace
	} from '#lib/stackvars.ts';
	import { canAnywhere, canInEnvironment, type StackGit } from '#lib/git.ts';
	import StackEntryCard from '#lib/components/cloud/StackEntryCard.svelte';
	import CloudNotices from '#lib/components/cloud/CloudNotices.svelte';
	import ResetStackDialog from '#lib/components/cloud/ResetStackDialog.svelte';
	import { cloudHeld, mayStart, meCloud, workspace } from '#lib/cloud.svelte.ts';
	import { CLOUD_ID, isCloud } from '#lib/cloudenv.ts';
	import { shellData } from '#lib/shell.svelte.ts';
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
	let compose = $state('');
	let env = $state('');
	let plan = $state<StackPlan | undefined>();
	let validation = $state<ValidationResult | undefined>();
	/** compose.yaml of the active revision; undefined when never deployed. */
	let baseline = $state<string | undefined>();
	let writebackOpen = $state(false);
	/** Git source: null when not connected, undefined until loaded (or without git:read). */
	let git = $state<StackGit | null | undefined>();
	let gitFailure = $state('');

	/** In CON10ER Cloud: no host to show, reset from the daily backup, no scans. */
	const cloud = $derived(isCloud(environment));
	const listHref = $derived(
		stack && !cloud ? `/stacks?env=${encodeURIComponent(stack.environmentId)}` : '/stacks'
	);

	useBreadcrumbs(() => [
		{ label: m.nav_stacks(), href: listHref },
		{ label: stack?.name ?? stackId },
		...(stack && tab !== 'overview'
			? [{ label: tab === 'domains' ? m.dom_tab() : m.stk_crumb_edit() }]
			: [])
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
			await loadGit(s);
			if (meCloud()) void workspace.refresh().catch(() => undefined);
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

	async function loadGit(s: StackDetail) {
		// Stacks without a Git source have nothing to fetch.
		if (!s.gitConnected) {
			git = null;
			gitFailure = '';
			return;
		}
		if (!canInEnvironment('git:read', s.environmentId)) return;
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

	// The assistant changed this stack (0.8.0): follow at once and highlight.
	/** "geändert durch Assistent, freigegeben von …" after the assistant's change. */
	let assistantNote = $state('');
	let secretsHighlight = $state('');
	let seenChange = 0;
	$effect(() => {
		const c = assistantChanges.last;
		if (!c || c.seq === seenChange || !touchesStack(c, stackId)) return;
		seenChange = c.seq;
		void refresh();
		const a = dockChat.plans[c.approvalId];
		assistantNote = m.dock_stack_changed_by({
			users: a?.approvedBy ?? '',
			time: clockTime(new Date(c.at).toISOString())
		});
		const section = c.target.section ?? '';
		if (section === 'secrets') {
			const name = (c.step.arguments as Record<string, unknown>)['name'];
			secretsHighlight = typeof name === 'string' ? name : '';
			if (c.reveal && tab !== 'secrets') showTab('secrets');
			setTimeout(() => (secretsHighlight = ''), 6000);
			return;
		}
		if (c.step.diff || c.step.tool.startsWith('stack_')) {
			if (c.reveal && tab !== 'compose') showTab('compose');
			void editorPanel?.followAssistant(changedLines(c.step.diff));
		}
	});

	const canWrite = $derived(session.can('stack:write') && !cloudHeld());
	const canDeploy = $derived(session.can('stack:deploy') && !cloudHeld());
	const canReveal = $derived(session.can('stack:secrets.read'));
	const running = $derived(activeOp?.status === 'running');
	/** It is back by itself in a moment. */
	const back = $derived(stack?.hold === 'resuming' || stack?.hold === 'maintenance');
	const busy = $derived(!!stack?.busy || back || running || acting);
	const envId = $derived(stack?.environmentId ?? '');
	const canGitRead = $derived(!!envId && canInEnvironment('git:read', envId));
	const canGitManage = $derived(!!envId && canInEnvironment('git:manage', envId) && !cloudHeld());
	// Domains per project (M26): reading needs proxy:read on the host, changing proxy:manage.
	const canDomains = $derived(!!envId && canInEnvironment('proxy:read', envId));
	const canDomainsManage = $derived(
		!!envId && canInEnvironment('proxy:manage', envId) && canWrite && canDeploy
	);
	let domainPending = $state(false);

	// Tabs: the files, then secrets, the graphical overview and the history.
	// Scanner modules of the tenant that check stacks (tab "Prüfung").
	let checkModules = $state<string[]>([]);
	let checkCount = $state<number | undefined>();
	$effect(() => {
		if (!canAnywhere('scan:read')) return;
		void call(api.GET('/scan-modules'))
			.then((st) => {
				checkModules = st.modules
					.filter((x) => (x.key === 'config' || x.key === 'secrets') && x.usable)
					.map((x) => x.key);
			})
			.catch(() => {});
	});
	const tabIdsList = [
		'overview',
		'compose',
		'env',
		'secrets',
		'check',
		'graph',
		'history',
		'git',
		'domains'
	];
	/** Tab names of earlier versions, so old links still land in the right place. */
	const legacyTabs: Record<string, string> = {
		editor: 'compose',
		deploy: 'compose',
		services: 'graph'
	};
	const requestedTab = page.url.searchParams.get('tab') ?? '';
	const wantedTab = legacyTabs[requestedTab] ?? requestedTab;
	// In CON10ER Cloud a stack opens with its address, elsewhere with its file.
	let tab = $state(tabIdsList.includes(wantedTab) ? wantedTab : meCloud() ? 'overview' : 'compose');
	/** A stack that was never started has nothing to open yet, only a file to write. */
	const written = $derived(stack?.status === 'draft' && !stack.busy && !activeOp);
	const hasOverview = $derived(cloud && !written);
	const firstTab = $derived(hasOverview ? 'overview' : 'compose');
	$effect(() => {
		if (tab === 'overview' && stack && environment && !hasOverview) tab = 'compose';
	});

	// Variables of the Compose file without value, by the tab their value goes to.
	let chosenPlaces = $state<Record<string, VarPlace>>({});
	const missingVars = $derived(missingVariables(validation?.variables));
	const missingSecrets = $derived(missingVars.filter((v) => placeOf(v, chosenPlaces) === 'secret'));
	const missingEnv = $derived(missingVars.filter((v) => placeOf(v, chosenPlaces) === 'env'));
	const missingAlert = (n: number) =>
		n === 0 ? undefined : n === 1 ? m.v041_tab_missing_one() : m.v041_tab_missing({ count: n });

	/** Shows the tab with the input for a missing variable and focuses it. */
	function showVar(name: string, place: VarPlace) {
		showTab(place === 'secret' ? 'secrets' : 'env');
		requestAnimationFrame(() => {
			const el = document.getElementById(varInputId(name));
			el?.scrollIntoView({ block: 'center' });
			el?.focus();
		});
	}

	function switchVar(name: string, to: VarPlace) {
		chosenPlaces = { ...chosenPlaces, [name]: to };
		showVar(name, to);
	}

	/** Writes values of missing variables into the .env (replacing empty lines) and saves the draft. */
	async function saveEnvValues(values: { name: string; value: string }[]) {
		let text = env;
		for (const { name, value } of values) text = envUpsert(text, name, value);
		editorPanel?.replaceEnv(text);
		if (!(await editorPanel?.save(true))) throw new Error(m.editor_save_failed());
	}

	const tabs: TabItem[] = $derived([
		...(hasOverview ? [{ id: 'overview', label: m.entry_tab() }] : []),
		{ id: 'compose', label: 'compose.yaml', dot: dirty },
		{
			id: 'env',
			label: '.env',
			count: envNames(env).length,
			alert: missingAlert(missingEnv.length)
		},
		{
			id: 'secrets',
			label: m.stack_tab_secrets(),
			count: stack?.secretNames.length ?? 0,
			alert: missingAlert(missingSecrets.length)
		},
		// Configuration check and secret scan of the stack (scanner modules, 0.9.0).
		...(!cloud && (checkModules.length || tab === 'check')
			? [{ id: 'check', label: m.sm_tab_check(), count: checkCount }]
			: []),
		{ id: 'graph', label: m.stk_tab_graph() },
		{ id: 'history', label: m.stk_tab_history() },
		...(canGitRead && (stack?.gitConnected || tab === 'git')
			? [{ id: 'git', label: m.git_tab() }]
			: []),
		...(canDomains ? [{ id: 'domains', label: m.dom_tab() }] : [])
	]);

	const editorVisible = $derived(tab === 'compose' || tab === 'env');

	// Graphical view: changes are counted against the deployed revision (as the editor marks them).
	const graphBaseline = $derived(baseline ?? stack?.draft.compose ?? '');
	const graphChanges = $derived(
		tab === 'graph' ? (composeChanges(graphBaseline, compose)?.length ?? 0) : 0
	);
	const canWriteBack = $derived(!!stack?.gitConnected && canGitManage && canWrite);
	/** owner/repo of the Git source for the header. */
	const repoShort = $derived.by(() => {
		const url = git?.repoUrl ?? '';
		const path = url.replace(/^[a-z+]+:\/\/[^/]+\//i, '').replace(/^[^@/]+@[^:]+:/, '');
		return (
			path
				.replace(/\.git$/, '')
				.split('/')
				.filter(Boolean)
				.slice(-2)
				.join('/') || url
		);
	});
	const editorIds = $derived(tabIds('st', tab === 'env' ? 'env' : 'compose'));

	function onTab(id: string) {
		const url = new URL(page.url.href);
		if (id === firstTab) url.searchParams.delete('tab');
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

	// After the first deploy of a stack without a domain: offer "Domains einrichten" (0.4.1).
	let offerDomains = $state(false);
	let domainWizardOpen = $state(false);

	function finished(op: StackOperation) {
		activeOp = op;
		offerDomains =
			op.status === 'succeeded' &&
			op.kind === 'deploy' &&
			op.revision === 1 &&
			!stack?.domain &&
			canDomainsManage;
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
		down: m.stack_action_down,
		recreate: m.stk_op_recreate
	};

	const status = $derived(stack?.status);
	const deployed = $derived((stack?.services.total ?? 0) > 0);

	let downOpen = $state(false);
	let downVolumes = $state(false);
	let deleteOpen = $state(false);
	let deployOpen = $state(false);
	let resetOpen = $state(false);
	let discardOpen = $state(false);

	const menuItems = $derived.by(() => {
		const list: MenuEntry[] = [];
		if (!canDeploy || !stack) return list;
		const deployedOnce = stack.activeRevision != null;
		const lifecycle: [StackAction, typeof Play][] = [];
		if (deployedOnce && (status === 'stopped' || status === 'partial')) {
			lifecycle.push(['start', Play]);
		}
		if (status === 'running' || status === 'partial') {
			lifecycle.push(['restart', RotateCw], ['stop', Square]);
		}
		for (const [a, icon] of lifecycle) {
			list.push({ label: actionLabels[a](), icon, disabled: busy, onselect: () => void action(a) });
		}
		if (lifecycle.length) list.push('separator');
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
		if (cloud && workspace.value?.backupEnabled && mayStart())
			list.push({
				label: m.cloud_reset_open(),
				icon: RotateCcw,
				disabled: busy,
				onselect: () => (resetOpen = true)
			});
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

	function openDeploy() {
		editorPanel?.check();
		deployOpen = true;
	}

	function onKeydown(e: KeyboardEvent) {
		if (!editorVisible || e.defaultPrevented) return;
		if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
			e.preventDefault();
			editorPanel?.check();
		}
	}

	// Rollback from the revisions card
	let rollbackTarget = $state<StackRevision | undefined>();
	let rollbackOpen = $state(false);

	async function rollback() {
		if (!rollbackTarget) return;
		const rev = rollbackTarget.revision;
		rollbackOpen = false;
		try {
			const op = await call(
				api.POST('/stacks/{stackId}/deploy', {
					params: { path: { stackId } },
					body: { revision: rev, pull: false }
				})
			);
			started(op);
		} catch (err) {
			toasts.error(m.stk_rollback_failed({ rev }), errorMessage(err));
		}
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

{#snippet entryCard(look: 'page' | 'setup')}
	{#if stack && environment && !stack.hold}
		<StackEntryCard
			{look}
			{stackId}
			stackName={stack.name}
			environmentId={envId}
			reload={`${stack.status}/${activeOp?.status}/${stack.domain}/${historyKey}`}
			ondomains={canDomainsManage ? () => showTab('domains') : undefined}
			onedit={() => showTab('compose')}
		/>
	{/if}
{/snippet}

{#snippet operation()}
	{#if activeOp}
		<OperationView
			{stackId}
			operation={activeOp}
			onfinished={finished}
			onclose={() => (activeOp = undefined)}
		/>
	{/if}
{/snippet}

<svelte:head><title>{stack?.name ?? m.nav_stacks()} · CON10ER</title></svelte:head>
<svelte:window onkeydown={onKeydown} />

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
	<div class="flex flex-col gap-[18px]">
		<div class="flex flex-wrap items-start justify-between gap-4 @main-xl:flex-nowrap">
			<div class="flex min-w-0 flex-col gap-2">
				<div class="flex flex-wrap items-center gap-3">
					<h1 class="font-display text-[28px] leading-tight font-bold break-all">{stack.name}</h1>
					{#if tab === 'domains' && domainPending}
						<span
							class="rounded-full bg-chip-warn px-2.5 py-1 text-xs font-semibold text-[#92400e]"
							role="status"
						>
							{m.dom_pending_chip()}
						</span>
					{:else if graphChanges > 0}
						<span
							class="rounded-full bg-chip-warn px-2.5 py-1 text-xs font-semibold text-[#92400e]"
							role="status"
						>
							{graphChanges === 1 ? m.stk2_changes_one() : m.stk2_changes({ count: graphChanges })}
						</span>
					{:else if dirty}
						<span
							class="rounded-full bg-chip-warn px-2.5 py-1 text-xs font-semibold text-[#92400e]"
							role="status"
						>
							{m.editor_unsaved()}
						</span>
					{:else if stack.draft.differsFromActive && stack.activeRevision != null}
						<span
							class="rounded-full bg-chip-warn px-2.5 py-1 text-xs font-semibold text-[#92400e]"
						>
							{m.stk_not_deployed_changes()}
						</span>
					{:else}
						<StatusChip
							tone={back ? 'info' : stack.hold ? 'warn' : stackStatusTone(stack.status)}
							label={back
								? stack.hold === 'maintenance'
									? m.cloud_upkeep()
									: m.cloud_starting()
								: stack.hold
									? m.cloud_held()
									: stackStatusLabel(stack.status)}
						/>
					{/if}
					{#if stack.group}
						<a
							href="/stacks?{new URLSearchParams({
								env: cloud ? CLOUD_ID : stack.environmentId,
								group: stack.group.id
							})}"
							class="inline-flex items-center gap-1.5 rounded-full border border-line bg-card px-2.5 py-1 text-xs font-semibold text-ink-muted hover:border-select-line hover:text-brand-blue"
							title={m.sg_chip_title({ name: stack.group.name })}
						>
							<Layers class="size-3.5" aria-hidden="true" />{stack.group.name}
						</a>
					{/if}
				</div>
				{#if tab === 'domains'}
					<div class="text-[13px] text-ink-muted">
						{cloud && stack.activeRevision != null
							? m.stk_meta_revision({ rev: stack.activeRevision })
							: cloud
								? m.stk_meta_never_deployed()
								: stack.activeRevision != null
									? m.dom_stack_meta({
											host: environment?.name ?? stack.environmentId,
											rev: stack.activeRevision,
											count: stack.servicesDetail.length || stack.services.total
										})
									: `${m.stack_host()} ${environment?.name ?? stack.environmentId} · ${m.stk_meta_never_deployed()}`}
					</div>
				{:else}
					{#if assistantNote}
						<span
							class="inline-flex items-center gap-1.5 self-start rounded-full bg-[#eefaf2] px-2.5 py-0.5 text-[11.5px] font-semibold text-[#166534]"
							role="status"
							data-testid="stack-assistant-note"
						>
							<AssistantIcon class="size-3" />{assistantNote}
						</span>
					{/if}
					<div class="flex flex-wrap gap-x-[18px] gap-y-1 text-[13px] text-ink-muted">
						{#if environment && !cloud}
							<span>{m.stack_host()} {environment.name}</span>
						{:else if environment && !shellData.cloudOnly}
							<span>{environment.name}</span>
						{/if}
						<span>
							{#if stack.activeRevision != null}
								{m.stk_meta_revision({ rev: stack.activeRevision })}
								{#if stack.deployedAt}
									<span title={formatDateTime(stack.deployedAt)}>
										· {m.stk_meta_deployed({ when: formatRelative(stack.deployedAt) })}
									</span>
								{/if}
							{:else}
								{m.stk_meta_never_deployed()}
							{/if}
						</span>
						<span>
							{#if stack.gitConnected}
								{m.stk_meta_source_git()}
								{#if git}
									·
									<button
										type="button"
										class="hover:underline"
										title={git.repoUrl}
										onclick={() => showTab('git')}
									>
										<span class="font-mono text-ink">{repoShort}</span>
										{#if git.ref}@ {git.ref}{/if}
									</button>
								{/if}
							{:else}
								{m.stk_meta_source_local()}
								{#if canGitManage}
									·
									<button
										type="button"
										class="font-semibold text-brand-blue hover:underline"
										onclick={() => showTab('git')}
									>
										{m.stk_meta_connect_git()}
									</button>
								{/if}
							{/if}
						</span>
					</div>
				{/if}
			</div>
			<div class="flex flex-wrap items-center gap-2 @main-xl:shrink-0">
				{#if tab === 'domains'}
					<a
						class="btn ask h-[42px] px-3.5 text-[15px]"
						href="/assistant?prompt={encodeURIComponent(m.dom_ask_prompt({ name: stack.name }))}"
					>
						<AssistantIcon class="size-3.5 text-brand-blue" />{m.dom_ask_assistant()}
					</a>
				{:else}
					{#if canWrite && (tab !== 'overview' || dirty)}
						<button
							type="button"
							class="btn btn-ghost"
							disabled={!dirty}
							onclick={() => (discardOpen = true)}
						>
							{m.stk_discard()}
						</button>
					{/if}
					<!-- In the graph of a Git stack, taking changes to the repository replaces saving. -->
					{#if canWrite && (tab !== 'overview' || dirty) && !(tab === 'graph' && canWriteBack)}
						<button
							type="button"
							class="btn btn-secondary"
							disabled={!dirty}
							onclick={() => editorPanel?.save()}
							aria-keyshortcuts="Control+S Meta+S"
						>
							{m.common_save()}
						</button>
					{/if}
					{#if canWriteBack && tab !== 'overview'}
						<button type="button" class="btn btn-secondary" onclick={() => (writebackOpen = true)}>
							{m.stk2_writeback()}
						</button>
					{/if}
					{#if canDeploy && (tab !== 'overview' || dirty || stack.draft.differsFromActive)}
						<button type="button" class="btn btn-primary" disabled={busy} onclick={openDeploy}>
							{m.stk_check_and_deploy()}
						</button>
					{/if}
					{#if menuItems.length}
						<Menu
							label={m.stack_more_actions({ name: stack.name })}
							items={menuItems}
							triggerClass="btn btn-secondary size-10 p-0 text-ink-muted"
						>
							{#snippet trigger()}
								<EllipsisVertical class="size-[18px]" aria-hidden="true" />
							{/snippet}
						</Menu>
					{/if}
				{/if}
			</div>
		</div>

		{#if failure}
			<Notice kind="warning" title={m.detail_refresh_failed()}>{failure}</Notice>
		{/if}

		{#if stack.hold === 'resuming'}
			<Notice kind="info" title={m.cloud_resuming_title()}>{m.cloud_resuming_text()}</Notice>
		{:else if stack.hold === 'maintenance'}
			<Notice kind="info">{m.cloud_upkeep_text()}</Notice>
		{:else if stack.hold}
			<Notice kind="warning" title={m.cloud_held_title()}>
				{stack.hold === 'suspended' ? m.cloud_held_locked() : m.cloud_held_ended()}
			</Notice>
		{/if}
		{#if cloud}<CloudNotices ws={workspace.value} {stackId} />{/if}

		{#if busy && !activeOp && !stack.hold}
			<Notice kind="info">{m.stack_busy()}</Notice>
		{/if}

		<StackAppNotice
			{stackId}
			canUpdate={canWrite && canDeploy}
			autoOpen={page.url.searchParams.get('app') === 'update'}
			onstarted={started}
			onchanged={() => {
				historyKey++;
				void refresh();
			}}
		/>

		{#if offerDomains && activeOp?.status === 'succeeded'}
			<Notice kind="info" title={m.v041_offer_domains_title()}>
				<p>{m.v041_offer_domains_text()}</p>
				<div class="mt-3 flex flex-wrap gap-2">
					<button
						type="button"
						class="btn btn-primary btn-sm"
						onclick={() => {
							domainWizardOpen = true;
							offerDomains = false;
						}}
					>
						{m.v041_offer_domains_button()}
					</button>
					<button type="button" class="btn btn-ghost btn-sm" onclick={() => (offerDomains = false)}>
						{m.v041_offer_domains_later()}
					</button>
				</div>
			</Notice>
		{/if}

		{#if tab !== 'overview'}
			<!-- An open first setup shows above every tab. -->
			{@render entryCard('setup')}
			{@render operation()}
		{/if}

		<Tabs items={tabs} bind:value={tab} prefix="st" label={m.stk_views()} onchange={onTab} />

		{#if tab === 'overview'}
			{@const ids = tabIds('st', 'overview')}
			<div
				id={ids.panel}
				role="tabpanel"
				aria-labelledby={ids.tab}
				tabindex="-1"
				class="flex flex-col gap-[18px]"
			>
				{@render entryCard('page')}
				{@render operation()}
			</div>
		{/if}

		<!-- The editor stays mounted so unsaved text, undo history and cursor survive tab changes. -->
		<div
			id={editorIds.panel}
			role="tabpanel"
			aria-labelledby={editorIds.tab}
			class={editorVisible ? '' : 'hidden'}
		>
			{#if tab === 'env' && missingEnv.length}
				<div class="mb-4">
					<StackExpectedVars
						kind="env"
						vars={missingEnv}
						{canWrite}
						onswitch={switchVar}
						onsave={saveEnvValues}
					/>
				</div>
			{/if}
			<StackEditorPanel
				bind:this={editorPanel}
				{stack}
				file={tab === 'env' ? 'env' : 'compose'}
				{canWrite}
				{canDeploy}
				{busy}
				reloadKey={historyKey}
				visible={editorVisible}
				bind:dirty
				bind:compose
				bind:env
				bind:plan
				bind:validation
				bind:baseline
				{git}
				onshowgit={() => showTab('git')}
				onsaved={(draft) => {
					if (stack) stack = { ...stack, draft };
				}}
				onshowsecrets={() => showTab('secrets')}
				onshowvar={showVar}
				{chosenPlaces}
				onshowhistory={() => showTab('history')}
				onrollback={(r) => {
					rollbackTarget = r;
					rollbackOpen = true;
				}}
			/>
		</div>
		{#if tab === 'graph'}
			{@const ids = tabIds('st', 'graph')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<StackGraphPanel
					{stack}
					{compose}
					baseline={graphBaseline}
					{canWrite}
					{canDeploy}
					{busy}
					onstarted={started}
					onedit={(text) => editorPanel?.replaceCompose(text)}
					onshowdiff={() => showTab('compose')}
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
		{:else if tab === 'domains' && canDomains}
			{@const ids = tabIds('st', 'domains')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<StackDomainsPanel
					{stack}
					hostName={environment?.name ?? stack.environmentId}
					canManage={canDomainsManage}
					{busy}
					reloadKey={historyKey}
					bind:pending={domainPending}
					onstarted={(op) => {
						started(op);
						historyKey++;
					}}
				/>
			</div>
		{:else if tab === 'check' && stack && !cloud}
			{@const ids = tabIds('st', 'check')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<StackCheckPanel
					{stackId}
					stackName={stack.name}
					environmentId={envId}
					modules={checkModules}
					oncount={(n) => (checkCount = n)}
				/>
			</div>
		{:else if tab === 'secrets'}
			{@const ids = tabIds('st', 'secrets')}
			<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab} tabindex="-1">
				<StackSecretsPanel
					{stackId}
					highlight={secretsHighlight}
					environmentId={envId}
					onstarted={(op) => started(op)}
					{canWrite}
					{canReveal}
					expected={missingSecrets}
					onswitchvar={switchVar}
					onchanged={() => {
						editorPanel?.check();
						void refresh();
					}}
				/>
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

	{#if canDomainsManage && stack.id}
		<DomainWizard
			bind:open={domainWizardOpen}
			stackId={stack.id}
			stackName={stack.name}
			hostName={environment?.name ?? stack.environmentId}
			onapplied={() => {
				historyKey++;
				void refresh();
			}}
		/>
	{/if}

	<StackDeployDialog
		bind:open={deployOpen}
		{stack}
		{dirty}
		{plan}
		{validation}
		{busy}
		onsave={async () => (await editorPanel?.save()) ?? false}
		ondraftchanged={load}
		onstarted={(op) => {
			started(op);
			historyKey++;
		}}
	/>

	{#if canWriteBack}
		<GitWritebackDialog
			bind:open={writebackOpen}
			{stack}
			{compose}
			{env}
			{dirty}
			{git}
			onsave={async () => (await editorPanel?.save()) ?? false}
			ondone={refresh}
		/>
	{/if}

	<ConfirmDialog
		bind:open={discardOpen}
		title={m.stk_discard_title()}
		description={m.stk_discard_description()}
		confirmLabel={m.stk_discard()}
		danger
		onconfirm={() => {
			discardOpen = false;
			editorPanel?.discard();
		}}
	/>

	<ConfirmDialog
		bind:open={rollbackOpen}
		title={m.stk_rollback_title({ rev: rollbackTarget?.revision ?? 0 })}
		description={m.stk_rollback_description()}
		confirmLabel={m.stk_rollback()}
		onconfirm={rollback}
	/>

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

	{#if cloud}
		<ResetStackDialog
			bind:open={resetOpen}
			stacks={[{ id: stackId, name: stack.name }]}
			{stackId}
			onstarted={(op) => {
				started(op);
				historyKey++;
			}}
		/>
	{/if}

	<DeleteStackDialog
		bind:open={deleteOpen}
		{stackId}
		name={stack.name}
		{deployed}
		{cloud}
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

<style>
	.ask {
		border: 1px solid var(--color-chip-info-line);
		background: var(--color-chip-info);
		color: var(--color-ink);
		font-weight: 600;
	}
</style>
