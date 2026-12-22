<script lang="ts">
	import { shellData } from '#lib/shell.svelte.ts';
	import { pickable } from '#lib/cloudenv.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { EllipsisVertical, ListChecks, Pencil, Play, Plus, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import JobsList from '#lib/components/JobsList.svelte';
	import Tabs, { tabIds, type TabItem } from '#lib/components/Tabs.svelte';
	import ScheduleDialog from '#lib/components/ScheduleDialog.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import {
		jobHref,
		jobStatusLabel,
		jobStatusTone,
		jobTypeLabel,
		type JobTypeInfo,
		type Schedule
	} from '#lib/jobs.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, getLocale, m } from '#lib/i18n.ts';

	// Zeitpläne & Jobs (0.6.0): jobs are a tab here, no longer an entry of their own.
	const tab = $derived(page.url.searchParams.get('tab') === 'jobs' ? 'jobs' : 'schedules');
	const tabItems: TabItem[] = $derived([
		{ id: 'schedules', label: m.nav_schedules() },
		{ id: 'jobs', label: m.jobs_title() }
	]);
	function onTab(id: string) {
		const url = new URL(page.url.origin + page.url.pathname);
		if (id === 'jobs') url.searchParams.set('tab', 'jobs');
		void goto(url, { replace: true });
	}
	useBreadcrumbs(() => [
		{ label: m.ia06_nav_schedules(), href: '/schedules' },
		{ label: tab === 'jobs' ? m.jobs_title() : m.nav_schedules() }
	]);

	let environments = $state<Environment[] | undefined>();
	let jobTypes = $state<JobTypeInfo[] | undefined>();
	let items = $state<Schedule[] | undefined>();
	let failure = $state('');
	let dialogOpen = $state(false);
	let editTarget = $state<Schedule | undefined>();
	let deleteTarget = $state<Schedule | undefined>();
	let deleteOpen = $state(false);
	let busyId = $state('');

	const envFilter = $derived(page.url.searchParams.get('env') ?? '');
	const canCreate = $derived(canAnywhere('job:manage'));
	const envName = (id: string) => environments?.find((e) => e.id === id)?.name ?? id;
	const lang = () => (getLocale() === 'en' ? 'en' : 'de');

	async function load() {
		try {
			const [envs, types, list] = await Promise.all([
				call(api.GET('/environments')),
				jobTypes ? Promise.resolve(jobTypes) : call(api.GET('/job-types')),
				call(
					api.GET('/schedules', {
						params: { query: { environmentId: envFilter || undefined, lang: lang() } }
					})
				)
			]);
			environments = envs;
			jobTypes = types;
			items = list.sort((a, b) => a.name.localeCompare(b.name));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 15_000);

	function pickEnv(id: string) {
		const url = new URL(page.url.href);
		if (id) url.searchParams.set('env', id);
		else url.searchParams.delete('env');
		items = undefined;
		void goto(url, { replace: true, reset: false }).then(refresh);
	}

	function openCreate() {
		editTarget = undefined;
		dialogOpen = true;
	}

	function openEdit(s: Schedule) {
		editTarget = s;
		dialogOpen = true;
	}

	function saved(s: Schedule) {
		toasts.success(
			editTarget ? m.schedules_saved({ name: s.name }) : m.schedules_created({ name: s.name })
		);
		void refresh();
	}

	async function setEnabled(s: Schedule, on: boolean) {
		busyId = s.id;
		try {
			const next = await call(
				api.PUT('/schedules/{scheduleId}', {
					params: { path: { scheduleId: s.id }, query: { lang: lang() } },
					body: { enabled: on }
				})
			);
			items = items?.map((x) => (x.id === s.id ? next : x));
			toasts.success(
				on ? m.schedules_enabled({ name: s.name }) : m.schedules_disabled({ name: s.name })
			);
		} catch (err) {
			toasts.error(m.schedules_save_failed(), errorMessage(err));
		} finally {
			busyId = '';
		}
	}

	async function runNow(s: Schedule) {
		busyId = s.id;
		try {
			const job = await call(
				api.POST('/schedules/{scheduleId}/run', { params: { path: { scheduleId: s.id } } })
			);
			toasts.success(m.schedules_run_started({ name: s.name }));
			await goto(jobHref(job.id));
		} catch (err) {
			toasts.error(m.schedules_run_failed({ name: s.name }), errorMessage(err));
		} finally {
			busyId = '';
		}
	}

	async function confirmDelete() {
		const s = deleteTarget;
		if (!s) return;
		busyId = s.id;
		try {
			await call(api.DELETE('/schedules/{scheduleId}', { params: { path: { scheduleId: s.id } } }));
			deleteOpen = false;
			toasts.success(m.schedules_deleted({ name: s.name }));
			await refresh();
		} catch (err) {
			toasts.error(m.schedules_delete_failed(), errorMessage(err));
		} finally {
			busyId = '';
		}
	}

	function menu(s: Schedule): MenuEntry[] {
		return [
			{ label: m.schedules_run_now(), icon: Play, onselect: () => void runNow(s) },
			{ label: m.schedules_edit(), icon: Pencil, onselect: () => openEdit(s) },
			{
				label: m.schedules_show_jobs(),
				icon: ListChecks,
				href: `/schedules?tab=jobs&schedule=${encodeURIComponent(s.id)}`
			},
			'separator',
			{
				label: m.schedules_delete_ellipsis(),
				icon: Trash2,
				danger: true,
				onselect: () => {
					deleteTarget = s;
					deleteOpen = true;
				}
			}
		];
	}
</script>

<svelte:head><title>{m.ia06_nav_schedules()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_nav_schedules()} subtitle={m.schedules_subtitle()}>
		{#snippet actions()}
			{#if canCreate && tab === 'schedules'}
				<button type="button" class="btn btn-primary" onclick={openCreate}>
					<Plus class="size-4" aria-hidden="true" />{m.schedules_new()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	<Tabs
		items={tabItems}
		value={tab}
		prefix="schedules"
		label={m.ia06_schedules_tabs()}
		onchange={onTab}
	/>

	{#if tab === 'jobs'}
		{@const ids = tabIds('schedules', 'jobs')}
		<div id={ids.panel} role="tabpanel" aria-labelledby={ids.tab}>
			<JobsList />
		</div>
	{:else}
		{#if pickable(environments).length > 1}
			<label class="flex items-center gap-2 text-sm">
				<span class="font-medium">{m.containers_host()}</span>
				<select
					class="input h-9 w-auto"
					value={envFilter}
					onchange={(e) => pickEnv(e.currentTarget.value)}
				>
					<option value="">{m.jobs_filter_all_hosts()}</option>
					{#each pickable(environments) as e (e.id)}
						<option value={e.id}>{e.name}</option>
					{/each}
				</select>
			</label>
		{/if}

		{#if failure}
			<Notice kind="error" title={m.schedules_load_failed()}>{failure}</Notice>
		{/if}

		<div class="card relative overflow-x-auto">
			{#if !items}
				{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
			{:else}
				<table class="data-table min-w-[1100px]">
					<caption class="sr-only">{m.schedules_caption()}</caption>
					<thead>
						<tr>
							<th scope="col">{m.col_name()}</th>
							<th scope="col">{m.jobs_col_type()}</th>
							{#if !shellData.cloudOnly}<th scope="col">{m.jobs_col_host()}</th>{/if}
							<th scope="col">{m.schedules_col_when()}</th>
							<th scope="col">{m.schedules_col_next()}</th>
							<th scope="col">{m.schedules_col_last()}</th>
							<th scope="col">{m.schedules_col_enabled()}</th>
							<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
						</tr>
					</thead>
					<tbody>
						{#each items as s (s.id)}
							{@const manage = session.canEnv('job:manage', s.environmentId)}
							<tr>
								<td class="max-w-64">
									<a
										href="/schedules/{encodeURIComponent(s.id)}"
										class="font-semibold break-words text-ink hover:text-brand-blue hover:underline"
									>
										{s.name}
									</a>
								</td>
								<td class="whitespace-nowrap">{jobTypeLabel(s.jobType)}</td>
								{#if !shellData.cloudOnly}
									<td class="whitespace-nowrap">{envName(s.environmentId)}</td>
								{/if}
								<td class="max-w-72">
									<div>{s.description}</div>
									<div class="font-mono text-xs text-ink-faint">
										{s.cron} · {s.timezone}{s.jitterSeconds
											? ` · ${m.schedules_jitter_short({ seconds: s.jitterSeconds })}`
											: ''}
									</div>
								</td>
								<td class="whitespace-nowrap text-ink-muted">
									{#if s.nextRunAt}
										<time datetime={s.nextRunAt} title={formatDateTime(s.nextRunAt)}>
											{formatRelative(s.nextRunAt)}
										</time>
									{:else}–{/if}
								</td>
								<td class="whitespace-nowrap">
									{#if s.lastJobId && s.lastJobStatus}
										<a
											href={jobHref(s.lastJobId)}
											class="inline-flex items-center gap-2 hover:underline"
										>
											<StatusChip
												small
												tone={jobStatusTone(s.lastJobStatus)}
												label={jobStatusLabel(s.lastJobStatus)}
											/>
											{#if s.lastRunAt}
												<time class="text-xs text-ink-muted" datetime={s.lastRunAt}>
													{formatRelative(s.lastRunAt)}
												</time>
											{/if}
										</a>
									{:else}
										<span class="text-ink-faint">{m.schedules_never_run()}</span>
									{/if}
								</td>
								<td>
									{#if manage}
										<Toggle
											checked={s.enabled}
											label={m.schedules_enabled_label({ name: s.name })}
											disabled={busyId === s.id}
											onchange={(on) => setEnabled(s, on)}
										/>
									{:else}
										<StatusChip
											small
											tone={s.enabled ? 'ok' : 'neutral'}
											label={s.enabled ? m.schedules_on() : m.schedules_off()}
										/>
									{/if}
								</td>
								<td class="w-12 text-right">
									{#if manage}
										<Menu label={m.schedules_actions({ name: s.name })} items={menu(s)}>
											{#snippet trigger()}
												<EllipsisVertical class="size-[18px]" aria-hidden="true" />
											{/snippet}
										</Menu>
									{/if}
								</td>
							</tr>
						{:else}
							<tr>
								<td colspan="8" class="py-10 text-center text-ink-muted">{m.schedules_empty()}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</div>
	{/if}
</div>

<ScheduleDialog
	bind:open={dialogOpen}
	{environments}
	{jobTypes}
	schedule={editTarget}
	envId={envFilter}
	onsaved={saved}
/>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.schedules_delete_title({ name: deleteTarget?.name ?? '' })}
	description={m.schedules_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	busy={!!busyId}
	onconfirm={confirmDelete}
/>
