<script lang="ts">
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { ownHosts } from '#lib/cloudenv.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		Archive,
		FolderOpen,
		Gauge,
		Pencil,
		Plus,
		PlugZap,
		RefreshCw,
		RotateCcw,
		ShieldCheck,
		Trash2
	} from '@lucide/svelte';
	import BackupBrowseDialog from '#lib/components/BackupBrowseDialog.svelte';
	import BackupDbRestoreCard from '#lib/components/BackupDbRestoreCard.svelte';
	import BackupPolicyDialog from '#lib/components/BackupPolicyDialog.svelte';
	import BackupRepositoryDialog from '#lib/components/BackupRepositoryDialog.svelte';
	import BackupRestoreDialog from '#lib/components/BackupRestoreDialog.svelte';
	import BackupSnapshotsPanel from '#lib/components/BackupSnapshotsPanel.svelte';
	import BackupTargetsAside from '#lib/components/BackupTargetsAside.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import FullBackupTab from '#lib/components/fullbackup/FullBackupTab.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import {
		formatDuration,
		formatWhen,
		kindLabel,
		kindShort,
		policyStatus,
		repositoryLocation,
		repositoryStatus,
		usageView,
		type BackupOverview,
		type BackupPolicy,
		type BackupRepository,
		type BackupSnapshot,
		type Job
	} from '#lib/backups.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, formatDateTime, formatRelative, getLocale, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_backups() }]);

	type Tab = 'repositories' | 'policies' | 'snapshots' | 'complete';
	const initialTab = page.url.searchParams.get('tab');
	let tab = $state<Tab>(
		initialTab === 'repositories' || initialTab === 'snapshots' || initialTab === 'complete'
			? initialTab
			: 'policies'
	);
	/**
	 * CON10ER Cloud backs up its stacks itself: without own hosts only the full backup and its
	 * targets are left.
	 */
	const cloudOnly = $derived(shellData.cloudOnly);
	$effect(() => {
		if (cloudOnly && (tab === 'policies' || tab === 'snapshots')) tab = 'complete';
	});
	function onTab(id: string) {
		const url = new URL(page.url.href);
		if (id === 'policies') url.searchParams.delete('tab');
		else url.searchParams.set('tab', id);
		void goto(url, { replace: true, shallow: true });
	}

	const canManageRepos = $derived(session.can('backup:manage'));
	const canManagePolicies = $derived(canAnywhere('backup:manage'));
	const canSeeJobs = $derived(canAnywhere('job:read'));

	let environments = $state<Environment[]>([]);
	let repositories = $state<BackupRepository[] | undefined>();
	let policies = $state<BackupPolicy[] | undefined>();
	let overview = $state<BackupOverview | undefined>();
	let failure = $state('');

	const tabs = $derived<TabItem[]>([
		{ id: 'repositories', label: m.backup_tab_repositories(), count: repositories?.length },
		...(cloudOnly
			? []
			: [
					{ id: 'policies', label: m.backup_tab_policies(), count: policies?.length },
					{ id: 'snapshots', label: m.backup_tab_snapshots(), count: overview?.snapshots }
				]),
		{ id: 'complete', label: m.fb_tab() }
	]);

	const envById = (id: string | undefined) => environments.find((e) => e.id === id);
	const envName = (id: string | undefined) =>
		id ? (envById(id)?.name ?? id) : m.backup_host_any();
	const repoById = (id: string) => repositories?.find((r) => r.id === id);

	async function load() {
		try {
			const lang = getLocale() === 'en' ? 'en' : 'de';
			const [envs, repos, pols, ov] = await Promise.all([
				call(api.GET('/environments')).catch(() => [] as Environment[]),
				call(api.GET('/backup-repositories')),
				call(api.GET('/backup-policies', { params: { query: { lang } } })),
				call(api.GET('/backup-overview')).catch(() => undefined)
			]);
			environments = envs;
			repositories = repos;
			// The built-in database policy first, then by name.
			policies = [...pols].sort(
				(a, b) => Number(!!b.builtin) - Number(!!a.builtin) || a.name.localeCompare(b.name)
			);
			overview = ov;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	/** Hosts the user may create policies on. */
	const policyHosts = $derived(
		ownHosts(environments).filter((e) => session.canEnv('backup:manage', e.id))
	);

	// ----- Selection: the policy whose snapshots are shown -----
	let selectedId = $state('');
	const selected = $derived(
		policies?.find((p) => p.id === selectedId) ?? policies?.find((p) => p.builtin) ?? policies?.[0]
	);
	let snapRefresh = $state(0);
	let dbRestore = $state<BackupSnapshot | undefined>();
	let lastSelected = '';
	$effect(() => {
		const id = selected?.id ?? '';
		if (id !== lastSelected) {
			lastSelected = id;
			if (dbRestore && dbRestore.policyId !== id) dbRestore = undefined;
		}
	});

	// ----- Repositories -----
	let repoDialogOpen = $state(false);
	let repoEdit = $state<BackupRepository | undefined>();
	let repoBusy = $state<Record<string, string>>({});

	function openRepo(r?: BackupRepository) {
		repoEdit = r;
		repoDialogOpen = true;
	}

	async function repoAction(r: BackupRepository, action: 'init' | 'test') {
		repoBusy = { ...repoBusy, [r.id]: action };
		try {
			const path = { params: { path: { repositoryId: r.id } }, body: {} };
			const res = await call(
				action === 'init'
					? api.POST('/backup-repositories/{repositoryId}/init', path)
					: api.POST('/backup-repositories/{repositoryId}/test', path)
			);
			if (res.ok) {
				toasts.success(
					action === 'init'
						? res.alreadyInitialized
							? m.backup_repo_already_initialized({ name: r.name })
							: m.backup_repo_initialized({ name: r.name })
						: m.backup_repo_test_ok({ name: r.name, count: res.snapshotCount ?? 0 })
				);
			} else {
				toasts.error(m.backup_repo_test_failed({ name: r.name, error: res.error ?? '' }));
			}
			await load();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			const { [r.id]: _, ...rest } = repoBusy;
			repoBusy = rest;
		}
	}

	async function startJob(promise: Promise<Job>, label: string) {
		try {
			await promise;
			toasts.success(m.backup_job_started({ label }));
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	function checkRepo(r: BackupRepository) {
		void startJob(
			call(
				api.POST('/backup-repositories/{repositoryId}/check', {
					params: { path: { repositoryId: r.id } },
					body: {}
				})
			),
			m.backup_job_check()
		);
	}

	function refreshUsage(r: BackupRepository) {
		void startJob(
			call(
				api.POST('/backup-repositories/{repositoryId}/usage', {
					params: { path: { repositoryId: r.id } },
					body: {}
				})
			),
			m.bkp2_job_usage()
		);
	}

	let repoDeleteOpen = $state(false);
	let repoDeleteTarget = $state<BackupRepository | undefined>();
	let deleteBusy = $state(false);
	async function deleteRepo() {
		const r = repoDeleteTarget;
		if (!r) return;
		deleteBusy = true;
		try {
			await call(
				api.DELETE('/backup-repositories/{repositoryId}', {
					params: { path: { repositoryId: r.id } }
				})
			);
			repoDeleteOpen = false;
			toasts.success(m.backup_repo_deleted({ name: r.name }));
			await load();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			deleteBusy = false;
		}
	}

	// ----- Policies -----
	let policyDialogOpen = $state(false);
	let policyEdit = $state<BackupPolicy | undefined>();
	function openPolicy(p?: BackupPolicy) {
		policyEdit = p;
		policyDialogOpen = true;
	}

	function runPolicy(p: BackupPolicy) {
		void startJob(
			call(api.POST('/backup-policies/{policyId}/run', { params: { path: { policyId: p.id } } })),
			p.name
		);
	}

	function envOffline(p: BackupPolicy): boolean {
		const e = envById(p.environmentId);
		return !!e && e.status !== 'online';
	}

	interface Chip {
		label: string;
		kind: 'db' | 'bind' | 'plain';
	}
	function chips(p: BackupPolicy): Chip[] {
		const out: Chip[] = [];
		for (const s of p.sources) {
			switch (s.type) {
				case 'database':
					out.push({
						kind: 'db',
						label:
							overview?.database?.driver === 'postgres'
								? m.bkp2_chip_db_pg()
								: m.bkp2_chip_db_sqlite()
					});
					break;
				case 'volume':
					out.push({ kind: 'plain', label: m.bkp2_chip_volume({ name: s.name ?? '' }) });
					break;
				case 'bindMount':
					out.push({ kind: 'bind', label: m.bkp2_chip_bind({ path: s.label ?? s.path ?? '' }) });
					break;
				case 'stack':
					out.push({ kind: 'plain', label: m.bkp2_chip_stack({ name: s.stackName ?? '' }) });
					out.push({ kind: 'plain', label: 'compose.yaml' });
					break;
			}
		}
		return out;
	}

	/** "täglich 02:30 · vor jedem Update · Hook: pg_dump in db" */
	function policyLine(p: BackupPolicy): string {
		const parts = (p.schedules ?? []).filter((s) => s.enabled).map((s) => s.description);
		if (p.sources.some((s) => s.type === 'database' && s.beforeUpdate))
			parts.push(m.bkp2_before_update());
		for (const h of p.hooks) {
			if (h.kind === 'exec' && h.when === 'before' && h.command?.length) {
				parts.push(m.bkp2_hook_summary({ command: h.command[0]!, container: h.container }));
			}
		}
		if (!parts.length) parts.push(m.bkp2_no_schedule());
		return parts.join(' · ');
	}

	type CountKey =
		'keepLast' | 'keepHourly' | 'keepDaily' | 'keepWeekly' | 'keepMonthly' | 'keepYearly';
	const retentionPhrases: [CountKey, (n: number) => string][] = [
		['keepLast', (n) => m.bkp2_ret_last({ count: n })],
		['keepHourly', (n) => m.bkp2_ret_hourly({ count: n })],
		['keepDaily', (n) => m.bkp2_ret_daily({ count: n })],
		['keepWeekly', (n) => m.bkp2_ret_weekly({ count: n })],
		['keepMonthly', (n) => m.bkp2_ret_monthly({ count: n })],
		['keepYearly', (n) => m.bkp2_ret_yearly({ count: n })]
	];
	function retentionShort(p: BackupPolicy): string {
		const r = p.retention;
		if (!r) return m.backup_retention_keep_all();
		const parts = retentionPhrases.filter(([k]) => (r[k] ?? 0) > 0).map(([k, f]) => f(r[k]!));
		if (r.keepWithin) parts.push(m.bkp2_ret_within({ duration: r.keepWithin }));
		return parts.join(', ') || m.backup_retention_keep_all();
	}

	let policyDeleteOpen = $state(false);
	let policyDeleteTarget = $state<BackupPolicy | undefined>();
	async function deletePolicy() {
		const p = policyDeleteTarget;
		if (!p) return;
		deleteBusy = true;
		try {
			await call(
				api.DELETE('/backup-policies/{policyId}', { params: { path: { policyId: p.id } } })
			);
			policyDeleteOpen = false;
			toasts.success(m.backup_policy_deleted({ name: p.name }));
			await load();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			deleteBusy = false;
		}
	}

	// ----- Snapshots tab -----
	let snapRepoId = $state(page.url.searchParams.get('repo') ?? '');
	let snapPolicy = $state('');
	let snapEnv = $state('');
	let snapshots = $state<BackupSnapshot[] | undefined>();
	let snapRefreshedAt = $state<string | undefined>();
	let snapFailure = $state('');
	let snapBusy = $state(false);

	const snapRepo = $derived(repositories?.find((r) => r.id === snapRepoId));
	$effect(() => {
		if (!snapRepoId && repositories?.length) snapRepoId = repositories[0]!.id;
	});

	async function loadSnapshots(refresh = false) {
		const id = snapRepoId;
		if (!id) return;
		snapFailure = '';
		if (refresh) snapBusy = true;
		else snapshots = undefined;
		try {
			const res = refresh
				? await call(
						api.POST('/backup-repositories/{repositoryId}/snapshots/refresh', {
							params: { path: { repositoryId: id } },
							body: {}
						})
					)
				: await call(
						api.GET('/backup-repositories/{repositoryId}/snapshots', {
							params: { path: { repositoryId: id } }
						})
					);
			if (id !== snapRepoId) return;
			snapshots = res.items;
			snapRefreshedAt = res.refreshedAt;
		} catch (err) {
			if (id !== snapRepoId) return;
			snapshots ??= [];
			snapFailure = errorMessage(err);
		} finally {
			snapBusy = false;
		}
	}

	$effect(() => {
		if (tab === 'snapshots' && snapRepoId) void loadSnapshots();
	});

	const filteredSnapshots = $derived(
		(snapshots ?? []).filter(
			(s) => (!snapPolicy || s.policyId === snapPolicy) && (!snapEnv || s.environmentId === snapEnv)
		)
	);
	const snapPolicies = $derived((policies ?? []).filter((p) => p.repositoryId === snapRepoId));
	const snapEnvs = $derived([
		...new Set((snapshots ?? []).map((s) => s.environmentId).filter((x): x is string => !!x))
	]);
	const policyName = (id: string | undefined) =>
		id ? (policies?.find((p) => p.id === id)?.name ?? '') : '';

	function canRestore(s: BackupSnapshot): boolean {
		if (s.database) return session.can('backup:restore');
		return (
			session.can('backup:restore') ||
			(!!s.environmentId && session.canEnv('backup:restore', s.environmentId))
		);
	}

	let browseOpen = $state(false);
	let restoreOpen = $state(false);
	let activeSnapshot = $state<BackupSnapshot | undefined>();
	let activeRepo = $state<BackupRepository | undefined>();
	let restoreSource = $state('');
	let restoreIncludes = $state<string[]>([]);

	function openBrowse(s: BackupSnapshot, r: BackupRepository | undefined) {
		activeSnapshot = s;
		activeRepo = r;
		browseOpen = true;
	}
	function openRestore(
		s: BackupSnapshot,
		r: BackupRepository | undefined,
		source = '',
		includes: string[] = []
	) {
		if (s.database) {
			// The own database is restored by hand, following the instructions.
			const p = policies?.find((x) => x.id === s.policyId);
			if (p) selectedId = p.id;
			if (tab !== 'policies') {
				tab = 'policies';
				onTab('policies');
			}
			dbRestore = s;
			return;
		}
		activeSnapshot = s;
		activeRepo = r;
		restoreSource = source;
		restoreIncludes = includes;
		restoreOpen = true;
	}
	function restoreStarted() {
		toasts.success(m.backup_restore_started());
	}

	const failedText = $derived.by(() => {
		if (!overview) return '';
		const parts: string[] = [];
		if (overview.failed24h) parts.push(m.bkp2_kpi_failed({ count: overview.failed24h }));
		if (overview.skipped24h) parts.push(m.bkp2_kpi_skipped({ count: overview.skipped24h }));
		return parts.join(' · ');
	});

	function toneText(tone: string): string {
		switch (tone) {
			case 'ok':
				return 'text-success-ink';
			case 'error':
				return 'text-danger-ink';
			case 'warn':
				return 'text-[#92400e]';
		}
		return 'text-ink-muted';
	}
	function toneDot(tone: string): string {
		switch (tone) {
			case 'ok':
				return 'bg-dot-ok';
			case 'error':
				return 'bg-status-danger';
			case 'warn':
				return 'bg-status-warning';
		}
		return 'bg-dot-neutral';
	}
</script>

<svelte:head><title>{m.nav_backups()} · CON10ER</title></svelte:head>

<div class="flex min-w-0 flex-col gap-5">
	<div class="flex flex-wrap items-end justify-between gap-4 @main-xl:flex-nowrap">
		<div class="min-w-0">
			<h1 class="font-display text-[28px] leading-tight font-bold">{m.nav_backups()}</h1>
			<p class="mt-1.5 text-sm text-ink-muted">
				{cloudOnly ? m.cloud_backups_subtitle() : m.bkp2_subtitle()}
			</p>
		</div>
		<div class="flex flex-none gap-2">
			{#if canManageRepos}
				<button
					type="button"
					class="inline-flex h-10 items-center rounded-lg border border-line-strong bg-card px-4 text-sm font-semibold text-brand-blue hover:bg-select"
					onclick={() => openRepo()}
				>
					{m.bkp2_add_target()}
				</button>
			{/if}
			{#if canManagePolicies && !cloudOnly}
				<button
					type="button"
					class="btn btn-primary h-10"
					disabled={!repositories?.length || !policyHosts.length}
					onclick={() => openPolicy()}
				>
					{m.bkp2_add_policy()}
				</button>
			{/if}
		</div>
	</div>

	{#if failure}
		<Notice kind="error" title={m.backup_load_failed()}>{failure}</Notice>
	{/if}

	<!-- The tabs sit at the same place on every tab, right under the title. -->
	<Tabs items={tabs} bind:value={tab} prefix="bk" label={m.backup_sections()} onchange={onTab} />

	{#if meCloud()}
		<Notice kind="info">
			{m.cloud_backup_note()}
			<a href="/stacks" class="font-semibold text-brand-blue underline">{m.cloud_to_stacks()}</a>
		</Notice>
	{/if}

	{#if tab !== 'complete' && !cloudOnly}
		<section aria-label={m.bkp2_kpis()} class="grid gap-4 sm:grid-cols-2 @main-xl:grid-cols-4">
			<div class="bkp2-kpi">
				<span class="bkp2-kpi-label">{m.backup_tab_policies()}</span>
				<span class="bkp2-kpi-value">{overview?.policies ?? '–'}</span>
				<span class="text-xs text-ink-muted">
					{m.bkp2_kpi_builtin({ count: overview?.builtinPolicies ?? 0 })}
				</span>
			</div>
			<div class="bkp2-kpi">
				<span class="bkp2-kpi-label">{m.bkp2_kpi_24h()}</span>
				<span class="bkp2-kpi-value">
					{overview?.succeeded24h ?? '–'}
					<span class="text-sm font-semibold text-success-ink">{m.bkp2_kpi_succeeded()}</span>
				</span>
				{#if failedText}
					<span class="text-xs font-semibold text-danger-ink">{failedText}</span>
				{:else}
					<span class="text-xs text-ink-muted">{m.bkp2_kpi_no_failures()}</span>
				{/if}
			</div>
			<div class="bkp2-kpi">
				<span class="bkp2-kpi-label">{m.backup_tab_snapshots()}</span>
				<span class="bkp2-kpi-value">{overview?.snapshots ?? '–'}</span>
				<span class="text-xs text-ink-muted">
					{m.bkp2_kpi_on_targets({ count: overview?.repositories ?? 0 })}
				</span>
			</div>
			<div class="bkp2-kpi">
				<span class="bkp2-kpi-label">{m.bkp2_kpi_usage()}</span>
				<span class="bkp2-kpi-value">{overview ? formatBytes(overview.usedBytes) : '–'}</span>
				{#if overview?.repositoriesOver80}
					<span class="text-xs font-semibold text-[#92400e]">
						{m.bkp2_kpi_over80({ count: overview.repositoriesOver80 })}
					</span>
				{:else}
					<span class="text-xs text-ink-muted">{m.bkp2_kpi_none_over80()}</span>
				{/if}
			</div>
		</section>
	{/if}

	{#if tab === 'complete'}
		{@const ids = tabIds('bk', 'complete')}
		<div
			id={ids.panel}
			role="tabpanel"
			aria-labelledby={ids.tab}
			tabindex="0"
			class="flex min-w-0 flex-col gap-4"
		>
			<FullBackupTab />
		</div>
	{:else if tab === 'policies'}
		{@const ids = tabIds('bk', 'policies')}
		<div
			id={ids.panel}
			role="tabpanel"
			aria-labelledby={ids.tab}
			tabindex="0"
			class="flex min-w-0 flex-col gap-4"
		>
			{#if canManagePolicies && repositories && !repositories.length}
				<Notice kind="info">{m.backup_policies_need_repo()}</Notice>
			{/if}
			<section
				aria-label={m.backup_tab_policies()}
				class="relative overflow-x-auto rounded-(--radius-card) border border-line bg-card"
			>
				{#if !policies}
					{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
				{:else}
					<table class="bkp2-table w-full min-w-[1000px]">
						<caption class="sr-only">{m.backup_policies_caption()}</caption>
						<thead>
							<tr>
								<th scope="col" class="w-[25%]">{m.bkp2_col_policy()}</th>
								<th scope="col" class="w-[13%]">{m.backup_field_host()}</th>
								<th scope="col" class="w-[12%]">{m.bkp2_col_target()}</th>
								<th scope="col" class="w-[15%]">{m.backup_col_last_run()}</th>
								<th scope="col" class="w-[8%] text-right">{m.bkp2_col_size()}</th>
								<th scope="col" class="w-[14%]">{m.backup_retention()}</th>
								<th scope="col" class="w-[13%] text-right">
									<span class="sr-only">{m.col_actions()}</span>
								</th>
							</tr>
						</thead>
						<tbody>
							{#each policies as p (p.id)}
								{@const st = policyStatus(p)}
								{@const repo = repoById(p.repositoryId)}
								{@const isSel = selected?.id === p.id}
								{@const offline = envOffline(p)}
								<tr class={isSel ? 'bkp2-selected' : ''}>
									<th scope="row">
										<div class="flex flex-col gap-1.5">
											<div class="flex flex-wrap items-center gap-2">
												<button
													type="button"
													class="text-left text-sm font-bold hover:text-brand-blue"
													aria-pressed={isSel}
													onclick={() => (selectedId = p.id)}
												>
													{p.name}
												</button>
												{#if p.builtin}
													<span
														class="rounded-full bg-brand-anthracite px-2 py-0.5 text-[11px] font-bold tracking-[.04em] text-white uppercase"
													>
														{m.bkp2_builtin()}
													</span>
												{/if}
											</div>
											<div class="flex flex-wrap gap-1.5">
												{#each chips(p) as c, i (i)}
													<span
														class="rounded-md px-2 py-0.5 text-xs {c.kind === 'db'
															? 'border border-line-strong bg-card'
															: c.kind === 'bind'
																? 'bg-chip-info text-[#075985]'
																: 'bg-page'}"
													>
														{c.label}
													</span>
												{/each}
											</div>
											<span class="text-xs text-ink-muted">{policyLine(p)}</span>
										</div>
									</th>
									<td>
										<div class="flex flex-col gap-0.5">
											<span>{envName(p.environmentId)}</span>
											{#if p.builtin}
												<span class="text-xs text-ink-muted">{m.bkp2_server_itself()}</span>
											{/if}
										</div>
									</td>
									<td>
										<div class="flex flex-col gap-0.5">
											<span>{repo?.name ?? p.repositoryId}</span>
											{#if repo}
												<span class="text-xs text-ink-muted">{kindShort(repo.kind)}</span>
											{/if}
										</div>
									</td>
									<td>
										<div class="flex flex-col gap-0.5">
											<span
												class="inline-flex items-center gap-1.5 font-semibold {toneText(st.tone)}"
											>
												<span class="size-[7px] rounded-full {toneDot(st.tone)}" aria-hidden="true"
												></span>
												{st.label}
											</span>
											<span class="text-xs text-ink-muted">
												{#if p.lastStatus === 'skipped'}
													{@const env = envById(p.environmentId)}
													{env?.lastSeenAt
														? m.bkp2_host_offline_since({ since: formatRelative(env.lastSeenAt) })
														: m.bkp2_host_offline()}
												{:else if p.lastRunAt}
													{formatWhen(p.lastRunAt)}
													{#if p.lastStatus === 'failed' && p.lastJobId && canSeeJobs}
														·
														<a
															class="font-semibold text-brand-blue hover:underline"
															href="/jobs/{encodeURIComponent(p.lastJobId)}"
														>
															{m.bkp2_view_job()}
														</a>
													{:else if p.lastDurationSeconds != null}
														· {formatDuration(p.lastDurationSeconds)}
													{/if}
												{/if}
											</span>
										</div>
									</td>
									<td class="text-right tabular-nums">
										{p.lastSnapshotSize != null && p.lastStatus !== 'failed'
											? formatBytes(p.lastSnapshotSize)
											: '–'}
									</td>
									<td><span class="text-xs text-ink-muted">{retentionShort(p)}</span></td>
									<td class="text-right">
										{#if session.canEnv('backup:run', p.environmentId)}
											<button
												type="button"
												class="h-[30px] rounded-md border bg-card px-2.5 text-xs whitespace-nowrap hover:bg-page disabled:text-ink-faint {isSel
													? 'border-line-strong font-semibold text-brand-blue'
													: 'border-line font-medium'}"
												disabled={offline}
												onclick={() => runPolicy(p)}
											>
												{p.lastStatus === 'failed' ? m.bkp2_retry() : m.bkp2_run_now()}
												<span class="sr-only">: {p.name}</span>
											</button>
										{/if}
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="7" class="py-10 text-center text-ink-muted">
										{m.backup_policies_empty()}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				{/if}
			</section>

			<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1.55fr)_minmax(320px,1fr)]">
				<div class="flex min-w-0 flex-col gap-4">
					{#if selected}
						{@const repo = repoById(selected.repositoryId)}
						<BackupSnapshotsPanel
							policy={selected}
							repository={repo}
							database={overview?.database}
							selected={dbRestore?.id}
							refresh={snapRefresh}
							canCheck={session.canEnv('backup:run', selected.environmentId)}
							canEdit={session.canEnv('backup:manage', selected.environmentId)}
							{canRestore}
							oncheck={() => repo && checkRepo(repo)}
							onedit={() => openPolicy(selected)}
							onrestore={(s) => openRestore(s, repo)}
						/>
						{#if dbRestore && repo}
							<BackupDbRestoreCard
								repository={repo}
								snapshot={dbRestore}
								onclose={() => (dbRestore = undefined)}
							/>
						{/if}
					{/if}
				</div>
				<BackupTargetsAside
					repositories={repositories ?? []}
					{environments}
					onall={() => {
						tab = 'repositories';
						onTab('repositories');
					}}
					onfingerprint={(r) => openRepo(r)}
				/>
			</div>
		</div>
	{:else if tab === 'repositories'}
		{@const ids = tabIds('bk', 'repositories')}
		<div
			id={ids.panel}
			role="tabpanel"
			aria-labelledby={ids.tab}
			tabindex="0"
			class="flex min-w-0 flex-col gap-3"
		>
			<p class="text-sm text-ink-muted">
				{cloudOnly ? m.cloud_repos_intro() : m.backup_repos_intro()}
			</p>
			<div class="card relative overflow-x-auto">
				{#if !repositories}
					{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
				{:else}
					<table class="data-table min-w-[1100px]">
						<caption class="sr-only">{m.backup_repos_caption()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.col_name()}</th>
								<th scope="col">{m.backup_field_kind()}</th>
								<th scope="col">{m.backup_col_location()}</th>
								<th scope="col">{m.backup_field_host()}</th>
								<th scope="col">{m.backup_col_status()}</th>
								<th scope="col">{m.bkp2_target_used()}</th>
								<th scope="col">{m.backup_col_snapshots()}</th>
								<th scope="col">{m.backup_col_last_check()}</th>
								<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
							</tr>
						</thead>
						<tbody>
							{#each repositories as r (r.id)}
								{@const st = r.hostKeyChanged
									? { tone: 'warn' as const, label: m.bkp2_hostkey_changed() }
									: repositoryStatus(r)}
								{@const usage = usageView(r.usage)}
								<tr>
									<td>
										<span class="inline-flex items-center gap-2 font-semibold whitespace-nowrap">
											<Archive class="size-3.5 text-ink-faint" aria-hidden="true" />{r.name}
										</span>
									</td>
									<td class="whitespace-nowrap">{kindLabel(r.kind)}</td>
									<td class="font-mono text-[12.5px]">
										<span class="block max-w-60 truncate" title={repositoryLocation(r)}>
											{repositoryLocation(r)}{r.kind === 'sftp' ? ' ' + (r.config.path ?? '') : ''}
										</span>
									</td>
									<td class="whitespace-nowrap">{envName(r.environmentId)}</td>
									<td>
										<span title={r.lastCheckError ?? ''}>
											<StatusChip small tone={st.tone} label={st.label} />
										</span>
										{#if r.lastCheckError}
											<p
												class="mt-1 block max-w-56 truncate text-xs text-danger-ink"
												title={r.lastCheckError}
											>
												{r.lastCheckError}
											</p>
										{/if}
									</td>
									<td class="text-[13px] whitespace-nowrap">
										{usage?.text ?? '–'}
										{#if r.usage?.refreshedAt}
											<span class="block text-xs text-ink-muted">
												{formatRelative(r.usage.refreshedAt)}
											</span>
										{/if}
										{#if r.usage?.error}
											<span
												class="block max-w-48 truncate text-xs text-danger-ink"
												title={r.usage.error}
											>
												{r.usage.error}
											</span>
										{/if}
									</td>
									<td class="whitespace-nowrap">
										{m.backup_repo_counts({ snapshots: r.snapshotCount, policies: r.policyCount })}
									</td>
									<td class="whitespace-nowrap text-ink-muted">
										{#if r.lastCheckAt}
											<time datetime={r.lastCheckAt} title={formatDateTime(r.lastCheckAt)}>
												{formatRelative(r.lastCheckAt)}
											</time>
										{:else}–{/if}
									</td>
									<td class="text-right whitespace-nowrap">
										<div class="inline-flex justify-end gap-1.5">
											{#if canManageRepos}
												{#if !r.initializedAt}
													<button
														type="button"
														class="btn btn-ghost btn-sm"
														disabled={!!repoBusy[r.id]}
														onclick={() => repoAction(r, 'init')}
													>
														<Plus class="size-3.5" aria-hidden="true" />{m.backup_repo_init()}
														<span class="sr-only">: {r.name}</span>
													</button>
												{/if}
												<button
													type="button"
													class="btn btn-ghost btn-sm"
													disabled={!!repoBusy[r.id]}
													onclick={() => repoAction(r, 'test')}
												>
													{#if repoBusy[r.id] === 'test'}
														<Spinner label="" />
													{:else}
														<PlugZap class="size-3.5" aria-hidden="true" />
													{/if}
													{m.backup_repo_test()}<span class="sr-only">: {r.name}</span>
												</button>
											{/if}
											{#if r.initializedAt && canAnywhere('backup:run')}
												<button
													type="button"
													class="btn btn-ghost btn-sm"
													onclick={() => checkRepo(r)}
												>
													<ShieldCheck class="size-3.5" aria-hidden="true" />{m.backup_repo_check()}
													<span class="sr-only">: {r.name}</span>
												</button>
												<button
													type="button"
													class="btn btn-ghost btn-sm"
													onclick={() => refreshUsage(r)}
												>
													<Gauge class="size-3.5" aria-hidden="true" />{m.bkp2_refresh_usage()}
													<span class="sr-only">: {r.name}</span>
												</button>
											{/if}
											{#if canManageRepos}
												<button
													type="button"
													class="btn btn-ghost btn-sm"
													onclick={() => openRepo(r)}
												>
													<Pencil class="size-3.5" aria-hidden="true" />{m.backup_edit()}
													<span class="sr-only">: {r.name}</span>
												</button>
												<button
													type="button"
													class="btn btn-ghost btn-sm text-danger-ink"
													onclick={() => {
														repoDeleteTarget = r;
														repoDeleteOpen = true;
													}}
												>
													<Trash2 class="size-3.5" aria-hidden="true" />{m.common_delete()}
													<span class="sr-only">: {r.name}</span>
												</button>
											{/if}
										</div>
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="9" class="py-10 text-center text-ink-muted">
										{m.backup_repos_empty()}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				{/if}
			</div>
		</div>
	{:else}
		{@const ids = tabIds('bk', 'snapshots')}
		<div
			id={ids.panel}
			role="tabpanel"
			aria-labelledby={ids.tab}
			tabindex="0"
			class="flex min-w-0 flex-col gap-3"
		>
			{#if repositories && !repositories.length}
				<Notice kind="info">{m.backup_repos_empty()}</Notice>
			{:else}
				<div class="flex flex-wrap items-end gap-3">
					<label class="flex flex-col gap-1 text-sm font-medium">
						{m.backup_field_repository()}
						<select
							class="input h-9 w-auto"
							bind:value={snapRepoId}
							onchange={() => (snapPolicy = '')}
						>
							{#each repositories ?? [] as r (r.id)}<option value={r.id}>{r.name}</option>{/each}
						</select>
					</label>
					<label class="flex flex-col gap-1 text-sm font-medium">
						{m.backup_filter_policy()}
						<select class="input h-9 w-auto" bind:value={snapPolicy}>
							<option value="">{m.backup_filter_all()}</option>
							{#each snapPolicies as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
						</select>
					</label>
					<label class="flex flex-col gap-1 text-sm font-medium">
						{m.backup_field_host()}
						<select class="input h-9 w-auto" bind:value={snapEnv}>
							<option value="">{m.backup_filter_all()}</option>
							{#each snapEnvs as e (e)}<option value={e}>{envName(e)}</option>{/each}
						</select>
					</label>
					<button
						type="button"
						class="btn btn-ghost"
						disabled={snapBusy || !snapRepo?.initializedAt}
						onclick={() => loadSnapshots(true)}
					>
						<RefreshCw class="size-4 {snapBusy ? 'animate-spin' : ''}" aria-hidden="true" />
						{m.backup_snapshots_refresh()}
					</button>
					<span class="text-xs text-ink-muted">
						{snapRefreshedAt
							? m.backup_snapshots_refreshed({ time: formatRelative(snapRefreshedAt) })
							: m.backup_snapshots_never_refreshed()}
					</span>
				</div>
				{#if snapFailure}<Notice kind="error">{snapFailure}</Notice>{/if}
				<div class="card relative overflow-x-auto">
					{#if !snapshots}
						<div class="p-6"><Spinner label={m.common_loading()} /></div>
					{:else}
						<table class="data-table min-w-[1000px]">
							<caption class="sr-only">{m.backup_snapshots_caption()}</caption>
							<thead>
								<tr>
									<th scope="col">{m.backup_col_time()}</th>
									<th scope="col">{m.backup_col_id()}</th>
									<th scope="col">{m.backup_field_host()}</th>
									<th scope="col">{m.backup_col_content()}</th>
									<th scope="col">{m.backup_filter_policy()}</th>
									<th scope="col">{m.bkp2_col_size()}</th>
									<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
								</tr>
							</thead>
							<tbody>
								{#each filteredSnapshots as s (s.id)}
									<tr>
										<td class="whitespace-nowrap">
											<time datetime={s.time} title={formatRelative(s.time)}>
												{formatDateTime(s.time)}
											</time>
										</td>
										<td class="font-mono text-[12.5px]">{s.shortId}</td>
										<td class="whitespace-nowrap">{s.hostname}</td>
										<td class="font-mono text-[12.5px]">
											<span class="block max-w-64 truncate" title={s.paths.join(', ')}>
												{s.database
													? m.bkp2_snapshot_db_short()
													: [
															...s.volumes,
															...(s.bindMounts ?? []),
															...s.stacks.map((x) => `${m.backup_source_stack()} ${x}`)
														].join(', ') || s.paths.join(', ')}
											</span>
										</td>
										<td class="whitespace-nowrap">{policyName(s.policyId) || '–'}</td>
										<td class="whitespace-nowrap text-ink-muted">
											{s.size != null ? formatBytes(s.size) : '–'}
										</td>
										<td class="text-right whitespace-nowrap">
											<div class="inline-flex justify-end gap-1.5">
												<button
													type="button"
													class="btn btn-ghost btn-sm"
													onclick={() => openBrowse(s, snapRepo)}
												>
													<FolderOpen class="size-3.5" aria-hidden="true" />{m.backup_browse()}
													<span class="sr-only">: {s.shortId}</span>
												</button>
												{#if canRestore(s)}
													<button
														type="button"
														class="btn btn-ghost btn-sm"
														onclick={() => openRestore(s, snapRepo)}
													>
														<RotateCcw class="size-3.5" aria-hidden="true" />{m.backup_restore()}
														<span class="sr-only">: {s.shortId}</span>
													</button>
												{/if}
											</div>
										</td>
									</tr>
								{:else}
									<tr>
										<td colspan="7" class="py-10 text-center text-ink-muted">
											{snapRepo && !snapRepo.initializedAt
												? m.backup_snapshots_uninitialized()
												: m.backup_snapshots_empty()}
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					{/if}
				</div>
			{/if}
		</div>
	{/if}
</div>

<BackupRepositoryDialog
	bind:open={repoDialogOpen}
	repository={repoEdit}
	{environments}
	onsaved={(r, initialized) => {
		toasts.success(
			repoEdit
				? m.backup_repo_saved({ name: r.name })
				: initialized
					? m.bkp2_repo_created_initialized({ name: r.name })
					: m.backup_repo_created({ name: r.name })
		);
		void load();
	}}
/>

<BackupPolicyDialog
	bind:open={policyDialogOpen}
	policy={policyEdit}
	environments={policyHosts}
	repositories={repositories ?? []}
	onsaved={(p) => {
		toasts.success(
			policyEdit
				? m.backup_policy_saved({ name: p.name })
				: m.backup_policy_created({ name: p.name })
		);
		selectedId = p.id;
		snapRefresh++;
		void load();
	}}
	ondelete={(p) => {
		policyDeleteTarget = p;
		policyDeleteOpen = true;
	}}
/>

<BackupBrowseDialog
	bind:open={browseOpen}
	repository={activeRepo}
	snapshot={activeSnapshot}
	onrestore={(src, inc) => activeSnapshot && openRestore(activeSnapshot, activeRepo, src, inc)}
/>

<BackupRestoreDialog
	bind:open={restoreOpen}
	repository={activeRepo}
	snapshot={activeSnapshot}
	sourcePath={restoreSource}
	includes={restoreIncludes}
	onstarted={restoreStarted}
/>

<ConfirmDialog
	bind:open={repoDeleteOpen}
	title={m.backup_repo_delete_title({ name: repoDeleteTarget?.name ?? '' })}
	description={m.backup_repo_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	busy={deleteBusy}
	onconfirm={deleteRepo}
/>

<ConfirmDialog
	bind:open={policyDeleteOpen}
	title={m.backup_policy_delete_title({ name: policyDeleteTarget?.name ?? '' })}
	description={m.backup_policy_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	busy={deleteBusy}
	onconfirm={deletePolicy}
/>

<style>
	.bkp2-kpi {
		display: flex;
		flex-direction: column;
		gap: 6px;
		line-height: normal;
		padding: 16px 18px;
		background: var(--color-card);
		border: 1px solid var(--color-line);
		border-radius: 12px;
	}
	.bkp2-kpi-label {
		font-size: 11px;
		font-weight: 600;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--color-ink-muted);
	}
	.bkp2-kpi-value {
		font-family: var(--font-display);
		font-size: 24px;
		font-weight: 700;
	}
	:global(.bkp2-table) {
		border-collapse: separate;
		border-spacing: 0;
	}
	:global(.bkp2-table thead th) {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: var(--color-brand-light);
		border-bottom: 1px solid var(--color-line);
	}
	:global(.bkp2-table thead th.text-right) {
		text-align: right;
	}
	:global(.bkp2-table tbody th),
	:global(.bkp2-table td) {
		font-size: 13px;
		font-weight: 400;
		text-align: left;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: top;
	}
	:global(.bkp2-table td.text-right) {
		text-align: right;
	}
	:global(.bkp2-table tbody tr:last-child th),
	:global(.bkp2-table tbody tr:last-child td) {
		border-bottom: 0;
	}
	:global(.bkp2-table tr.bkp2-selected th),
	:global(.bkp2-table tr.bkp2-selected td) {
		background: var(--color-select);
	}
	:global(.bkp2-table tr.bkp2-selected th) {
		box-shadow: inset 3px 0 0 var(--color-brand-blue);
	}
</style>
