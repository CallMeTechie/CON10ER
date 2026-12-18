<script lang="ts">
	import { Archive, ExternalLink, HeartPulse } from '@lucide/svelte';
	import HumanStepPanel from './HumanStepPanel.svelte';
	import PlanTimeChoice, { type TimeChoice } from './PlanTimeChoice.svelte';
	import StatusChip from './StatusChip.svelte';
	import UnifiedDiffText from './UnifiedDiffText.svelte';
	import {
		approvalHref,
		approvalStatusLabel,
		approvalStatusTone,
		cannotDecideText,
		countdown,
		stepStatusLabel,
		stepStatusTone,
		atText,
		stepsText,
		waitingStep,
		whenText,
		type ApprovalRequest,
		type DecideOptions,
		type PlanStep
	} from '#lib/approvals.svelte.ts';
	import { inlineMarkdown } from '#lib/assistantchat.ts';
	import { m } from '#lib/i18n.ts';

	let {
		approval: a,
		now,
		busy = false,
		manageWindows = false,
		ondecide,
		oncancel,
		onupdated
	}: {
		approval: ApprovalRequest;
		/** Current time in ms, ticking, for countdowns. */
		now: number;
		busy?: boolean;
		/** Show the link to the maintenance windows. */
		manageWindows?: boolean;
		ondecide?: (approve: boolean, opts?: DecideOptions) => void;
		oncancel?: () => void;
		/** A step for a person was completed (the request as it is now). */
		onupdated?: (a: ApprovalRequest) => void;
	} = $props();

	const titleId = $props.id();
	let openDiff = $state<number | undefined>();
	let time = $state<TimeChoice | undefined>();

	type Risk = NonNullable<PlanStep['risk']>;
	const riskOf = (s: PlanStep): Risk =>
		s.risk ??
		(s.human
			? 'human'
			: s.category === 'critical'
				? 'high'
				: s.category === 'read'
					? 'low'
					: 'medium');
	const riskLabel = (r: Risk) =>
		({
			low: m.asst_risk_low,
			medium: m.asst_risk_medium,
			high: m.asst_risk_high,
			critical: m.tool_risk_critical,
			human: m.tool_du
		})[r]();
	const riskText: Record<Risk, string> = {
		low: 'text-success-ink',
		medium: 'text-[#92400e]',
		high: 'text-danger-ink',
		critical: 'text-danger-ink',
		human: 'text-brand-blue'
	};
	const riskDot: Record<Risk, string> = {
		low: 'bg-chip-ok text-success-ink',
		medium: 'bg-chip-warn text-[#92400e]',
		high: 'bg-chip-error text-danger-ink',
		critical: 'bg-chip-error text-danger-ink',
		human: 'bg-[#e8f0fb] text-brand-blue'
	};
	const due = $derived(a.status === 'waiting' ? waitingStep(a) : undefined);

	const n = $derived(a.steps.length);
	const pending = $derived(a.status === 'pending');
	const deciding = $derived(pending && a.canDecide && !!ondecide);
	const locked = $derived(a.selectedSteps ?? undefined);
	const numberOf = (s: PlanStep, i: number) => s.number ?? i + 1;

	/** Selected steps form a prefix of the plan: count is its length. */
	let count = $state(0);
	let countFor = '';
	$effect.pre(() => {
		const key = `${a.id}:${n}:${locked?.join(',') ?? ''}`;
		if (key !== countFor) {
			countFor = key;
			count = locked ? locked.length : n;
		}
	});

	const bound = (s: PlanStep) => (s.boundTo ?? 0) - 1;
	/** Extend a prefix so that health checks stay with their deploy. */
	function settle(c: number): number {
		let k = c;
		while (k < n) {
			const s = a.steps[k];
			if (s?.auto === 'verify' && bound(s) >= 0 && bound(s) < k) k++;
			else break;
		}
		return k;
	}
	function toggle(i: number) {
		count = i < count ? settle(i) : settle(i + 1);
	}
	/** Automatic steps cannot be deselected while their step is selected. */
	function fixed(i: number): boolean {
		const s = a.steps[i];
		if (!s?.auto) return false;
		const b = bound(s);
		return b >= 0 && b < count && (s.auto === 'backup' || i < count);
	}

	const selectedNums = $derived(a.steps.slice(0, count).map(numberOf));
	const restNums = $derived(a.steps.slice(count).map(numberOf));
	const allSelected = $derived(count === n);
	/** The prefix behind "Nur Schritt 1" in a fully selected plan. */
	const firstOnly = $derived(settle(1));

	const whyNot = $derived(cannotDecideText(a.cannotDecideReason));
	const tz = $derived(a.scheduleOptions?.timezone);

	/** "Nur Schritt 1 freigeben" or "Nur Schritte 1 + 2 freigeben". */
	function onlyStepsText(nums: number[]): string {
		const steps = nums.join(' + ');
		return nums.length === 1 ? m.asst2_only_steps({ steps }) : m.fx050_only_steps_many({ steps });
	}

	const whenPhrase = $derived.by(() => {
		if (!time || time.mode === 'immediate') return m.asst2_at_now();
		if (time.start) return atText(time.start, now, tz);
		return m.asst2_at_custom();
	});

	const footerText = $derived.by(() => {
		if (!deciding) {
			return a.cannotDecideReason === 'own_request'
				? m.asst_plan_waiting_own()
				: (whyNot ?? m.asst_plan_waiting());
		}
		if (count === 0) return m.asst2_none_selected();
		const run =
			allSelected && n > 1
				? m.asst2_all_run({ when: whenPhrase })
				: selectedNums.length === 1
					? m.fx050_step_runs({ n: selectedNums[0] ?? 0, when: whenPhrase })
					: m.asst2_steps_run({ steps: stepsText(selectedNums), when: whenPhrase });
		const rest = restNums.length
			? ' ' +
				(restNums.length === 1
					? m.asst2_rest_one({ n: restNums[0] ?? 0 })
					: m.asst2_rest_many({ steps: stepsText(restNums) }))
			: '';
		const second =
			a.requiredApprovals > 1 || time?.needsSecond
				? ' ' + m.asst_plan_needs_two({ count: a.approvalCount, required: 2 })
				: '';
		const du = a.steps.slice(0, count).flatMap((s, i) => (s.human ? [numberOf(s, i)] : []));
		const duText = du.length
			? ' ' +
				(du.length === 1
					? m.tool_plan_du_one({ n: du[0] ?? 0 })
					: m.tool_plan_du_many({ list: du.slice(0, -1).join(', '), last: du.at(-1) ?? 0 }))
			: '';
		return run + rest + duText + second;
	});

	function decide(approve: boolean, upto?: number) {
		if (!ondecide) return;
		if (!approve) {
			ondecide(false);
			return;
		}
		const c = upto ?? count;
		const opts: DecideOptions = {};
		if (!locked) {
			if (c < n) opts.steps = Array.from({ length: c }, (_, i) => i + 1);
			if (time) opts.schedule = time.choice;
		}
		ondecide(true, opts);
	}

	const scheduledText = $derived(
		a.scheduledAt ? whenText(a.scheduledAt, now, tz) : m.asst2_at_now()
	);
	const approvers = $derived(
		a.decisions.filter((d) => d.decision === 'approve').map((d) => d.username)
	);
	const secondaryBtn =
		'btn btn-sm h-9 border border-line-strong bg-white px-3.5 text-brand-blue hover:bg-page';
