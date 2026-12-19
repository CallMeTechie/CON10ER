<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { ArrowDownToLine, Ban, RotateCw } from '@lucide/svelte';
	import { tick } from 'svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { ApiFailure, api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { stripAnsi } from '#lib/ansi.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		imageUpdateLabel,
		imageUpdateTone,
		jobActive,
		jobActorLabel,
		jobHref,
		jobStatusLabel,
		jobStatusTone,
		jobTypeLabel,
		runDuration,
		scanHref,
		targetSummary,
		type ImageUpdate,
		type JobDetail
	} from '#lib/jobs.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	const jobId = $derived(page.params.jobId ?? '');

	let detail = $state<JobDetail | undefined>();
	let environment = $state<Environment | undefined>();
	let stackName = $state<string | undefined>();
	let failure = $state('');
	let notFound = $state(false);
	let cancelOpen = $state(false);
	let acting = $state(false);

	const job = $derived(detail?.job);

	useBreadcrumbs(() => [
		{ label: m.jobs_title(), href: '/schedules?tab=jobs' },
		{ label: job ? jobTypeLabel(job.type) : jobId.slice(0, 8) }
	]);

	async function load() {
		try {
			const d = await call(api.GET('/jobs/{jobId}', { params: { path: { jobId } } }));
			detail = d;
			failure = '';
			if (!environment || environment.id !== d.job.environmentId) {
				environment = (await call(api.GET('/environments')).catch(() => [])).find(
					(e) => e.id === d.job.environmentId
				);
			}
			const sid = d.job.target.stackId;
			if (typeof sid === 'string' && sid && stackName === undefined) {
				const stacks = await call(
					api.GET('/environments/{envId}/stacks', {
						params: { path: { envId: d.job.environmentId } }
					})
				).catch(() => []);
				stackName = stacks.find((s) => s.id === sid)?.name ?? '';
			}
		} catch (err) {
			notFound = err instanceof ApiFailure && err.status === 404;
			failure = errorMessage(err);
		}
	}

	// Poll while the job is queued or running; finished jobs no longer change.
	$effect(() => {
		void jobId;
		detail = undefined;
		stackName = undefined;
		let stopped = false;
		let timer: ReturnType<typeof setTimeout> | undefined;
		const poll = async () => {
			await load();
			if (stopped) return;
			if (!detail || jobActive(detail.job.status) || failure) {
				timer = setTimeout(poll, document.visibilityState === 'visible' ? 1500 : 5000);
			}
		};
		void poll();
		return () => {
			stopped = true;
			clearTimeout(timer);
		};
	});

	const canManage = $derived(!!job && session.canEnv('job:manage', job.environmentId));

	async function cancel() {
		if (!job) return;
		acting = true;
		try {
			const j = await call(
				api.POST('/jobs/{jobId}/cancel', { params: { path: { jobId: job.id } } })
			);
			cancelOpen = false;
			if (detail) detail = { ...detail, job: j };
			toasts.success(m.jobs_cancel_requested());
		} catch (err) {
			toasts.error(m.jobs_cancel_failed(), errorMessage(err));
		} finally {
			acting = false;
		}
	}

	async function rerun() {
		if (!job) return;
		acting = true;
		try {
			const j = await call(
				api.POST('/jobs', {
					body: { type: job.type, environmentId: job.environmentId, target: job.target }
				})
			);
			toasts.success(m.jobs_started({ type: jobTypeLabel(j.type) }));
			await goto(jobHref(j.id));
		} catch (err) {
			toasts.error(m.jobs_start_failed(), errorMessage(err));
		} finally {
			acting = false;
		}
	}

	// Newest attempt first.
	const runs = $derived([...(detail?.runs ?? [])].sort((a, b) => b.attempt - a.attempt));

	// Result helpers: the shape depends on the job type.
	const result = $derived(
		job?.result && typeof job.result === 'object' ? (job.result as Record<string, unknown>) : {}
	);
	const num = (v: unknown) => (typeof v === 'number' ? v : 0);
	const text = (v: unknown) => (typeof v === 'string' ? v : '');
	interface ScanItem {
		image: string;
		scanId?: string;
		total: number;
		error?: string;
	}
	const scanItems = $derived(
		Array.isArray(result.scans) ? (result.scans as ScanItem[]) : ([] as ScanItem[])
	);
	interface CheckItem {
		image: string;
		status: ImageUpdate['status'];
		error?: string;
	}
	const checkItems = $derived(
		Array.isArray(result.images) ? (result.images as CheckItem[]) : ([] as CheckItem[])
	);

	// Follow the log of the running attempt.
	let pane: HTMLPreElement | undefined = $state();
	let follow = $state(true);
	const liveLog = $derived(runs[0]?.log ?? '');
	$effect(() => {
		void liveLog;
		if (!follow || !pane) return;
		void tick().then(() => pane && (pane.scrollTop = pane.scrollHeight));
	});
	function onScroll() {
		if (pane) follow = pane.scrollHeight - pane.scrollTop - pane.clientHeight < 24;
	}
