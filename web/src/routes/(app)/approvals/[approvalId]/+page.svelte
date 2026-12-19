<script lang="ts">
	import { page } from '$app/state';
	import { Ban, CalendarClock, Timer } from '@lucide/svelte';
	import AssistantPlanCard from '#lib/components/AssistantPlanCard.svelte';
	import HumanStepPanel from '#lib/components/HumanStepPanel.svelte';
	import PlanTimeChoice, { type TimeChoice } from '#lib/components/PlanTimeChoice.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import UnifiedDiffText from '#lib/components/UnifiedDiffText.svelte';
	import VaultApprovalView from '#lib/components/vault/VaultApprovalView.svelte';
	import { isVaultPlan } from '#lib/vaultai.ts';
	import { ApiFailure, api, call, errorMessage } from '#lib/api/client.ts';
	import {
		actorKindLabel,
		approvalStatusLabel,
		approvalStatusTone,
		approvalSummary,
		cannotDecideText,
		categoryLabel,
		connectionLabel,
		countdown,
		levelLabel,
		stepStatusLabel,
		stepStatusTone,
		whenText,
		type ApprovalRequest,
		type DecideOptions
	} from '#lib/approvals.svelte.ts';
	import { inlineMarkdown } from '#lib/assistantchat.ts';
	import { session } from '#lib/session.svelte.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	const approvalId = $derived(page.params.approvalId ?? '');

	let a = $state<ApprovalRequest | undefined>();
	let failure = $state('');
	let notFound = $state(false);
	let comment = $state('');
	let acting = $state(false);
	let cancelOpen = $state(false);
	let moving = $state(false);
	let moveTo = $state<TimeChoice | undefined>();
	let now = $state(Date.now());

	useBreadcrumbs(() => [
		{ label: m.approval_title(), href: '/approvals' },
		{ label: a?.title ?? approvalId.slice(0, 8) }
	]);

	async function load() {
		try {
			a = await call(api.GET('/approvals/{approvalId}', { params: { path: { approvalId } } }));
			failure = '';
		} catch (err) {
			notFound = err instanceof ApiFailure && err.status === 404;
			failure = errorMessage(err);
		}
	}

	// Poll while the request is open or its plan runs.
	$effect(() => {
		void approvalId;
		a = undefined;
		let stopped = false;
		let timer: ReturnType<typeof setTimeout> | undefined;
		const poll = async () => {
			await load();
			if (stopped) return;
			if (
				!a ||
				a.status === 'pending' ||
				a.status === 'approved' ||
				a.status === 'scheduled' ||
				a.status === 'waiting'
			) {
				timer = setTimeout(poll, document.visibilityState === 'visible' ? 3000 : 10000);
			}
		};
		void poll();
		return () => {
			stopped = true;
			clearTimeout(timer);
		};
	});

	$effect(() => {
		const t = setInterval(() => (now = Date.now()), 1000);
		return () => clearInterval(t);
	});

	async function decide(approve: boolean, opts?: DecideOptions) {
		if (!a) return;
		acting = true;
		try {
			const path = approve ? '/approvals/{approvalId}/approve' : '/approvals/{approvalId}/reject';
			a = await call(
				api.POST(path, {
					params: { path: { approvalId: a.id } },
					body: {
						comment: comment.trim() || undefined,
						steps: approve ? opts?.steps : undefined,
						schedule: approve ? opts?.schedule : undefined,
						confirmations: approve ? opts?.confirmations : undefined,
						secrets: approve ? opts?.secrets : undefined
					}
				})
			);
			comment = '';
			toasts.success(
				!approve
					? m.approval_rejected_toast()
					: a.status === 'scheduled'
						? m.asst2_scheduled_toast()
						: m.approval_approved_toast()
			);
			void approvalSummary.refresh();
		} catch (err) {
			toasts.error(m.approval_decide_failed(), errorMessage(err));
			await load();
		} finally {
			acting = false;
		}
	}

	async function reschedule() {
		if (!a || !moveTo?.valid) return;
		acting = true;
		try {
			a = await call(
				api.POST('/approvals/{approvalId}/reschedule', {
					params: { path: { approvalId: a.id } },
					body: moveTo.choice
				})
			);
			moving = false;
			toasts.success(m.asst2_moved_toast());
		} catch (err) {
			toasts.error(m.asst2_move_failed(), errorMessage(err));
		} finally {
			acting = false;
		}
	}

	async function cancel() {
		if (!a) return;
		acting = true;
		try {
			a = await call(
				api.POST('/approvals/{approvalId}/cancel', { params: { path: { approvalId: a.id } } })
			);
			cancelOpen = false;
			toasts.success(m.approval_cancelled_toast());
			void approvalSummary.refresh();
		} catch (err) {
			toasts.error(m.approval_cancel_failed(), errorMessage(err));
		} finally {
			acting = false;
		}
	}

	const json = (v: unknown) => JSON.stringify(v, null, 2);
	const whyNot = $derived(cannotDecideText(a?.cannotDecideReason));
