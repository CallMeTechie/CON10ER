<script lang="ts">
	import '#lib/dashboard.css';
	import { goto } from '$app/navigation';
	import CloudNotices from '#lib/components/cloud/CloudNotices.svelte';
	import CloudStart from '#lib/components/cloud/CloudStart.svelte';
	import SetupNotices from '#lib/components/cloud/SetupNotices.svelte';
	import PlanCard from '#lib/components/cloud/PlanCard.svelte';
	import { backupWhen } from '#lib/cloudbackup.ts';
	import CreateStackDialog from '#lib/components/CreateStackDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import ActivityList from '#lib/components/dashboard/ActivityList.svelte';
	import AttentionList from '#lib/components/dashboard/AttentionList.svelte';
	import LoadChart from '#lib/components/dashboard/LoadChart.svelte';
	import { shellData } from '#lib/shell.svelte.ts';
	import { cloudHeld, mayStart, meCloud, workspace } from '#lib/cloud.svelte.ts';
	import { startPage } from '#lib/cloudstart.svelte.ts';
	import { errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		attentionItems,
		capitalize,
		containerCounts,
		durationSince,
		hostCounts,
		loadDashboard,
		nextBackupRun,
		spelledCount,
		stackCounts,
		stackUpdates,
		formatUpcoming,
		type DashboardData
	} from '#lib/dashboard.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { formatBytes, formatRelative, m } from '#lib/i18n.ts';

	// CON10ER Cloud: a workspace without a stack starts with choosing an app.
	const cloudTenant = $derived(!!meCloud());
	const starting = $derived(
		['trial', 'active', 'past_due'].includes(meCloud()?.state ?? '') &&
			session.can('environment:read')
	);
	$effect(() => {
		if (!cloudTenant) return;
		void workspace
			.refresh()
			.catch(() => undefined)
			.finally(() => (wsAsked = true));
	});
	let wsAsked = $state(false);
	const ws = $derived(cloudTenant ? workspace.value : undefined);
	const onStart = startPage(
		() => (ws && starting ? (session.me?.tenant?.activeId ?? '') : ''),
		() => ws?.usage.stacks === 0
	);
	const showStart = $derived(onStart());
	useBreadcrumbs(() => [{ label: showStart ? m.cloud_welcome_crumb() : m.nav_dashboard() }]);

	let data = $state<DashboardData | undefined>();
	let failure = $state('');

	usePolling(async () => {
		try {
			data = await loadDashboard();
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}, 30_000);

	// Re-render relative times ("vor 12 Minuten") without reloading.
	let now = $state(Date.now());
	$effect(() => {
		const t = setInterval(() => (now = Date.now()), 30_000);
		return () => clearInterval(t);
	});

	const greeting = $derived.by(() => {
		void now;
		const h = new Date().getHours();
		const name = session.user?.displayName || session.user?.username || '';
		if (h >= 5 && h < 11) return m.dash_greeting_morning({ name });
		if (h >= 11 && h < 18) return m.dash_greeting_day({ name });
		return m.dash_greeting_evening({ name });
	});

	const updates = $derived(data ? stackUpdates(data.hosts, data.gitUpdates) : []);
	const containers = $derived(data ? containerCounts(data.hosts) : undefined);
	const stacks = $derived(data ? stackCounts(data.hosts, updates) : undefined);
	const hosts = $derived(data ? hostCounts(data.hosts) : undefined);
	/** Own hosts have load and state to show; CON10ER Cloud has neither. */
	const withHosts = $derived(!cloudTenant || (hosts?.total ?? 0) > 0);
	const attention = $derived(data ? attentionItems(data, updates) : undefined);
	const nextBackup = $derived(nextBackupRun(data?.schedules));

	const summary = $derived.by(() => {
		if (!hosts || !containers || !attention) return '';
		const parts = [
			...(withHosts
				? [hosts.total === 1 ? m.dash_hosts_one() : m.dash_hosts_other({ count: hosts.total })]
				: []),
			containers.total === 1
				? m.dash_containers_one()
				: m.dash_containers_other({ count: containers.total })
		];
		if (stacks) {
			parts.push(
				stacks.total === 1 ? m.dash_stacks_one() : m.dash_stacks_other({ count: stacks.total })
			);
		}
		if (cloudHeld() && shellData.cloudOnly) return m.cloud_stacks_held();
		const n = attention.length;
		const tail =
			n === 0
				? m.dash_attention_none()
				: n === 1
					? m.dash_attention_one()
					: m.dash_attention_other({ count: capitalize(spelledCount(n)) });
		return `${parts.join(', ')}. ${tail}`;
	});

	/** Hosts a new stack can go to. */
	const stackTargets = $derived(
		(data?.hosts ?? [])
			.map((h) => h.env)
			.filter((e) => e.status === 'online' && session.canEnv('stack:write', e.id))
	);
	const gitTargets = $derived(stackTargets.filter((e) => session.canEnv('git:manage', e.id)));

	let createOpen = $state(false);
	let createTab = $state<string | undefined>();
	let createEnv = $state<{ id: string; name: string } | undefined>();

	function newStack(git: boolean) {
		const targets = git ? gitTargets : stackTargets;
		const env = targets.length === 1 ? targets[0] : undefined;
		if (!env) {
			// With several hosts the stacks page lets the user pick one.
			if (targets[0]) void goto(`/stacks?env=${encodeURIComponent(targets[0].id)}`);
			return;
		}
		createEnv = { id: env.id, name: env.name };
		createTab = git ? 'git' : undefined;
		createOpen = true;
	}

	/** Width of a bar segment in an SVG of width 100. */
	const share = (part: number, total: number) => (total > 0 ? (part / total) * 100 : 0);

	const hostLine = $derived.by(() => {
		void now;
		if (!hosts) return '';
		if (hosts.total === 0) return m.dash_no_hosts();
		const w = hosts.worst;
		if (w) {
			const text = w.lastSeenAt
				? m.dash_host_unreachable_for({ name: w.name, duration: durationSince(w.lastSeenAt) })
				: m.dash_host_never_connected({ name: w.name });
			return hosts.offline > 1 ? m.dash_more_hosts({ text, count: hosts.offline - 1 }) : text;
		}
		const pending = data?.hosts.find((h) => h.env.status === 'pending');
		if (pending) return m.dash_host_waiting({ name: pending.env.name });
		return m.dash_hosts_all_online();
	});

	const lastDeploy = $derived.by(() => {
		void now;
		if (!stacks?.lastDeploy) return stacks?.total ? m.dash_no_deploy() : m.dash_no_stacks();
		return m.dash_last_deploy({
			name: stacks.lastDeploy.name,
			when: formatRelative(stacks.lastDeploy.at)
		});
	});

	const backupLine = $derived.by(() => {
		const b = data?.backups;
		if (!b) return '';
		const repos =
			b.repositories.length === 1
				? m.dash_backup_repos_one()
				: m.dash_backup_repos_other({ count: b.repositories.length });
		return b.snapshots === 1
			? m.dash_backup_snapshots_one({ repos })
			: m.dash_backup_snapshots_other({ count: b.snapshots, repos });
	});
</script>

<svelte:head>
	<title>{showStart ? m.cloud_welcome_crumb() : m.nav_dashboard()} · CON10ER</title>
</svelte:head>

{#snippet dotLabel(cls: string, text: string)}
	<span class="inline-flex items-center gap-1.5">
		<span class="size-2 rounded-full {cls}" aria-hidden="true"></span>{text}
	</span>
{/snippet}

{#snippet tileHead(label: string, count: number | undefined)}
	<h2 class="label-caps">
		{label}
		{#if count != null}<span
				class="ml-1 font-display text-[15px] font-semibold tracking-normal text-ink normal-case"
			>
				{count}
			</span>{/if}
	</h2>
{/snippet}

{#if ws && showStart}
	<CloudStart {ws} />
{:else if cloudTenant && !ws && !wsAsked}
	<Spinner label={m.common_loading()} />
{:else}
	<div class="flex flex-col gap-6">
		<div class="flex flex-wrap items-end justify-between gap-4">
			<div class="min-w-0">
				<h1 class="font-display text-[30px] leading-tight font-bold break-words">{greeting}</h1>
				<p class="mt-1.5 min-h-[1.5em] text-[15px] text-ink-muted">{summary}</p>
			</div>
			{#if cloudTenant}
				{#if mayStart()}
					<a href="/apps" class="btn btn-primary">{m.cloud_new()}</a>
				{/if}
			{:else if stackTargets.length > 0}
				<div class="flex flex-wrap gap-2.5">
					{#if gitTargets.length > 0}
						<button type="button" class="btn btn-secondary" onclick={() => newStack(true)}>
							{m.dash_stack_from_git()}
						</button>
					{/if}
					<button type="button" class="btn btn-primary" onclick={() => newStack(false)}>
						{m.dash_new_stack()}
					</button>
				</div>
			{/if}
		</div>

		{#if failure}
			<Notice kind="error" title={m.dash_failed()}>{failure}</Notice>
		{/if}
		{#if cloudTenant && session.can('stack:read')}<SetupNotices />{/if}

		<CloudNotices {ws} />

		{#if !data && !failure}
			<Spinner label={m.common_loading()} />
		{:else if data && containers && hosts}
			<section
				aria-label={m.dash_kpis()}
				class="grid gap-4 sm:grid-cols-2 {withHosts
					? '@main-xl:grid-cols-4'
					: '@main-xl:grid-cols-3'}"
			>
				<div class="card c10-card c10-container flex flex-col gap-3 p-5">
					{@render tileHead(m.dash_kpi_containers(), containers.total)}
					{#if containers.total > 0}
						<div
							class="flex flex-wrap gap-x-3.5 gap-y-1.5 text-xs font-semibold tracking-[0.03em] uppercase"
						>
							{@render dotLabel('bg-dot-ok', m.dash_running({ count: containers.running }))}
							{@render dotLabel('bg-dot-neutral', m.dash_stopped({ count: containers.stopped }))}
							{#if containers.failing > 0}
								{@render dotLabel(
									'bg-status-danger',
									m.dash_failing({ count: containers.failing })
								)}
							{/if}
						</div>
						<div class="c10-wide mt-auto h-1.5 overflow-hidden rounded-full bg-line-soft">
							<svg
								viewBox="0 0 100 6"
								preserveAspectRatio="none"
								class="block h-full w-full"
								role="img"
								aria-label={m.dash_containers_bar({
									running: containers.running,
									stopped: containers.stopped,
									failing: containers.failing
								})}
							>
								<rect
									x="0"
									y="0"
									height="6"
									width={share(containers.running, containers.total)}
									class="fill-dot-ok"
								/>
								<rect
									x={share(containers.running, containers.total)}
									y="0"
									height="6"
									width={share(containers.stopped, containers.total)}
									class="fill-dot-neutral"
								/>
								<rect
									x={share(containers.running + containers.stopped, containers.total)}
									y="0"
									height="6"
									width={share(containers.failing, containers.total)}
									class="fill-status-danger"
								/>
							</svg>
						</div>
					{:else}
						<p class="text-[13px] text-ink-muted">{m.dash_no_containers()}</p>
					{/if}
				</div>

				{#if stacks}
					<div class="card c10-card c10-stacks flex flex-col gap-3 p-5">
						{@render tileHead(m.dash_kpi_stacks(), stacks.total)}
						{#if stacks.total > 0}
							<div
								class="flex flex-wrap gap-x-3.5 gap-y-1.5 text-xs font-semibold tracking-[0.03em] uppercase"
							>
								{@render dotLabel(
									'bg-dot-ok',
									m.dash_stacks_current({ count: stacks.total - stacks.updates })
								)}
								{#if stacks.updates > 0}
									{@render dotLabel(
										'bg-brand-cyan',
										stacks.updates === 1
											? m.dash_stacks_updates({ count: 1 })
											: m.dash_stacks_updates_other({ count: stacks.updates })
									)}
								{/if}
							</div>
						{/if}
						<p class="text-[13px] text-ink-muted">{lastDeploy}</p>
						{#if stacks.unmanaged > 0}
							<p class="text-xs text-ink-faint" title={m.v041_unmanaged_title()}>
								{m.v041_unmanaged_more({ count: stacks.unmanaged })}
							</p>
						{/if}
					</div>
				{/if}

				{#if withHosts}
					<div class="card c10-card c10-hosts flex flex-col gap-3 p-5">
						{@render tileHead(m.dash_kpi_hosts(), hosts.total)}
						{#if hosts.total > 0}
							<div
								class="flex flex-wrap gap-x-3.5 gap-y-1.5 text-xs font-semibold tracking-[0.03em] uppercase"
							>
								{@render dotLabel('bg-dot-ok', m.dash_hosts_online({ count: hosts.online }))}
								{#if hosts.offline > 0 || hosts.pending === 0}
									{@render dotLabel(
										hosts.offline > 0 ? 'bg-status-danger' : 'bg-dot-neutral',
										m.dash_hosts_offline({ count: hosts.offline })
									)}
								{/if}
								{#if hosts.pending > 0}
									{@render dotLabel(
										'bg-brand-cyan',
										m.dash_hosts_pending({ count: hosts.pending })
									)}
								{/if}
							</div>
						{/if}
						<p class="text-[13px] text-ink-muted">{hostLine}</p>
					</div>
				{/if}

				{#if ws && (!withHosts || (ws.cloudStacks > 0 && !data.backups?.repositories.length))}
					<div class="card c10-card c10-backups flex flex-col gap-3 p-5">
						{@render tileHead(m.dash_kpi_backups(), undefined)}
						<p class="text-[13px] text-ink-muted">
							{!ws.backupEnabled
								? m.cloud_backup_off()
								: ws.lastBackupAt
									? m.cloud_backup_last({ when: backupWhen(ws.lastBackupAt, true) })
									: m.cloud_backup_first()}
						</p>
						<a href="/stacks" class="text-[13px] font-semibold text-brand-blue hover:underline">
							{m.cloud_to_stacks()}
						</a>
					</div>
				{:else if data.backups}
					<div class="card c10-card c10-backups flex flex-col gap-3 p-5">
						{@render tileHead(m.dash_kpi_backups(), undefined)}
						{#if data.backups.repositories.length === 0}
							<p class="text-[13px] text-ink-muted">{m.dash_backup_none()}</p>
							{#if session.can('backup:manage')}
								<a
									href="/backups"
									class="text-[13px] font-semibold text-brand-blue hover:underline"
								>
									{m.dash_backup_setup()}
								</a>
							{/if}
						{:else}
							<span class="font-display text-2xl font-bold" title={m.dash_backup_size_hint()}>
								{formatBytes(data.backups.storedBytes)}
							</span>
							<p class="text-[13px] text-ink-muted">{backupLine}</p>
							<p class="text-[13px] text-ink-muted">
								{nextBackup
									? m.dash_backup_next({ when: formatUpcoming(nextBackup) })
									: m.dash_backup_no_schedule()}
							</p>
						{/if}
					</div>
				{/if}
			</section>

			<section class="grid gap-6 @main-lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
				{#if withHosts}<LoadChart />{:else if ws}<PlanCard {ws} />{/if}
				<AttentionList items={attention} />
			</section>

			{#if data.activity}
				<section class="card flex flex-col gap-1 p-6" aria-labelledby="dash-activity">
					<div class="mb-2 flex items-center justify-between gap-3">
						<h2 id="dash-activity" class="font-display text-lg font-semibold">
							{m.dash_activity_title()}
						</h2>
						<a
							href="/settings/tenant/audit"
							class="text-sm font-semibold text-brand-blue hover:underline"
						>
							{m.dash_open_audit()}
						</a>
					</div>
					<ActivityList events={data.activity} />
				</section>
			{/if}
		{/if}
	</div>

	{#if createEnv}
		<CreateStackDialog
			bind:open={createOpen}
			envId={createEnv.id}
			hostName={createEnv.name}
			openTab={createTab}
		/>
	{/if}
{/if}
