<script lang="ts">
	import { shellData } from '#lib/shell.svelte.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		ArrowRight,
		Check,
		History,
		MessageSquare,
		MessageSquarePlus,
		Settings,
		Sparkles,
		Trash2
	} from '@lucide/svelte';
	import { tick, untrack } from 'svelte';
	import ActionMeter from '#lib/components/ActionMeter.svelte';
	import AssistantDomainSide from '#lib/components/domains/AssistantDomainSide.svelte';
	import AssistantPlanCard from '#lib/components/AssistantPlanCard.svelte';
	import AssistantVaultCard from '#lib/components/vault/AssistantVaultCard.svelte';
	import AssistantVaultSide from '#lib/components/vault/AssistantVaultSide.svelte';
	import HandbookSources from '#lib/components/HandbookSources.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import AutonomyNotice from '#lib/components/assistant/AutonomyNotice.svelte';
	import ChatText from '#lib/components/assistant/ChatText.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import {
		ApiFailure,
		api,
		call,
		errorMessage,
		type AuditEvent,
		type Environment
	} from '#lib/api/client.ts';
	import {
		approvalHref,
		approvalSummary,
		assistantUsage,
		clockTime,
		whenText,
		windowText,
		type ApprovalRequest,
		type DecideOptions,
		type MaintenanceWindow,
		type AssistantStatus,
		type Conversation,
		type ConversationDetail
	} from '#lib/approvals.svelte.ts';
	import {
		activityText,
		activityTime,
		buildTurns,
		endedNow,
		mergeMessages,
		reportPlanResult,
		showActivity,
		type ToolCall
	} from '#lib/assistantchat.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { citations, loadHandbookIndex, type HandbookIndex } from '#lib/handbook.ts';
	import { session } from '#lib/session.svelte.ts';
	import {
		githubPlan,
		isVaultPlan,
		joinNames,
		readsText,
		toolLabel,
		type ConversationVaultEntry
	} from '#lib/vaultai.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { assistantAutonomy, autonomyName } from '#lib/assistantautonomy.svelte.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { formatDateTime, formatRelative, getLocale, m, roleLabel } from '#lib/i18n.ts';

	let status = $state<AssistantStatus | undefined>();
	// Handbook answers whose offer to set things up was declined.
	let declined = $state(new Set<string>());
	let conversations = $state<Conversation[] | undefined>();
	let current = $state<ConversationDetail | undefined>();
	let failure = $state('');
	let text = $state('');
	let sending = $state(false);
	let pendingText = $state('');
	/** The conversation the pending message belongs to. */
	let pendingFor = $state('');
	/** The conversation in which the assistant checks the result of a plan. */
	let checkingFor = $state('');
	/** Plans that ended while the person watched and still have to be checked. */
	const ended = new Set<string>();
	let allHistory = $state(false);
	let deleteOpen = $state(false);
	let stopOpen = $state(false);
	let switching = $state(false);
	let pane: HTMLDivElement | undefined = $state();
	let input: HTMLTextAreaElement | undefined = $state();

	/** Plans of this conversation, by approval id. */
	let plans = $state<Record<string, ApprovalRequest>>({});
	let open = $state<ApprovalRequest[] | undefined>();
	let scheduled = $state<ApprovalRequest[] | undefined>();
	let windows = $state<MaintenanceWindow[] | undefined>();
	let activity = $state<AuditEvent[] | undefined>();
	let environments = $state<Environment[] | undefined>();
	let acting = $state('');
	let openTool = $state('');
	let now = $state(Date.now());
	let handbook = $state<HandbookIndex | undefined>();
	/** Tresor entries the assistant used in this conversation (names and counts, never values). */
	let vaultUsed = $state<ConversationVaultEntry[]>([]);

	/**
	 * The address is the only source of the shown conversation (?c=, none = a new one):
	 * menu, list, back/forward and links all change it, everything else follows.
	 */
	const selected = $derived(page.url.searchParams.get('c') ?? '');
	/** Set once the page took over the conversation of the dock (see below). */
	let entered = $state(false);
	const canStop = $derived(session.can('settings:manage'));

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

	/** Open approvals and the assistant's recent activity for the side panel. */
	async function loadSide() {
		const [o, sch, win, act] = await Promise.all([
			call(api.GET('/approvals', { params: { query: { status: 'pending', limit: 20 } } })).catch(
				() => undefined
			),
			call(api.GET('/approvals', { params: { query: { status: 'scheduled', limit: 20 } } })).catch(
				() => undefined
			),
			call(api.GET('/assistant/windows')).catch(() => undefined),
			call(api.GET('/assistant/activity', { params: { query: { limit: 12 } } })).catch(
				() => undefined
			),
			assistantUsage.refresh()
		]);
		open = o ?? open ?? [];
		scheduled = sch ? [...sch].reverse() : (scheduled ?? []);
		windows = win ?? windows ?? [];
		activity = act ? act.filter(showActivity).slice(0, 6) : (activity ?? []);
	}

	async function loadVault(id: string) {
		if (!id) {
			vaultUsed = [];
			return;
		}
		try {
			const list = await call(
				api.GET('/assistant/conversations/{conversationId}/vault', {
					params: { path: { conversationId: id } }
				})
			);
			if ((current?.id ?? selected) === id) vaultUsed = list;
		} catch {
			// The side panel falls back to the default cards.
		}
	}

	let loadSeq = 0;
	async function loadConversation(id: string, force = false) {
		// Just created by sendText (or shown already): nothing to load.
		if (!force && id && current?.id === id) return;
		const seq = ++loadSeq;
		if (!id) {
			vaultUsed = [];
			current = undefined;
			return;
		}
		void loadVault(id);
		try {
			const c = await call(
				api.GET('/assistant/conversations/{conversationId}', {
					params: { path: { conversationId: id } }
				})
			);
			if (seq !== loadSeq) return; // another one was opened meanwhile
			const other = current?.id !== id;
			current = c;
			await tick();
			await loadPlans();
			if (other) await scrollDown();
		} catch (err) {
			if (seq !== loadSeq) return;
			if (err instanceof ApiFailure && err.status === 404) {
				current = undefined;
				toasts.error(m.asst_conversation_gone(), m.asst_conversation_gone_text());
				void select('', true);
			} else toasts.error(m.ai_chat_load_failed(), errorMessage(err));
		}
	}

	/** Loads the plans of the conversation that are new or still open. */
	async function loadPlans() {
		const ids = planIds.filter((id) => {
			const p = plans[id];
			return (
				!p ||
				p.status === 'pending' ||
				p.status === 'approved' ||
				p.status === 'waiting' ||
				p.status === 'scheduled'
			);
		});
		if (!ids.length) return;
		const got = await Promise.all(
			ids.map((approvalId) =>
				call(api.GET('/approvals/{approvalId}', { params: { path: { approvalId } } })).catch(
					() => undefined
				)
			)
		);
		const next = { ...plans };
		for (const a of got) {
			if (!a) continue;
			if (endedNow(plans[a.id], a)) ended.add(a.id);
			next[a.id] = a;
		}
		plans = next;
		void checkResult();
	}

	/** Lets the assistant check the result of a plan that ended, without a question. */
	async function checkResult() {
		const conv = current?.id;
		const id = [...ended].find((x) => planIds.includes(x));
		if (!id || !conv || current?.busy || sending) return;
		ended.delete(id);
		sending = true;
		checkingFor = conv;
		await scrollDown();
		try {
			const added = await reportPlanResult(conv, id);
			if (current?.id === conv) {
				current.messages = mergeMessages(current.messages, added);
				await tick();
				await loadPlans();
			}
			void loadSide();
		} finally {
			sending = false;
			checkingFor = '';
			await scrollDown();
		}
	}

	$effect(() => {
		void loadList();
		void loadSide();
		loadHandbookIndex().then(
			(i) => (handbook = i),
			() => undefined
		);
		if (session.can('environment:read')) {
			call(api.GET('/environments')).then(
				(list) => (environments = list),
				() => undefined
			);
		}
	});
	$effect(() => {
		const id = selected;
		untrack(() => void loadConversation(id));
	});
	// One conversation per person across pages (0.8.0): opening the page continues the
	// one of the dock, afterwards the dock follows what is shown here.
	let entering = false;
	$effect(() => {
		if (entering || !assistantDock.user) return;
		entering = true;
		const id = assistantDock.conversationId;
		const go = !selected && id && !page.url.searchParams.get('prompt');
		void (go ? select(id, true) : Promise.resolve()).then(() => (entered = true));
	});
	$effect(() => {
		if (entered) assistantDock.setConversation(selected);
	});

	// Other pages hand over a prepared question via ?prompt=; it is only put into the
	// input field, never sent without the user.
	$effect(() => {
		const prompt = page.url.searchParams.get('prompt');
		if (!prompt) return;
		text = prompt.slice(0, 4000);
		const url = new URL(page.url.href);
		url.searchParams.delete('prompt');
		void goto(url, { replace: true, reset: false }).then(() => input?.focus());
	});

	// Keep plans, open approvals and the activity fresh; tick the countdowns.
	$effect(() => {
		const clock = setInterval(() => (now = Date.now()), 1000);
		const poll = setInterval(() => {
			if (document.visibilityState !== 'visible' || sending) return;
			// Reloaded while an answer was being written: it appears when it is done.
			if (current?.busy) void loadConversation(current.id, true).then(loadList);
			void loadPlans();
			void loadSide();
			if (current && planIds.some((id) => isVaultPlan(plans[id]))) void loadVault(current.id);
		}, 5000);
		return () => {
			clearInterval(clock);
			clearInterval(poll);
		};
	});

	async function scrollDown() {
		await tick();
		if (pane) pane.scrollTop = pane.scrollHeight;
	}

	/** Shows a conversation ('' = a new one) through the address. A real navigation:
	 * a shallow one changes the address bar but not page.url. */
	function select(id: string, replace = false): Promise<void> {
		const url = new URL(page.url.href);
		if (id) url.searchParams.set('c', id);
		else url.searchParams.delete('c');
		if (url.href === page.url.href) return Promise.resolve();
		return goto(url, { replace, reset: false });
	}

	async function create(): Promise<string | undefined> {
		try {
			const c = await call(api.POST('/assistant/conversations', { body: {} }));
			return c.id;
		} catch (err) {
			toasts.error(m.ai_chat_create_failed(), errorMessage(err));
		}
	}

	/** An empty page; the conversation is created with its first message. */
	async function newConversation() {
		await select('');
		await tick();
		input?.focus();
	}

	async function sendText(msg: string) {
		if (!msg || sending) return;
		let id = current?.id ?? selected;
		if (!id) {
			id = (await create()) ?? '';
			if (!id) return;
			current = { id, title: '', createdAt: '', updatedAt: '', busy: false, messages: [] };
			void select(id);
		}
		sending = true;
		pendingText = msg;
		pendingFor = id;
		text = '';
		await scrollDown();
		try {
			const added = await call(
				api.POST('/assistant/conversations/{conversationId}/messages', {
					params: { path: { conversationId: id } },
					body: { text: msg }
				})
			);
			if (current && current.id === id) {
				// The first message names the conversation (as the server does).
				if (!current.messages.length) current.title = msg.split(/\s+/).join(' ').slice(0, 80);
				current.messages = mergeMessages(current.messages, added);
				current.busy = false;
			}
			if (added.some((mm) => mm.blocks.some((b) => b.approvalId))) void approvalSummary.refresh();
			await tick();
			await loadPlans();
			void loadList();
			void loadSide();
			void loadVault(id);
		} catch (err) {
			text = msg;
			toasts.error(m.ai_chat_send_failed(), errorMessage(err));
			if ((current?.id ?? '') === id) await loadConversation(id, true);
		} finally {
			sending = false;
			pendingText = '';
			await scrollDown();
		}
	}

	function send(e: SubmitEvent) {
		e.preventDefault();
		void sendText(text.trim());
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
			void select('', true);
		} catch (err) {
			toasts.error(m.ai_chat_delete_failed(), errorMessage(err));
		}
	}

	async function decide(a: ApprovalRequest, approve: boolean, opts?: DecideOptions) {
		acting = a.id;
		try {
			const next = approve
				? await call(
						api.POST('/approvals/{approvalId}/approve', {
							params: { path: { approvalId: a.id } },
							body: {
								steps: opts?.steps,
								schedule: opts?.schedule,
								confirmations: opts?.confirmations,
								secrets: opts?.secrets
							}
						})
					)
				: await call(
						api.POST('/approvals/{approvalId}/reject', {
							params: { path: { approvalId: a.id } },
							body: {}
						})
					);
			if (endedNow(plans[a.id], next)) ended.add(a.id);
			plans = { ...plans, [a.id]: next };
			void checkResult();
			toasts.success(
				!approve
					? m.approval_rejected_toast()
					: next.status === 'scheduled'
						? m.asst2_scheduled_toast()
						: m.approval_approved_toast()
			);
			void approvalSummary.refresh();
			void loadSide();
		} catch (err) {
			toasts.error(m.approval_decide_failed(), errorMessage(err));
		} finally {
			acting = '';
		}
	}

	async function withdraw(a: ApprovalRequest) {
		acting = a.id;
		try {
			const next = await call(
				api.POST('/approvals/{approvalId}/cancel', { params: { path: { approvalId: a.id } } })
			);
			plans = { ...plans, [a.id]: next };
			toasts.success(m.approval_cancelled_toast());
			void approvalSummary.refresh();
			void loadSide();
		} catch (err) {
			toasts.error(m.approval_cancel_failed(), errorMessage(err));
		} finally {
			acting = '';
		}
	}

	async function setEnabled(enabled: boolean) {
		switching = true;
		try {
			status = await call(api.PUT('/assistant/enabled', { body: { enabled } }));
			stopOpen = false;
			toasts.success(enabled ? m.ai_killswitch_on_toast() : m.ai_killswitch_off_toast());
			void approvalSummary.refresh();
			void loadSide();
			void loadPlans();
		} catch (err) {
			toasts.error(m.asst_stop_failed(), errorMessage(err));
		} finally {
			switching = false;
		}
	}

	function onKey(e: KeyboardEvent) {
		if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
			e.preventDefault();
			(e.currentTarget as HTMLTextAreaElement).form?.requestSubmit();
		}
	}

	const pretty = (s: string | undefined) => {
		try {
			return JSON.stringify(JSON.parse(s ?? ''), null, 2);
		} catch {
			return s ?? '';
		}
	};

	const ready = $derived(!!status?.enabled && !!status?.chatConfigured);
	const turns = $derived(current ? buildTurns(current.messages) : []);
	/** The message being answered, when it belongs to the shown conversation. */
	const pendingHere = $derived(pendingFor === (current?.id ?? selected) ? pendingText : '');
	const planIds = $derived(
		turns.flatMap((t) =>
			t.kind === 'assistant'
				? t.segments.flatMap((s) => (s.kind === 'plan' ? [s.approvalId] : []))
				: []
		)
	);
	/** A plan that gives a stack a domain (M26): the side shows what waits for the person. */
	const domainPlan = $derived(
		[...planIds]
			.reverse()
			.map((id) => plans[id])
			.find((a) => a?.steps.some((st) => st.tool.startsWith('domains_')))
	);
	/** The newest pull request plan of this conversation (for the rules on the side). */
	const vaultBase = $derived.by(() => {
		for (let i = planIds.length - 1; i >= 0; i--) {
			const p = plans[planIds[i] ?? ''];
			const g = p && isVaultPlan(p) ? githubPlan(p) : undefined;
			if (g?.base) return g.base;
		}
		return 'main';
	});
	const waiting = $derived(
		planIds.some((id) => plans[id]?.status === 'pending' || plans[id]?.status === 'waiting')
	);
	const badge = $derived.by(() => {
		if (status && !status.enabled) return { tone: 'error' as const, label: m.asst_state_stopped() };
		if (status && !status.chatConfigured)
			return { tone: 'neutral' as const, label: m.asst_state_not_configured() };
		if (pendingHere || checkingFor || current?.busy)
			return { tone: 'info' as const, label: m.asst_state_working() };
		if (waiting) return { tone: 'warn' as const, label: m.asst_state_waiting() };
		return { tone: 'ok' as const, label: m.asst_state_ready() };
	});

	const user = $derived(session.user);
	const allEnvs = $derived(session.can('environment:read'));
	/** Environments the user reaches: all with a global grant, else those of the bindings. */
	const envText = $derived.by(() => {
		const names = allEnvs
			? (environments ?? []).map((e) => e.name)
			: Object.keys(session.me?.environmentPermissions ?? {}).map(
					(id) => environments?.find((e) => e.id === id)?.name ?? id
				);
		if (!names.length) return allEnvs ? m.asst_envs_all_short() : '–';
		return names.length > 3
			? m.asst_envs_more({ list: names.slice(0, 3).join(', '), count: names.length - 3 })
			: names.join(', ');
	});
	const envShort = $derived(
		allEnvs ? m.asst_envs_all_count({ count: environments?.length ?? 0 }) : envText
	);

	const suggestions = $derived(
		waiting
			? [m.asst_suggest_plan_why(), m.asst_suggest_plan_risk(), m.asst_suggest_plan_alt()]
			: [m.asst_suggest_down(), m.asst_suggest_scans(), m.asst_suggest_load()]
	);

	const menu = $derived<MenuEntry[]>([
		{ label: m.ai_chat_new(), icon: MessageSquarePlus, onselect: newConversation },
		...((conversations ?? []).length ? ['separator' as const] : []),
		...(conversations ?? []).slice(0, 15).map((c) => ({
			label: c.title,
			icon: c.id === current?.id ? Check : MessageSquare,
			sub: formatRelative(c.updatedAt),
			onselect: () => void select(c.id)
		})),
		...(current
			? [
					'separator' as const,
					{
						label: m.ai_chat_delete(),
						icon: Trash2,
						danger: true,
						disabled: sending && pendingFor === current.id,
						onselect: () => (deleteOpen = true)
					}
				]
			: [])
	]);
	const allFine = (calls: ToolCall[]) => calls.every((c) => !c.isError);
	/** Handbook sources an assistant turn cites, numbered in order of appearance. */
	const turnRefs = (t: (typeof turns)[number]) =>
		t.kind === 'assistant'
			? citations(t.segments.flatMap((s) => (s.kind === 'text' ? [s.text] : [])))
			: [];
	/** Sources of the newest answer that cites the handbook. */
	const lastRefs = $derived.by(() => {
		for (let i = turns.length - 1; i >= 0; i--) {
			const t = turns[i];
			if (t?.kind !== 'assistant') continue;
			const r = turnRefs(t);
			if (r.length) return r;
		}
		return [];
	});

	const usage = $derived(assistantUsage.usage);
	const canWindows = $derived(session.can('assistant:manage'));
	/** Actions of the newest open plan of this conversation. */
	const planNeeds = $derived.by(() => {
		for (let i = planIds.length - 1; i >= 0; i--) {
			const p = plans[planIds[i] ?? ''];
			if (p?.status === 'pending') return p.actions ?? p.steps.length;
		}
		return undefined;
	});
	const activeWindows = $derived((windows ?? []).filter((w) => w.enabled));
	/** "gilt für Produktion" – the environments the listed windows cover. */
	const windowScope = $derived.by(() => {
		if (!activeWindows.length) return '';
		if (activeWindows.every((w) => w.labels.length === 0)) return m.asst2_scope_all();
		const names = [...new Set(activeWindows.flatMap((w) => w.environments.map((e) => e.name)))];
		return names.length ? m.asst2_scope_envs({ list: names.join(', ') }) : m.asst2_scope_none();
	});
