<script lang="ts">
	import { ExternalLink } from '@lucide/svelte';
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
		type ApprovalRequest,
		type PlanStep
	} from '#lib/approvals.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		approval: a,
		now,
		busy = false,
		ondecide,
		oncancel
	}: {
		approval: ApprovalRequest;
		/** Current time in ms, ticking, for the expiry countdown. */
		now: number;
		busy?: boolean;
		ondecide?: (approve: boolean) => void;
		oncancel?: () => void;
	} = $props();

	const titleId = $props.id();
	let openDiff = $state<number | undefined>();

	type Risk = NonNullable<PlanStep['risk']>;
	const riskOf = (s: PlanStep): Risk =>
		s.risk ?? (s.category === 'critical' ? 'high' : s.category === 'read' ? 'low' : 'medium');
	const riskLabel = (r: Risk) =>
		({ low: m.asst_risk_low, medium: m.asst_risk_medium, high: m.asst_risk_high })[r]();
	const riskText: Record<Risk, string> = {
		low: 'text-success-ink',
		medium: 'text-[#92400e]',
		high: 'text-danger-ink'
	};
	const riskDot: Record<Risk, string> = {
		low: 'bg-chip-ok text-success-ink',
		medium: 'bg-chip-warn text-[#92400e]',
		high: 'bg-chip-error text-danger-ink'
	};

	const pending = $derived(a.status === 'pending');
	const whyNot = $derived(cannotDecideText(a.cannotDecideReason));
	const risky = $derived(
		a.steps.flatMap((s, i) => (riskOf(s) === 'low' ? [] : [i + 1])).map(String)
	);
	const footerText = $derived.by(() => {
		if (!a.canDecide) {
			return a.cannotDecideReason === 'own_request'
				? m.asst_plan_waiting_own()
				: (whyNot ?? m.asst_plan_waiting());
		}
		const steps =
			risky.length === 0
				? ''
				: risky.length === 1
					? m.asst_plan_step_one({ n: risky[0] ?? '' })
					: m.asst_plan_steps_many({
							list: risky.slice(0, -1).join(', '),
							last: risky.at(-1) ?? ''
						});
		const who =
			a.requiredApprovals > 1
				? m.asst_plan_needs_two({ count: a.approvalCount, required: a.requiredApprovals })
				: m.asst_plan_needs_you();
		return steps ? `${steps} ${who}` : who;
	});
</script>

<article
	class="max-w-[92%] overflow-hidden rounded-xl border border-line-strong"
	aria-labelledby={titleId}
	data-testid="chat-plan-card"
>
	<div
		class="flex flex-wrap items-center justify-between gap-2 border-b border-line bg-[#f4f7fc] px-4 py-3"
	>
		<h3 id={titleId} class="min-w-0 flex-1 truncate text-sm font-semibold" title={a.title}>
			{m.asst_plan_title()}<span class="font-normal text-ink-muted">{' · '}{a.title}</span>
		</h3>
		{#if pending}
			<span class="text-xs whitespace-nowrap text-ink-muted tabular-nums">
				{a.requiredApprovals > 1 ? m.asst_plan_four_eyes() : m.asst_plan_one_person()} · {m.asst_plan_expires(
					{ time: countdown(a.expiresAt, now) }
				)}
			</span>
		{:else}
			<StatusChip small tone={approvalStatusTone(a.status)} label={approvalStatusLabel(a.status)} />
		{/if}
	</div>
	<ol>
		{#each a.steps as s, i (i)}
			{@const risk = riskOf(s)}
			<li
				class="flex flex-col gap-2 border-b border-line-soft px-4 py-3 text-[13px] last:border-b-0"
			>
				<div class="flex items-start gap-3">
					<span
						class="grid size-[22px] flex-none place-items-center rounded-full text-xs font-bold {riskDot[
							risk
						]}"
						aria-hidden="true"
					>
						{i + 1}
					</span>
					<span class="min-w-0 flex-1 break-words">
						<span class="sr-only">{m.approval_step_label({ n: i + 1 })}:</span>
						{s.summary}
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
					{#if s.status !== 'pending' || !pending}
						<StatusChip small tone={stepStatusTone(s.status)} label={stepStatusLabel(s.status)} />
					{/if}
					<span class="text-[11px] font-bold tracking-[0.04em] uppercase {riskText[risk]}">
						<span class="sr-only">{m.asst_plan_risk()}:</span>{riskLabel(risk)}
					</span>
				</div>
				{#if s.diff && openDiff === i}
					<UnifiedDiffText diff={s.diff} label={m.approval_step_diff({ n: i + 1 })} />
				{/if}
				{#if s.error}
					<p class="text-xs text-danger-ink">{s.error}</p>
				{/if}
			</li>
		{/each}
	</ol>
	{#if pending}
		<div
			class="flex flex-wrap items-center gap-2 border-t border-[#f6ddb0] bg-[#fffaf0] px-4 py-3.5"
		>
			<span class="min-w-[220px] flex-1 text-[13px] text-[#92400e]">{footerText}</span>
			<a
				href={approvalHref(a.id)}
				class="btn btn-ghost btn-sm h-9"
				title={m.asst_plan_details()}
				aria-label={m.asst_plan_details()}
			>
				<ExternalLink class="size-4" aria-hidden="true" />
			</a>
			{#if a.canCancel && !a.canDecide && oncancel}
				<button
					type="button"
					class="btn btn-secondary btn-sm h-9"
					disabled={busy}
					onclick={oncancel}
				>
					{m.asst_plan_withdraw()}
				</button>
			{/if}
			{#if a.canDecide && ondecide}
				<button
					type="button"
					class="btn btn-sm h-9 bg-transparent text-danger-ink hover:bg-chip-error"
					disabled={busy}
					onclick={() => ondecide(false)}
				>
					{m.asst_plan_reject()}
				</button>
				<button
					type="button"
					class="btn btn-primary btn-sm h-9 px-4"
					disabled={busy}
					onclick={() => ondecide(true)}
				>
					{m.asst_plan_approve()}
				</button>
			{/if}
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
