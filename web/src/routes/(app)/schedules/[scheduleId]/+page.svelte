<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Pencil, Play, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import ScheduleDialog from '#lib/components/ScheduleDialog.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { ApiFailure, api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		formatInZone,
		jobHref,
		jobStatusLabel,
		jobStatusTone,
		jobTypeLabel,
		runDuration,
		targetSummary,
		type Job,
		type JobTypeInfo,
		type Schedule
	} from '#lib/jobs.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, getLocale, m } from '#lib/i18n.ts';

	const scheduleId = $derived(page.params.scheduleId ?? '');

	let schedule = $state<Schedule | undefined>();
	let environments = $state<Environment[] | undefined>();
	let jobTypes = $state<JobTypeInfo[] | undefined>();
	let jobs = $state<Job[] | undefined>();
	let failure = $state('');
	let notFound = $state(false);
	let editOpen = $state(false);
	let deleteOpen = $state(false);
	let busy = $state(false);

	useBreadcrumbs(() => [
		{ label: m.nav_schedules(), href: '/schedules' },
		{ label: schedule?.name ?? scheduleId.slice(0, 8) }
	]);

	async function load() {
		try {
			const [s, envs, types, page] = await Promise.all([
				call(
					api.GET('/schedules/{scheduleId}', {
						params: {
							path: { scheduleId },
							query: { lang: getLocale() === 'en' ? 'en' : 'de' }
						}
					})
				),
				environments ? Promise.resolve(environments) : call(api.GET('/environments')),
				jobTypes ? Promise.resolve(jobTypes) : call(api.GET('/job-types')),
				call(api.GET('/jobs', { params: { query: { scheduleId, limit: 20 } } }))
			]);
			schedule = s;
			environments = envs;
			jobTypes = types;
			jobs = page.items;
			failure = '';
		} catch (err) {
			notFound = err instanceof ApiFailure && err.status === 404;
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 10_000);
	const canManage = $derived(!!schedule && session.canEnv('job:manage', schedule.environmentId));
	const envName = $derived(
		environments?.find((e) => e.id === schedule?.environmentId)?.name ?? schedule?.environmentId
	);

	async function runNow() {
		if (!schedule) return;
		busy = true;
		try {
			const job = await call(
				api.POST('/schedules/{scheduleId}/run', { params: { path: { scheduleId } } })
			);
			toasts.success(m.schedules_run_started({ name: schedule.name }));
			await goto(jobHref(job.id));
		} catch (err) {
			toasts.error(m.schedules_run_failed({ name: schedule.name }), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function remove() {
		if (!schedule) return;
		busy = true;
		try {
			await call(api.DELETE('/schedules/{scheduleId}', { params: { path: { scheduleId } } }));
			toasts.success(m.schedules_deleted({ name: schedule.name }));
			await goto('/schedules');
		} catch (err) {
			toasts.error(m.schedules_delete_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>{schedule?.name ?? m.nav_schedules()} · CON10ER</title></svelte:head>

{#if !schedule}
	{#if failure}
		<Notice kind="error" title={notFound ? m.schedules_not_found() : m.schedules_load_failed()}>
			{failure}
			<a href="/schedules" class="ml-1 font-semibold text-brand-blue underline">
				{m.schedules_back()}
			</a>
		</Notice>
	{:else}
		<Spinner label={m.common_loading()} />
	{/if}
{:else}
	<div class="flex flex-col gap-5">
		<div class="flex flex-wrap items-start justify-between gap-4">
			<div class="flex min-w-0 flex-col gap-2">
				<div class="flex flex-wrap items-center gap-3">
					<h1 class="font-display text-[28px] leading-tight font-bold break-words">
						{schedule.name}
					</h1>
					<StatusChip
						tone={schedule.enabled ? 'ok' : 'neutral'}
						label={schedule.enabled ? m.schedules_on() : m.schedules_off()}
					/>
				</div>
				<p class="text-sm text-ink-muted">
					{jobTypeLabel(schedule.jobType)} · {envName} ·
					<span class="font-mono text-xs">{targetSummary(schedule.jobType, schedule.target)}</span>
				</p>
			</div>
			{#if canManage}
				<div class="flex flex-wrap gap-2">
					<button type="button" class="btn btn-secondary" disabled={busy} onclick={runNow}>
						<Play class="size-4" aria-hidden="true" />{m.schedules_run_now()}
					</button>
					<button type="button" class="btn btn-secondary" onclick={() => (editOpen = true)}>
						<Pencil class="size-4" aria-hidden="true" />{m.schedules_edit()}
					</button>
					<button
						type="button"
						class="btn btn-ghost text-danger-ink"
						onclick={() => (deleteOpen = true)}
					>
						<Trash2 class="size-4" aria-hidden="true" />{m.common_delete()}
					</button>
				</div>
			{/if}
		</div>

		{#if failure}
			<Notice kind="warning" title={m.detail_refresh_failed()}>{failure}</Notice>
		{/if}

		<section class="card p-5" aria-label={m.schedules_section_timing()}>
			<dl class="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-2 @main-lg:grid-cols-4">
				<div class="sm:col-span-2">
					<dt class="label-caps">{m.schedules_col_when()}</dt>
					<dd class="mt-1">
						<span class="font-medium">{schedule.description}</span>
						<span class="ml-1 font-mono text-xs text-ink-muted">({schedule.cron})</span>
					</dd>
				</div>
				<div>
					<dt class="label-caps">{m.schedules_field_timezone()}</dt>
					<dd class="mt-1">{schedule.timezone}</dd>
				</div>
				<div>
					<dt class="label-caps">{m.schedules_field_jitter()}</dt>
					<dd class="mt-1">{m.schedules_jitter_short({ seconds: schedule.jitterSeconds })}</dd>
				</div>
				<div>
					<dt class="label-caps">{m.schedules_col_next()}</dt>
					<dd class="mt-1">
						{schedule.nextRunAt ? formatInZone(schedule.nextRunAt, schedule.timezone) : '–'}
					</dd>
				</div>
				<div>
					<dt class="label-caps">{m.schedules_col_last()}</dt>
					<dd class="mt-1">{formatDateTime(schedule.lastRunAt)}</dd>
				</div>
				<div>
					<dt class="label-caps">{m.schedules_created_by()}</dt>
					<dd class="mt-1">{schedule.createdBy}</dd>
				</div>
				<div>
					<dt class="label-caps">{m.schedules_updated()}</dt>
					<dd class="mt-1">
						{formatDateTime(schedule.updatedAt)}{schedule.updatedBy
							? ` · ${schedule.updatedBy}`
							: ''}
					</dd>
				</div>
			</dl>
		</section>

		<section class="card relative overflow-x-auto" aria-labelledby="schedule-jobs">
			<div class="flex items-center justify-between gap-3 border-b border-line px-4 py-3">
				<h2 id="schedule-jobs" class="font-display text-lg font-semibold">
					{m.schedules_recent_jobs()}
				</h2>
				<a
					href="/schedules?tab=jobs&schedule={encodeURIComponent(schedule.id)}"
					class="text-sm text-brand-blue hover:underline"
				>
					{m.schedules_show_jobs()}
				</a>
			</div>
			{#if !jobs}
				<div class="p-6"><Spinner label={m.common_loading()} /></div>
			{:else}
				<table class="data-table min-w-[640px]">
					<caption class="sr-only">{m.schedules_recent_jobs()}</caption>
					<thead>
						<tr>
							<th scope="col">{m.jobs_col_created()}</th>
							<th scope="col">{m.jobs_col_status()}</th>
							<th scope="col" class="text-right">{m.jobs_col_duration()}</th>
							<th scope="col">{m.jobs_col_actor()}</th>
						</tr>
					</thead>
					<tbody>
						{#each jobs as j (j.id)}
							<tr>
								<td class="whitespace-nowrap">
									<a
										href={jobHref(j.id)}
										class="font-semibold hover:text-brand-blue hover:underline"
									>
										<time datetime={j.createdAt} title={formatDateTime(j.createdAt)}>
											{formatRelative(j.createdAt)}
										</time>
									</a>
								</td>
								<td>
									<StatusChip
										small
										tone={jobStatusTone(j.status)}
										label={jobStatusLabel(j.status)}
									/>
								</td>
								<td class="text-right tabular-nums">{j.startedAt ? runDuration(j) : '–'}</td>
								<td>{j.createdBy}</td>
							</tr>
						{:else}
							<tr>
								<td colspan="4" class="py-8 text-center text-ink-muted">{m.schedules_no_jobs()}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</section>
	</div>

	<ScheduleDialog
		bind:open={editOpen}
		{environments}
		{jobTypes}
		{schedule}
		onsaved={(s) => {
			schedule = s;
			toasts.success(m.schedules_saved({ name: s.name }));
			void refresh();
		}}
	/>

	<ConfirmDialog
		bind:open={deleteOpen}
		title={m.schedules_delete_title({ name: schedule.name })}
		description={m.schedules_delete_description()}
		confirmLabel={m.common_delete()}
		danger
		{busy}
		onconfirm={remove}
	/>
{/if}
