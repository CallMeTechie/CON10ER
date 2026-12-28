<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		BookOpen,
		Check,
		ChevronsRight,
		History,
		Maximize2,
		MessageSquare,
		MessageSquarePlus,
		Settings,
		Sparkles,
		X
	} from '@lucide/svelte';
	import Menu, { type MenuEntry } from '../Menu.svelte';
	import HelpArticle from '../help/HelpArticle.svelte';
	import AssistantIcon from '../icons/AssistantIcon.svelte';
	import DockChat from './DockChat.svelte';
	import AssistantChangeToast from './AssistantChangeToast.svelte';
	import AssistantQuickSettings from './AssistantQuickSettings.svelte';
	import { api, call } from '#lib/api/client.ts';
	import type { Conversation } from '#lib/approvals.svelte.ts';
	import { assistantAutonomy } from '#lib/assistantautonomy.svelte.ts';
	import { assistantDock, DOCK_MAX, DOCK_MIN } from '#lib/assistantdock.svelte.ts';
	import { dockChat } from '#lib/assistantdockchat.svelte.ts';
	import { helpPanel } from '#lib/helppanel.svelte.ts';
	import { helpForPath } from '#lib/help.ts';
	import { session } from '#lib/session.svelte.ts';
	import { formatRelative, m } from '#lib/i18n.ts';

	/**
	 * The dock over the right of every page (0.8.0): the assistant and the context
	 * help share it as tabs. It never changes the size of the page, which stays
	 * usable next to it. It keeps its conversation across pages, its width per
	 * user, and fits the window height (the content scrolls inside).
	 */
	const canAssistant = $derived(session.canAssistant);
	/** Remote support: the vendor's conversations live only in this session (no history page). */
	const vendor = $derived(!!session.vendorView);
	const fullPage = $derived(page.url.pathname.startsWith('/assistant'));
	const visible = $derived(
		assistantDock.open &&
			!fullPage &&
			(assistantDock.tab === 'help' ? !!helpPanel.ref : canAssistant)
	);

	$effect(() => {
		const u = session.user?.id;
		if (u) assistantDock.load(u);
		// Loaded once for the dock and the page of the assistant.
		if (u && canAssistant && !vendor) void assistantAutonomy.load(u);
	});
	// Without the assistant the dock only shows the help.
	$effect(() => {
		if (assistantDock.open && assistantDock.tab === 'assistant' && session.user && !canAssistant)
			assistantDock.close();
	});

	let conversations = $state<Conversation[]>([]);
	async function loadConversations() {
		try {
			conversations = await call(api.GET('/assistant/conversations'));
		} catch {
			conversations = [];
		}
	}

	$effect(() => {
		void dockChat.current?.id;
		if (visible && canAssistant) void loadConversations();
	});

	const history = $derived<MenuEntry[]>([
		{
			label: m.ai_chat_new(),
			icon: MessageSquarePlus,
			onselect: () => void dockChat.newConversation()
		},
		...(conversations.length ? ['separator' as const] : []),
		...conversations.slice(0, 12).map((c) => ({
			label: c.title,
			icon: c.id === dockChat.current?.id ? Check : MessageSquare,
			sub: formatRelative(c.updatedAt),
			onselect: () => assistantDock.setConversation(c.id)
		})),
		...(vendor
			? []
			: [
					'separator' as const,
					{
						label: m.dock_all_history(),
						icon: History,
						onselect: () => void goto('/assistant')
					}
				])
	]);

	// ---- resizing ----
	let dragging = $state(false);
	function startDrag(e: PointerEvent) {
		if (e.button !== 0) return;
		e.preventDefault();
		dragging = true;
		const el = e.currentTarget as HTMLElement;
		el.setPointerCapture(e.pointerId);
	}
	function onDrag(e: PointerEvent) {
		if (!dragging) return;
		assistantDock.setWidth(window.innerWidth - e.clientX);
	}
	function endDrag() {
		dragging = false;
	}
	function onGripKey(e: KeyboardEvent) {
		const step = e.shiftKey ? 40 : 16;
		if (e.key === 'ArrowLeft') assistantDock.setWidth(assistantDock.width + step);
		else if (e.key === 'ArrowRight') assistantDock.setWidth(assistantDock.width - step);
		else if (e.key === 'Home') assistantDock.setWidth(DOCK_MAX);
		else if (e.key === 'End') assistantDock.setWidth(DOCK_MIN);
		else return;
		e.preventDefault();
	}

	// Escape closes the dock, unless the person is typing in a field, editor or terminal of the page.
	$effect(() => {
		if (!visible) return;
		const onKey = (e: KeyboardEvent) => {
			if (e.key !== 'Escape' || e.defaultPrevented) return;
			// A dialog or an open menu closes first.
			if (document.querySelector('dialog:modal, :popover-open')) return;
			const t = e.target as HTMLElement | null;
			if (
				!t?.closest('#assistant-dock') &&
				t?.closest('input, textarea, select, [contenteditable="true"], .cm-editor, .xterm')
			)
				return;
			assistantDock.close();
		};
		window.addEventListener('keydown', onKey);
		return () => window.removeEventListener('keydown', onKey);
	});

	const pageHelp = $derived(helpForPath(page.url.pathname));
	function openHelp() {
		if (!helpPanel.ref && pageHelp) {
			helpPanel.ref = pageHelp;
			helpPanel.source = `page:${pageHelp}`;
		}
		assistantDock.show('help');
	}
	const helpHint = $derived(helpPanel.source.startsWith('page:') ? '' : m.dock_help_fits());
	const fullHref = $derived(
		dockChat.current ? `/assistant?c=${encodeURIComponent(dockChat.current.id)}` : '/assistant'
	);
	const iconBtn =
		'grid size-[30px] flex-none place-items-center rounded-[7px] border border-line bg-white text-ink-muted hover:bg-page';
	const planPip = $derived(
		assistantDock.tab === 'help' && dockChat.activePlan
			? dockChat.activePlan.status === 'approved'
				? m.dock_pip_running()
				: m.dock_pip_waiting()
			: ''
	);
