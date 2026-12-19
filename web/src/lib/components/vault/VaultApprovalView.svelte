<script lang="ts">
	/**
	 * Approval request of an AI or MCP write action with a Tresor entry (pull request
	 * plan): key facts, the steps with the hidden access, the decision and the entry used.
	 */
	import {
		ArrowLeft,
		Bot,
		Check,
		ExternalLink,
		Lock,
		ShieldCheck,
		Sparkles,
		User
	} from '@lucide/svelte';
	import Notice from '#lib/components/Notice.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import VaultAccessChip from './VaultAccessChip.svelte';
	import VaultDiff from './VaultDiff.svelte';
	import VaultKindIcon from './VaultKindIcon.svelte';
	import {
		actorKindLabel,
		approvalStatusLabel,
		approvalStatusTone,
		cannotDecideText,
		connectionLabel,
		levelLabel,
		stepStatusLabel,
		type ApprovalRequest
	} from '#lib/approvals.svelte.ts';
	import { inlineMarkdown } from '#lib/assistantchat.ts';
	import { session } from '#lib/session.svelte.ts';
	import { changedLines, githubPlan, shortUrl } from '#lib/vaultai.ts';
	import { aiLabel } from '#lib/vault.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';
	import '#lib/vault.css';

	let {
		approval: a,
		now,
		busy = false,
		comment = $bindable(''),
		ondecide,
		oncancel
	}: {
		approval: ApprovalRequest;
		now: number;
		busy?: boolean;
		comment?: string;
		ondecide: (approve: boolean) => void;
		oncancel: () => void;
	} = $props();

	const plan = $derived(githubPlan(a));
	const entry = $derived(a.vault?.find((v) => v.id === plan?.entryId) ?? a.vault?.[0]);
	const pending = $derived(a.status === 'pending');
	const whyNot = $derived(cannotDecideText(a.cannotDecideReason));
	const nothingYet = $derived(a.steps.every((s) => s.status === 'pending'));
	const ActorIcon = $derived(
		a.actorKind === 'assistant' ? (a.connection === 'chat' ? Sparkles : Bot) : User
	);

	/** "23 h 56 min" or "29 min" until iso. */
	function left(iso: string): string {
		const min = Math.max(0, Math.ceil((new Date(iso).getTime() - now) / 60000));
		return min >= 60
			? m.vai_hours_minutes({ h: Math.floor(min / 60), min: min % 60 })
			: m.vai_minutes({ min });
	}

	const stepTone = (s: ApprovalRequest['steps'][number]['status']) =>
		s === 'succeeded'
			? 'bg-[#e7f6ec] text-[#166534]'
			: s === 'failed'
				? 'vt-b-err'
				: s === 'running'
					? 'vt-b-info'
					: 'vt-b-off';
	const prOf = (r: unknown) =>
		r && typeof r === 'object' && 'url' in r && 'number' in r
			? (r as { url: string; number: number })
			: undefined;
</script>

