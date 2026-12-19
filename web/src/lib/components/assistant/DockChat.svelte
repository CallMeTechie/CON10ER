<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { ArrowRight, Check, Eye, Layers, ShieldCheck, Sparkles, X } from '@lucide/svelte';
	import { tick } from 'svelte';
	import AssistantPlanCard from '../AssistantPlanCard.svelte';
	import HandbookSources from '../HandbookSources.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import AssistantIcon from '../icons/AssistantIcon.svelte';
	import {
		approvalHref,
		assistantUsage,
		type ApprovalRequest,
		type PlanStep
	} from '#lib/approvals.svelte.ts';
	import { inlineMarkdown, textBlocks, type ToolCall } from '#lib/assistantchat.ts';
	import {
		assistantChanges,
		assistantDock,
		contextKey,
		pageContext,
		suggestionsFor,
		targetContext,
		type ContextItem
	} from '#lib/assistantdock.svelte.ts';
	import { dockChat } from '#lib/assistantdockchat.svelte.ts';
	import { breadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { citations, handbookHref, splitCitations } from '#lib/handbook.ts';
	import { session } from '#lib/session.svelte.ts';
	import { assistantState } from '#lib/shell.svelte.ts';
	import { clockTime } from '#lib/approvals.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';

	let text = $state('');
	let input: HTMLTextAreaElement | undefined = $state();
	let pane: HTMLDivElement | undefined = $state();
	let now = $state(Date.now());
	/** A plan the person wants changed: the next message replaces it. */
	let adjusting = $state<ApprovalRequest | undefined>();

	const status = $derived(assistantState.status);
	const ready = $derived(!!status?.enabled && !!status?.chatConfigured);
	const ctx = $derived(
		pageContext(
			page.url.pathname,
			page.url.searchParams,
			breadcrumbs.all.map((c) => c.label)
		)
	);
	const active = $derived(dockChat.activePlan);
	/** Page context plus the object the open plan works on (when it is another one). */
	const chips = $derived.by(() => {
		const out: ContextItem[] = [...ctx.items];
		const t = active?.steps.find((s) => s.target)?.target;
		const extra = t ? targetContext(t) : undefined;
		if (extra && !out.some((c) => c.kind === extra.kind && c.id === extra.id)) out.push(extra);
		return out.filter((c) => !assistantDock.removed.includes(contextKey(c)));
	});
	const suggestions = $derived(active ? [] : suggestionsFor(ctx.kind));
	const turns = $derived(dockChat.turns);

	// Removed chips come back on the next page.
	let lastPath = '';
	$effect(() => {
		const p = page.url.pathname;
		if (p !== lastPath) {
			lastPath = p;
			assistantDock.removed = [];
		}
	});

	$effect(() => {
		void dockChat.load(assistantDock.conversationId);
	});
	$effect(() => {
		void assistantUsage.refresh();
		const clock = setInterval(() => (now = Date.now()), 1000);
		return () => clearInterval(clock);
	});
	// Running plans are followed closely, waiting ones now and then.
	$effect(() => {
		const fast = dockChat.activePlan?.status === 'approved';
		const t = setInterval(
			() => {
				if (document.visibilityState === 'visible' && !dockChat.sending)
					void dockChat.refreshPlans();
			},
			fast ? 1500 : 5000
		);
		return () => clearInterval(t);
	});
	// Text handed over from elsewhere (help tab, other pages).
	$effect(() => {
		if (!assistantDock.draft) return;
		text = assistantDock.draft;
		assistantDock.draft = '';
		void tick().then(() => input?.focus());
	});

	let lastCount = 0;
	$effect(() => {
		const n = turns.length + (dockChat.pendingText ? 1 : 0);
		if (n !== lastCount) {
			lastCount = n;
			void tick().then(() => {
				if (pane) pane.scrollTop = pane.scrollHeight;
			});
		}
	});

	async function send(msg: string) {
		if (!msg.trim() || dockChat.sending) return;
		const replace = adjusting;
		adjusting = undefined;
		text = '';
		const ok = await dockChat.send(msg, chips);
		if (!ok) text = msg;
		else if (replace && replace.status === 'pending') void dockChat.cancel(replace);
	}

	function submit(e: SubmitEvent) {
		e.preventDefault();
		void send(text);
	}

	function onKey(e: KeyboardEvent) {
		if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
			e.preventDefault();
			(e.currentTarget as HTMLTextAreaElement).form?.requestSubmit();
		}
	}

	function adjust(a: ApprovalRequest) {
		adjusting = a;
		text = m.dock_adjust_prefix();
		void tick().then(() => input?.focus());
	}

	/** "Zeig mir": open the page of the change and highlight it. */
	async function showMe(a: ApprovalRequest, s: PlanStep) {
		const t = s.target;
		if (!t?.href) return;
		const href =
			t.kind === 'stack' && t.section === 'compose'
				? `/stacks/${encodeURIComponent(t.id)}`
				: t.href;
		if (page.url.pathname + page.url.search !== href) await goto(href);
		assistantChanges.emit({ target: t, step: s, approvalId: a.id, reveal: true });
	}

	const turnRefs = (t: (typeof turns)[number]) =>
		t.kind === 'assistant'
			? citations(t.segments.flatMap((s) => (s.kind === 'text' ? [s.text] : [])))
			: [];
	const chipText = (c: ToolCall) => {
		const i = c.input as Record<string, unknown>;
		const arg = [i['entry'], i['name'], i['containerId'], i['query'], i['stackId']].find(
			(v) => typeof v === 'string' && v
		);
		return arg ? `${c.name} ${String(arg)}` : c.name;
	};
	const userMsgContext = (seq: number) => {
		const msg = dockChat.current?.messages.find((mm) => mm.seq === seq);
		return msg;
	};
	const usage = $derived(assistantUsage.usage);
	const meta = $derived(
		[
			session.user
				? m.dock_as_user({ user: session.user.displayName || session.user.username })
				: '',
			session.user ? roleLabel(session.user.role) : '',
			usage ? m.dock_actions_today({ used: usage.used, limit: usage.limit }) : ''
		]
			.filter(Boolean)
			.join(' · ')
	);
	const continuation = (a: ApprovalRequest) =>
		a.continuationId ? dockChat.plans[a.continuationId] : undefined;
