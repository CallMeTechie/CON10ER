<script lang="ts">
	import { secretField } from '#lib/autofill.ts';
	import { page } from '$app/state';
	import { ArrowLeft, Check, Cloud, FlaskConical, KeyRound, Play } from '@lucide/svelte';
	import FullBackupKeyPanel from '#lib/components/fullbackup/FullBackupKeyPanel.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		bytes,
		dayTime,
		fileWhen,
		shortDuration,
		shortSum,
		weekdayNames,
		type FullBackupOverview,
		type FullBackupTestRestore,
		type Scope
	} from '#lib/fullbackup.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const scope: Scope = page.url.searchParams.get('scope') === 'server' ? 'server' : 'tenant';
	const back = scope === 'server' ? '/settings/server/backup' : '/backups?tab=complete';

	useBreadcrumbs(() =>
		scope === 'server'
			? [
					{ label: m.nav_settings(), href: '/settings' },
					{ label: m.ia06_lv_server(), href: '/settings/server/backup' },
					{ label: m.fb_srv_title(), href: '/settings/server/backup' },
					{ label: m.fb_sched_crumb() }
				]
			: [
					{ label: m.nav_backups(), href: '/backups' },
					{ label: m.fb_tab(), href: '/backups?tab=complete' },
					{ label: m.fb_sched_crumb() }
				]
	);

	let overview = $state<FullBackupOverview | undefined>();
	let failure = $state('');

	// Form state.
	let enabled = $state(false);
	let frequency = $state<'daily' | 'weekly'>('daily');
	let time = $state('03:00');
	let weekday = $state(0);
	let timezone = $state('Europe/Berlin');
	let skipWindowId = $state('');
	let keepLast = $state(14);
	let keepMonthly = $state(6);
	let repositoryId = $state('');
	let secondRepositoryId = $state('');
	let folder = $state('');
	let withData = $state(false);
	let runPoliciesFirst = $state(true);
	let includeAudit = $state(false);
	let includeSubtenants = $state(false);
	let checkWeekday = $state(0);
	let saving = $state(false);

	async function load() {
		try {
			const o = await call(api.GET('/full-backups', { params: { query: { scope } } }));
			overview = o;
			const s = o.schedule;
			if (s) {
				enabled = s.enabled;
				frequency = s.frequency;
				time = s.time;
				weekday = s.weekday;
				timezone = s.timezone;
				skipWindowId = s.skipWindowId ?? '';
				keepLast = s.keepLast;
				keepMonthly = s.keepMonthly;
				repositoryId = s.repositoryId ?? o.targets[0]?.id ?? '';
				secondRepositoryId = s.secondRepositoryId ?? '';
				folder = s.folder || (o.tenant ? `${o.tenant.slug}/komplett` : 'server/komplett');
				withData = s.withData;
				runPoliciesFirst = s.runPoliciesFirst;
				includeAudit = s.includeAudit;
				includeSubtenants = s.includeSubtenants;
				checkWeekday = s.checkWeekday;
			}
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		void load();
	});

	const canManage = $derived(!!overview?.permissions.export);
	const sched = $derived(overview?.schedule);
	const history = $derived(sched?.history ?? []);
	const okDays = $derived(history.filter((d) => d.status === 'ok').length);
	const failDays = $derived(history.filter((d) => d.status === 'failed'));
	const lastAuto = $derived(
		overview?.files.find((f) => f.origin === 'auto' && f.status !== 'running')
	);
	const newest = $derived(overview?.files.find((f) => f.status === 'ok'));
	const lastTest = $derived(overview?.lastTestRestore);
	const days = weekdayNames();

	async function save(run = false) {
		saving = true;
		try {
			await call(
				api.PUT('/full-backups/schedule', {
					params: { query: { scope } },
					body: {
						enabled,
						frequency,
						time,
						weekday,
						timezone,
						skipWindowId: skipWindowId || undefined,
						keepLast,
						keepMonthly,
						repositoryId: repositoryId || undefined,
						secondRepositoryId: secondRepositoryId || undefined,
						folder,
						withData,
						runPoliciesFirst,
						includeAudit,
						includeSubtenants,
						checkWeekday
					}
				})
			);
			toasts.success(m.fb_sched_saved());
			if (run) {
				await call(api.POST('/full-backups/schedule/run', { params: { query: { scope } } }));
				toasts.success(m.fb_started(), m.fb_started_detail());
			}
			await load();
		} catch (err) {
			toasts.error(m.fb_sched_save_failed(), errorMessage(err));
		} finally {
			saving = false;
		}
	}

	// Test restore with passphrase on the newest file.
	let testOpen = $state(false);
	let secret = $state('');
	let testBusy = $state(false);
	let testError = $state('');
	let testResult = $state<FullBackupTestRestore | undefined>();
	async function test(e: SubmitEvent) {
		e.preventDefault();
		if (!newest) return;
		testBusy = true;
		testError = '';
		try {
			testResult = await call(
				api.POST('/full-backups/files/{fileId}/test-restore', {
					params: { path: { fileId: newest.id } },
					body: { secret }
				})
			);
			secret = '';
			testOpen = false;
			await load();
		} catch (err) {
			testError = errorMessage(err);
		} finally {
			testBusy = false;
		}
	}
