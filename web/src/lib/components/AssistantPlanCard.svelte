<script lang="ts">
	import {
		Archive,
		ExternalLink,
		HeartPulse,
		LocateFixed,
		Lock,
		Pause,
		Pencil,
		Play,
		Undo2,
		Zap
	} from '@lucide/svelte';
	import HumanStepPanel from './HumanStepPanel.svelte';
	import AssistantAccessBox from './assistant/AssistantAccessBox.svelte';
	import ComposeDiff from './assistant/ComposeDiff.svelte';
	import DangerConfirmDialog from './assistant/DangerConfirmDialog.svelte';
	import StepSecretBox, { type SecretSource } from './assistant/StepSecretBox.svelte';
	import Spinner from './Spinner.svelte';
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
		clockTime,
		stepsText,
		waitingStep,
		whenText,
		type ApprovalRequest,
		type DecideOptions,
		type PlanStep
	} from '#lib/approvals.svelte.ts';
	import { planAccess } from '#lib/assistantaccess.ts';
	import { inlineMarkdown } from '#lib/assistantchat.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		approval: a,
		now,
		busy = false,
		manageWindows = false,
		ondecide,
		oncancel,
		onupdated,
		dock = false,
		onadjust,
		onpause,
		onundo,
		onshow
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
		/** Compact form of the assistant dock (0.8.0): diffs open, live footers. */
		dock?: boolean;
		/** "Anpassen": the person describes what the plan should do instead. */
		onadjust?: () => void;
		/** "Nach diesem Schritt anhalten" while the plan runs. */
		onpause?: () => void;
		/** "Rückgängig" of an executed plan. */
		onundo?: () => void;
		/** "Zeig mir": open the page of what a step changed. */
		onshow?: (s: PlanStep) => void;
	} = $props();

	const titleId = $props.id();
	let openDiff = $state<number | undefined>();
	let time = $state<TimeChoice | undefined>();
	/** Other sources for secret values, by step index (first approver). */
	let secretSrc = $state<Record<number, SecretSource>>({});
	let secretVal = $state<Record<number, string>>({});
	let dangerOpen = $state(false);
	/** The dock shows the time choice only on request ("Sofort" is the default). */
	let showTime = $state(false);
	let diffFor = '';
	$effect.pre(() => {
		// The dock shows the first compose change right away.
		if (!dock || diffFor === a.id) return;
		diffFor = a.id;
		const i = a.steps.findIndex((st) => st.diff && st.target?.section === 'compose');
		openDiff = i >= 0 && a.status === 'pending' ? i : undefined;
	});
	const diffStats = (d: string) => {
		let add = 0;
		let del = 0;
		for (const l of d.split('\n')) {
			if (l.startsWith('+') && !l.startsWith('+++')) add++;
			else if (l.startsWith('-') && !l.startsWith('---')) del++;
		}
		return `+${add} −${del}`;
	};
	const diffFile = (st: PlanStep) =>
		st.target?.section === 'compose' || st.tool.startsWith('stack_') ? 'compose.yaml' : st.tool;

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

	/** A new app under a new address runs without approval by rules of its own. */
	const published = $derived(a.steps.some((s) => s.tool === 'app_publish_verify'));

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
		const v = session.vendorView;
		if (dock && v && deciding) {
			// Remote support (0.8.0): the support person decides; the customer follows it live.
			return m.dock_vendor_decide({ customer: v.remote?.customer ?? v.tenantName });
		}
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

	let pendingUpto = $state<number | undefined>();
	/** Dangerous steps among the first c steps: they need the typed name. */
	const dangerIn = (c: number) => a.steps.slice(0, c).filter((st) => !!st.confirmName);
	const dangerSteps = $derived(dangerIn(count));

	function decide(approve: boolean, upto?: number, confirmations?: string[]) {
		if (!ondecide) return;
		if (!approve) {
			ondecide(false);
			return;
		}
		const c = upto ?? count;
		if (!confirmations && dangerIn(c).length) {
			pendingUpto = c;
			dangerOpen = true;
			return;
		}
		const opts: DecideOptions = {};
		if (!locked) {
			if (c < n) opts.steps = Array.from({ length: c }, (_, i) => i + 1);
			if (time) opts.schedule = time.choice;
			const secrets: NonNullable<DecideOptions['secrets']> = [];
			for (let i = 0; i < c; i++) {
				const src = secretSrc[i];
				if (!src || src === 'keep') continue;
				secrets.push(
					src === 'generate'
						? { step: i + 1, source: 'generate' }
						: { step: i + 1, source: 'input', value: secretVal[i] ?? '' }
				);
			}
			if (secrets.length) opts.secrets = secrets;
		}
		if (confirmations) opts.confirmations = confirmations;
		ondecide(true, opts);
	}
	const secretsReady = $derived(
		a.steps
			.slice(0, count)
			.every((_, i) => secretSrc[i] !== 'input' || (secretVal[i] ?? '').trim() !== '')
	);
	/** How to reach what the plan set up; also when only its last check failed. */
	const access = $derived(
		a.status === 'executed' || a.status === 'failed' ? planAccess(a.steps) : undefined
	);
	const running = $derived(a.status === 'approved');
	const doneSteps = $derived(a.steps.filter((st) => st.status === 'succeeded').length);
	const runningIdx = $derived(a.steps.findIndex((st) => st.status === 'running'));
	const showTarget = $derived(
		a.steps[runningIdx]?.target ??
			[...a.steps].reverse().find((st) => st.status === 'succeeded' && st.target)?.target ??
			a.steps.find((st) => st.target)?.target
	);
	const showStep = $derived(a.steps.find((st) => st.target === showTarget));
	const details = $derived(a.steps.flatMap((st) => st.details ?? []));
	const decidedAt = $derived(a.decidedAt ? clockTime(a.decidedAt) : '');
	const executedAt = $derived(a.executedAt ? clockTime(a.executedAt) : '');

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
		<h3
			id={titleId}
			class="{a.autonomous ? 'min-w-36' : 'min-w-0'} flex-1 truncate text-sm font-semibold"
			title={a.title}
		>
			{a.autonomous ? a.title : m.asst2_plan_title({ title: a.title })}
		</h3>
		<span class="text-xs whitespace-nowrap text-ink-muted tabular-nums">
			{running && !a.autonomous
				? m.dock_step_of({ n: Math.min(doneSteps + 1, n), count: n })
				: [
						n === 1 ? m.asst2_steps_count_one() : m.asst2_steps_count({ count: n }),
						dock || a.autonomous ? '' : m.asst2_actions_count({ count: a.actions ?? n }),
						pending ? m.asst_plan_expires({ time: countdown(a.expiresAt, now) }) : ''
					]
						.filter(Boolean)
						.join(' · ')}
		</span>
		{#if a.autonomous}
			<span
				class="inline-flex items-center gap-1 rounded-full bg-[#e8f7fd] px-2 py-0.5 text-[11px] font-semibold text-[#075985]"
				data-testid="plan-autonomous"
			>
				<Zap class="size-3" aria-hidden="true" />{running
					? m.asst_auto_running()
					: a.status === 'executed'
						? m.asst_auto_done()
						: m.asst_auto_badge()}
			</span>
		{/if}
		{#if !pending && !(a.autonomous && (running || a.status === 'executed'))}
			<StatusChip small tone={approvalStatusTone(a.status)} label={approvalStatusLabel(a.status)} />
		{/if}
	</div>
	{#if details.length}
		<dl
			class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 border-b border-line-soft bg-[#fbfcfe] px-4 py-2.5 text-[12.5px]"
			data-testid="plan-details"
		>
			{#each details as d, k (k)}
				<dt class="text-ink-muted">{d.label}</dt>
				<dd class="min-w-0 font-semibold break-words">{d.value}</dd>
			{/each}
		</dl>
	{/if}
	<ol>
		{#each a.steps as s, i (i)}
			{@const risk = a.autonomous ? 'low' : riskOf(s)}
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
							{#if dock && openDiff !== i}
								<span class="text-xs text-ink-muted tabular-nums">{diffStats(s.diff)}</span>
							{/if}
						{/if}
					</span>
					{#if s.secret}
						<StepSecretBox
							approvalId={a.id}
							step={s}
							number={i + 1}
							editable={deciding && on && !locked && !busy}
							bind:source={
								() => secretSrc[i] ?? 'keep', (v) => (secretSrc = { ...secretSrc, [i]: v })
							}
							bind:value={() => secretVal[i] ?? '', (v) => (secretVal = { ...secretVal, [i]: v })}
						/>
					{/if}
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
						{#if dock}
							<ComposeDiff
								diff={s.diff}
								file={diffFile(s)}
								label={m.approval_step_diff({ n: num })}
							/>
						{:else}
							<UnifiedDiffText diff={s.diff} label={m.approval_step_diff({ n: num })} />
						{/if}
					{/if}
					{#if s.error}
						<span class="text-xs text-danger-ink">{s.error}</span>
					{/if}
				</span>
				{#if running && s.status === 'running'}
					<span class="flex-none" data-testid="step-running">
						<Spinner label={stepStatusLabel(s.status)} />
					</span>
				{:else if (s.status !== 'pending' || !pending) && !(s.human && s.status === 'waiting')}
					<StatusChip small tone={stepStatusTone(s.status)} label={stepStatusLabel(s.status)} />
				{/if}
				{#if !a.autonomous}
					<span
						class="text-[11px] font-bold tracking-[0.04em] whitespace-nowrap uppercase {riskText[
							risk
						]}"
					>
						<span class="sr-only">{m.asst_plan_risk()}:</span>{riskLabel(risk)}
					</span>
				{/if}
			</li>
		{/each}
	</ol>
	{#each access?.stacks ?? [] as id, i (id)}
		<AssistantAccessBox stackId={id} dns={i === 0 ? access?.dns : undefined} />
	{/each}

	{#if deciding && a.scheduleOptions && dock && !showTime}
		<div class="flex items-center gap-2 border-t border-line-soft px-4 py-2 text-xs text-ink-muted">
			<span>{m.dock_time_now()}</span>
			<button
				type="button"
				class="font-semibold text-brand-blue hover:underline"
				onclick={() => (showTime = true)}
			>
				{m.dock_time_change()}
			</button>
		</div>
	{/if}
	{#if deciding && a.scheduleOptions}
		<div class={dock && !showTime ? 'hidden' : ''}>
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
		</div>
	{/if}

	{#if pending}
		<div
			class="flex flex-wrap items-center gap-2 border-t border-[#f6ddb0] bg-[#fffaf0] px-4 py-3.5"
		>
			<span class="flex-[1_1_100%] text-[13px] text-[#92400e]" data-testid="plan-footer">
				{footerText}
				{#if dock && a.steps.some((st) => st.secret?.source === 'vault' || st.tool.startsWith('vault_'))}
					<span class="mt-0.5 flex items-center gap-1 text-xs text-ink-muted">
						<Lock class="size-3" aria-hidden="true" />{m.dock_vault_note()}
					</span>
				{/if}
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
				{#if onadjust}
					<button type="button" class={secondaryBtn} disabled={busy} onclick={onadjust}>
						<Pencil class="size-3.5" aria-hidden="true" />
						{m.dock_adjust()}
					</button>
				{/if}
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
					{#if n > 1 && firstOnly < n && !dock}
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
						disabled={busy || !time?.valid || !secretsReady}
						onclick={() => decide(true)}
						data-testid="plan-run"
					>
						<Play class="size-3.5" aria-hidden="true" />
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
	{:else if running}
		<div
			class="flex flex-wrap items-center gap-2 border-t border-line bg-[#f8fafc] px-4 py-3 text-[13px] text-ink-muted"
			data-testid="plan-footer"
		>
			<span class="flex-[1_1_100%]">
				{a.pauseRequested
					? m.dock_running_pausing()
					: a.autonomous
						? published
							? m.asst_publish_running_text()
							: m.asst_auto_running_text()
						: m.dock_running_text({ users: a.approvedBy ?? '', time: decidedAt })}
			</span>
			<span class="flex-1"></span>
			{#if onpause && !a.pauseRequested && runningIdx < n - 1}
				<button type="button" class={secondaryBtn} onclick={onpause} data-testid="plan-pause">
					<Pause class="size-3.5" aria-hidden="true" />
					{m.dock_pause_after()}
				</button>
			{/if}
			{#if onshow && showStep}
				<button
					type="button"
					class="btn btn-primary btn-sm h-9 px-3.5"
					onclick={() => showStep && onshow(showStep)}
					data-testid="plan-show"
				>
					<LocateFixed class="size-3.5" aria-hidden="true" />
					{m.dock_show_me()}
				</button>
			{/if}
		</div>
	{:else if a.status === 'executed' && (dock || a.autonomous)}
		<div
			class="flex flex-wrap items-center gap-2 border-t border-[#b7e4c7] bg-[#eefaf2] px-4 py-3 text-[13px] text-[#166534]"
			data-testid="plan-footer"
		>
			<span class="flex-[1_1_100%]">
				{a.continuationId
					? m.dock_stopped_text({ n: n })
					: a.autonomous
						? (published ? m.asst_publish_done_text : m.asst_auto_done_text)({
								user: a.requestedBy,
								time: executedAt
							})
						: m.dock_done_text({ users: a.approvedBy ?? '', time: executedAt })}
				{#if a.continuationId}
					<a href={approvalHref(a.continuationId)} class="font-semibold underline">
						{m.dock_stopped_rest()}
					</a>
				{/if}
			</span>
			<span class="flex-1"></span>
			{#if onundo && a.undo?.available}
				<button
					type="button"
					class={secondaryBtn}
					disabled={busy}
					onclick={onundo}
					data-testid="plan-undo"
				>
					<Undo2 class="size-3.5" aria-hidden="true" />
					{m.dock_undo({ label: a.undo.label ?? '' })}
				</button>
			{:else if a.undo?.reason === 'done'}
				<span class="text-xs">{m.dock_undone()}</span>
			{/if}
			{#if onshow && showStep}
				<button
					type="button"
					class="btn btn-primary btn-sm h-9 px-3.5"
					onclick={() => showStep && onshow(showStep)}
					data-testid="plan-show"
				>
					<LocateFixed class="size-3.5" aria-hidden="true" />
					{m.dock_show_me()}
				</button>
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

{#if dangerSteps.length || dangerOpen}
	<DangerConfirmDialog
		bind:open={dangerOpen}
		approval={a}
		steps={dangerIn(pendingUpto ?? count)}
		{busy}
		onconfirm={(names) => {
			dangerOpen = false;
			decide(true, pendingUpto, names);
		}}
	/>
{/if}
