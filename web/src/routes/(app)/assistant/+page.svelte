<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Bot, ClipboardCheck, MessageSquarePlus, Send, Trash2, Wrench } from '@lucide/svelte';
	import { tick } from 'svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		approvalHref,
		approvalSummary,
		type AssistantStatus,
		type ChatBlock,
		type ChatMessage,
		type Conversation,
		type ConversationDetail
	} from '#lib/approvals.svelte.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let status = $state<AssistantStatus | undefined>();
	let conversations = $state<Conversation[] | undefined>();
	let current = $state<ConversationDetail | undefined>();
	let failure = $state('');
	let text = $state('');
	let sending = $state(false);
	let pendingText = $state('');
	let deleteOpen = $state(false);
	let pane: HTMLDivElement | undefined = $state();

	const selected = $derived(page.url.searchParams.get('c') ?? '');

	useBreadcrumbs(() => [{ label: m.ai_chat_title() }]);

	async function loadList() {
		try {
			[status, conversations] = await Promise.all([
				call(api.GET('/assistant/status')),
				call(api.GET('/assistant/conversations'))
			]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	async function loadConversation(id: string) {
		if (!id) {
			current = undefined;
			return;
		}
		try {
			current = await call(
				api.GET('/assistant/conversations/{conversationId}', {
					params: { path: { conversationId: id } }
				})
			);
			await scrollDown();
		} catch (err) {
			current = undefined;
			toasts.error(m.ai_chat_load_failed(), errorMessage(err));
		}
	}

	$effect(() => {
		void loadList();
	});
	$effect(() => {
		void loadConversation(selected);
	});

	async function scrollDown() {
		await tick();
		if (pane) pane.scrollTop = pane.scrollHeight;
	}

	function select(id: string) {
		const url = new URL(page.url.href);
		if (id) url.searchParams.set('c', id);
		else url.searchParams.delete('c');
		void goto(url, { shallow: true });
	}

	async function create(): Promise<string | undefined> {
		try {
			const c = await call(api.POST('/assistant/conversations', { body: {} }));
			conversations = [c, ...(conversations ?? [])];
			return c.id;
		} catch (err) {
			toasts.error(m.ai_chat_create_failed(), errorMessage(err));
		}
	}

	async function newConversation() {
		const id = await create();
		if (id) select(id);
	}

	async function send(e: SubmitEvent) {
		e.preventDefault();
		const msg = text.trim();
		if (!msg || sending) return;
		let id = current?.id ?? selected;
		if (!id) {
			id = (await create()) ?? '';
			if (!id) return;
			current = { id, title: '', createdAt: '', updatedAt: '', busy: false, messages: [] };
			select(id);
		}
		sending = true;
		pendingText = msg;
		text = '';
		await scrollDown();
		try {
			const added = await call(
				api.POST('/assistant/conversations/{conversationId}/messages', {
					params: { path: { conversationId: id } },
					body: { text: msg }
				})
			);
			if (current && current.id === id) current.messages = [...current.messages, ...added];
			if (added.some((mm) => mm.blocks.some((b) => b.approvalId))) void approvalSummary.refresh();
			void loadList();
		} catch (err) {
			text = msg;
			toasts.error(m.ai_chat_send_failed(), errorMessage(err));
			await loadConversation(id);
		} finally {
			sending = false;
			pendingText = '';
			await scrollDown();
		}
	}

	async function remove() {
		if (!current) return;
		try {
			await call(
				api.DELETE('/assistant/conversations/{conversationId}', {
					params: { path: { conversationId: current.id } }
				})
			);
			deleteOpen = false;
			conversations = conversations?.filter((c) => c.id !== current?.id);
			select('');
		} catch (err) {
			toasts.error(m.ai_chat_delete_failed(), errorMessage(err));
		}
	}

	function onKey(e: KeyboardEvent) {
		if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
			e.preventDefault();
			(e.currentTarget as HTMLTextAreaElement).form?.requestSubmit();
		}
	}

	/** User messages that only carry tool results are shown as tool cards, not as bubbles. */
	const isToolOnly = (msg: ChatMessage) =>
		msg.blocks.length > 0 && msg.blocks.every((b) => b.type === 'tool_result');
	const visibleBlocks = (msg: ChatMessage) => msg.blocks.filter((b) => b.type !== 'other');
	const json = (v: unknown) => JSON.stringify(v ?? {}, null, 2);
	const pretty = (s: string | undefined) => {
		try {
			return JSON.stringify(JSON.parse(s ?? ''), null, 2);
		} catch {
			return s ?? '';
		}
	};
	const ready = $derived(!!status?.enabled && !!status?.chatConfigured);
</script>

<svelte:head><title>{m.ai_chat_title()} · CON10ER</title></svelte:head>

{#snippet toolCard(b: ChatBlock)}
	{#if b.type === 'tool_use'}
		<div class="flex flex-col gap-1 rounded-lg border border-line bg-line-soft px-3 py-2 text-sm">
			<span class="flex items-center gap-2 font-medium">
				<Wrench class="size-4 text-ink-muted" aria-hidden="true" />
				{m.ai_chat_tool_call({ tool: b.toolName ?? '' })}
			</span>
			{#if b.input && Object.keys(b.input).length}
				<details>
					<summary class="cursor-pointer text-xs text-brand-blue">{m.ai_chat_tool_input()}</summary>
					<pre class="mt-1 overflow-auto font-mono text-[12px]">{json(b.input)}</pre>
				</details>
			{/if}
		</div>
	{:else if b.type === 'tool_result'}
		{#if b.approvalId}
			<a
				href={approvalHref(b.approvalId)}
				class="flex items-center gap-3 rounded-lg border-2 border-status-warning bg-chip-warn px-3 py-2.5 text-sm hover:underline"
				data-testid="chat-approval-card"
			>
				<ClipboardCheck class="size-5 shrink-0" aria-hidden="true" />
				<span class="flex flex-col">
					<span class="font-semibold">{m.ai_chat_approval_card()}</span>
					<span class="text-xs text-ink-muted">{m.ai_chat_approval_card_hint()}</span>
				</span>
			</a>
		{:else}
			<details
				class="rounded-lg border px-3 py-2 text-sm {b.isError
					? 'border-status-danger/50 bg-chip-error'
					: 'border-line bg-card'}"
			>
				<summary class="cursor-pointer text-xs font-medium text-ink-muted">
					{b.isError
						? m.ai_chat_tool_error({ tool: b.toolName ?? '' })
						: m.ai_chat_tool_result({ tool: b.toolName ?? '' })}
				</summary>
				<pre
					class="mt-1 max-h-72 overflow-auto font-mono text-[12px] break-all whitespace-pre-wrap">{pretty(
						b.output
					)}</pre>
			</details>
		{/if}
	{/if}
{/snippet}

<div class="flex flex-col gap-5">
	<PageHeader title={m.ai_chat_title()} subtitle={m.ai_chat_subtitle()}>
		{#snippet actions()}
			<button type="button" class="btn btn-secondary" onclick={newConversation}>
				<MessageSquarePlus class="size-4" aria-hidden="true" />{m.ai_chat_new()}
			</button>
		{/snippet}
	</PageHeader>

	{#if failure}
		<Notice kind="error" title={m.ai_chat_load_failed()}>{failure}</Notice>
	{/if}
	{#if status && !status.enabled}
		<Notice kind="error" title={m.ai_killswitch_banner()}>{m.ai_chat_disabled_text()}</Notice>
	{:else if status && !status.chatConfigured}
		<Notice kind="info" title={m.ai_chat_setup_title()}>
			{m.ai_chat_setup_text()}
			{#if session.can('assistant:manage')}
				<a href="/settings?tab=assistant" class="ml-1 font-semibold text-brand-blue underline">
					{m.ai_chat_setup_link()}
				</a>
			{/if}
		</Notice>
	{/if}

	<div class="grid min-h-[60vh] gap-4 lg:grid-cols-[260px_1fr]">
		<nav class="card flex flex-col gap-1 p-2" aria-label={m.ai_chat_conversations()}>
			{#if !conversations}
				<div class="p-3"><Spinner label={m.common_loading()} /></div>
			{:else if conversations.length === 0}
				<p class="p-3 text-sm text-ink-muted">{m.ai_chat_no_conversations()}</p>
			{:else}
				{#each conversations as c (c.id)}
					<button
						type="button"
						class="flex flex-col rounded-md px-3 py-2 text-left text-sm hover:bg-line-soft {c.id ===
						selected
							? 'bg-select font-semibold'
							: ''}"
						aria-current={c.id === selected ? 'page' : undefined}
						onclick={() => select(c.id)}
					>
						<span class="truncate">{c.title}</span>
						<span class="text-xs font-normal text-ink-faint" title={formatDateTime(c.updatedAt)}>
							{formatRelative(c.updatedAt)}
						</span>
					</button>
				{/each}
			{/if}
		</nav>

		<section class="card flex min-h-0 flex-col" aria-label={m.ai_chat_messages()}>
			{#if current}
				<div class="flex items-center justify-between gap-2 border-b border-line px-4 py-2">
					<span class="truncate text-sm font-semibold">{current.title}</span>
					<button
						type="button"
						class="btn btn-ghost h-8"
						aria-label={m.ai_chat_delete()}
						title={m.ai_chat_delete()}
						disabled={sending}
						onclick={() => (deleteOpen = true)}
					>
						<Trash2 class="size-4" aria-hidden="true" />
					</button>
				</div>
			{/if}
			<div
				bind:this={pane}
				class="flex max-h-[65vh] min-h-[40vh] flex-1 flex-col gap-3 overflow-y-auto p-4"
				role="log"
				aria-live="polite"
				data-testid="chat-log"
			>
				{#if !current || (current.messages.length === 0 && !pendingText)}
					<div
						class="m-auto flex max-w-md flex-col items-center gap-2 text-center text-sm text-ink-muted"
					>
						<Bot class="size-8" aria-hidden="true" />
						<p>{m.ai_chat_empty()}</p>
					</div>
				{:else}
					{#each current.messages as msg (msg.seq)}
						{#if msg.role === 'user' && !isToolOnly(msg)}
							{#each visibleBlocks(msg) as b, i (i)}
								{#if b.type === 'text'}
									<div
										class="ml-auto max-w-[80%] rounded-2xl rounded-br-sm bg-brand-blue px-4 py-2 text-sm break-words whitespace-pre-wrap text-white"
									>
										{b.text}
									</div>
								{:else}
									{@render toolCard(b)}
								{/if}
							{/each}
						{:else}
							{#each visibleBlocks(msg) as b, i (i)}
								{#if b.type === 'text'}
									<div
										class="mr-auto max-w-[85%] rounded-2xl rounded-bl-sm bg-line-soft px-4 py-2 text-sm break-words whitespace-pre-wrap"
										data-testid="chat-assistant-text"
									>
										{b.text}
									</div>
								{:else}
									<div class="mr-auto w-full max-w-[85%]">{@render toolCard(b)}</div>
								{/if}
							{/each}
						{/if}
					{/each}
					{#if pendingText}
						<div
							class="ml-auto max-w-[80%] rounded-2xl rounded-br-sm bg-brand-blue px-4 py-2 text-sm break-words whitespace-pre-wrap text-white opacity-70"
						>
							{pendingText}
						</div>
						<div class="mr-auto"><Spinner label={m.ai_chat_thinking()} /></div>
					{/if}
				{/if}
			</div>
			<form class="flex items-end gap-2 border-t border-line p-3" onsubmit={send}>
				<label class="sr-only" for="chat-input">{m.ai_chat_input_label()}</label>
				<textarea
					id="chat-input"
					class="input min-h-11 flex-1 resize-y"
					rows="2"
					maxlength="16000"
					placeholder={m.ai_chat_placeholder()}
					disabled={!ready || sending}
					bind:value={text}
					onkeydown={onKey}></textarea>
				<button type="submit" class="btn btn-primary" disabled={!ready || sending || !text.trim()}>
					<Send class="size-4" aria-hidden="true" />{m.ai_chat_send()}
				</button>
			</form>
		</section>
	</div>
	<p class="text-xs text-ink-faint">{m.ai_chat_footer()}</p>
</div>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.ai_chat_delete()}
	confirmLabel={m.ai_chat_delete()}
	danger
	onconfirm={remove}
>
	{m.ai_chat_delete_text()}
</ConfirmDialog>
