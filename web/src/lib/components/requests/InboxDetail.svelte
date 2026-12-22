<script lang="ts">
	import { Eye, Headset, Mail, Pencil, Send } from '@lucide/svelte';
	import EscalatePanel from './EscalatePanel.svelte';
	import RequestThread from './RequestThread.svelte';
	import StatusBadge from './StatusBadge.svelte';
	import LevelIcon from '../settings/LevelIcon.svelte';
	import Notice from '../Notice.svelte';
	import ViewAsDialog from '../viewas/ViewAsDialog.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { LEVELS } from '#lib/settings-nav.ts';
	import {
		levelColour,
		refText,
		urgencyLabel,
		type SupportPathStep,
		type SupportRequest,
		type SupportRequestMessage,
		type VendorSupport
	} from '#lib/supportrequests.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * A request in the Support-Eingang (0.6.0): where it is, its way, the thread as this level
	 * sees it, and what this level can do: answer, write an internal note, take over the view
	 * of the person, hand it on (up or back) and, for the operator, hand it to the vendor.
	 */
	let {
		request: r,
		vendor,
		onchange
	}: {
		request: SupportRequest;
		vendor?: VendorSupport;
		onchange: (r?: SupportRequest) => void;
	} = $props();

	type Compose = 'reply' | 'note' | 'vendor' | 'forward' | 'return';
	let compose = $state<Compose | undefined>();
	let escalating = $state(false);
	let text = $state('');
	let notify = $state(true);
	let shareNotes = $state<string[]>([]);
	let busy = $state(false);
	let failure = $state('');
	let viewOpen = $state(false);

	const acting = $derived(
		r.viewerLevels.includes(r.level === 'vendor' ? 'server' : r.level)
			? r.level === 'vendor'
				? 'server'
				: r.level
			: r.viewerLevel
	);
	const lv = $derived(LEVELS[levelColour(acting)]);
	const ownNotes = $derived(r.messages.filter((x) => x.kind === 'note' && x.level === r.level));
	const nr = $derived(String(r.number));

	function stepName(s: SupportPathStep): string {
		if (s.you) return m.sr06_you_small();
		if (s.level === 'vendor') return r.escalation || r.level === 'vendor' ? 'CON10ER' : 'CON10ER?';
		if (s.passed || s.level === 'user') return s.people[0] ?? s.name;
		if (s.level === 'tenant') return m.sr06_admins_of({ tenant: s.name });
		if (s.level === 'server') return meCloud() ? m.cloud_sr06_operator() : m.sr06_operator();
		return s.name;
	}
	function targetName(s: SupportPathStep): string {
		return s.level === 'server'
			? meCloud()
				? m.cloud_sr06_operator()
				: m.sr06_operator()
			: s.name;
	}

	function open(c: Compose) {
		compose = compose === c ? undefined : c;
		escalating = false;
		text = '';
		failure = '';
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!text.trim() || !compose) return;
		busy = true;
		failure = '';
		try {
			let out: SupportRequest;
			if (compose === 'forward' || compose === 'return') {
				out = await call(
					api.POST('/support/requests/{number}/forward', {
						params: { path: { number: nr } },
						body: {
							direction: compose === 'forward' ? 'up' : 'down',
							text: text.trim(),
							noteIds: compose === 'forward' ? shareNotes : [],
							notify
						}
					})
				);
				toasts.success(m.sr06_forwarded_ok());
			} else {
				out = await call(
					api.POST('/support/requests/{number}/messages', {
						params: { path: { number: nr } },
						body: { kind: compose, text: text.trim() }
					})
				);
			}
			compose = undefined;
			text = '';
			shareNotes = [];
			onchange(out);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
	async function setStatus(s: 'done' | 'open') {
		busy = true;
		try {
			await call(
				api.POST('/support/requests/{number}/status', {
					params: { path: { number: nr } },
					body: { status: s }
				})
			);
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}
	async function release(msg: SupportRequestMessage) {
		try {
			onchange(
				await call(
					api.POST('/support/requests/{number}/messages/{messageId}/release', {
						params: { path: { number: nr, messageId: msg.id } }
					})
				)
			);
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}
	const composeLabel = $derived(
		{
			reply: m.sr06_c_reply({ name: r.requesterName }),
			note: m.sr06_c_note(),
			vendor: m.sr06_c_vendor(),
			forward: r.actions.forwardTo
				? m.sr06_c_forward({ target: targetName(r.actions.forwardTo) })
				: '',
			return: r.actions.returnTo ? m.sr06_c_return({ target: targetName(r.actions.returnTo) }) : ''
		}[compose ?? 'reply']
	);
	const viewButton = $derived(
		acting === 'server'
			? 'border-lv-server-line bg-lv-server-bg text-lv-server'
			: acting === 'provider'
				? 'border-lv-provider-line bg-lv-provider-bg text-lv-provider'
				: 'border-lv-tenant-line bg-lv-tenant-bg text-lv-tenant'
	);
</script>

<div class="flex min-w-0 flex-1 flex-col gap-3.5">
	<section class="card flex flex-col gap-2.5 border-t-[3px]! px-5 py-4 {lv.top}">
		<div class="flex flex-col gap-1.5">
			<span class="flex flex-wrap items-center gap-2.5">
				<span class="font-mono text-[13px] text-ink-faint">#{r.number}</span>
				{#if r.level !== 'vendor'}
					<span
						class="inline-flex items-center gap-[7px] rounded-full border py-1 pr-2.5 pl-1.5 text-[12.5px] font-semibold {LEVELS[
							levelColour(r.level)
						].bg} {LEVELS[levelColour(r.level)].line} {LEVELS[levelColour(r.level)].text}"
					>
						<LevelIcon level={levelColour(r.level)} size="sm" />
						{r.viewerLevels.includes(r.level)
							? m.sr06_to_you_as({
									level: {
										tenant: m.sr06_as_tenant(),
										provider: m.sr06_as_provider(),
										server: m.sr06_as_server(),
										user: '',
										vendor: ''
									}[r.level]
								})
							: m.sr06_at_level({
									level: stepName(r.path.find((p) => p.level === r.level) ?? r.path[0]!)
								})}
					</span>
				{/if}
				<StatusBadge status={r.status} />
				<span class="inline-flex items-center gap-1.5 text-xs font-semibold text-ink-muted">
					<span
						class="size-2 rounded-full {r.urgency === 'high'
							? 'bg-danger-strong'
							: r.urgency === 'low'
								? 'bg-dot-ok'
								: 'bg-dot-neutral'}"
						aria-hidden="true"
					></span>
					{urgencyLabel(r.urgency)}
				</span>
			</span>
			<h2 class="font-display text-xl font-bold">{r.subject}</h2>
			<span class="text-[13px] text-ink-muted">
				{[
					r.tenantName,
					r.requesterName,
					r.refs.length ? `${m.sr06_concerns()}: ${r.refs.map(refText).join(', ')}` : ''
				]
					.filter(Boolean)
					.join(' · ')}
			</span>
		</div>
		<ol class="flex flex-wrap items-center gap-1.5" aria-label={m.sr06_path()}>
			{#each r.path as s, i (s.level)}
				{@const sl = LEVELS[levelColour(s.level)]}
				{@const dim = s.level === 'vendor' && !s.current && !s.passed}
				{#if i > 0}<li class="text-ink-faint" aria-hidden="true">→</li>{/if}
				<li
					class="flex items-center gap-1.5 text-xs font-semibold {dim ? 'text-[#98a2b3]' : sl.text}"
				>
					<LevelIcon level={levelColour(s.level)} size="sm" muted={dim} />
					{stepName(s)}
				</li>
			{/each}
		</ol>
		<div class="flex flex-wrap items-center gap-2 pt-1">
			{#if r.actions.reply}
				<button type="button" class="btn btn-primary btn-sm" onclick={() => open('reply')}>
					<Mail class="size-4" aria-hidden="true" />{m.sr06_reply()}
				</button>
			{/if}
			{#if r.actions.note}
				<button
					type="button"
					class="btn btn-sm border border-[#f3d58a] bg-[#fffbeb] text-[#92400e]"
					onclick={() => open('note')}
				>
					<Pencil class="size-4" aria-hidden="true" />{m.sr06_note()}
				</button>
			{/if}
			{#if r.actions.takeOver}
				<button
					type="button"
					class="btn btn-sm border {viewButton}"
					onclick={() => (viewOpen = true)}
				>
					<Eye class="size-4" aria-hidden="true" />{m.sr06_take_over({
						name: r.actions.takeOver.userName
					})}
				</button>
			{/if}
			{#if r.actions.forwardTo}
				<button type="button" class="btn btn-secondary btn-sm" onclick={() => open('forward')}>
					<Send class="size-4" aria-hidden="true" />{m.sr06_forward_to({
						target: targetName(r.actions.forwardTo)
					})}
				</button>
			{/if}
			{#if r.actions.escalate}
				<button
					type="button"
					class="btn btn-sm border border-lv-vendor bg-lv-vendor text-white shadow-[0_0_0_3px_var(--color-lv-vendor-line)]"
					onclick={() => {
						compose = undefined;
						escalating = !escalating;
					}}
				>
					<Headset class="size-4" aria-hidden="true" />{m.sr06_escalate()}
				</button>
			{/if}
			{#if r.actions.followUp}
				<button
					type="button"
					class="btn btn-sm border border-lv-vendor-line bg-lv-vendor-bg text-lv-vendor"
					onclick={() => open('vendor')}
				>
					<Headset class="size-4" aria-hidden="true" />{m.sr06_c_vendor()}
				</button>
			{/if}
			<span class="ml-auto flex gap-2">
				{#if r.actions.returnTo}
					<button type="button" class="btn btn-neutral btn-sm" onclick={() => open('return')}>
						{m.sr06_return_to({ target: targetName(r.actions.returnTo) })}
					</button>
				{/if}
				{#if r.actions.close}
					<button
						type="button"
						class="btn btn-neutral btn-sm"
						disabled={busy}
						onclick={() => setStatus('done')}
					>
						{m.sr06_mark_done()}
					</button>
				{:else if r.actions.reopen}
					<button
						type="button"
						class="btn btn-neutral btn-sm"
						disabled={busy}
						onclick={() => setStatus('open')}
					>
						{m.sr06_reopen()}
					</button>
				{/if}
			</span>
		</div>
		{#if r.escalation && (r.escalation.error || r.escalation.state === 'pending')}
			<Notice kind={r.escalation.state === 'failed' ? 'error' : 'warning'}>
				{r.escalation.state === 'pending' ? m.sr06_esc_pending() : ''}
				{r.escalation.error ?? ''}
			</Notice>
		{/if}
		{#if compose}
			<form class="flex flex-col gap-2 border-t border-line-soft pt-3" onsubmit={submit}>
				<span class="text-xs font-semibold text-ink-muted">{composeLabel}</span>
				<textarea
					class="input h-auto! min-h-20 rounded-[10px] px-3.5 py-3 text-[13.5px] leading-relaxed {compose ===
					'note'
						? 'border-[#f3d58a] bg-[#fffbeb]'
						: ''}"
					rows="3"
					maxlength="20000"
					bind:value={text}
					aria-label={composeLabel}></textarea>
				{#if compose === 'forward'}
					{#each ownNotes as n (n.id)}
						<label class="flex items-start gap-2 text-[13px]">
							<input
								type="checkbox"
								class="mt-0.5 size-4 accent-brand-blue"
								value={n.id}
								bind:group={shareNotes}
							/>
							<span>
								{m.sr06_with_note({ who: n.authorName })}
								<span class="text-ink-faint">„{n.text.slice(0, 80)}“</span>
							</span>
						</label>
					{/each}
					<label class="flex items-center gap-2 text-[13px]">
						<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={notify} />
						{m.sr06_notify_requester({ name: r.requesterName })}
					</label>
					<span class="text-xs text-ink-faint">{m.sr06_forward_hint()}</span>
				{/if}
				{#if failure}<Notice kind="error">{failure}</Notice>{/if}
				<div class="flex gap-2">
					<button type="submit" class="btn btn-primary btn-sm" disabled={busy || !text.trim()}>
						{compose === 'note'
							? m.sr06_save_note()
							: compose === 'forward' || compose === 'return'
								? m.sr06_hand_on()
								: m.sr06_send_short()}
					</button>
					<button
						type="button"
						class="btn btn-neutral btn-sm"
						onclick={() => (compose = undefined)}
					>
						{m.common_cancel()}
					</button>
				</div>
			</form>
		{/if}
	</section>

	<RequestThread request={r} mode="admin" onrelease={release} />

	{#if escalating && vendor}
		<EscalatePanel
			request={r}
			{vendor}
			oncancel={() => (escalating = false)}
			ondone={(out) => {
				escalating = false;
				onchange(out);
			}}
		/>
	{/if}
</div>

{#if r.actions.takeOver}
	<ViewAsDialog
		bind:open={viewOpen}
		tenantId={r.actions.takeOver.tenantId}
		tenantName={r.actions.takeOver.tenantName}
		userId={r.actions.takeOver.userId}
		reason={m.sr06_view_reason({ number: r.number })}
	/>
{/if}