</script>

<svelte:head><title>{a?.title ?? m.approval_title()} · CON10ER</title></svelte:head>

{#if !a}
	{#if failure}
		<Notice kind="error" title={notFound ? m.approval_not_found() : m.approval_load_failed()}>
			{failure}
			<a href="/approvals" class="ml-1 font-semibold text-brand-blue underline">
				{m.approval_back()}
			</a>
		</Notice>
	{:else}
		<Spinner label={m.common_loading()} />
	{/if}
{:else if isVaultPlan(a)}
	<VaultApprovalView
		approval={a}
		{now}
		busy={acting}
		bind:comment
		ondecide={(approve) => decide(approve)}
		oncancel={() => (cancelOpen = true)}
	/>
	<ConfirmDialog
		bind:open={cancelOpen}
		title={m.approval_cancel_title()}
		confirmLabel={m.approval_cancel()}
		danger
		busy={acting}
		onconfirm={cancel}
	>
		{m.approval_cancel_text()}
	</ConfirmDialog>
{:else}
	<div class="flex flex-col gap-5">
		<div class="flex flex-wrap items-start justify-between gap-4">
			<div class="flex min-w-0 flex-col gap-2">
				<div class="flex flex-wrap items-center gap-3">
					<h1 class="font-display text-[28px] leading-tight font-bold break-words">{a.title}</h1>
					<span role="status" aria-live="polite" data-testid="approval-status">
						<StatusChip tone={approvalStatusTone(a.status)} label={approvalStatusLabel(a.status)} />
					</span>
					<StatusChip
						tone={a.level === 'critical' ? 'error' : 'warn'}
						label={levelLabel(a.level)}
					/>
				</div>
				<p class="text-sm text-ink-muted">
					{m.approval_requested_by_line({
						user: a.requestedBy,
						kind: actorKindLabel(a.actorKind),
						via: connectionLabel(a.connection)
					})}
				</p>
			</div>
			<div class="flex flex-wrap gap-2">
				{#if a.status === 'scheduled' && a.canReschedule}
					<button
						type="button"
						class="btn btn-secondary"
						disabled={acting}
						aria-expanded={moving}
						onclick={() => (moving = !moving)}
					>
						<CalendarClock class="size-4" aria-hidden="true" />{m.asst2_move()}
					</button>
				{/if}
				{#if a.canCancel && (a.status === 'pending' || a.status === 'scheduled')}
					<button
						type="button"
						class="btn btn-secondary"
						disabled={acting}
						onclick={() => (cancelOpen = true)}
					>
						<Ban class="size-4" aria-hidden="true" />{a.status === 'scheduled'
							? m.asst2_cancel_plan()
							: m.approval_cancel()}
					</button>
				{/if}
			</div>
		</div>

		{#if failure}
			<Notice kind="warning" title={m.detail_refresh_failed()}>{failure}</Notice>
		{/if}
		{#if a.status === 'scheduled'}
			<Notice
				kind="info"
				title={m.asst2_scheduled_notice({
					when: a.scheduledAt
						? whenText(a.scheduledAt, now, a.scheduleOptions?.timezone)
						: m.asst2_at_now()
				})}
			>
				{a.windowName ? m.asst2_window_named({ name: a.windowName }) + ' · ' : ''}{a.runUntil
					? m.asst2_run_until({ time: formatDateTime(a.runUntil) })
					: ''}
			</Notice>
			{#if moving && a.scheduleOptions}
				<section class="card overflow-hidden" aria-label={m.asst2_move()}>
					<PlanTimeChoice
						options={a.scheduleOptions}
						{now}
						manageWindows={session.can('assistant:manage')}
						disabled={acting}
						bind:value={moveTo}
					/>
					<div class="flex justify-end gap-2 border-t border-line px-4 py-3">
						<button type="button" class="btn btn-ghost btn-sm" onclick={() => (moving = false)}>
							{m.common_cancel()}
						</button>
						<button
							type="button"
							class="btn btn-primary btn-sm"
							disabled={acting || !moveTo?.valid}
							onclick={reschedule}
						>
							{m.asst2_move_save()}
						</button>
					</div>
				</section>
			{/if}
		{/if}
		{#if a.error}
			<Notice kind="error" title={m.approval_error_title()}>
				<span class="break-words whitespace-pre-wrap">{a.error}</span>
			</Notice>
		{/if}

		<section class="card p-5" aria-labelledby="approval-facts">
			<h2 id="approval-facts" class="sr-only">{m.approval_facts()}</h2>
			<dl class="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-2 @main-lg:grid-cols-4">
				<div>
					<dt class="label-caps">{m.approval_progress_label()}</dt>
					<dd class="mt-1 flex items-center gap-2" data-testid="approval-progress">
						<span class="flex gap-1" aria-hidden="true">
							{#each Array.from({ length: a.requiredApprovals }, (_, i) => i) as i (i)}
								<span
									class="size-3 rounded-full {i < a.approvalCount
										? 'bg-dot-ok'
										: 'border border-dot-neutral'}"
								></span>
							{/each}
						</span>
						{m.approval_progress({ count: a.approvalCount, required: a.requiredApprovals })}
						{#if a.requiredApprovals > 1}
							<span class="text-xs text-ink-muted">({m.approval_four_eyes()})</span>
						{/if}
					</dd>
				</div>
				<div>
					<dt class="label-caps">{m.approval_col_created()}</dt>
					<dd class="mt-1"><time datetime={a.createdAt}>{formatDateTime(a.createdAt)}</time></dd>
				</div>
				<div>
					<dt class="label-caps">{m.approval_col_expires()}</dt>
					<dd class="mt-1">
						{#if a.status === 'pending'}
							<span class="inline-flex items-center gap-1.5 font-semibold tabular-nums">
								<Timer class="size-4" aria-hidden="true" />
								<span title={formatDateTime(a.expiresAt)}>{countdown(a.expiresAt, now)}</span>
							</span>
						{:else}
							<time datetime={a.expiresAt}>{formatDateTime(a.expiresAt)}</time>
						{/if}
					</dd>
				</div>
				<div>
					<dt class="label-caps">{m.approval_executed_at()}</dt>
					<dd class="mt-1">
						{#if a.executedAt}
							<time datetime={a.executedAt}>{formatDateTime(a.executedAt)}</time>
						{:else}–{/if}
					</dd>
				</div>
			</dl>
			{#if a.reason}
				<div class="mt-4 text-sm">
					<p class="label-caps">{m.approval_reason()}</p>
					<p class="mt-1 break-words whitespace-pre-wrap">{a.reason}</p>
					<p class="mt-1 text-xs text-ink-faint">{m.approval_reason_hint()}</p>
				</div>
			{/if}
			{#if a.conversationId && a.connection === 'chat'}
				<p class="mt-3 text-sm">
					<a
						href="/assistant?c={encodeURIComponent(a.conversationId)}"
						class="text-brand-blue hover:underline"
					>
						{m.approval_to_conversation()}
					</a>
				</p>
			{/if}
		</section>

		<section class="flex flex-col gap-3" aria-labelledby="approval-steps">
			<h2 id="approval-steps" class="font-display text-lg font-semibold">
				{m.approval_steps({ count: a.steps.length })}
			</h2>
			{#each a.steps as s, i (i)}
				<article
					class="card flex flex-col gap-3 p-5"
					aria-label={m.approval_step_label({ n: i + 1 })}
				>
					<div class="flex flex-wrap items-center gap-2">
						<span class="font-semibold">
							{i + 1}. {#each inlineMarkdown(s.summary) as p, k (k)}{#if p.kind === 'code'}<code
										class="font-mono text-[14px]"
									>
										{p.text}
									</code>{:else}{p.text}{/if}{/each}
						</span>
						<StatusChip small tone={stepStatusTone(s.status)} label={stepStatusLabel(s.status)} />
						{#if s.human}
							<span
								class="rounded-full bg-[#e8f0fb] px-2 py-0.5 text-[11px] font-bold tracking-[0.04em] text-brand-blue"
								title={m.tool_du_hint()}
							>
								{m.tool_du()}
							</span>
						{:else}
							<StatusChip
								small
								tone={s.category === 'critical' ? 'error' : 'warn'}
								label={categoryLabel(s.category)}
							/>
						{/if}
					</div>
					{#if s.human}
						<div class="flex flex-col gap-1.5 text-sm">
							<HumanStepPanel
								approvalId={a.id}
								step={s}
								number={i + 1}
								onupdated={(n) => (a = n)}
							/>
						</div>
					{/if}
					<dl class="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-3">
						<div>
							<dt class="label-caps">{m.approval_step_tool()}</dt>
							<dd class="mt-0.5 font-mono text-[13px]">{s.tool}</dd>
						</div>
						<div>
							<dt class="label-caps">{m.approval_step_env()}</dt>
							<dd class="mt-0.5">{s.environmentName ?? s.environmentId ?? '–'}</dd>
						</div>
						<div>
							<dt class="label-caps">{m.approval_step_perms()}</dt>
							<dd class="mt-0.5 font-mono text-xs">{s.permissions.join(', ') || '–'}</dd>
						</div>
					</dl>
					{#if s.diff}
						<UnifiedDiffText diff={s.diff} label={m.approval_step_diff({ n: i + 1 })} />
					{/if}
					<details class="text-sm">
						<summary class="cursor-pointer font-medium text-brand-blue">
							{m.approval_step_args()}
						</summary>
						<pre
							class="mt-2 overflow-auto rounded-lg border border-line bg-line-soft px-3 py-2 font-mono text-[12.5px]">{json(
								s.arguments
							)}</pre>
					</details>
					{#if s.error}
						<Notice kind="error">{s.error}</Notice>
					{/if}
					{#if s.result !== undefined && s.result !== null}
						<details class="text-sm">
							<summary class="cursor-pointer font-medium text-brand-blue">
								{m.approval_step_result()}
							</summary>
							<pre
								class="mt-2 max-h-80 overflow-auto rounded-lg border border-line bg-line-soft px-3 py-2 font-mono text-[12.5px]">{json(
									s.result
								)}</pre>
						</details>
					{/if}
				</article>
			{/each}
		</section>

		<section class="card flex flex-col gap-3 p-5" aria-labelledby="approval-decisions">
			<h2 id="approval-decisions" class="font-display text-lg font-semibold">
				{m.approval_decisions()}
			</h2>
			{#if a.decisions.length === 0}
				<p class="text-sm text-ink-muted">{m.approval_no_decisions()}</p>
			{:else}
				<ul class="flex flex-col gap-2 text-sm">
					{#each a.decisions as d (d.username)}
						<li class="flex flex-wrap items-baseline gap-2">
							<StatusChip
								small
								tone={d.decision === 'approve' ? 'ok' : 'error'}
								label={d.decision === 'approve' ? m.approval_approve() : m.approval_reject()}
							/>
							<span class="font-semibold">{d.username}</span>
							<time class="text-xs text-ink-muted" datetime={d.at}>{formatDateTime(d.at)}</time>
							{#if d.comment}<span class="w-full break-words text-ink-muted">
									„{d.comment}“
								</span>{/if}
						</li>
					{/each}
				</ul>
			{/if}

			{#if a.status === 'pending'}
				{#if a.canDecide}
					<div class="flex flex-col gap-3 border-t border-line pt-4">
						<label class="flex flex-col gap-1.5 text-sm">
							<span class="font-medium">{m.approval_comment()}</span>
							<textarea class="input min-h-20" maxlength="2000" bind:value={comment}></textarea>
						</label>
						<AssistantPlanCard
							approval={a}
							{now}
							busy={acting}
							manageWindows={session.can('assistant:manage')}
							ondecide={(approve, opts) => decide(approve, opts)}
						/>
						<p class="text-xs text-ink-muted">{m.approval_decide_hint()}</p>
					</div>
				{:else if whyNot}
					<Notice kind="info">{whyNot}</Notice>
				{/if}
			{/if}
		</section>
	</div>

	<ConfirmDialog
		bind:open={cancelOpen}
		title={a.status === 'scheduled' ? m.asst2_cancel_plan() : m.approval_cancel_title()}
		confirmLabel={a.status === 'scheduled' ? m.asst2_cancel_plan() : m.approval_cancel()}
		danger
		busy={acting}
		onconfirm={cancel}
	>
		{m.approval_cancel_text()}
	</ConfirmDialog>
{/if}