</script>

{#snippet md(text: string)}{#each inlineMarkdown(text) as p, i (i)}{#if p.kind === 'bold'}<b
				class="font-semibold"
			>
				{p.text}
			</b>{:else if p.kind === 'italic'}<i>{p.text}</i>{:else if p.kind === 'code'}<code
				class="rounded border border-line bg-page px-1 font-mono text-[12px]"
			>
				{p.text}
			</code>{:else}{p.text}{/if}{/each}{/snippet}
{#snippet rich(
	text: string,
	refs: string[]
)}{#each splitCitations(text, refs) as c, i (i)}{#if c.kind === 'cite'}<a
				href={handbookHref(c.ref)}
				class="mx-0.5 inline-grid h-[18px] min-w-[18px] place-items-center rounded bg-select px-1 align-[1px] text-[11px] leading-none font-bold text-brand-blue"
				aria-label={m.hb_source_n({ n: c.n })}
			>
				{c.n}
			</a>{:else}{@render md(c.text)}{/if}{/each}{/snippet}

{#snippet plan(a: ApprovalRequest)}
	<AssistantPlanCard
		approval={a}
		{now}
		dock
		busy={dockChat.acting === a.id}
		ondecide={(approve, opts) => void dockChat.decide(a, approve, opts)}
		oncancel={() => void dockChat.cancel(a)}
		onupdated={(n) => dockChat.set(n)}
		onadjust={() => adjust(a)}
		onpause={() => void dockChat.pause(a)}
		onundo={() => void dockChat.undo(a)}
		onshow={(s) => void showMe(a, s)}
	/>
{/snippet}

<div class="flex items-center gap-2.5 border-b border-line-soft px-4 py-2">
	<span
		class="grid size-7 flex-none place-items-center rounded-[9px] bg-gradient-to-br from-brand-blue to-brand-cyan"
		aria-hidden="true"
	>
		<Sparkles class="size-4 text-white" />
	</span>
	<div class="flex min-w-0 flex-1 flex-col">
		<b class="truncate text-[13.5px] font-semibold" data-testid="dock-title">
			{dockChat.current?.title || m.asst_conversation_new()}
		</b>
		<span class="truncate text-xs text-ink-muted">{meta}</span>
	</div>
</div>

{#if chips.length}
	<div
		class="flex items-center gap-2 overflow-hidden border-b border-line-soft bg-[#fafbfd] px-4 py-2"
		data-testid="dock-context"
	>
		<span class="text-xs font-semibold text-ink-muted">{m.dock_context()}</span>
		<ul class="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
			{#each chips as c (contextKey(c))}
				<li
					class="inline-flex h-[26px] max-w-full min-w-0 items-center gap-1.5 rounded-[7px] border border-[#9db7e3] bg-[#eaf1fc] pr-1 pl-2 text-[12.5px] font-semibold whitespace-nowrap text-brand-blue"
					data-testid="dock-context-chip"
				>
					<Layers class="size-3.5 flex-none" aria-hidden="true" />
					<span class="truncate">{c.label}</span>
					<button
						type="button"
						class="grid size-4 flex-none place-items-center rounded hover:bg-white"
						aria-label={m.dock_context_remove({ label: c.label })}
						onclick={() => (assistantDock.removed = [...assistantDock.removed, contextKey(c)])}
					>
						<X class="size-3" aria-hidden="true" />
					</button>
				</li>
			{/each}
		</ul>
		<span class="flex-none text-ink-faint" title={m.dock_context_sees()}>
			<Eye class="size-3.5" aria-hidden="true" />
			<span class="sr-only">{m.dock_context_sees()}</span>
		</span>
	</div>
{/if}

<div
	bind:this={pane}
	class="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto px-4 py-3.5"
	role="log"
	aria-live="polite"
	data-testid="dock-log"
>
	{#if status && !status.enabled}
		<Notice kind="error" title={m.ai_killswitch_banner()}>{m.ai_chat_disabled_text()}</Notice>
	{:else if status && !status.chatConfigured}
		<Notice kind="info" title={m.ai_chat_setup_title()}>{m.ai_chat_setup_text()}</Notice>
	{/if}
	{#if dockChat.loading && !dockChat.current}
		<div class="m-auto"><Spinner label={m.common_loading()} /></div>
	{:else if turns.length === 0 && !dockChat.pendingText}
		<div
			class="m-auto flex max-w-xs flex-col items-center gap-2 text-center text-[13px] text-ink-muted"
		>
			<AssistantIcon class="size-8 text-brand-blue" />
			<p>{m.dock_empty()}</p>
		</div>
	{:else}
		{#each turns as turn (turn.key)}
			{#if turn.kind === 'user'}
				{@const msg = userMsgContext(Number(turn.key.slice(1).split('-')[0]))}
				{#if msg?.context?.length}
					<div class="flex items-center gap-2 text-xs whitespace-nowrap text-ink-faint">
						<span class="h-px flex-1 bg-line"></span>
						{clockTime(msg.createdAt)} · {m.dock_on_page({ page: msg.context[0]?.label ?? '' })}
						<span class="h-px flex-1 bg-line"></span>
					</div>
				{/if}
				<div
					class="max-w-[82%] self-end rounded-[14px_14px_4px_14px] bg-brand-blue px-3.5 py-2.5 text-[13.5px] leading-normal break-words whitespace-pre-wrap text-white"
				>
					{turn.text}
				</div>
			{:else}
				{@const refs = turnRefs(turn)}
				<div class="flex flex-col gap-2.5">
					{#each turn.segments as seg, i (i)}
						{#if seg.kind === 'text'}
							<div
								class="flex flex-col gap-2 text-[13.5px] leading-[1.58] break-words"
								data-testid="dock-text"
							>
								{#each textBlocks(seg.text) as b, bi (bi)}
									{#if b.kind === 'ol'}
										<ol class="flex list-decimal flex-col gap-1 pl-5">
											{#each b.items as item, ii (ii)}<li>{@render rich(item, refs)}</li>{/each}
										</ol>
									{:else}
										<p class="whitespace-pre-wrap">{@render rich(b.text, refs)}</p>
									{/if}
								{/each}
							</div>
						{:else if seg.kind === 'tools'}
							<div class="flex flex-wrap gap-1.5">
								{#each seg.calls as c (c.id)}
									<span
										class="inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 font-mono text-xs {c.isError
											? 'border-[#f5c2c0] bg-chip-error text-danger-ink'
											: 'border-line-soft bg-[#f8fafc] text-ink-muted'}"
										data-testid="dock-tool"
										title={c.isError ? c.output : undefined}
									>
										{#if !c.isError}<Check
												class="size-3 text-success-ink"
												aria-hidden="true"
											/>{/if}
										{chipText(c)}
									</span>
								{/each}
							</div>
						{:else}
							{@const a = dockChat.plans[seg.approvalId]}
							{#if a}
								{@render plan(a)}
								{@const rest = continuation(a)}
								{#if rest}{@render plan(rest)}{/if}
							{:else}
								<a
									href={approvalHref(seg.approvalId)}
									class="rounded-xl border border-line-strong px-4 py-3 text-sm text-brand-blue hover:underline"
								>
									{m.ai_chat_approval_card()}
								</a>
							{/if}
						{/if}
					{/each}
					{#if refs.length}<HandbookSources {refs} />{/if}
				</div>
			{/if}
		{/each}
		{#if dockChat.pendingText}
			<div
				class="max-w-[82%] self-end rounded-[14px_14px_4px_14px] bg-brand-blue px-3.5 py-2.5 text-[13.5px] break-words whitespace-pre-wrap text-white opacity-70"
			>
				{dockChat.pendingText}
			</div>
			<div><Spinner label={m.ai_chat_thinking()} /></div>
		{/if}
	{/if}
</div>

{#if ready && suggestions.length}
	<div
		class="flex gap-1.5 overflow-x-auto border-t border-line-soft px-4 pt-2 pb-2.5"
		data-testid="dock-suggestions"
	>
		{#each suggestions as s (s)}
			<button
				type="button"
				class="inline-flex h-7 flex-none items-center gap-1.5 rounded-full border border-[#d5dbe6] bg-white px-2.5 text-[12.5px] font-medium whitespace-nowrap hover:bg-page"
				disabled={dockChat.sending}
				onclick={() => void send(s)}
			>
				<Sparkles class="size-3 text-brand-blue" aria-hidden="true" />{s}
			</button>
		{/each}
	</div>
{/if}

<div
	class="flex flex-col gap-1.5 px-4 pt-2 pb-3 {suggestions.length && ready
		? ''
		: 'border-t border-line-soft'}"
>
	{#if adjusting}
		<div class="flex items-center justify-between gap-2 text-xs text-ink-muted">
			<span>{m.dock_adjust_hint({ title: adjusting.title })}</span>
			<button
				type="button"
				class="font-semibold text-brand-blue"
				onclick={() => (adjusting = undefined)}
			>
				{m.common_cancel()}
			</button>
		</div>
	{/if}
	<form
		class="flex items-end gap-2 rounded-[10px] border border-[#c9d4e8] bg-white py-2 pr-2 pl-3 focus-within:border-brand-blue"
		onsubmit={submit}
	>
		<label class="sr-only" for="dock-input">{m.ai_chat_input_label()}</label>
		<textarea
			id="dock-input"
			bind:this={input}
			class="max-h-32 min-h-8 flex-1 resize-none bg-transparent py-1 text-[13.5px] outline-none placeholder:text-ink-faint"
			rows="1"
			maxlength="16000"
			placeholder={m.dock_placeholder()}
			disabled={!ready || dockChat.sending}
			bind:value={text}
			onkeydown={onKey}
			data-testid="dock-input"></textarea>
		<button
			type="submit"
			class="btn btn-primary size-[34px] p-0"
			disabled={!ready || dockChat.sending || !text.trim()}
			aria-label={m.ai_chat_send()}
			title={m.ai_chat_send()}
			data-testid="dock-send"
		>
			<ArrowRight class="size-4" aria-hidden="true" />
		</button>
	</form>
	<span class="flex items-center gap-1.5 text-[11.5px] text-ink-muted">
		<ShieldCheck class="size-3.5" aria-hidden="true" />{m.dock_note()}
	</span>
</div>