</script>

<svelte:head><title>{job ? jobTypeLabel(job.type) : m.jobs_title()} · CON10ER</title></svelte:head>

{#if !detail || !job}
	{#if failure}
		<Notice kind="error" title={notFound ? m.jobs_not_found() : m.jobs_load_failed()}>
			{failure}
			<a href="/schedules?tab=jobs" class="ml-1 font-semibold text-brand-blue underline">
				{m.jobs_back()}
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
					<h1 class="font-display text-[28px] leading-tight font-bold">{jobTypeLabel(job.type)}</h1>
					<span role="status" aria-live="polite">
						<StatusChip tone={jobStatusTone(job.status)} label={jobStatusLabel(job.status)} />
					</span>
					{#if job.cancelRequested && jobActive(job.status)}
						<StatusChip tone="warn" label={m.jobs_cancel_pending()} />
					{/if}
				</div>
				<p class="font-mono text-[13px] break-all text-ink-muted">
					{targetSummary(job.type, job.target, () => stackName || undefined) || '–'}
				</p>
			</div>
			{#if canManage}
				<div class="flex flex-wrap gap-2">
					{#if jobActive(job.status)}
						<button
							type="button"
							class="btn btn-secondary"
							disabled={acting || job.cancelRequested}
							onclick={() => (cancelOpen = true)}
						>
							<Ban class="size-4" aria-hidden="true" />{m.jobs_cancel()}
						</button>
					{:else}
						<button type="button" class="btn btn-secondary" disabled={acting} onclick={rerun}>
							<RotateCw class="size-4" aria-hidden="true" />{m.jobs_rerun()}
						</button>
					{/if}
				</div>
			{/if}
		</div>

		{#if failure}
			<Notice kind="warning" title={m.detail_refresh_failed()}>{failure}</Notice>
		{/if}

		{#if job.error}
			<Notice kind="error" title={m.jobs_error_title()}>
				<span class="break-words whitespace-pre-wrap">{job.error}</span>
			</Notice>
		{/if}

		<section class="card p-5" aria-labelledby="job-facts">
			<h2 id="job-facts" class="sr-only">{m.jobs_facts()}</h2>
			<dl class="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-2 @main-lg:grid-cols-4">
				<div>
					<dt class="label-caps">{m.jobs_col_host()}</dt>
					<dd class="mt-1 font-medium">{environment?.name ?? job.environmentId}</dd>
				</div>
				<div>
					<dt class="label-caps">{m.jobs_col_actor()}</dt>
					<dd class="mt-1">
						{jobActorLabel(job)}
						{#if job.scheduleId}
							<a
								href="/schedules/{encodeURIComponent(job.scheduleId)}"
								class="ml-1 text-brand-blue hover:underline"
							>
								{m.jobs_from_schedule()}
							</a>
						{/if}
					</dd>
				</div>
				<div>
					<dt class="label-caps">{m.jobs_col_created()}</dt>
					<dd class="mt-1">
						<time datetime={job.createdAt}>{formatDateTime(job.createdAt)}</time>
					</dd>
				</div>
				<div>
					<dt class="label-caps">{m.jobs_finished()}</dt>
					<dd class="mt-1">
						{#if job.finishedAt}
							<time datetime={job.finishedAt}>{formatDateTime(job.finishedAt)}</time>
						{:else}–{/if}
					</dd>
				</div>
				<div>
					<dt class="label-caps">{m.jobs_col_duration()}</dt>
					<dd class="mt-1 tabular-nums">{job.startedAt ? runDuration(job) : '–'}</dd>
				</div>
				<div>
					<dt class="label-caps">{m.jobs_attempts_label()}</dt>
					<dd class="mt-1">{m.jobs_attempts({ attempts: job.attempts, max: job.maxAttempts })}</dd>
				</div>
				{#if job.status === 'queued' && job.attempts > 0}
					<div>
						<dt class="label-caps">{m.jobs_next_attempt()}</dt>
						<dd class="mt-1">
							<time datetime={job.runAfter} title={formatDateTime(job.runAfter)}>
								{formatRelative(job.runAfter)}
							</time>
						</dd>
					</div>
				{/if}
				<div>
					<dt class="label-caps">{m.jobs_id()}</dt>
					<dd class="mt-1 font-mono text-xs break-all text-ink-muted">{job.id}</dd>
				</div>
			</dl>
			<details class="mt-4 text-sm">
				<summary class="cursor-pointer font-medium text-brand-blue">{m.jobs_target_raw()}</summary>
				<pre
					class="mt-2 overflow-auto rounded-lg border border-line bg-line-soft px-3 py-2 font-mono text-[12.5px]">{JSON.stringify(
						job.target,
						null,
						2
					)}</pre>
			</details>
		</section>

		{#if job.status === 'succeeded' && job.result !== undefined}
			<section class="card p-5" aria-labelledby="job-result">
				<h2 id="job-result" class="mb-3 font-display text-lg font-semibold">{m.jobs_result()}</h2>
				{#if job.type === 'container_exec'}
					<p class="text-sm">{m.jobs_exit_code({ code: num(result.exitCode) })}</p>
					{#if text(result.output)}
						<pre
							class="mt-2 max-h-80 overflow-auto rounded-lg bg-term px-3 py-2 font-mono text-[12.5px] break-all whitespace-pre-wrap text-term-ink">{stripAnsi(
								text(result.output)
							)}</pre>
					{/if}
				{:else if job.type === 'scan'}
					<ul class="flex flex-col gap-1.5 text-sm">
						{#each scanItems as s (s.image)}
							<li class="flex flex-wrap items-center gap-2">
								<span class="font-mono text-[13px]">{s.image}</span>
								{#if s.scanId}
									<a href={scanHref(s.scanId)} class="text-brand-blue hover:underline">
										{m.scans_findings_count({ count: s.total })}
									</a>
								{/if}
								{#if s.error}<span class="text-danger-ink">{s.error}</span>{/if}
							</li>
						{/each}
					</ul>
				{:else if job.type === 'image_update_check'}
					<p class="text-sm">
						{m.imgupd_result_summary({
							checked: num(result.checked),
							updates: num(result.updates),
							errors: num(result.errors)
						})}
					</p>
					{#if checkItems.length}
						<ul class="mt-3 flex flex-col gap-1.5 text-sm">
							{#each checkItems as c (c.image)}
								<li class="flex flex-wrap items-center gap-2">
									<StatusChip
										small
										tone={imageUpdateTone(c.status)}
										label={imageUpdateLabel(c.status)}
									/>
									<span class="font-mono text-[13px]">{c.image}</span>
									{#if c.error}<span class="text-xs text-danger-ink">{c.error}</span>{/if}
								</li>
							{/each}
						</ul>
					{/if}
				{:else if job.type === 'system_prune'}
					<ul class="flex flex-col gap-0.5 text-sm">
						<li>{m.prune_result_images({ count: num(result.imagesDeleted) })}</li>
						<li>{m.prune_result_networks({ count: num(result.networksDeleted) })}</li>
						<li>{m.prune_result_volumes({ count: num(result.volumesDeleted) })}</li>
						<li class="font-semibold">
							{m.prune_result_space({ size: formatBytes(num(result.spaceReclaimedBytes)) })}
						</li>
					</ul>
				{:else}
					<pre
						class="overflow-auto rounded-lg border border-line bg-line-soft px-3 py-2 font-mono text-[12.5px]">{JSON.stringify(
							job.result,
							null,
							2
						)}</pre>
				{/if}
				{#if typeof result.operation === 'string' && typeof job.target.stackId === 'string'}
					<p class="mt-3 text-sm">
						<a
							href="/stacks/{encodeURIComponent(job.target.stackId)}?tab=history"
							class="text-brand-blue hover:underline"
						>
							{m.jobs_to_stack_history()}
						</a>
					</p>
				{/if}
			</section>
		{/if}

		<section class="flex flex-col gap-3" aria-labelledby="job-runs">
			<h2 id="job-runs" class="font-display text-lg font-semibold">{m.jobs_runs()}</h2>
			{#if runs.length === 0}
				<div class="card p-5 text-sm text-ink-muted">
					{job.status === 'queued' ? m.jobs_runs_waiting() : m.jobs_runs_none()}
				</div>
			{/if}
			{#each runs as r, i (r.attempt)}
				<section
					class="on-dark flex flex-col overflow-hidden rounded-(--radius-card) bg-term"
					aria-label={m.jobs_run_label({ attempt: r.attempt })}
				>
					<div
						class="flex flex-wrap items-center gap-3 border-b border-term-line bg-term-bar px-4 py-2.5 text-[13px] text-term-ink"
					>
						<span class="font-semibold text-brand-light">
							{m.jobs_run_label({ attempt: r.attempt })}
						</span>
						<StatusChip small tone={jobStatusTone(r.status)} label={jobStatusLabel(r.status)} />
						<span class="text-term-muted">
							{formatDateTime(r.startedAt)} · {runDuration(r)}
						</span>
						<span class="flex-1"></span>
						{#if i === 0 && r.status === 'running' && !follow}
							<button
								type="button"
								class="inline-flex h-7 items-center gap-1.5 rounded-md border border-nav-line px-2 text-xs font-semibold hover:bg-nav-raised"
								onclick={() => {
									follow = true;
									if (pane) pane.scrollTop = pane.scrollHeight;
								}}
							>
								<ArrowDownToLine class="size-3.5" aria-hidden="true" />{m.logs_follow()}
							</button>
						{/if}
					</div>
					{#if i === 0}
						<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
						<pre
							bind:this={pane}
							class="max-h-96 min-h-16 overflow-auto px-4 py-3 font-mono text-[12.5px] leading-[1.6] break-all whitespace-pre-wrap text-term-ink"
							role="log"
							aria-label={m.jobs_log()}
							tabindex="0"
							onscroll={onScroll}>{stripAnsi(r.log) ||
								(r.status === 'running' ? m.op_waiting_output() : m.op_no_output())}</pre>
					{:else}
						<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
						<pre
							class="max-h-64 min-h-12 overflow-auto px-4 py-3 font-mono text-[12.5px] leading-[1.6] break-all whitespace-pre-wrap text-term-ink"
							role="log"
							aria-label={m.jobs_log()}
							tabindex="0">{stripAnsi(r.log) || m.op_no_output()}</pre>
					{/if}
					{#if r.error}
						<p class="border-t border-term-line px-4 py-2 text-xs text-[#fca5a5]">{r.error}</p>
					{/if}
				</section>
			{/each}
		</section>
	</div>

	<ConfirmDialog
		bind:open={cancelOpen}
		title={m.jobs_cancel_title()}
		description={m.jobs_cancel_description()}
		confirmLabel={m.jobs_cancel()}
		danger
		busy={acting}
		onconfirm={cancel}
	/>
{/if}