</script>

{#if visible && assistantDock.collapsed}
	<button
		type="button"
		class="no-print fixed top-1/2 right-0 z-30 flex -translate-y-1/2 flex-col items-center gap-2 rounded-l-xl border border-r-0 border-line bg-card px-2 py-3 text-brand-blue shadow-lg"
		aria-label={m.dock_expand()}
		onclick={() => (assistantDock.collapsed = false)}
		data-testid="dock-rail"
	>
		<AssistantIcon class="size-5" />
		<span class="text-xs font-semibold [writing-mode:vertical-rl]">{m.shell_assistant()}</span>
	</button>
{:else if visible}
	<aside
		class="no-print fixed top-16 right-0 bottom-0 z-30 flex w-[var(--dock-w,440px)] max-w-full flex-col border-l border-line-strong bg-card text-ink shadow-[-16px_0_40px_rgba(16,24,40,0.18)]"
		id="assistant-dock"
		aria-label={m.dock_label()}
		data-testid="assistant-dock"
	>
		<!-- svelte-ignore a11y_no_noninteractive_element_interactions, a11y_no_noninteractive_tabindex -->
		<div
			class="absolute top-1/2 -left-[5px] z-10 hidden h-11 w-[9px] -translate-y-1/2 cursor-col-resize flex-col items-center justify-center gap-[3px] rounded-[5px] border border-[#c9d4e8] bg-white focus-visible:outline-2 focus-visible:outline-brand-blue md:flex"
			role="separator"
			aria-orientation="vertical"
			aria-label={m.dock_resize()}
			aria-valuemin={DOCK_MIN}
			aria-valuemax={DOCK_MAX}
			aria-valuenow={assistantDock.width}
			tabindex="0"
			onpointerdown={startDrag}
			onpointermove={onDrag}
			onpointerup={endDrag}
			onpointercancel={endDrag}
			onkeydown={onGripKey}
		>
			<i class="size-[3px] rounded-full bg-ink-faint"></i>
			<i class="size-[3px] rounded-full bg-ink-faint"></i>
			<i class="size-[3px] rounded-full bg-ink-faint"></i>
		</div>
		<div
			class="flex h-12 flex-none items-stretch gap-0.5 border-b border-line pr-2.5 pl-3.5"
			role="tablist"
		>
			{#if canAssistant}
				<button
					type="button"
					role="tab"
					aria-selected={assistantDock.tab === 'assistant'}
					class="relative inline-flex items-center gap-1.5 px-3 text-[13.5px] {assistantDock.tab ===
					'assistant'
						? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
						: 'font-medium text-ink-muted'}"
					onclick={() => assistantDock.show('assistant')}
					data-testid="dock-tab-assistant"
				>
					<Sparkles class="size-[15px]" aria-hidden="true" />{m.shell_assistant()}
					{#if planPip}
						<span class="rounded-full bg-[#eefaf2] px-1.5 text-[10.5px] font-bold text-[#166534]">
							{planPip}
						</span>
					{/if}
				</button>
			{/if}
			<button
				type="button"
				role="tab"
				aria-selected={assistantDock.tab === 'help'}
				class="relative inline-flex items-center gap-1.5 px-3 text-[13.5px] disabled:opacity-50 {assistantDock.tab ===
				'help'
					? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
					: 'font-medium text-ink-muted'}"
				disabled={!helpPanel.ref && !pageHelp}
				onclick={openHelp}
				data-testid="dock-tab-help"
			>
				<BookOpen class="size-[15px]" aria-hidden="true" />{m.hb_help()}
			</button>
			<span class="ml-auto flex items-center gap-1.5">
				{#if canAssistant}
					<Menu label={m.dock_history()} items={history} triggerClass={iconBtn}>
						{#snippet trigger()}<History class="size-[15px]" aria-hidden="true" />{/snippet}
					</Menu>
					{#if !vendor}
						<button
							type="button"
							class={iconBtn}
							title={m.asst_quick_open()}
							aria-label={m.asst_quick_open()}
							onclick={() => (assistantAutonomy.open = true)}
							data-testid="dock-settings"
						>
							<Settings class="size-[15px]" aria-hidden="true" />
						</button>
						<a
							href={fullHref}
							class={iconBtn}
							title={m.dock_fullscreen()}
							aria-label={m.dock_fullscreen()}
						>
							<Maximize2 class="size-3.5" aria-hidden="true" />
						</a>
					{/if}
				{/if}
				<button
					type="button"
					class={iconBtn}
					title={m.dock_collapse()}
					aria-label={m.dock_collapse()}
					onclick={() => (assistantDock.collapsed = true)}
				>
					<ChevronsRight class="size-3.5" aria-hidden="true" />
				</button>
				<button
					type="button"
					class={iconBtn}
					title={m.common_close()}
					aria-label={m.dock_close()}
					onclick={() => assistantDock.close()}
					data-testid="dock-close"
				>
					<X class="size-3.5" aria-hidden="true" />
				</button>
			</span>
		</div>
		<div class="flex min-h-0 flex-1 flex-col" role="tabpanel">
			{#if assistantDock.tab === 'help' && helpPanel.ref}
				<HelpArticle
					ref={helpPanel.ref}
					titleId="dock-help-title"
					hint={helpHint}
					onask={canAssistant ? (q) => assistantDock.ask(q) : undefined}
				/>
			{:else if canAssistant}
				<DockChat />
			{/if}
		</div>
	</aside>
{/if}
{#if canAssistant}
	<AssistantChangeToast />
	{#if !vendor}<AssistantQuickSettings />{/if}
{/if}
