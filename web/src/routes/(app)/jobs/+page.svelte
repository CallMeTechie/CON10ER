<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { CalendarClock, Plus } from '@lucide/svelte';
	import JobDialog from '#lib/components/JobDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import {
		JOB_STATUSES,
		jobActorLabel,
		jobHref,
		jobStatusLabel,
		jobStatusTone,
		jobTypeLabel,
		runDuration,
		targetSummary,
		type Job,
		type JobStatus,
		type JobTypeInfo
	} from '#lib/jobs.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.jobs_title() }]);

	const PAGE_SIZE = 50;

	let environments = $state<Environment[] | undefined>();
	let jobTypes = $state<JobTypeInfo[] | undefined>();
	let items = $state<Job[] | undefined>();
	let nextBefore = $state<string | undefined>();
	let olderLoaded = $state(false);
	let loadingMore = $state(false);
	let failure = $state('');
	let dialogOpen = $state(false);
	/** Stack names by ID, for target summaries. */
	let stackNames = $state<Record<string, string>>({});
	const stackEnvsLoaded = new Set<string>();

	const envFilter = $derived(page.url.searchParams.get('env') ?? '');
	const typeFilter = $derived(page.url.searchParams.get('type') ?? '');
	const statusFilter = $derived((page.url.searchParams.get('status') ?? '') as JobStatus | '');
	const scheduleFilter = $derived(page.url.searchParams.get('schedule') ?? '');

	const canCreate = $derived(canAnywhere('job:manage'));
	const envName = (id: string) => environments?.find((e) => e.id === id)?.name ?? id;

	function fetchPage(before?: string) {
		return call(
			api.GET('/jobs', {
				params: {
					query: {
						environmentId: envFilter || undefined,
						type: typeFilter || undefined,
						status: statusFilter || undefined,
						scheduleId: scheduleFilter || undefined,
						before,
						limit: PAGE_SIZE
					}
				}
			})
		);
	}

	async function load() {
		try {
			const [envs, types, first] = await Promise.all([
				environments ? Promise.resolve(environments) : call(api.GET('/environments')),
				jobTypes ? Promise.resolve(jobTypes) : call(api.GET('/job-types')),
				fetchPage()
			]);
			environments = envs;
			jobTypes = types;
			if (olderLoaded && items) {
				// Keep the older pages the user loaded; replace the newest page.
				const ids = new Set(first.items.map((j) => j.id));
				const last = first.items[first.items.length - 1]?.createdAt ?? '';
				items = [
					...first.items,
					...items.filter((j) => !ids.has(j.id) && (!last || j.createdAt < last))
				];
			} else {
				items = first.items;
				nextBefore = first.nextBefore;
			}
			failure = '';
			void loadStackNames(items);
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	async function loadStackNames(list: Job[]) {
		const envs = new Set(
			list
				.filter((j) => typeof j.target.stackId === 'string' && !(j.target.stackId in stackNames))
				.map((j) => j.environmentId)
				.filter((id) => !stackEnvsLoaded.has(id))
		);
		for (const envId of envs) {
			stackEnvsLoaded.add(envId);
			const stacks = await call(
				api.GET('/environments/{envId}/stacks', { params: { path: { envId } } })
			).catch(() => []);
			const next = { ...stackNames };
			for (const s of stacks) if (s.id) next[s.id] = s.name;
			stackNames = next;
		}
	}

	const refresh = usePolling(load, 5_000);

	async function more() {
		if (!nextBefore) return;
		loadingMore = true;
		try {
			const p = await fetchPage(nextBefore);
			items = [...(items ?? []), ...p.items];
			nextBefore = p.nextBefore;
			olderLoaded = true;
			void loadStackNames(p.items);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			loadingMore = false;
		}
	}

	function setFilter(key: string, value: string) {
		const url = new URL(page.url.href);
		if (value) url.searchParams.set(key, value);
		else url.searchParams.delete(key);
		items = undefined;
		olderLoaded = false;
		nextBefore = undefined;
		void goto(url, { replace: true, reset: false }).then(refresh);
	}

	function resetFilters() {
		const url = new URL(page.url.href);
		url.search = '';
		items = undefined;
		olderLoaded = false;
		void goto(url, { replace: true, reset: false }).then(refresh);
	}

	const filtered = $derived(!!(envFilter || typeFilter || statusFilter || scheduleFilter));
</script>

<svelte:head><title>{m.jobs_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.jobs_title()} subtitle={m.jobs_subtitle()}>
		{#snippet actions()}
			<a href="/schedules" class="btn btn-secondary">
				<CalendarClock class="size-4" aria-hidden="true" />{m.nav_schedules()}
			</a>
			{#if canCreate}
				<button type="button" class="btn btn-primary" onclick={() => (dialogOpen = true)}>
					<Plus class="size-4" aria-hidden="true" />{m.jobs_new()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	<div class="flex flex-wrap items-end gap-3" role="group" aria-label={m.jobs_filters()}>
		<label class="flex flex-col gap-1.5 text-sm">
			<span class="font-medium">{m.jobs_col_host()}</span>
			<select
				class="input h-9 w-auto"
				value={envFilter}
				onchange={(e) => setFilter('env', e.currentTarget.value)}
			>
				<option value="">{m.jobs_filter_all_hosts()}</option>
				{#each environments ?? [] as e (e.id)}
					<option value={e.id}>{e.name}</option>
				{/each}
			</select>
		</label>
		<label class="flex flex-col gap-1.5 text-sm">
			<span class="font-medium">{m.jobs_col_type()}</span>
			<select
				class="input h-9 w-auto"
				value={typeFilter}
				onchange={(e) => setFilter('type', e.currentTarget.value)}
			>
				<option value="">{m.jobs_filter_all_types()}</option>
				{#each jobTypes ?? [] as t (t.name)}
					<option value={t.name}>{jobTypeLabel(t.name)}</option>
				{/each}
			</select>
		</label>
		<label class="flex flex-col gap-1.5 text-sm">
			<span class="font-medium">{m.jobs_col_status()}</span>
			<select
				class="input h-9 w-auto"
				value={statusFilter}
				onchange={(e) => setFilter('status', e.currentTarget.value)}
			>
				<option value="">{m.jobs_filter_all_statuses()}</option>
				{#each JOB_STATUSES as s (s)}
					<option value={s}>{jobStatusLabel(s)}</option>
				{/each}
			</select>
		</label>
		{#if filtered}
			<button type="button" class="btn btn-ghost h-9" onclick={resetFilters}>
				{m.common_reset_filter()}
			</button>
		{/if}
	</div>

	{#if scheduleFilter}
		<Notice kind="info">{m.jobs_filtered_schedule()}</Notice>
	{/if}

	{#if failure}
		<Notice kind="error" title={m.jobs_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card overflow-x-auto">
		{#if !items}
			{#if !failure}<div class="p-6"><Spinner label={m.common_loading()} /></div>{/if}
		{:else}
			<table class="data-table min-w-[1000px]">
				<caption class="sr-only">{m.jobs_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.jobs_col_type()}</th>
						<th scope="col">{m.jobs_col_target()}</th>
						<th scope="col">{m.jobs_col_host()}</th>
						<th scope="col">{m.jobs_col_status()}</th>
						<th scope="col">{m.jobs_col_created()}</th>
						<th scope="col" class="text-right">{m.jobs_col_duration()}</th>
						<th scope="col">{m.jobs_col_actor()}</th>
					</tr>
				</thead>
				<tbody>
					{#each items as j (j.id)}
						<tr>
							<td class="whitespace-nowrap">
								<a
									href={jobHref(j.id)}
									class="font-semibold text-ink hover:text-brand-blue hover:underline"
								>
									{jobTypeLabel(j.type)}
								</a>
							</td>
							<td
								class="max-w-80 truncate font-mono text-xs text-ink-muted"
								title={targetSummary(j.type, j.target, (id) => stackNames[id])}
							>
								{targetSummary(j.type, j.target, (id) => stackNames[id]) || '–'}
							</td>
							<td class="whitespace-nowrap">{envName(j.environmentId)}</td>
							<td>
								<span class="inline-flex items-center gap-2">
									<StatusChip
										small
										tone={jobStatusTone(j.status)}
										label={jobStatusLabel(j.status)}
									/>
									{#if j.attempts > 1 || (j.status === 'queued' && j.attempts > 0)}
										<span class="text-xs text-ink-faint">
											{m.jobs_attempts({ attempts: j.attempts, max: j.maxAttempts })}
										</span>
									{/if}
								</span>
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								<time datetime={j.createdAt} title={formatDateTime(j.createdAt)}>
									{formatRelative(j.createdAt)}
								</time>
							</td>
							<td class="text-right whitespace-nowrap tabular-nums">
								{j.startedAt ? runDuration(j) : '–'}
							</td>
							<td class="whitespace-nowrap">
								{jobActorLabel(j)}
								{#if j.scheduleId}
									<a
										href="/schedules/{encodeURIComponent(j.scheduleId)}"
										class="ml-1 text-xs text-brand-blue hover:underline"
									>
										{m.jobs_from_schedule()}
									</a>
								{/if}
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="7" class="py-10 text-center text-ink-muted">
								{filtered ? m.jobs_no_match() : m.jobs_empty()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
			<div
				class="flex flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
			>
				<span>{m.jobs_shown({ count: items.length })}</span>
				{#if nextBefore}
					<button
						type="button"
						class="btn btn-secondary btn-sm"
						disabled={loadingMore}
						onclick={more}
					>
						{loadingMore ? m.common_loading() : m.audit_load_more()}
					</button>
				{:else}
					<span>{m.resources_auto_refresh()}</span>
				{/if}
			</div>
		{/if}
	</div>
</div>

<JobDialog
	bind:open={dialogOpen}
	{environments}
	{jobTypes}
	envId={envFilter}
	onstarted={(job) => void goto(jobHref(job.id))}
/>