<div class="flex flex-col gap-5">
	<a
		href="/approvals"
		class="flex items-center gap-1.5 self-start text-[13px] font-semibold text-brand-blue"
	>
		<ArrowLeft class="size-[15px]" aria-hidden="true" />{m.vai_back()}
	</a>
	<div class="-mt-2 flex flex-wrap items-start justify-between gap-4">
		<div class="flex min-w-0 flex-col gap-2">
			<div class="flex flex-wrap items-center gap-3">
				<h1 class="font-display text-[28px] leading-tight font-bold break-words">{a.title}</h1>
				<span role="status" aria-live="polite" data-testid="approval-status">
					<span
						class="vt-bd {pending
							? 'vt-b-warn'
							: a.status === 'executed'
								? 'bg-[#e7f6ec] text-[#166534]'
								: a.status === 'failed' || a.status === 'rejected'
									? 'vt-b-err'
									: 'vt-b-off'}"
					>
						{approvalStatusLabel(a.status)}
					</span>
				</span>
			</div>
			<p class="flex flex-wrap items-center gap-1.5 text-sm text-ink-muted">
				<ActorIcon class="size-4 text-brand-blue" aria-hidden="true" />
				{m.vai_requested_by()} <b class="font-semibold text-ink">{a.requestedBy}</b>
				{m.vai_requested_meta({
					kind: actorKindLabel(a.actorKind),
					via: connectionLabel(a.connection),
					when: formatRelative(a.createdAt)
				})}
			</p>
		</div>
		{#if a.canCancel && pending}
			<button
				type="button"
				class="btn h-[38px] border border-[#f4c7c3] bg-card text-danger-ink hover:bg-[#fef3f2]"
				disabled={busy}
				onclick={oncancel}
			>
				{m.approval_cancel()}
			</button>
		{/if}
	</div>

	{#if a.error}
		<Notice kind="error" title={m.approval_error_title()}>
			<span class="break-words whitespace-pre-wrap">{a.error}</span>
		</Notice>
	{/if}

	<div class="grid grid-cols-1 items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_360px]">
		<div class="flex flex-col gap-4">
			<section class="card flex flex-col gap-4 p-5" aria-labelledby="vai-facts">
				<h2 id="vai-facts" class="font-display text-base font-bold">{m.vai_facts()}</h2>
				<dl class="vt-kv">
					<dt>{m.vai_level()}</dt>
					<dd><span class="vt-bd vt-b-write">{levelLabel(a.level)}</span></dd>
					{#if pending}
						<dt>{m.vai_expires_label()}</dt>
						<dd>{left(a.expiresAt)}</dd>
					{:else if a.executedAt}
						<dt>{m.approval_executed_at()}</dt>
						<dd>{formatDateTime(a.executedAt)}</dd>
					{/if}
					<dt>{m.vai_needed()}</dt>
					<dd>
						{m.vai_needed_value({ count: a.approvalCount, required: a.requiredApprovals })}
						{#if a.fourEyes}<span class="text-ink-muted">· {m.approval_four_eyes()}</span>{/if}
					</dd>
					<dt>{m.vai_why()}</dt>
					<dd>
						{#if entry?.writeNeedsApproval}
							{m.vai_why_entry_full_before()}{#if session.can('vault:read')}<a
									href="/settings/tenant/tresor/{entry.id}"
									class="font-semibold text-brand-blue hover:underline"
								>
									{entry.name}
								</a>{:else}<b class="font-semibold">
									{entry.name}
								</b>{/if}{m.vai_why_entry_full_after()}
						{:else}
							{m.vai_why_ai()}
						{/if}
						{#if a.fourEyes}{m.vai_why_four_eyes()}{/if}
					</dd>
				</dl>
				{#if a.reason}
					<div class="flex flex-col gap-2">
						<b class="text-[13.5px]">{m.vai_reason()}</b>
						<p
							class="rounded-lg border border-line bg-[#f8fafc] px-3.5 py-2.5 text-[13.5px] leading-relaxed break-words whitespace-pre-wrap"
						>
							„{a.reason}“
						</p>
						<span class="text-xs text-ink-muted">{m.vai_reason_hint()}</span>
					</div>
				{/if}
			</section>

			<section class="card overflow-hidden" aria-labelledby="vai-plan">
				<div class="flex items-center justify-between gap-3 border-b border-line px-5 py-4">
					<h2 id="vai-plan" class="font-display text-base font-bold">
						{m.vai_plan_title({ count: a.steps.length })}
					</h2>
					{#if nothingYet}<span class="text-xs text-ink-muted">{m.vai_plan_nothing()}</span>{/if}
				</div>
				<ol>
					{#each a.steps as s, i (i)}
						{@const pr = s.tool === 'github.pull_request.open' ? prOf(s.result) : undefined}
						{@const args = s.arguments as { path?: string; blobSha?: string }}
						<li class="flex gap-3 border-b border-line-soft px-5 py-3.5">
							<span
								class="grid size-6 flex-none place-items-center rounded-full bg-[#eef2ff] text-xs font-bold text-brand-blue"
							>
								{i + 1}
							</span>
							<div class="flex min-w-0 flex-1 flex-col gap-2.5">
								<div class="flex flex-wrap items-center gap-2">
									<span class="mr-auto text-[13.5px] font-semibold">
										{#each inlineMarkdown(s.summary) as p, k (k)}{p.text}{/each}
									</span>
									<span class="font-mono text-xs text-ink-muted">
										{s.tool === 'github.pull_request.open' ? 'github.pull_request.create' : s.tool}
									</span>
									<span class="vt-bd vt-b-write">{m.vai_write()}</span>
									<span class="vt-bd {stepTone(s.status)}">{stepStatusLabel(s.status)}</span>
								</div>
								{#if s.tool === 'github.file.update' && s.diff}
									<VaultDiff change={changedLines(args.path ?? '', s.diff, !args.blobSha)} />
								{/if}
								{#if s.vault}
									<VaultAccessChip name={s.vault.entryName} target={s.vault.target} short />
								{/if}
								{#if pr}
									<a
										href={pr.url}
										target="_blank"
										rel="noopener noreferrer"
										class="flex items-center gap-1.5 text-[13px] text-brand-blue hover:underline"
									>
										{m.vai_pr_created({ n: pr.number })} · {shortUrl(pr.url)}<ExternalLink
											class="size-3.5"
											aria-hidden="true"
										/>
									</a>
								{/if}
								{#if s.error}<Notice kind="error">{s.error}</Notice>{/if}
							</div>
						</li>
					{/each}
				</ol>
				<p
					class="flex flex-wrap items-center gap-1.5 bg-[#f8fafc] px-5 py-3 text-xs text-ink-muted"
				>
					<ShieldCheck class="size-3.5 text-success-ink" aria-hidden="true" />
					{m.vai_main_locked_before()} <code class="vt-chip">{plan?.base || 'main'}</code>
					{m.vai_main_locked_after()}
				</p>
			</section>
		</div>

		<aside class="flex flex-col gap-4">
			<section class="card flex flex-col gap-3 p-5" aria-labelledby="vai-decision">
				<h2 id="vai-decision" class="font-display text-base font-bold">{m.vai_decision_title()}</h2>
				{#if a.decisions.length === 0}
					<p class="text-[13px] text-ink-muted">{m.vai_no_decision()}</p>
				{:else}
					<ul class="flex flex-col gap-1.5 text-[13px]">
						{#each a.decisions as d (d.username)}
							<li class="flex flex-wrap items-center gap-2">
								<StatusChip
									small
									tone={d.decision === 'approve' ? 'ok' : 'error'}
									label={d.decision === 'approve' ? m.approval_approve() : m.approval_reject()}
								/>
								<b class="font-semibold">{d.username}</b>
								<span class="text-xs text-ink-muted">{formatDateTime(d.at)}</span>
								{#if d.comment}<span class="w-full text-ink-muted">„{d.comment}“</span>{/if}
							</li>
						{/each}
					</ul>
				{/if}
				{#if pending && a.canDecide}
					<label class="flex flex-col gap-1.5">
						<span class="text-[13px] font-semibold">{m.vai_comment()}</span>
						<textarea
							class="input min-h-[68px] text-[13px]"
							maxlength="2000"
							placeholder={m.vai_comment_placeholder()}
							bind:value={comment}></textarea>
					</label>
					<div class="grid grid-cols-2 gap-2.5">
						<button
							type="button"
							class="btn h-[38px] border border-[#f4c7c3] bg-card text-danger-ink hover:bg-[#fef3f2]"
							disabled={busy}
							onclick={() => ondecide(false)}
						>
							{m.vai_reject()}
						</button>
						<button
							type="button"
							class="btn btn-primary h-[38px]"
							disabled={busy}
							onclick={() => ondecide(true)}
						>
							<Check class="size-4" aria-hidden="true" />{m.vai_approve()}
						</button>
					</div>
					<p class="text-xs leading-normal text-ink-muted">
						{m.vai_after_approval({ who: a.requestedBy })}
					</p>
				{:else if pending && whyNot}
					<p class="text-[13px] text-ink-muted">{whyNot}</p>
				{:else if !pending}
					<StatusChip tone={approvalStatusTone(a.status)} label={approvalStatusLabel(a.status)} />
				{/if}
			</section>

			{#if entry}
				<section class="card flex flex-col gap-3 p-5" aria-labelledby="vai-entry">
					<h2 id="vai-entry" class="text-[13.5px] font-bold">{m.vai_entry_used()}</h2>
					<div class="flex items-start gap-2.5">
						<VaultKindIcon kind={entry.kind} size={28} />
						<div class="flex min-w-0 flex-col">
							<b class="text-[13.5px] break-words">{entry.name}</b>
							<span class="text-xs text-ink-muted">
								{m.vai_targets({ list: entry.targets.join(', ') || '–' })}
							</span>
						</div>
					</div>
					<dl class="grid grid-cols-[120px_minmax(0,1fr)] gap-x-3 gap-y-2 text-[13px]">
						<dt class="text-ink-muted">{m.vai_ai_use()}</dt>
						<dd>{entry.aiAccess === 'write' ? m.vai_ai_write() : aiLabel(entry.aiAccess)}</dd>
						<dt class="text-ink-muted">{m.vai_value()}</dt>
						<dd>
							<span class="vt-lock">
								<Lock
									class="size-3 text-brand-cyan"
									strokeWidth={2.2}
									aria-hidden="true"
								/>{m.vai_hidden()}
							</span>
						</dd>
						<dt class="text-ink-muted">{m.vai_today()}</dt>
						<dd>{m.vai_today_value({ count: entry.usesToday, writes: entry.writesToday })}</dd>
					</dl>
					{#if session.can('vault:read')}
						<a
							href="/settings/tenant/tresor/{entry.id}"
							class="text-[13px] font-semibold text-brand-blue hover:underline"
						>
							{m.vai_open_entry()}
						</a>
					{/if}
				</section>
			{/if}
		</aside>
	</div>
</div>
