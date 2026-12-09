<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		Archive,
		FolderOpen,
		Pencil,
		Play,
		Plus,
		PlugZap,
		RefreshCw,
		RotateCcw,
		ShieldCheck,
		Trash2
	} from '@lucide/svelte';
	import BackupBrowseDialog from '#lib/components/BackupBrowseDialog.svelte';
	import BackupPolicyDialog from '#lib/components/BackupPolicyDialog.svelte';
	import BackupRepositoryDialog from '#lib/components/BackupRepositoryDialog.svelte';
	import BackupRestoreDialog from '#lib/components/BackupRestoreDialog.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import {
		jobStatusLabel,
		jobStatusTone,
		jobTypeLabel,
		kindLabel,
		policyStatus,
		repositoryLocation,
		repositoryStatus,
		type BackupPolicy,
		type BackupRepository,
		type BackupSnapshot,
		type Job
	} from '#lib/backups.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, formatDateTime, formatRelative, getLocale, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_backups() }]);

	type Tab = 'repositories' | 'policies' | 'snapshots';
	const tabs: TabItem[] = [
		{ id: 'repositories', label: m.backup_tab_repositories() },
		{ id: 'policies', label: m.backup_tab_policies() },
		{ id: 'snapshots', label: m.backup_tab_snapshots() }
	];
	const initialTab = page.url.searchParams.get('tab');
	let tab = $state<Tab>(
		initialTab === 'policies' || initialTab === 'snapshots' ? initialTab : 'repositories'
	);
	function onTab(id: string) {
		const url = new URL(page.url.href);
		if (id === 'repositories') url.searchParams.delete('tab');
		else url.searchParams.set('tab', id);
		void goto(url, { replace: true, shallow: true });
	}

	const canManageRepos = $derived(session.can('backup:manage'));
	const canManagePolicies = $derived(canAnywhere('backup:manage'));
	const canSeeJobs = $derived(canAnywhere('job:read'));

	let environments = $state<Environment[]>([]);
	let repositories = $state<BackupRepository[] | undefined>();
	let policies = $state<BackupPolicy[] | undefined>();
	let jobs = $state<Job[] | undefined>();
	let failure = $state('');

	const envName = (id: string | undefined) =>
		id ? (environments.find((e) => e.id === id)?.name ?? id) : m.backup_host_any();
	const repoName = (id: string) => repositories?.find((r) => r.id === id)?.name ?? id;
	const policyName = (id: string | undefined) =>
		id ? (policies?.find((p) => p.id === id)?.name ?? '') : '';

	async function loadJobs() {
		if (!canSeeJobs) return;
		const types = ['backup', 'backup_check', 'backup_prune', 'backup_restore'];
		const pages = await Promise.all(
			types.map((type) =>
				call(api.GET('/jobs', { params: { query: { type, limit: 10 } } })).catch(() => ({
					items: [] as Job[]
				}))
			)
		);
		jobs = pages
			.flatMap((p) => p.items)
			.sort((a, b) => b.createdAt.localeCompare(a.createdAt))
			.slice(0, 15);
	}

	async function load() {
		try {
			const lang = getLocale() === 'en' ? 'en' : 'de';
			const [envs, repos, pols] = await Promise.all([
				call(api.GET('/environments')).catch(() => [] as Environment[]),
				call(api.GET('/backup-repositories')),
				call(api.GET('/backup-policies', { params: { query: { lang } } }))
			]);
			environments = envs;
			repositories = repos;
			policies = pols;
			failure = '';
			await loadJobs();
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});
	// Job states change in the background; refresh the list now and then.
	usePolling(loadJobs, 10_000);

	/** Hosts the user may create policies on. */
	const policyHosts = $derived(environments.filter((e) => session.canEnv('backup:manage', e.id)));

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
			const job = await promise;
			toasts.success(m.backup_job_started({ label }));
			jobs = [job, ...(jobs ?? [])];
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

	function sourceLabel(p: BackupPolicy): string {
		return p.sources
			.map((s) =>
				s.type === 'volume' ? s.name : `${m.backup_source_stack()} ${s.stackName ?? s.stackId}`
			)
			.join(', ');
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

	// ----- Snapshots -----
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

	function canRestore(s: BackupSnapshot): boolean {
		return (
			session.can('backup:restore') ||
			(!!s.environmentId && session.canEnv('backup:restore', s.environmentId))
		);
	}

	let browseOpen = $state(false);
	let restoreOpen = $state(false);
	let activeSnapshot = $state<BackupSnapshot | undefined>();
	let restoreSource = $state('');
	let restoreIncludes = $state<string[]>([]);

	function openBrowse(s: BackupSnapshot) {
		activeSnapshot = s;
		browseOpen = true;
	}
	function openRestore(s: BackupSnapshot, source = '', includes: string[] = []) {
		activeSnapshot = s;
		restoreSource = source;
		restoreIncludes = includes;
		restoreOpen = true;
	}
	function restoreStarted(job: Job) {
		toasts.success(m.backup_restore_started());
		jobs = [job, ...(jobs ?? [])];
	}
</script>

<svelte:head><title>{m.nav_backups()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.nav_backups()} subtitle={m.backup_subtitle()} />

	{#if failure}
		<Notice kind="error" title={m.backup_load_failed()}>{failure}</Notice>
	{/if}

	<Tabs items={tabs} bind:value={tab} prefix="bk" label={m.backup_sections()} onchange={onTab} />

	{#if tab === 'repositories'}
		{@const ids = tabIds('bk', 'repositories')}
		<div
			id={ids.panel}
			role="tabpanel"
			aria-labelledby={ids.tab}
			tabindex="0"
			class="flex flex-col gap-3"
		>
			<div class="flex flex-wrap items-center justify-between gap-3">
				<p class="text-sm text-ink-muted">{m.backup_repos_intro()}</p>
				{#if canManageRepos}
					<button type="button" class="btn btn-primary" onclick={() => openRepo()}>
						<Plus class="size-4" aria-hidden="true" />{m.backup_repo_add()}
					</button>
				{/if}
			</div>
			<div class="card overflow-x-auto">
				{#if !repositories}
					{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
				{:else}
					<table class="data-table min-w-[1000px]">
						<caption class="sr-only">{m.backup_repos_caption()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.col_name()}</th>
								<th scope="col">{m.backup_field_kind()}</th>
								<th scope="col">{m.backup_col_location()}</th>
								<th scope="col">{m.backup_field_host()}</th>
								<th scope="col">{m.backup_col_status()}</th>
								<th scope="col">{m.backup_col_snapshots()}</th>
								<th scope="col">{m.backup_col_last_check()}</th>
								<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
							</tr>
						</thead>
						<tbody>
							{#each repositories as r (r.id)}
								{@const st = repositoryStatus(r)}
								<tr>
									<td>
										<span class="inline-flex items-center gap-2 font-semibold whitespace-nowrap">
											<Archive class="size-3.5 text-ink-faint" aria-hidden="true" />{r.name}
										</span>
									</td>
									<td class="whitespace-nowrap">{kindLabel(r.kind)}</td>
									<td class="font-mono text-[12.5px]">
										<span class="block max-w-60 truncate" title={repositoryLocation(r)}>
											{repositoryLocation(r)}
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
									<td colspan="8" class="py-10 text-center text-ink-muted">
										{m.backup_repos_empty()}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				{/if}
			</div>
		</div>
	{:else if tab === 'policies'}
		{@const ids = tabIds('bk', 'policies')}
		<div
			id={ids.panel}
			role="tabpanel"
			aria-labelledby={ids.tab}
			tabindex="0"
			class="flex flex-col gap-3"
		>
			<div class="flex flex-wrap items-center justify-between gap-3">
				<p class="text-sm text-ink-muted">{m.backup_policies_intro()}</p>
				{#if canManagePolicies}
					<button
						type="button"
						class="btn btn-primary"
						disabled={!repositories?.length || !policyHosts.length}
						onclick={() => openPolicy()}
					>
						<Plus class="size-4" aria-hidden="true" />{m.backup_policy_add()}
					</button>
				{/if}
			</div>
			{#if canManagePolicies && repositories && !repositories.length}
				<Notice kind="info">{m.backup_policies_need_repo()}</Notice>
			{/if}
			<div class="card overflow-x-auto">
				{#if !policies}
					{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
				{:else}
					<table class="data-table min-w-[1100px]">
						<caption class="sr-only">{m.backup_policies_caption()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.col_name()}</th>
								<th scope="col">{m.backup_field_host()}</th>
								<th scope="col">{m.backup_field_repository()}</th>
								<th scope="col">{m.backup_sources()}</th>
								<th scope="col">{m.backup_retention()}</th>
								<th scope="col">{m.backup_col_last_run()}</th>
								<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
							</tr>
						</thead>
						<tbody>
							{#each policies as p (p.id)}
								{@const st = policyStatus(p)}
								<tr>
									<td class="font-semibold whitespace-nowrap">
										{p.name}
										{#if p.hooks.length}
											<span class="block text-xs font-normal text-ink-muted">
												{m.backup_policy_hooks_count({ count: p.hooks.length })}
											</span>
										{/if}
									</td>
									<td class="whitespace-nowrap">{envName(p.environmentId)}</td>
									<td class="whitespace-nowrap">{repoName(p.repositoryId)}</td>
									<td class="font-mono text-[12.5px]">
										<span class="block max-w-56 truncate" title={sourceLabel(p)}>
											{sourceLabel(p)}
										</span>
									</td>
									<td class="max-w-72 text-[13px]">
										{p.retentionDescription ?? ''}{#if p.prune}<span class="text-ink-muted">
												· prune
											</span>{/if}
									</td>
									<td class="whitespace-nowrap">
										<span title={p.lastError ?? ''}>
											<StatusChip small tone={st.tone} label={st.label} />
										</span>
										{#if p.lastRunAt}
											<span class="ml-1 text-xs text-ink-muted">
												<time datetime={p.lastRunAt} title={formatDateTime(p.lastRunAt)}>
													{formatRelative(p.lastRunAt)}
												</time>
											</span>
										{/if}
										{#if p.lastJobId && canSeeJobs}
											<a
												class="ml-1 text-xs text-brand-blue underline"
												href="/jobs/{encodeURIComponent(p.lastJobId)}"
											>
												{m.backup_job_link()}
											</a>
										{/if}
									</td>
									<td class="text-right whitespace-nowrap">
										<div class="inline-flex justify-end gap-1.5">
											{#if session.canEnv('backup:run', p.environmentId)}
												<button
													type="button"
													class="btn btn-primary btn-sm"
													onclick={() => runPolicy(p)}
												>
													<Play class="size-3.5" aria-hidden="true" />{m.backup_run_now()}
													<span class="sr-only">: {p.name}</span>
												</button>
											{/if}
											{#if session.canEnv('backup:manage', p.environmentId)}
												<button
													type="button"
													class="btn btn-ghost btn-sm"
													onclick={() => openPolicy(p)}
												>
													<Pencil class="size-3.5" aria-hidden="true" />{m.backup_edit()}
													<span class="sr-only">: {p.name}</span>
												</button>
												<button
													type="button"
													class="btn btn-ghost btn-sm text-danger-ink"
													onclick={() => {
														policyDeleteTarget = p;
														policyDeleteOpen = true;
													}}
												>
													<Trash2 class="size-3.5" aria-hidden="true" />{m.common_delete()}
													<span class="sr-only">: {p.name}</span>
												</button>
											{/if}
										</div>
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
			</div>
		</div>
	{:else}
		{@const ids = tabIds('bk', 'snapshots')}
		<div
			id={ids.panel}
			role="tabpanel"
			aria-labelledby={ids.tab}
			tabindex="0"
			class="flex flex-col gap-3"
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
				<div class="card overflow-x-auto">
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
									<th scope="col">{m.backup_col_added()}</th>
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
												{[
													...s.volumes,
													...s.stacks.map((x) => `${m.backup_source_stack()} ${x}`)
												].join(', ') || s.paths.join(', ')}
											</span>
										</td>
										<td class="whitespace-nowrap">{policyName(s.policyId) || '–'}</td>
										<td class="whitespace-nowrap text-ink-muted">
											{s.summary ? formatBytes(s.summary.dataAdded) : '–'}
										</td>
										<td class="text-right whitespace-nowrap">
											<div class="inline-flex justify-end gap-1.5">
												<button
													type="button"
													class="btn btn-ghost btn-sm"
													onclick={() => openBrowse(s)}
												>
													<FolderOpen class="size-3.5" aria-hidden="true" />{m.backup_browse()}
													<span class="sr-only">: {s.shortId}</span>
												</button>
												{#if canRestore(s)}
													<button
														type="button"
														class="btn btn-ghost btn-sm"
														onclick={() => openRestore(s)}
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

	{#if canSeeJobs}
		<section class="flex flex-col gap-2" aria-labelledby="bk-jobs-title">
			<h2 id="bk-jobs-title" class="text-lg font-semibold">{m.backup_recent_jobs()}</h2>
			<div class="card overflow-x-auto">
				{#if !jobs}
					<div class="p-6"><Spinner label={m.common_loading()} /></div>
				{:else}
					<table class="data-table min-w-[800px]">
						<caption class="sr-only">{m.backup_recent_jobs()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.backup_col_job()}</th>
								<th scope="col">{m.backup_col_status()}</th>
								<th scope="col">{m.backup_field_host()}</th>
								<th scope="col">{m.backup_col_created()}</th>
								<th scope="col">{m.backup_col_error()}</th>
							</tr>
						</thead>
						<tbody>
							{#each jobs as j (j.id)}
								<tr>
									<td class="whitespace-nowrap">
										<a
											class="font-semibold text-brand-blue underline"
											href="/jobs/{encodeURIComponent(j.id)}"
										>
											{jobTypeLabel(j.type)}
										</a>
										{#if j.type === 'backup' && typeof j.target.policyId === 'string'}
											<span class="text-ink-muted">· {policyName(j.target.policyId)}</span>
										{/if}
									</td>
									<td>
										<StatusChip
											small
											tone={jobStatusTone(j.status)}
											label={jobStatusLabel(j.status)}
										/>
									</td>
									<td class="whitespace-nowrap">{envName(j.environmentId)}</td>
									<td class="whitespace-nowrap text-ink-muted">
										<time datetime={j.createdAt} title={formatDateTime(j.createdAt)}>
											{formatRelative(j.createdAt)}
										</time>
									</td>
									<td class="text-xs text-danger-ink">
										<span class="block max-w-96 truncate" title={j.error ?? ''}>
											{j.error ?? ''}
										</span>
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="5" class="py-6 text-center text-ink-muted">
										{m.backup_jobs_empty()}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				{/if}
			</div>
		</section>
	{/if}
</div>

<BackupRepositoryDialog
	bind:open={repoDialogOpen}
	repository={repoEdit}
	{environments}
	onsaved={(r) => {
		toasts.success(
			repoEdit ? m.backup_repo_saved({ name: r.name }) : m.backup_repo_created({ name: r.name })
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
		void load();
	}}
/>

<BackupBrowseDialog
	bind:open={browseOpen}
	repository={snapRepo}
	snapshot={activeSnapshot}
	onrestore={(src, inc) => activeSnapshot && openRestore(activeSnapshot, src, inc)}
/>

<BackupRestoreDialog
	bind:open={restoreOpen}
	repository={snapRepo}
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
