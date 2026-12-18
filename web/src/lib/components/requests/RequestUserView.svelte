<script lang="ts">
	import { Check, RotateCcw } from '@lucide/svelte';
	import RequestThread from './RequestThread.svelte';
	import StatusBadge from './StatusBadge.svelte';
	import Notice from '../Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import type { SupportRequest } from '#lib/supportrequests.ts';

	// A request as the person who asked sees it (0.6.0): the answers, who handed it on, and a
	// reply box. Internal notes and what went along with a hand-over never arrive here.
	let { request, onchange }: { request: SupportRequest; onchange: (r?: SupportRequest) => void } =
		$props();

	let text = $state('');
	let busy = $state(false);
	let failure = $state('');

	async function reply(e: SubmitEvent) {
		e.preventDefault();
		if (!text.trim()) return;
		busy = true;
		failure = '';
		try {
			const r = await call(
				api.POST('/support/requests/{number}/messages', {
					params: { path: { number: String(request.number) } },
					body: { kind: 'reply', text: text.trim() }
				})
			);
			text = '';
			onchange(r);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
	async function status(s: 'done' | 'open') {
		busy = true;
		try {
			await call(
				api.POST('/support/requests/{number}/status', {
					params: { path: { number: String(request.number) } },
					body: { status: s }
				})
			);
			onchange();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<section class="card overflow-hidden">
	<div class="flex flex-col gap-2 border-b border-line-soft px-[22px] py-4">
		<div class="flex flex-wrap items-center justify-between gap-2">
			<span class="flex flex-wrap items-center gap-2.5">
				<span class="font-mono text-[13px] text-ink-faint">#{request.number}</span>
				<StatusBadge status={request.status} />
				{#if request.status === 'vendor' && request.escalatedBy}
					<span class="text-xs text-ink-faint">
						{m.sr06_escalated_by({ org: request.escalatedBy })}
					</span>
				{/if}
			</span>
			{#if request.actions.close}
				<button
					type="button"
					class="btn btn-neutral btn-sm"
					disabled={busy}
					onclick={() => status('done')}
				>
					<Check class="size-3.5 text-[#15803d]" strokeWidth={2.6} aria-hidden="true" />
					{m.sr06_solved()}
				</button>
			{:else if request.actions.reopen}
				<button
					type="button"
					class="btn btn-neutral btn-sm"
					disabled={busy}
					onclick={() => status('open')}
				>
					<RotateCcw class="size-3.5" aria-hidden="true" />{m.sr06_reopen()}
				</button>
			{/if}
		</div>
		<h2 class="font-display text-xl font-bold">{request.subject}</h2>
	</div>
	<div class="bg-[#fafbfd] px-[22px] py-4">
		<RequestThread {request} mode="user" />
	</div>
	{#if request.actions.reply}
		<form class="flex gap-2.5 border-t border-line-soft px-[22px] py-4" onsubmit={reply}>
			<input
				class="input flex-1"
				placeholder={m.sr06_reply_ph()}
				aria-label={m.sr06_reply()}
				bind:value={text}
				maxlength="20000"
			/>
			<button type="submit" class="btn btn-primary" disabled={busy || !text.trim()}>
				{m.sr06_reply()}
			</button>
		</form>
	{/if}
	{#if failure}<div class="px-[22px] pb-4"><Notice kind="error">{failure}</Notice></div>{/if}
</section>
