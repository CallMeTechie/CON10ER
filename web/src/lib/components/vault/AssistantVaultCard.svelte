<script lang="ts">
	/**
	 * A plan of the assistant that writes with a Tresor entry (GitHub pull request), in the
	 * chat: what changes where, with which entry (value hidden), the approval and the result.
	 */
	import { Check, ExternalLink, GitPullRequest, ShieldCheck } from '@lucide/svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import VaultAccessChip from './VaultAccessChip.svelte';
	import VaultDiff from './VaultDiff.svelte';
	import {
		approvalHref,
		approvalStatusLabel,
		approvalStatusTone,
		cannotDecideText,
		clockTime,
		type ApprovalRequest
	} from '#lib/approvals.svelte.ts';
	import { githubPlan, minutesLeft, shortUrl } from '#lib/vaultai.ts';
	import { m } from '#lib/i18n.ts';
	import '#lib/vault.css';

	let {
		approval: a,
		now,
		busy = false,
		ondecide
	}: {
		approval: ApprovalRequest;
		now: number;
		busy?: boolean;
		ondecide?: (approve: boolean) => void;
	} = $props();

	const plan = $derived(githubPlan(a));
	const entry = $derived(a.vault?.find((v) => v.id === plan?.entryId) ?? a.vault?.[0]);
	const pending = $derived(a.status === 'pending');
	const approvers = $derived(
		a.decisions.filter((d) => d.decision === 'approve').map((d) => d.username)
	);
	const lastApproval = $derived(
		a.decisions.filter((d) => d.decision === 'approve').at(-1)?.at ?? a.decidedAt
	);
	const started = $derived(
		a.status === 'approved' || a.status === 'executed' || a.status === 'failed'
	);
	const whyNot = $derived(
		a.fourEyes ? m.vai_four_eyes_wait() : cannotDecideText(a.cannotDecideReason)
	);
</script>