</script>

<svelte:head><title>{m.ai_chat_title()} · CON10ER</title></svelte:head>

{#if failure}
	<div class="mb-4"><Notice kind="error" title={m.ai_chat_load_failed()}>{failure}</Notice></div>
{/if}

<h1 class="sr-only">{m.ai_chat_title()}</h1>
<div
	class="grid grid-cols-1 items-start gap-5 @main-xl:grid-cols-[minmax(0,1.7fr)_minmax(300px,1fr)]"
>
	<section
		class="card flex h-[calc(100dvh-9.5rem)] min-h-[560px] flex-col"
		aria-label={m.ai_chat_messages()}
	>
		<header class="flex items-center gap-3 border-b border-line px-5 py-4">
			<span
				class="grid size-9 flex-none place-items-center rounded-[10px] bg-gradient-to-br from-brand-blue to-brand-cyan"
				aria-hidden="true"
			>
				<Sparkles class="size-[18px] text-white" />
			</span>
			<div class="min-w-0 flex-1">
				<h2 class="truncate text-[15px] font-semibold" data-testid="chat-title">
					{current?.title || m.asst_conversation_new()}
				</h2>
				<p class="truncate text-xs text-ink-muted">
					{m.asst_via_chat()} · {m.asst_role()}
					<b class="font-semibold">{user ? roleLabel(user.role) : '–'}</b>
					{#if assistantAutonomy.level}· {autonomyName(assistantAutonomy.level)}{/if}
					· {m.asst_envs()}
					{envShort}
					{#if handbook}· {m.hb_chat_uses({ version: handbook.version })}{/if}
				</p>
			</div>
			{#if domainPlan}
				<span
					class="rounded-md bg-line-soft px-2 py-1 text-[11px] font-bold tracking-wide whitespace-nowrap text-ink-muted uppercase"
				>
					{m.dom_side_badge()}
				</span>
			{:else if vaultUsed.length}
				<span
					class="rounded-md bg-line-soft px-2 py-1 text-[11px] font-bold tracking-wide whitespace-nowrap text-ink-muted uppercase"
				>
					{m.vai_also_mcp()}
				</span>
			{/if}
			{#if badge.tone === 'error' || badge.tone === 'neutral' || !usage}
				<span role="status" data-testid="chat-state">
					<StatusChip tone={badge.tone} label={badge.label} />
				</span>
			{:else}
				<span class="sr-only" role="status" data-testid="chat-state">{badge.label}</span>
				<div class="hidden sm:block">
					<ActionMeter compact used={usage.used} limit={usage.limit} />
				</div>
			{/if}
			<button
				type="button"
				class="btn btn-ghost btn-sm size-9 flex-none p-0"
				title={m.asst_quick_open()}
				aria-label={m.asst_quick_open()}
				onclick={() => (assistantAutonomy.open = true)}
				data-testid="chat-settings"
			>
				<Settings class="size-4" aria-hidden="true" />
			</button>
			<Menu label={m.ai_chat_conversations()} items={menu}>
				{#snippet trigger()}<History class="size-4" aria-hidden="true" />{/snippet}
			</Menu>
		</header>

		<div
			bind:this={pane}
			class="flex flex-1 flex-col gap-[18px] overflow-y-auto p-5"
			role="log"
			aria-live="polite"
			data-testid="chat-log"
		>
			{#if status && !status.enabled}
				<Notice kind="error" title={m.ai_killswitch_banner()}>{m.ai_chat_disabled_text()}</Notice>
			{:else if status && !status.chatConfigured}
				<Notice kind="info" title={m.ai_chat_setup_title()}>
					{m.ai_chat_setup_text()}
					{#if session.can('assistant:manage')}
						<a href="/settings/server/ai" class="ml-1 font-semibold text-brand-blue underline">
							{m.ai_chat_setup_link()}
						</a>
					{/if}
				</Notice>
			{/if}

			<AutonomyNotice />

			{#if !conversations}
				<div class="m-auto"><Spinner label={m.common_loading()} /></div>
			{:else if turns.length === 0 && !pendingHere}
				<div
					class="m-auto flex max-w-md flex-col items-center gap-2 text-center text-sm text-ink-muted"
				>
					<Sparkles class="size-8 text-brand-blue" aria-hidden="true" />
					<p>
						{shellData.cloudOnly ? m.cloud_asst_empty() : m.asst_empty()}
						{assistantAutonomy.level === 'read'
							? m.dock_note_read()
							: assistantAutonomy.level === 'auto'
								? m.dock_note_auto()
								: m.dock_note()}
					</p>
				</div>
			{:else}
				{#each turns as turn (turn.key)}
					{#if turn.kind === 'user'}
						<div
							class="max-w-[72%] self-end rounded-[14px_14px_4px_14px] bg-brand-blue px-4 py-3 text-sm leading-[1.55] break-words whitespace-pre-wrap text-white"
						>
							{turn.text}
						</div>
					{:else}
						{@const refs = turnRefs(turn)}
						<div class="flex flex-col gap-[18px]">
							{#each turn.segments as seg, i (i)}
								{#if seg.kind === 'text'}
									<div
										class="flex max-w-[86%] flex-col gap-2.5 text-sm leading-[1.6] break-words"
										data-testid="chat-assistant-text"
									>
										<ChatText text={seg.text} {refs} size="page" />
									</div>
								{:else if seg.kind === 'tools'}
									{@const reads = readsText(seg.calls)}
									<div class="flex max-w-[86%] flex-col gap-2">
										<div class="flex flex-wrap items-center gap-1.5 text-xs text-ink-muted">
											{#each seg.calls as c (c.id)}
												<button
													type="button"
													class="rounded-md px-2 py-1 font-mono {c.isError
														? 'bg-chip-error text-danger-ink'
														: 'bg-page hover:bg-line-soft'} {reads
														? 'border border-line text-ink'
														: ''} {openTool === c.id ? 'ring-1 ring-line-strong' : ''}"
													aria-expanded={openTool === c.id}
													title={c.isError ? m.ai_chat_tool_error({ tool: c.name }) : undefined}
													onclick={() => (openTool = openTool === c.id ? '' : c.id)}
												>
													{toolLabel(c)}
												</button>
											{/each}
											{#if !reads}
												<span>
													{!allFine(seg.calls)
														? m.asst_tools_some_failed()
														: seg.calls.length === 1
															? m.asst_tools_auto_one()
															: m.asst_tools_auto({ count: seg.calls.length })}
												</span>
											{/if}
										</div>
										{#if reads}
											<span class="-mt-1 text-xs text-ink-muted">
												{reads.count === 1
													? m.vai_reads_one()
													: m.vai_reads({ count: reads.count })}
												<b class="font-semibold text-ink">
													{joinNames(reads.entries)}
												</b>{m.vai_reads_after()}
											</span>
										{/if}
										{#each seg.calls as c (c.id)}
											{#if openTool === c.id}
												<pre
													class="max-h-72 overflow-auto rounded-lg border border-line bg-page px-3 py-2 font-mono text-[12px] break-all whitespace-pre-wrap">{pretty(
														c.output
													)}</pre>
											{/if}
										{/each}
									</div>
								{:else if seg.kind === 'plan'}
									{@const a = plans[seg.approvalId]}
									{#if a && isVaultPlan(a)}
										<AssistantVaultCard
											approval={a}
											{now}
											busy={acting === a.id}
											ondecide={(approve) => decide(a, approve)}
										/>
									{:else if a}
										<div>
											<AssistantPlanCard
												approval={a}
												{now}
												busy={acting === a.id}
												manageWindows={canWindows}
												ondecide={(approve, opts) => decide(a, approve, opts)}
												oncancel={() => withdraw(a)}
												onupdated={(n) => {
													if (endedNow(plans[n.id], n)) ended.add(n.id);
													plans = { ...plans, [n.id]: n };
													void checkResult();
												}}
											/>
										</div>
									{:else}
										<a
											href={approvalHref(seg.approvalId)}
											class="max-w-[92%] rounded-xl border border-line-strong px-4 py-3 text-sm text-brand-blue hover:underline"
										>
											{m.ai_chat_approval_card()}
										</a>
									{/if}
								{/if}
							{/each}
							{#if refs.length}
								<div class="-mt-1.5 max-w-[92%]"><HandbookSources {refs} /></div>
								{#if !turn.segments.some((sg) => sg.kind === 'plan') && !declined.has(turn.key)}
									{@const isLast = turn === turns[turns.length - 1]}
									<div
										class="flex max-w-[92%] flex-wrap items-center gap-2 rounded-[10px] border border-line-strong bg-[#f4f7fc] px-3.5 py-3 text-sm"
									>
										<span class="min-w-[200px] flex-1 font-semibold">{m.asst3_offer_title()}</span>
										<button
											type="button"
											class="h-9 rounded-lg border border-line bg-card px-3.5 text-[13px] font-medium hover:bg-page"
											disabled={!isLast || sending}
											onclick={() => (declined = new Set([...declined, turn.key]))}
										>
											{m.asst3_offer_no()}
										</button>
										<button
											type="button"
											class="btn btn-primary h-9 text-[13px]"
											disabled={!isLast || !ready || sending}
											onclick={() => sendText(m.asst3_offer_yes_text())}
										>
											{m.asst3_offer_yes()}
										</button>
									</div>
								{/if}
							{/if}
						</div>
					{/if}
				{/each}
				{#if pendingHere}
					<div
						class="max-w-[72%] self-end rounded-[14px_14px_4px_14px] bg-brand-blue px-4 py-3 text-sm leading-[1.55] break-words whitespace-pre-wrap text-white opacity-70"
					>
						{pendingHere}
					</div>
					<div><Spinner label={m.ai_chat_thinking()} /></div>
				{:else if checkingFor && checkingFor === current?.id}
					<div data-testid="chat-checking"><Spinner label={m.asst_checking_result()} /></div>
				{/if}
			{/if}
		</div>

		<div class="flex flex-col gap-2.5 border-t border-line px-5 py-4">
			{#if ready && !vaultUsed.length}
				<div class="flex flex-wrap gap-1.5">
					{#each suggestions as s (s)}
						<button
							type="button"
							class="h-7 rounded-full border border-line bg-white px-2.5 text-xs font-medium hover:bg-page"
							disabled={sending}
							onclick={() => sendText(s)}
						>
							{s}
						</button>
					{/each}
				</div>
			{/if}
			<form
				class="flex items-end gap-2.5 rounded-[10px] border border-line-strong py-2 pr-2 pl-3.5 focus-within:border-brand-blue"
				onsubmit={send}
			>
				<label class="sr-only" for="chat-input">{m.ai_chat_input_label()}</label>
				<textarea
					id="chat-input"
					bind:this={input}
					class="max-h-40 min-h-9 flex-1 resize-none bg-transparent py-1.5 text-sm outline-none placeholder:text-ink-faint"
					rows="1"
					maxlength="16000"
					placeholder={m.asst_placeholder()}
					disabled={!ready || sending}
					bind:value={text}
					onkeydown={onKey}></textarea>
				<button
					type="submit"
					class="btn btn-primary size-9 p-0"
					disabled={!ready || sending || !text.trim()}
					aria-label={m.ai_chat_send()}
					title={m.ai_chat_send()}
				>
					<ArrowRight class="size-4" aria-hidden="true" />
				</button>
			</form>
			{#if vaultUsed.length}
				<p class="text-xs text-ink-muted">{m.vai_input_note()}</p>
			{/if}
		</div>
	</section>

	<!-- A handbook answer shows its sources and the handbook card; other
	     conversations show plans, approvals, the session frame and the log. -->
	<aside class="flex flex-col gap-4" aria-label={m.asst_side()}>
		<!-- On narrow screens the menu in the header is the history. -->
		{#if conversations?.length}
			<nav
				class="card hidden flex-col gap-2 p-[18px] @main-xl:flex"
				aria-labelledby="asst-history"
				data-testid="chat-history"
			>
				<div class="flex items-baseline justify-between gap-2">
					<h2 id="asst-history" class="font-display text-base font-bold">{m.dock_history()}</h2>
					{#if conversations.length > 5}
						<button
							type="button"
							class="text-xs font-semibold text-brand-blue hover:underline"
							aria-expanded={allHistory}
							onclick={() => (allHistory = !allHistory)}
						>
							{allHistory
								? m.asst_history_less()
								: m.asst_history_all({ count: conversations.length })}
						</button>
					{/if}
				</div>
				<ul class="-mx-2 flex max-h-80 flex-col overflow-y-auto">
					{#each allHistory ? conversations : conversations.slice(0, 5) as c (c.id)}
						<li>
							<a
								href="/assistant?c={encodeURIComponent(c.id)}"
								class="flex items-baseline justify-between gap-3 rounded-md px-2 py-1.5 text-[13px] hover:bg-line-soft {c.id ===
								selected
									? 'bg-line-soft font-semibold'
									: ''}"
								aria-current={c.id === selected ? 'page' : undefined}
							>
								<span class="min-w-0 truncate">{c.title}</span>
								<time
									class="flex-none text-xs font-normal text-ink-muted"
									datetime={c.updatedAt}
									title={formatDateTime(c.updatedAt)}
								>
									{formatRelative(c.updatedAt)}
								</time>
							</a>
						</li>
					{/each}
				</ul>
			</nav>
		{/if}
		{#if vaultUsed.length}
			<AssistantVaultSide entries={vaultUsed} base={vaultBase} />
		{:else if domainPlan}
			<AssistantDomainSide approval={domainPlan} {usage} />
		{:else if lastRefs.length}
			<section class="card flex flex-col gap-2.5 p-[18px]" aria-labelledby="asst-sources">
				<h2 id="asst-sources" class="font-display text-base font-bold">{m.hb_sources_title()}</h2>
				<HandbookSources refs={lastRefs} variant="list" />
			</section>
		{/if}
		{#if vaultUsed.length || domainPlan}
			<!-- the domain plan and the Tresor have their own side -->
		{:else if !lastRefs.length}
			<section class="card flex flex-col gap-3 p-[18px]" aria-labelledby="asst-scheduled">
				<h2 id="asst-scheduled" class="font-display text-base font-bold">
					{m.asst2_scheduled_title()}
				</h2>
				{#if !scheduled}
					<Spinner label={m.common_loading()} />
				{:else if scheduled.length === 0}
					<p class="text-[13px] text-ink-muted">{m.asst2_scheduled_none()}</p>
				{:else}
					<ul class="flex flex-col gap-2">
						{#each scheduled.slice(0, 4) as a (a.id)}
							{@const approvers = a.decisions
								.filter((d) => d.decision === 'approve')
								.map((d) => d.username)}
							<li
								class="flex flex-col gap-1.5 rounded-lg border border-line-strong bg-[#f4f7fc] p-3"
							>
								<div class="flex justify-between gap-2">
									<span class="text-[13px] font-semibold break-words">{a.title}</span>
									<span class="text-xs font-semibold whitespace-nowrap text-brand-blue">
										{a.scheduledAt
											? whenText(a.scheduledAt, now, a.scheduleOptions?.timezone ?? usage?.timezone)
											: m.asst2_at_now()}
									</span>
								</div>
								<span class="text-xs text-ink-muted">
									{[
										a.steps[0]?.environmentName,
										a.steps.length === 1
											? m.asst_open_step_one()
											: m.asst_open_steps({ count: a.steps.length }),
										approvers.length ? m.asst2_approved_by({ users: approvers.join(', ') }) : ''
									]
										.filter(Boolean)
										.join(' · ')}
								</span>
								<a
									href={approvalHref(a.id)}
									class="self-start text-xs font-semibold text-brand-blue hover:underline"
								>
									{m.asst2_move_or_cancel()}
								</a>
							</li>
						{/each}
					</ul>
				{/if}
			</section>

			<section class="card flex flex-col gap-3 p-[18px]" aria-labelledby="asst-open">
				<div class="flex items-baseline justify-between gap-2">
					<h2 id="asst-open" class="font-display text-base font-bold">{m.asst_open_title()}</h2>
					{#if open && open.length > 0}
						<a href="/approvals" class="text-xs font-semibold text-brand-blue hover:underline">
							{m.asst_open_all()}
						</a>
					{/if}
				</div>
				{#if !open}
					<Spinner label={m.common_loading()} />
				{:else if open.length === 0}
					<p class="text-[13px] text-ink-muted">{m.asst_open_none()}</p>
				{:else}
					<ul class="flex flex-col gap-2">
						{#each open.slice(0, 5) as a (a.id)}
							<li>
								<a
									href={approvalHref(a.id)}
									class="flex flex-col gap-1 rounded-lg border p-2.5 hover:border-line-strong {a.canDecide
										? 'border-[#f6ddb0] bg-[#fffaf0]'
										: 'border-line'}"
								>
									<span class="text-[13px] font-semibold break-words">{a.title}</span>
									<span class="text-xs text-ink-muted">
										{[
											a.steps.length === 1
												? m.asst_open_step_one()
												: m.asst_open_steps({ count: a.steps.length }),
											formatRelative(a.createdAt),
											a.canDecide ? '' : m.asst_open_by({ user: a.requestedBy })
										]
											.filter(Boolean)
											.join(' · ')}
									</span>
								</a>
							</li>
						{/each}
					</ul>
					{#if open.length > 5}
						<a href="/approvals" class="text-xs text-brand-blue hover:underline">
							{m.asst_open_more({ count: open.length - 5 })}
						</a>
					{/if}
				{/if}
			</section>

			<section class="card flex flex-col gap-2.5 p-[18px]" aria-labelledby="asst-frame">
				<h2 id="asst-frame" class="font-display text-base font-bold">{m.asst_frame_title()}</h2>
				<dl class="flex flex-col gap-2.5 text-[13px]">
					<div class="flex justify-between gap-3">
						<dt class="text-ink-muted">{m.asst_frame_account()}</dt>
						<dd class="truncate font-mono">{user?.username ?? '–'}</dd>
					</div>
					<div class="flex justify-between gap-3">
						<dt class="text-ink-muted">{m.asst_frame_role()}</dt>
						<dd>{user ? roleLabel(user.role) : '–'}</dd>
					</div>
					{#if usage}
						<div class="flex flex-col gap-1.5">
							<dt class="sr-only">{m.asst2_actions_today()}</dt>
							<dd class="flex flex-col gap-1.5">
								<ActionMeter used={usage.used} limit={usage.limit} />
								<span class="text-xs text-ink-muted">
									{[
										m.asst2_resets({ time: clockTime(usage.resetsAt) }),
										planNeeds ? m.asst2_plan_needs({ count: planNeeds }) : ''
									]
										.filter(Boolean)
										.join(' · ')}
								</span>
							</dd>
						</div>
						<div class="flex justify-between gap-3">
							<dt class="text-ink-muted">{m.asst2_backup_before()}</dt>
							<dd
								class="font-semibold {usage.backupBeforeChange
									? 'text-success-ink'
									: 'text-ink-muted'}"
							>
								{usage.backupBeforeChange ? m.asst2_on() : m.asst2_off()}
							</dd>
						</div>
					{/if}
					{#if status && !status.enabled}
						<div class="flex justify-between gap-3">
							<dt class="text-ink-muted">{m.asst_frame_state()}</dt>
							<dd class="font-semibold text-danger-ink">{m.ai_state_off()}</dd>
						</div>
					{/if}
				</dl>
				{#if canStop && status}
					{#if status.enabled}
						<button
							type="button"
							class="btn mt-1.5 h-9 border border-[#f5b5b5] bg-chip-error text-[13px] text-danger-ink hover:bg-[#fbd5d5]"
							disabled={switching}
							onclick={() => (stopOpen = true)}
							data-testid="asst-stop"
						>
							{m.asst_stop()}
						</button>
					{:else}
						<button
							type="button"
							class="btn btn-secondary mt-1.5 h-9 text-[13px]"
							disabled={switching}
							onclick={() => setEnabled(true)}
						>
							{m.ai_killswitch_turn_on()}
						</button>
					{/if}
				{/if}
			</section>

			<section class="card flex flex-col gap-2.5 p-[18px]" aria-labelledby="asst-windows">
				<div class="flex items-baseline justify-between gap-2">
					<h2 id="asst-windows" class="font-display text-base font-bold">
						{m.asst2_windows_title()}
					</h2>
					{#if canWindows}
						<a
							href="/settings/tenant/maintenance"
							class="text-xs font-semibold text-brand-blue hover:underline"
						>
							{m.asst2_manage_short()}
						</a>
					{/if}
				</div>
				{#if !windows}
					<Spinner label={m.common_loading()} />
				{:else if activeWindows.length === 0}
					<p class="text-[13px] text-ink-muted">{m.asst2_windows_none()}</p>
				{:else}
					<ul class="flex flex-col gap-2.5">
						{#each activeWindows as w (w.id)}
							<li class="flex justify-between gap-2 text-[13px]">
								<span class="font-semibold">{w.name}</span>
								<span class="text-ink-muted">{windowText(w)}</span>
							</li>
						{/each}
					</ul>
					<span class="text-xs text-ink-muted">
						{[usage ? m.asst2_timezone({ tz: usage.timezone }) : '', windowScope]
							.filter(Boolean)
							.join(' · ')}
					</span>
				{/if}
			</section>

			<section class="card flex flex-col gap-3 p-[18px]" aria-labelledby="asst-log">
				<h2 id="asst-log" class="font-display text-base font-bold">{m.asst_log_title()}</h2>
				{#if !activity}
					<Spinner label={m.common_loading()} />
				{:else if activity.length === 0}
					<p class="text-[13px] text-ink-muted">{m.asst_log_empty()}</p>
				{:else}
					<ul class="flex flex-col gap-3">
						{#each activity as e (e.id)}
							<li class="flex gap-2.5 text-[13px]">
								<time
									class="flex-none font-mono text-xs leading-5 text-ink-muted"
									datetime={e.at}
									title={formatDateTime(e.at)}
								>
									{activityTime(e.at)}
								</time>
								<span
									class="min-w-0 break-words {e.outcome === 'success' ? '' : 'text-danger-ink'}"
								>
									{activityText(e)}
								</span>
							</li>
						{/each}
					</ul>
				{/if}
				{#if session.can('audit:read')}
					<a
						href="/settings/tenant/audit"
						class="text-[13px] font-semibold text-brand-blue hover:underline"
					>
						{m.asst_log_open()}
					</a>
				{/if}
			</section>
		{:else}
			<section class="card flex flex-col gap-2.5 p-[18px]" aria-labelledby="asst-handbook">
				<h2 id="asst-handbook" class="font-display text-base font-bold">{m.hb_for_assistant()}</h2>
				<dl class="flex flex-col gap-2.5 text-[13px]">
					<div class="flex justify-between gap-3">
						<dt class="text-ink-muted">{m.hb_for_assistant_tools()}</dt>
						<dd class="text-right font-mono">handbook.search, handbook.read</dd>
					</div>
					<div class="flex justify-between gap-3">
						<dt class="text-ink-muted">{m.hb_for_assistant_level()}</dt>
						<dd class="text-right">{m.hb_for_assistant_level_value()}</dd>
					</div>
					<div class="flex justify-between gap-3">
						<dt class="text-ink-muted">{m.hb_for_assistant_state()}</dt>
						<dd class="text-right">
							{m.hb_for_assistant_state_value({
								version: handbook?.version ?? '–',
								language: getLocale() === 'en' ? m.shell_language_en() : m.shell_language_de()
							})}
						</dd>
					</div>
				</dl>
				<p class="text-xs leading-normal text-ink-muted">{m.hb_for_assistant_note()}</p>
			</section>
		{/if}
	</aside>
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

<ConfirmDialog
	bind:open={stopOpen}
	title={m.ai_killswitch_confirm_title()}
	confirmLabel={m.asst_stop()}
	danger
	busy={switching}
	onconfirm={() => setEnabled(false)}
>
	{m.ai_killswitch_confirm_text()}
</ConfirmDialog>