</script>

{#snippet rich(text: string)}{#each inlineMarkdown(text) as p, k (k)}{#if p.kind === 'bold'}<b
				class="font-semibold"
			>
				{p.text}
			</b>{:else if p.kind === 'code'}<code class="font-mono text-[13px]">
				{p.text}
			</code>{:else}{p.text}{/if}{/each}{/snippet}

<article
	class="overflow-hidden rounded-xl border border-line-strong"
	aria-labelledby={titleId}
	data-testid="chat-plan-card"
>
	<div
		class="flex flex-wrap items-center justify-between gap-3 border-b border-line bg-[#f4f7fc] px-4 py-3"
	>
		<h3 id={titleId} class="min-w-0 flex-1 truncate text-sm font-semibold" title={a.title}>
			{m.asst2_plan_title({ title: a.title })}
		</h3>
		<span class="text-xs whitespace-nowrap text-ink-muted tabular-nums">
			{[
				n === 1 ? m.asst2_steps_count_one() : m.asst2_steps_count({ count: n }),
				m.asst2_actions_count({ count: a.actions ?? n }),
				pending ? m.asst_plan_expires({ time: countdown(a.expiresAt, now) }) : ''
			]
				.filter(Boolean)
				.join(' · ')}
		</span>
		{#if !pending}
			<StatusChip small tone={approvalStatusTone(a.status)} label={approvalStatusLabel(a.status)} />
		{/if}
	</div>
	<ol>
		{#each a.steps as s, i (i)}
			{@const risk = riskOf(s)}
			{@const on = !deciding || i < count}
			{@const num = numberOf(s, i)}
			{@const b = a.steps[bound(s)]}
			<li
				class="flex items-start gap-3 border-b border-line-soft px-4 py-3 text-[13px] last:border-b-0 {s.auto ===
					'backup' && on
					? 'bg-[#fbfdff]'
					: ''} {on ? '' : 'text-ink-muted'}"
			>
				{#if deciding && n > 1}
					<input
						type="checkbox"
						class="mt-[3px] size-4 flex-none accent-brand-blue"
						checked={i < count}
						disabled={busy || !!locked}
						aria-disabled={fixed(i) || undefined}
						title={fixed(i) ? m.asst2_fixed_hint() : undefined}
						aria-label={m.asst2_step_select({ n: num })}
						onclick={(e) => {
							if (fixed(i)) e.preventDefault();
						}}
						onchange={() => toggle(i)}
					/>
				{/if}
				<span
					class="grid size-[22px] flex-none place-items-center rounded-full text-xs font-bold {on
						? riskDot[risk]
						: 'bg-[#f1f3f7] text-ink-muted'}"
					aria-hidden="true"
				>
					{num}
				</span>
				<span class="flex min-w-0 flex-1 flex-col gap-1 break-words">
					<span>
						<span class="sr-only">{m.approval_step_label({ n: num })}:</span>
						{@render rich(s.summary)}
						{#if s.diff}
							<button
								type="button"
								class="ml-1 font-semibold text-brand-blue hover:underline"
								aria-expanded={openDiff === i}
								onclick={() => (openDiff = openDiff === i ? undefined : i)}
							>
								{openDiff === i ? m.asst_plan_hide_diff() : m.asst_plan_show_diff()}
							</button>
						{/if}
					</span>
					{#if s.human}
						<HumanStepPanel approvalId={a.id} step={s} number={i + 1} {onupdated} />
					{/if}
					{#if s.auto && s.auto !== 'human'}
						<span
							class="inline-flex items-center gap-1.5 self-start rounded-full bg-[#e8f7fd] px-2 py-0.5 text-[11px] font-semibold text-[#075985]"
						>
							{#if s.auto === 'backup'}
								<Archive class="size-3" aria-hidden="true" />
								{m.asst2_auto_backup({ n: b ? numberOf(b, bound(s)) : num + 1 })}
							{:else}
								<HeartPulse class="size-3" aria-hidden="true" />
								{m.asst2_auto_verify({ n: b ? numberOf(b, bound(s)) : num - 1 })}
							{/if}
						</span>
					{/if}
					{#if deciding && !on}
						<span class="text-xs">{m.asst2_not_selected()}</span>
					{/if}
					{#if s.diff && openDiff === i}
						<UnifiedDiffText diff={s.diff} label={m.approval_step_diff({ n: num })} />
					{/if}
					{#if s.error}
						<span class="text-xs text-danger-ink">{s.error}</span>
					{/if}
				</span>
				{#if (s.status !== 'pending' || !pending) && !(s.human && s.status === 'waiting')}
					<StatusChip small tone={stepStatusTone(s.status)} label={stepStatusLabel(s.status)} />
				{/if}
				<span
					class="text-[11px] font-bold tracking-[0.04em] whitespace-nowrap uppercase {riskText[
						risk
					]}"
				>
					<span class="sr-only">{m.asst_plan_risk()}:</span>{riskLabel(risk)}
				</span>
			</li>
		{/each}
	</ol>

	{#if deciding && a.scheduleOptions}
		<PlanTimeChoice
			options={a.scheduleOptions}
			{now}
			{manageWindows}
			disabled={busy}
			locked={locked
				? { mode: a.scheduleMode ?? 'immediate', windowId: a.windowId, at: a.scheduledAt }
				: undefined}
			bind:value={time}
		/>
	{/if}

	{#if pending}
		<div
			class="flex flex-wrap items-center gap-2 border-t border-[#f6ddb0] bg-[#fffaf0] px-4 py-3.5"
		>
			<span class="flex-[1_1_100%] text-[13px] text-[#92400e]" data-testid="plan-footer">
				{footerText}
			</span>
			<span class="flex-1"></span>
			{#if !deciding}
				<a
					href={approvalHref(a.id)}
					class="btn btn-ghost btn-sm h-9"
					title={m.asst_plan_details()}
					aria-label={m.asst_plan_details()}
				>
					<ExternalLink class="size-4" aria-hidden="true" />
				</a>
			{/if}
			{#if a.canCancel && !a.canDecide && oncancel}
				<button type="button" class={secondaryBtn} disabled={busy} onclick={oncancel}>
					{m.asst_plan_withdraw()}
				</button>
			{/if}
			{#if deciding}
				<button
					type="button"
					class="btn btn-sm h-9 bg-transparent px-3.5 text-danger-ink hover:bg-chip-error"
					disabled={busy}
					onclick={() => decide(false)}
				>
					{m.asst_plan_reject()}
				</button>
				{#if locked}
					<button
						type="button"
						class="btn btn-primary btn-sm h-9 px-4"
						disabled={busy}
						onclick={() => decide(true)}
					>
						{m.asst2_approve_second()}
					</button>
				{:else if allSelected}
					{#if n > 1 && firstOnly < n}
						<button
							type="button"
							class={secondaryBtn}
							disabled={busy || !time?.valid}
							onclick={() => decide(true, firstOnly)}
						>
							{onlyStepsText(a.steps.slice(0, firstOnly).map(numberOf))}
						</button>
					{/if}
					<button
						type="button"
						class="btn btn-primary btn-sm h-9 px-4"
						disabled={busy || !time?.valid}
						onclick={() => decide(true)}
					>
						{n > 1 ? m.asst2_approve_all() : m.asst_plan_approve()}
					</button>
				{:else}
					<button
						type="button"
						class={secondaryBtn}
						disabled={busy || !time?.valid}
						onclick={() => decide(true, n)}
					>
						{m.asst2_approve_all()}
					</button>
					<button
						type="button"
						class="btn btn-primary btn-sm h-9 px-4"
						disabled={busy || count === 0 || !time?.valid}
						onclick={() => decide(true)}
					>
						{onlyStepsText(selectedNums)}
					</button>
				{/if}
			{/if}
		</div>
	{:else if due}
		<div
			class="flex flex-wrap items-center justify-between gap-2 border-t border-[#f6ddb0] bg-[#fffaf0] px-4 py-3 text-[13px] text-[#92400e]"
			data-testid="plan-footer"
		>
			<span>
				{m.tool_plan_waiting({ n: due.n, text: due.step.human?.instruction ?? due.step.summary })}
			</span>
			<a href={approvalHref(a.id)} class="text-xs font-semibold text-brand-blue hover:underline">
				{m.asst_plan_details()}
			</a>
		</div>
	{:else if a.status === 'scheduled'}
		<div
			class="flex flex-wrap items-center justify-between gap-2 border-t border-line bg-[#f4f7fc] px-4 py-2.5 text-xs text-ink-muted"
		>
			<span>
				{[
					m.asst2_scheduled_for({ when: scheduledText }),
					a.windowName ? m.asst2_window_named({ name: a.windowName }) : '',
					approvers.length ? m.asst2_approved_by({ users: approvers.join(', ') }) : ''
				]
					.filter(Boolean)
					.join(' · ')}
			</span>
			<a href={approvalHref(a.id)} class="font-semibold text-brand-blue hover:underline">
				{m.asst2_move_or_cancel()}
			</a>
		</div>
	{:else}
		<div
			class="flex flex-wrap items-center justify-between gap-2 border-t border-line bg-page px-4 py-2.5 text-xs text-ink-muted"
		>
			<span>
				{#if a.decisions.length}
					{m.asst_plan_decided_by({ users: a.decisions.map((d) => d.username).join(', ') })}
				{/if}
			</span>
			<a href={approvalHref(a.id)} class="font-semibold text-brand-blue hover:underline">
				{m.asst_plan_details()}
			</a>
		</div>
	{/if}
</article>