{#if plan}
	<div class="flex flex-col gap-3.5" data-testid="vault-plan">
		<section class="overflow-hidden rounded-xl border border-line-strong bg-card">
			<header class="flex items-center gap-2.5 border-b border-line bg-[#f8fafc] px-4 py-3">
				<GitPullRequest class="size-4 text-brand-blue" aria-hidden="true" />
				<b class="text-sm">{m.vai_card_title()}</b>
				<span class="truncate font-mono text-xs text-ink-muted">github.pull_request.create</span>
				<span class="vt-bd vt-b-write ml-auto">{m.vai_write()}</span>
			</header>
			<dl
				class="grid grid-cols-[110px_minmax(0,1fr)] gap-x-4 gap-y-2.5 px-4 py-3.5 text-[13px] sm:grid-cols-[144px_minmax(0,1fr)]"
			>
				<dt class="text-ink-muted">{m.vai_repo()}</dt>
				<dd class="font-mono text-[12.5px] break-all">{plan.repo}</dd>
				<dt class="text-ink-muted">{m.vai_new_branch()}</dt>
				<dd class="font-mono text-[12.5px] break-all">{plan.branch}</dd>
				<dt class="text-ink-muted">{m.vai_target()}</dt>
				<dd>
					<span class="font-mono text-[12.5px]">{plan.base}</span>
					<span class="text-ink-muted">· {m.vai_target_pr()}</span>
				</dd>
				<dt class="pt-2 text-ink-muted">{m.vai_change()}</dt>
				<dd class="flex flex-col gap-2">
					{#each plan.files as f (f.path)}
						<VaultDiff change={f} />
					{/each}
				</dd>
				<dt class="text-ink-muted">{m.vai_access()}</dt>
				<dd><VaultAccessChip name={plan.entryName} target={plan.target} /></dd>
			</dl>
		</section>

		{#if pending}
			<div
				class="flex flex-col gap-3 rounded-xl border border-[#f6ddb0] bg-[#fffaf0] px-4 py-3.5"
				role="group"
				aria-label={m.vai_approval_needed({ title: a.title })}
			>
				<div class="flex items-start gap-2.5">
					<ShieldCheck class="mt-0.5 size-[18px] flex-none text-[#b45309]" aria-hidden="true" />
					<div class="flex min-w-0 flex-1 flex-col gap-1">
						<div class="flex flex-wrap items-baseline justify-between gap-2">
							<b class="text-sm">{m.vai_approval_needed({ title: a.title })}</b>
							<span class="text-xs whitespace-nowrap text-[#b45309]">
								{m.vai_expires_in({ min: minutesLeft(a.expiresAt, now) })}
							</span>
						</div>
						<p class="text-[13px] leading-normal text-ink-muted">
							{#if entry?.writeNeedsApproval}
								{m.vai_why_entry_before()}<b class="font-semibold text-ink">
									{entry.name}
								</b>{m.vai_why_entry_after()}
							{:else}
								{m.vai_why_ai()}
							{/if}
							<br />{m.vai_nothing_yet()}
						</p>
					</div>
				</div>
				<div class="flex flex-wrap items-center justify-end gap-2">
					{#if a.canDecide && ondecide}
						<a href={approvalHref(a.id)} class="btn btn-ghost h-[38px] text-brand-blue">
							{m.vai_details()}
						</a>
						<button
							type="button"
							class="btn h-[38px] border border-[#f4c7c3] bg-card text-danger-ink hover:bg-[#fef3f2]"
							disabled={busy}
							onclick={() => ondecide?.(false)}
						>
							{m.vai_reject()}
						</button>
						<button
							type="button"
							class="btn btn-primary h-[38px]"
							disabled={busy}
							onclick={() => ondecide?.(true)}
						>
							<Check class="size-4" aria-hidden="true" />{m.vai_approve()}
						</button>
					{:else}
						{#if whyNot}<span class="mr-auto text-[13px] text-ink-muted">{whyNot}</span>{/if}
						<a href={approvalHref(a.id)} class="btn btn-secondary h-[38px]">{m.vai_details()}</a>
					{/if}
				</div>
			</div>
		{:else if started}
			<div
				class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[#b7e4c7] bg-[#eefaf2] px-4 py-3 text-[13px]"
			>
				<span class="flex items-center gap-2">
					<Check class="size-4 text-success-ink" aria-hidden="true" />
					<span>
						<b class="font-semibold">{m.vai_approved()}</b>
						{m.vai_by_at({
							users: approvers.join(', ') || '–',
							time: lastApproval ? clockTime(lastApproval) : '–'
						})}
					</span>
				</span>
				<span class="text-ink-muted">
					{a.fourEyes ? m.vai_four_eyes_done() : m.vai_four_eyes_not_needed()}
				</span>
			</div>
			{#if plan.pr}
				<section class="overflow-hidden rounded-xl border border-line-strong bg-card">
					<div class="flex items-start gap-3 px-4 py-3.5">
						<GitPullRequest class="mt-0.5 size-5 flex-none text-[#16a34a]" aria-hidden="true" />
						<div class="flex min-w-0 flex-1 flex-col gap-0.5">
							<b class="text-sm">{m.vai_pr_created({ n: plan.pr.number })}</b>
							<a
								href={plan.pr.url}
								target="_blank"
								rel="noopener noreferrer"
								class="flex items-center gap-1.5 text-[13px] break-all text-brand-blue hover:underline"
							>
								{shortUrl(plan.pr.url)}<ExternalLink
									class="size-3.5 flex-none"
									aria-hidden="true"
								/>
							</a>
						</div>
						<span class="vt-bd bg-[#e7f6ec] text-[#166534]">
							{plan.pr.state === 'open' ? m.vai_pr_open() : plan.pr.state}
						</span>
					</div>
					<div
						class="flex flex-wrap gap-x-5 gap-y-1 border-t border-line bg-[#f8fafc] px-4 py-2.5 text-xs text-ink-muted"
					>
						<span>{m.vai_branch()} <span class="font-mono">{plan.branch}</span></span>
						<span>
							{plan.pr.changedFiles === 1
								? m.vai_files_one()
								: m.vai_files({ count: plan.pr.changedFiles })}
						</span>
					</div>
				</section>
			{:else if a.status === 'approved'}
				<div class="flex items-center gap-2 text-[13px] text-ink-muted">
					<Spinner label={m.vai_running()} />
				</div>
			{:else if a.status === 'failed'}
				<div
					class="rounded-xl border border-[#f4c7c3] bg-[#fef3f2] px-4 py-3 text-[13px] text-danger-ink"
				>
					<b class="font-semibold">{approvalStatusLabel(a.status)}:</b>
					<span class="break-words">{a.error}</span>
				</div>
			{/if}
		{:else}
			<div class="flex flex-wrap items-center gap-2 text-[13px] text-ink-muted">
				<StatusChip tone={approvalStatusTone(a.status)} label={approvalStatusLabel(a.status)} />
				<a href={approvalHref(a.id)} class="text-brand-blue hover:underline">{m.vai_details()}</a>
			</div>
		{/if}
	</div>
{/if}
