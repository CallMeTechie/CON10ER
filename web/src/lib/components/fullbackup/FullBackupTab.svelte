<script lang="ts">
	import { meCloud } from '#lib/cloud.svelte.ts';
	import {
		Archive,
		Bell,
		Bot,
		Check,
		Clock,
		Globe,
		Layers,
		Lock,
		Network,
		Package,
		Upload,
		Users
	} from '@lucide/svelte';
	import FullBackupCreateDialog from './FullBackupCreateDialog.svelte';
	import FullBackupFilesTable from './FullBackupFilesTable.svelte';
	import FullBackupHistory from './FullBackupHistory.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		bytes,
		contentRows,
		dayTime,
		shortDuration,
		type FullBackupOverview
	} from '#lib/fullbackup.ts';
	import { isPlatformAdmin } from '#lib/tenants.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let overview = $state<FullBackupOverview | undefined>();
	let failure = $state('');
	let createOpen = $state(false);

	async function load() {
		try {
			overview = await call(api.GET('/full-backups'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
		// Running backups and checks finish in the background.
		const t = setInterval(() => {
			if (overview?.files.some((f) => f.status === 'running')) void load();
		}, 3000);
		return () => clearInterval(t);
	});

	const tenant = $derived(overview?.tenant);
	const sched = $derived(overview?.schedule);
	const files = $derived(overview?.files ?? []);
	const lastAuto = $derived(files.find((f) => f.origin === 'auto' && f.status !== 'running'));
	const lastOk = $derived(files.find((f) => f.status === 'ok'));
	const last = $derived(lastAuto ?? lastOk);
	const targetName = $derived(
		overview?.targets.find((t) => t.id === sched?.repositoryId)?.name ?? ''
	);
	const targetFiles = $derived(
		files.filter((f) => f.onTarget && f.repositoryId === sched?.repositoryId)
	);
	const test = $derived(overview?.lastTestRestore);
	const testSummary = $derived(
		(test?.report as { summary?: { total?: number } } | undefined)?.summary
	);
	const canExport = $derived(!!overview?.permissions.export);
	const canImport = $derived(!!overview?.permissions.import);

	async function toggleSchedule(on: boolean) {
		if (!sched) return;
		if (on && (!overview?.key.configured || !sched.repositoryId)) {
			window.location.assign('/backups/complete/schedule');
			return;
		}
		try {
			await call(
				api.PUT('/full-backups/schedule', {
					body: {
						enabled: on,
						frequency: sched.frequency,
						time: sched.time,
						weekday: sched.weekday,
						timezone: sched.timezone,
						keepLast: sched.keepLast,
						keepMonthly: sched.keepMonthly,
						repositoryId: sched.repositoryId,
						secondRepositoryId: sched.secondRepositoryId,
						folder: sched.folder,
						withData: sched.withData,
						runPoliciesFirst: sched.runPoliciesFirst,
						includeAudit: sched.includeAudit,
						includeSubtenants: sched.includeSubtenants,
						checkWeekday: sched.checkWeekday,
						skipWindowId: sched.skipWindowId
					}
				})
			);
			toasts.success(on ? m.fb_sched_on() : m.fb_sched_off());
			await load();
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	const freq = $derived(sched?.frequency === 'weekly' ? m.fb_freq_weekly() : m.fb_freq_daily());
	const icons: Record<string, typeof Layers> = {
		stacks: Layers,
		domains: Globe,
		vault: Lock,
		users: Users,
		notifications: Bell,
		schedules: Clock,
		backup: Archive,
		apps: Package,
		settings: Bot,
		monitoring: Network
	};
</script>

{#if failure}
	<Notice kind="error" title={m.fb_load_failed()}>{failure}</Notice>
{/if}

{#if !overview}
	{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
{:else}
	<section
		class="card flex flex-col gap-4 border-t-[3px] border-t-brand-blue p-5 sm:p-6 @main-lg:flex-row @main-lg:items-start @main-lg:justify-between"
		aria-labelledby="fb-hero-title"
	>
		<div class="flex max-w-[660px] min-w-0 flex-col gap-2.5">
			<div class="flex flex-wrap items-center gap-2.5">
				<span
					class="inline-flex items-center gap-1.5 rounded-full border border-lv-tenant-line bg-lv-tenant-bg px-2.5 py-1 text-xs font-semibold text-lv-tenant"
				>
					<span
						class="grid size-4 place-items-center rounded-full bg-lv-tenant text-[9px] text-white"
					>
						{tenant?.name.slice(0, 1).toUpperCase()}
					</span>
					{m.fb_tenant_chip({ name: tenant?.name ?? '' })}
				</span>
				{#if canExport}<span class="text-xs text-ink-muted">{m.fb_you_admin()}</span>{/if}
			</div>
			<h2 id="fb-hero-title" class="font-display text-xl font-bold">
				{m.fb_hero_title({ name: tenant?.name ?? '' })}
			</h2>
			<p class="text-sm leading-relaxed text-ink-muted">
				{meCloud() ? m.cloud_fb_hero_text() : m.fb_hero_text()}
			</p>
			{#if !overview.key.configured && canExport}
				<Notice kind="warning" title={m.fb_no_key_title()}>
					{m.fb_no_key_text()}
					<a
						href="/backups/complete/schedule#fb-key"
						class="font-semibold text-brand-blue hover:underline"
					>
						{m.fb_no_key_link()}
					</a>
				</Notice>
			{/if}
		</div>
		<div class="flex flex-none flex-wrap gap-2">
			{#if canImport}
				<a href="/backups/import" class="btn btn-neutral h-10">
					<Upload class="size-4" aria-hidden="true" />{m.fb_import()}
				</a>
			{/if}
			{#if canExport}
				<a href="/backups/complete/partial" class="btn btn-neutral h-10">
					<Check class="size-4" aria-hidden="true" />{m.fb_partial()}
				</a>
				<button type="button" class="btn btn-primary h-10" onclick={() => (createOpen = true)}>
					<Archive class="size-4" aria-hidden="true" />{m.fb_backup_now()}
				</button>
			{/if}
		</div>
	</section>

	<section aria-label={m.fb_kpis()} class="grid gap-4 sm:grid-cols-2 @main-xl:grid-cols-4">
		<div class="fb-kpi">
			<span class="fb-kpi-label">{m.fb_kpi_last()}</span>
			{#if last}
				<span class="fb-kpi-value {last.status === 'ok' ? 'text-success-ink' : 'text-danger-ink'}">
					{dayTime(last.createdAt)}
				</span>
				<span class="text-xs text-ink-muted">
					{last.origin === 'auto' ? m.fb_auto() : m.fb_manual()} · {bytes(last.size)} · {shortDuration(
						last.durationMs
					)}
				</span>
			{:else}
				<span class="fb-kpi-value text-ink-faint">–</span>
				<span class="text-xs text-ink-muted">{m.fb_kpi_none_yet()}</span>
			{/if}
		</div>
		<div class="fb-kpi">
			<span class="fb-kpi-label">{m.fb_kpi_next()}</span>
			{#if sched?.enabled && sched.nextRunAt}
				<span class="fb-kpi-value">{dayTime(sched.nextRunAt)}</span>
				<span class="text-xs text-ink-muted">{freq} · {m.fb_keep_n({ n: sched.keepLast })}</span>
			{:else}
				<span class="fb-kpi-value text-ink-faint">{m.fb_off()}</span>
				<a
					href="/backups/complete/schedule"
					class="text-xs font-semibold text-brand-blue hover:underline"
				>
					{m.fb_set_up_auto()}
				</a>
			{/if}
		</div>
		<div class="fb-kpi">
			<span class="fb-kpi-label">{m.fb_kpi_test()}</span>
			{#if test}
				<span
					class="fb-kpi-value {test.status === 'done' ? 'text-success-ink' : 'text-danger-ink'}"
				>
					{dayTime(test.createdAt, false)}
				</span>
				<span class="text-xs text-ink-muted">
					{test.status === 'done'
						? m.fb_test_ok({ n: testSummary?.total ?? 0 })
						: m.fb_test_failed()}
				</span>
			{:else}
				<span class="fb-kpi-value text-ink-faint">–</span>
				<span class="text-xs text-ink-muted">{m.fb_test_none()}</span>
			{/if}
		</div>
		<div class="fb-kpi">
			<span class="fb-kpi-label">{m.fb_kpi_target()}</span>
			{#if targetName}
				<span class="fb-kpi-value truncate">{targetName}</span>
				<span class="text-xs text-ink-muted">
					{m.fb_target_files({
						n: targetFiles.length,
						size: bytes(targetFiles.reduce((a, f) => a + f.size, 0))
					})}
				</span>
			{:else}
				<span class="fb-kpi-value text-ink-faint">–</span>
				<span class="text-xs text-ink-muted">{m.fb_no_target()}</span>
			{/if}
		</div>
	</section>

	<FullBackupFilesTable
		files={overview.files}
		scope="tenant"
		{canExport}
		{canImport}
		onchange={load}
	/>

	<div class="grid gap-4 @main-xl:grid-cols-[minmax(0,1.62fr)_minmax(0,1fr)]">
		<div class="flex min-w-0 flex-col gap-4">
			<section class="card p-5" aria-labelledby="fb-auto-title">
				<div class="mb-3 flex items-center justify-between gap-3">
					<h3 id="fb-auto-title" class="font-display text-base font-bold">{m.fb_auto_title()}</h3>
					<div class="flex items-center gap-2.5">
						{#if canExport}
							<Toggle
								checked={!!sched?.enabled}
								label={m.fb_auto_title()}
								onchange={toggleSchedule}
							/>
							<a href="/backups/complete/schedule" class="btn btn-neutral btn-sm">
								{m.fb_change()}
							</a>
						{/if}
					</div>
				</div>
				<dl
					class="grid grid-cols-[120px_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm sm:grid-cols-[150px_minmax(0,1fr)]"
				>
					<dt class="text-ink-muted">{m.fb_when()}</dt>
					<dd>{m.fb_when_text({ freq, time: sched?.time ?? '', tz: sched?.timezone ?? '' })}</dd>
					<dt class="text-ink-muted">{m.fb_keep()}</dt>
					<dd>{m.fb_keep_text({ n: sched?.keepLast ?? 0, months: sched?.keepMonthly ?? 0 })}</dd>
					<dt class="text-ink-muted">{m.fb_where()}</dt>
					<dd class="flex flex-wrap items-center gap-2">
						{targetName || m.fb_no_target()}
						{#if sched?.folder}
							<code
								class="rounded border border-line bg-brand-light px-1.5 py-0.5 font-mono text-xs"
							>
								/{sched.folder}
							</code>
						{/if}
					</dd>
					<dt class="text-ink-muted">{m.fb_data()}</dt>
					<dd>{sched?.withData ? m.fb_data_included() : m.fb_data_stay()}</dd>
					<dt class="text-ink-muted">{m.fb_probe()}</dt>
					<dd>
						{sched && sched.checkWeekday >= 0 ? m.fb_probe_text() : m.fb_probe_off()}
						<a
							href="/backups/complete/schedule#fb-probe"
							class="font-semibold text-brand-blue hover:underline"
						>
							{m.fb_probe_now()}
						</a>
					</dd>
					<dt class="text-ink-muted">{m.fb_on_failure()}</dt>
					<dd>{m.fb_on_failure_text()}</dd>
				</dl>
			</section>

			<section class="card p-5" aria-labelledby="fb-howto-title">
				<h3 id="fb-howto-title" class="mb-3 font-display text-base font-bold">
					{m.fb_howto_title()}
				</h3>
				<ol class="flex flex-col gap-2.5 text-sm">
					<li class="flex gap-2.5">
						<span class="fb-step">1</span>
						<span><b>{m.fb_import()}</b> {m.fb_howto_1()}</span>
					</li>
					<li class="flex gap-2.5">
						<span class="fb-step">2</span>
						<span><b>{m.fb_preview()}</b> {m.fb_howto_2()}</span>
					</li>
					<li class="flex gap-2.5">
						<span class="fb-step">3</span>
						<span><b>{m.fb_apply()}</b>. {m.fb_howto_3()}</span>
					</li>
				</ol>
				{#if tenant?.provider || tenant?.parentName}
					<div
						class="mt-4 flex gap-3 rounded-lg border border-lv-provider-line bg-lv-provider-bg p-3 text-[13px]"
					>
						<span
							class="grid size-7 flex-none place-items-center rounded-md bg-lv-provider text-white"
						>
							<Network class="size-4" aria-hidden="true" />
						</span>
						<span>
							<b class="text-lv-provider">{m.fb_provider_title()}</b>
							{m.fb_provider_text({
								name: tenant.provider ? tenant.name : (tenant.parentName ?? '')
							})}
						</span>
					</div>
				{/if}
			</section>
		</div>

		<section class="card flex flex-col gap-3 p-5" aria-labelledby="fb-in-title">
			<div class="flex items-baseline justify-between gap-2">
				<h3 id="fb-in-title" class="font-display text-base font-bold">{m.fb_in_title()}</h3>
				<span class="text-xs text-ink-muted">{m.fb_in_now()}</span>
			</div>
			<ul class="flex flex-col">
				{#each contentRows(overview.contents) as row (row.id)}
					{@const Icon = icons[row.id] ?? Layers}
					<li class="flex items-center gap-3 border-b border-line-soft py-2 last:border-b-0">
						<span
							class="grid size-7 flex-none place-items-center rounded-md bg-select text-brand-blue"
						>
							<Icon class="size-3.5" aria-hidden="true" />
						</span>
						<span class="flex min-w-0 flex-1 flex-col">
							<span class="text-sm font-semibold">{row.label}</span>
							{#if row.hint}<span class="truncate text-xs text-ink-muted">{row.hint}</span>{/if}
						</span>
						<span class="font-mono text-sm font-semibold tabular-nums">{row.value}</span>
					</li>
				{/each}
			</ul>
			<div class="flex flex-col gap-1 text-[13px]">
				{#if !meCloud()}
					<b>{m.fb_not_in_title()}</b>
					<p class="text-ink-muted">
						{m.fb_not_in_text()}
						{#if isPlatformAdmin()}
							<a
								href="/settings/server/backup"
								class="font-semibold text-lv-server hover:underline"
							>
								{m.fb_server_backup()}
							</a>.
						{:else}
							<span class="font-semibold text-lv-server">{m.fb_server_backup()}</span>.
						{/if}
					</p>
				{/if}
				<b class="mt-2">{meCloud() ? m.cloud_fb_data_title() : m.fb_data_title()}</b>
				<p class="text-ink-muted">{meCloud() ? m.cloud_fb_data_text() : m.fb_data_text()}</p>
			</div>
		</section>
	</div>

	<FullBackupHistory scope="tenant" />
{/if}

<!-- Without own hosts there is no target the data could stay in: a file without it saves nothing. -->
<FullBackupCreateDialog
	bind:open={createOpen}
	{overview}
	everything={shellData.cloudOnly}
	oncreated={load}
/>

<style>
	.fb-kpi {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 16px 18px;
		background: var(--color-card);
		border: 1px solid var(--color-line);
		border-radius: 12px;
		min-width: 0;
	}
	.fb-kpi-label {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
	}
	.fb-kpi-value {
		font-family: var(--font-display);
		font-size: 24px;
		font-weight: 700;
		line-height: 1.15;
	}
	.fb-step {
		display: grid;
		place-items: center;
		flex: none;
		width: 22px;
		height: 22px;
		border-radius: 999px;
		background: var(--color-brand-blue);
		color: #fff;
		font-size: 12px;
		font-weight: 700;
	}
</style>