</script>

<svelte:head><title>{m.fb_auto_title()} · CON10ER</title></svelte:head>

<div class="flex min-w-0 flex-col gap-5">
	<a
		href={back}
		class="inline-flex items-center gap-1.5 text-sm font-semibold text-brand-blue hover:underline"
	>
		<ArrowLeft class="size-4" aria-hidden="true" />{scope === 'server'
			? m.fb_back_server()
			: m.fb_back()}
	</a>
	{#if overview}
		<div class="flex flex-wrap items-end justify-between gap-4">
			<div class="min-w-0">
				{#if scope === 'server'}
					<span
						class="mb-2 inline-flex items-center gap-1.5 rounded-full border border-lv-server-line bg-lv-server-bg px-2.5 py-1 text-xs font-semibold text-lv-server"
					>
						{m.fb_srv_chip()}
					</span>
				{:else}
					<span
						class="mb-2 inline-flex items-center gap-1.5 rounded-full border border-lv-tenant-line bg-lv-tenant-bg px-2.5 py-1 text-xs font-semibold text-lv-tenant"
					>
						{m.fb_tenant_chip({ name: overview.tenant?.name ?? '' })}
					</span>
				{/if}
				<h1 class="font-display text-[28px] leading-tight font-bold">{m.fb_auto_title()}</h1>
				<p class="mt-1.5 text-sm text-ink-muted">{m.fb_sched_sub()}</p>
			</div>
			<Toggle
				checked={enabled}
				label={m.fb_switched_on()}
				showLabel
				disabled={!canManage}
				onchange={(on) => (enabled = on)}
			/>
		</div>
	{/if}

	{#if failure}<Notice kind="error" title={m.fb_load_failed()}>{failure}</Notice>{/if}
	{#if !overview}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		<div class="grid gap-4 @main-xl:grid-cols-[minmax(0,1.85fr)_minmax(0,1fr)]">
			<div class="flex min-w-0 flex-col gap-4">
				<section class="card flex flex-col gap-4 p-5" aria-labelledby="fb-when-title">
					<h2 id="fb-when-title" class="font-display text-base font-bold">{m.fb_when_title()}</h2>
					<div class="grid gap-4 md:grid-cols-3">
						<label class="flex flex-col gap-1.5 text-sm font-semibold">
							{m.fb_how_often()}
							<select class="input font-normal" bind:value={frequency} disabled={!canManage}>
								<option value="daily">{m.fb_freq_daily()}</option>
								<option value="weekly">{m.fb_freq_weekly()}</option>
							</select>
						</label>
						<label class="flex flex-col gap-1.5 text-sm font-semibold">
							{m.fb_time()}
							<span class="relative">
								<input
									class="input pr-28 font-normal"
									type="time"
									bind:value={time}
									disabled={!canManage}
								/>
								<span
									class="absolute top-1/2 right-3 -translate-y-1/2 text-xs font-normal text-ink-muted"
								>
									{timezone}
								</span>
							</span>
						</label>
						<label class="flex flex-col gap-1.5 text-sm font-semibold">
							{m.fb_not_during()}
							<select class="input font-normal" bind:value={skipWindowId} disabled={!canManage}>
								<option value="">{m.fb_no_window()}</option>
								{#each overview.windows as w (w.id)}<option value={w.id}>
										{m.fb_window_named({ name: w.name })}
									</option>{/each}
							</select>
						</label>
						{#if frequency === 'weekly'}
							<label class="flex flex-col gap-1.5 text-sm font-semibold">
								{m.fb_weekday()}
								<select class="input font-normal" bind:value={weekday} disabled={!canManage}>
									{#each days as d, i (i)}<option value={i}>{d}</option>{/each}
								</select>
							</label>
						{/if}
					</div>
					<div class="flex flex-col gap-1.5">
						<span class="text-sm font-semibold">{m.fb_keep()}</span>
						<div class="flex flex-wrap items-center gap-3 text-sm">
							<input
								class="input w-[88px]"
								type="number"
								min="1"
								max="365"
								bind:value={keepLast}
								disabled={!canManage}
								aria-label={m.fb_last_files()}
							/>
							<span>{m.fb_last_files()}</span>
							<span class="text-ink-muted">+</span>
							<input
								class="input w-[70px]"
								type="number"
								min="0"
								max="120"
								bind:value={keepMonthly}
								disabled={!canManage}
								aria-label={m.fb_month_files()}
							/>
							<span>{m.fb_month_files()}</span>
						</div>
						<span class="text-xs text-ink-muted">{m.fb_keep_hint()}</span>
					</div>
				</section>

				<section class="card flex flex-col gap-4 p-5" aria-labelledby="fb-where-title">
					<h2 id="fb-where-title" class="font-display text-base font-bold">{m.fb_where_title()}</h2>
					<div class="grid gap-4 md:grid-cols-2">
						<label class="flex flex-col gap-1.5 text-sm font-semibold">
							{m.fb_target_label()}
							<span class="relative">
								<Cloud
									class="absolute top-1/2 left-3 size-4 -translate-y-1/2 text-ink-muted"
									aria-hidden="true"
								/>
								<select
									class="input pl-9 font-normal"
									bind:value={repositoryId}
									disabled={!canManage}
								>
									<option value="">{m.fb_choose_target()}</option>
									{#each overview.targets as t (t.id)}<option value={t.id}>{t.name}</option>{/each}
								</select>
							</span>
							<span class="text-xs font-normal text-ink-muted">
								{scope === 'server' ? m.fb_targets_any() : m.fb_targets_own()}
							</span>
						</label>
						<label class="flex flex-col gap-1.5 text-sm font-semibold">
							{m.fb_folder()}
							<input
								class="input font-mono font-normal"
								bind:value={folder}
								disabled={!canManage}
							/>
						</label>
						{#if overview.targets.length > 1}
							<label class="flex flex-col gap-1.5 text-sm font-semibold md:col-span-2">
								{m.fb_second_copy()}
								<select
									class="input font-normal"
									bind:value={secondRepositoryId}
									disabled={!canManage}
								>
									<option value="">{m.fb_no_second()}</option>
									{#each overview.targets.filter((t) => t.id !== repositoryId) as t (t.id)}<option
											value={t.id}
										>
											{t.name}
										</option>{/each}
								</select>
							</label>
						{/if}
					</div>
					<div class="grid gap-3 md:grid-cols-2">
						<label class="fb-choice" class:fb-on={!withData}>
							<input
								type="radio"
								name="fb-sdata"
								checked={!withData}
								disabled={!canManage}
								onchange={() => (withData = false)}
							/>
							<span>
								<b>{m.fb_data_leave_short()}</b><span class="fb-hint">
									{m.fb_data_leave_sched()}
								</span>
							</span>
						</label>
						<label class="fb-choice" class:fb-on={withData}>
							<input
								type="radio"
								name="fb-sdata"
								checked={withData}
								disabled={!canManage}
								onchange={() => (withData = true)}
							/>
							<span>
								<b>{m.fb_data_include()}</b><span class="fb-hint">{m.fb_data_include_sched()}</span>
							</span>
						</label>
					</div>
					<label class="flex items-center gap-2.5 text-sm">
						<input
							type="checkbox"
							class="size-4"
							bind:checked={runPoliciesFirst}
							disabled={!canManage || withData}
						/>{m.fb_run_policies_first()}
					</label>
					{#if overview.tenant?.provider}
						<label class="flex items-center gap-2.5 text-sm">
							<input
								type="checkbox"
								class="size-4"
								bind:checked={includeSubtenants}
								disabled={!canManage}
							/>{m.fb_include_subtenants()}
						</label>
					{/if}
					<label class="flex items-center gap-2.5 text-sm">
						<input
							type="checkbox"
							class="size-4"
							bind:checked={includeAudit}
							disabled={!canManage || (!includeAudit && !session.can('audit:reveal'))}
						/>{m.fb_include_audit()}
					</label>
				</section>

				<FullBackupKeyPanel key={overview.key} {scope} {canManage} onchange={load} />

				{#if canManage}
					<div class="flex flex-wrap items-center gap-2.5">
						<button type="button" class="btn btn-primary" disabled={saving} onclick={() => save()}>
							{m.common_save()}
						</button>
						<a href={back} class="btn btn-neutral">{m.common_cancel()}</a>
						<button
							type="button"
							class="btn btn-neutral ml-auto"
							disabled={saving || !overview.key.configured || !repositoryId}
							onclick={() => save(true)}
						>
							<Play class="size-4" aria-hidden="true" />{m.fb_run_once()}
						</button>
					</div>
				{/if}
			</div>

			<div class="flex min-w-0 flex-col gap-4">
				<section class="card flex flex-col gap-3 p-5" aria-labelledby="fb-status-title">
					<h2 id="fb-status-title" class="font-display text-base font-bold">{m.fb_status()}</h2>
					<dl class="grid grid-cols-[132px_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-sm">
						<dt class="text-ink-muted">{m.fb_last_run()}</dt>
						<dd class="flex items-center gap-1.5">
							{#if lastAuto}
								<span
									class="size-2 rounded-full {lastAuto.status === 'ok'
										? 'bg-dot-ok'
										: 'bg-status-danger'}"
									aria-hidden="true"
								></span>
								{dayTime(lastAuto.createdAt)} · {shortDuration(lastAuto.durationMs)}
							{:else}–{/if}
						</dd>
						<dt class="text-ink-muted">{m.fb_result()}</dt>
						<dd
							class="line-clamp-3 break-words"
							title={lastAuto?.status === 'ok' ? undefined : (lastAuto?.error ?? undefined)}
						>
							{lastAuto
								? lastAuto.status === 'ok'
									? `${bytes(lastAuto.size)} · ${shortSum(lastAuto.sha256)}`
									: lastAuto.error
								: '–'}
						</dd>
						<dt class="text-ink-muted">{m.fb_next_run()}</dt>
						<dd>{sched?.enabled && sched.nextRunAt ? dayTime(sched.nextRunAt) : m.fb_off()}</dd>
						<dt class="text-ink-muted">{m.fb_last_30()}</dt>
						<dd>
							{m.fb_days_ok({ n: okDays })}
							{#if failDays.length}<span class="font-semibold text-danger-ink">
									· {m.fb_days_failed({ n: failDays.length })}
								</span>{/if}
						</dd>
					</dl>
					<div
						class="grid grid-cols-[repeat(30,minmax(0,1fr))] gap-[3px]"
						role="img"
						aria-label={m.fb_last_30_img({ ok: okDays, failed: failDays.length })}
					>
						{#each history as d (d.date)}
							<span
								class="h-5 rounded-sm {d.status === 'ok'
									? 'bg-dot-ok'
									: d.status === 'failed'
										? 'bg-status-danger'
										: 'bg-line'}"
								title={`${d.date}${d.error ? ': ' + d.error : ''}`}
							></span>
						{/each}
					</div>
					<p class="line-clamp-2 text-xs break-words text-ink-muted">
						{failDays.length
							? m.fb_fail_note({ error: failDays[failDays.length - 1]?.error ?? '' })
							: m.fb_no_fail_note()}
					</p>
				</section>

				<section
					id="fb-probe"
					class="card flex flex-col gap-3 p-5"
					aria-labelledby="fb-probe-title"
				>
					<h2 id="fb-probe-title" class="font-display text-base font-bold">
						{m.fb_test_restore()}
					</h2>
					<p class="text-sm text-ink-muted">{m.fb_probe_intro()}</p>
					<ul class="flex flex-col gap-2 text-[13px]">
						<li class="flex gap-2">
							<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" /><span>
								<b>{m.fb_probe_auto_title({ day: days[checkWeekday] ?? '' })}</b>
								{m.fb_probe_auto_text()}
							</span>
						</li>
						<li class="flex gap-2">
							<KeyRound class="mt-0.5 size-4 flex-none text-lv-tenant" aria-hidden="true" /><span>
								<b>{m.fb_probe_manual_title()}</b>
								{m.fb_probe_manual_text()}
							</span>
						</li>
					</ul>
					{#if canManage}
						<label class="flex items-center gap-2 text-sm">
							{m.fb_check_day()}
							<select class="input h-8 max-w-[180px] text-sm" bind:value={checkWeekday}>
								<option value={-1}>{m.fb_check_never()}</option>
								{#each days as d, i (i)}<option value={i}>{d}</option>{/each}
							</select>
						</label>
					{/if}
					{#if testResult || lastTest}
						<div class="flex gap-2.5 rounded-lg border border-dot-ok/40 bg-chip-ok p-3 text-[13px]">
							<Check class="mt-0.5 size-4 flex-none text-success-ink" aria-hidden="true" />
							<span>
								{#if testResult}
									{m.fb_probe_result({ n: testResult.summary.total, snaps: testResult.snapshots })}
								{:else if lastTest}
									{fileWhen(lastTest.createdAt)} · {lastTest.fileName}
								{/if}
							</span>
						</div>
					{/if}
					{#if newest}
						<button
							type="button"
							class="btn btn-neutral self-start"
							onclick={() => (testOpen = true)}
						>
							<FlaskConical class="size-4" aria-hidden="true" />{m.fb_probe_start()}
						</button>
					{/if}
				</section>

				{#if scope === 'tenant'}
					<section class="card flex flex-col gap-1.5 p-5 text-[13px]">
						<b class="text-sm">{m.fb_also_settings()}</b>
						<p class="text-ink-muted">{m.fb_also_settings_text()}</p>
					</section>
				{/if}
			</div>
		</div>
	{/if}
</div>

<Modal bind:open={testOpen} title={m.fb_test_title()} description={newest?.name} size="dialog">
	<form id="fb-ptest" class="flex flex-col gap-3" onsubmit={test}>
		<p class="text-sm text-ink-muted">{m.fb_test_text()}</p>
		{#if testError}<Notice kind="error">{testError}</Notice>{/if}
		<label class="flex flex-col gap-1.5 text-sm font-semibold">
			{m.fb_secret_label()}
			<input
				class="input font-normal"
				{...secretField('fullbackup-test-secret')}
				bind:value={secret}
				required
			/>
		</label>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-neutral" onclick={() => (testOpen = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="fb-ptest" class="btn btn-primary" disabled={testBusy || !secret}>
			{testBusy ? m.fb_testing() : m.fb_test_start()}
		</button>
	{/snippet}
</Modal>

<style>
	.fb-choice {
		display: flex;
		gap: 12px;
		align-items: flex-start;
		padding: 14px 16px;
		border: 1px solid var(--color-line);
		border-radius: 10px;
		background: var(--color-card);
		cursor: pointer;
		font-size: 14px;
	}
	.fb-choice.fb-on {
		border: 2px solid var(--color-brand-blue);
		padding: 13px 15px;
	}
	.fb-choice input {
		margin-top: 3px;
		width: 16px;
		height: 16px;
		flex: none;
		accent-color: var(--color-brand-blue);
	}
	.fb-choice b {
		display: block;
		font-weight: 600;
	}
	.fb-hint {
		display: block;
		margin-top: 2px;
		font-size: 13px;
		line-height: 1.45;
		color: var(--color-ink-muted);
	}
</style>
