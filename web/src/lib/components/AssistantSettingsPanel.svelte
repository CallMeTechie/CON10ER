<script lang="ts">
	import HelpButton from './HelpButton.svelte';
	import PageHelpButton from './PageHelpButton.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { ChevronDown, RefreshCw, Save } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import AssistantRulesPanel from './AssistantRulesPanel.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import CopyButton from './CopyButton.svelte';
	import Field from './Field.svelte';
	import Notice from './Notice.svelte';
	import AssistantConnectPanel from './AssistantConnectPanel.svelte';
	import AssistantRightsPanel from './AssistantRightsPanel.svelte';
	import AssistantSharingPanel from './AssistantSharingPanel.svelte';
	import AssistantTenantConnection from './AssistantTenantConnection.svelte';
	import { isPlatformAdmin } from '#lib/tenants.ts';
	import ServiceAccountDialog from './ServiceAccountDialog.svelte';
	import ServiceAccountTokensDialog from './ServiceAccountTokensDialog.svelte';
	import Spinner from './Spinner.svelte';
	import StatusChip from './StatusChip.svelte';
	import {
		api,
		call,
		errorMessage,
		type ApiToken,
		type AssistantModel,
		type User
	} from '#lib/api/client.ts';
	import type { components } from '../api/schema';
	import {
		approvalSummary,
		categoryLabel,
		type AssistantSettings,
		type AssistantStatus,
		type AssistantTool
	} from '#lib/approvals.svelte.ts';
	import { breadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m, roleLabel } from '#lib/i18n.ts';

	type Mode = 'approval' | 'four_eyes';

	let status = $state<AssistantStatus | undefined>();
	let settings = $state<AssistantSettings | undefined>();
	let tools = $state<AssistantTool[]>([]);
	let failure = $state('');
	let busy = $state(false);
	let offOpen = $state(false);
	let showClients = $state(false);

	// Rules form
	let change = $state<Mode>('approval');
	let critical = $state<Mode>('four_eyes');
	let expiry = $state('30');
	// Provider form
	let providerUrl = $state('');
	let model = $state('');
	let apiKey = $state('');
	let clearKey = $state(false);
	let modelError = $state<string | undefined>();
	// Model list of the provider (dropdown); free text stays as fallback.
	const OTHER_MODEL = '__other__';
	let models = $state<AssistantModel[] | undefined>();
	let modelsBusy = $state(false);
	let modelsError = $state('');
	let modelsInfo = $state('');
	let customModel = $state(false);
	let modelsAuto = false;

	// Service accounts with the assistant role and their tokens
	let accounts = $state<User[] | undefined>();
	let tokens = $state<Record<string, ApiToken[]>>({});
	let accountId = $state('');
	let createAccountOpen = $state(false);
	let tokensOpen = $state(false);
	let tokensCreate = $state(false);

	/**
	 * 0.6.0: the connection (provider, key, access) is a server setting (Einstellungen › Server ›
	 * KI-Anbindung); levels, tools and the emergency stop are under Mandant › KI-Assistent, the
	 * rules and time windows under Mandant › Wartungsfenster.
	 */
	let { scope = 'server' }: { scope?: 'server' | 'tenant' } = $props();

	type Sub = 'connection' | 'levels' | 'rules' | 'tools' | 'kill';
	const allSubs: { id: Sub; label: () => string; crumb: () => string }[] = [
		{ id: 'connection', label: m.asst2_sub_connection, crumb: m.asst2_sub_connection },
		{ id: 'levels', label: m.asst2_sub_levels, crumb: m.asst2_sub_levels },
		{ id: 'rules', label: m.asst2_sub_rules, crumb: m.asst2_crumb_rules },
		{ id: 'tools', label: m.asst2_sub_tools, crumb: m.asst2_sub_tools },
		{ id: 'kill', label: m.asst2_sub_kill, crumb: m.asst2_sub_kill }
	];
	const subs = $derived(
		allSubs.filter((x) =>
			scope === 'server'
				? x.id === 'connection'
				: ['connection', 'levels', 'tools', 'kill'].includes(x.id)
		)
	);
	const sub = $derived.by((): Sub => {
		const v = page.url.searchParams.get('sub');
		return subs.some((x) => x.id === v) ? (v as Sub) : (subs[0]?.id ?? 'connection');
	});
	function pickSub(id: Sub) {
		const url = new URL(page.url.href);
		url.searchParams.set('sub', id);
		url.hash = '';
		void goto(url, { replace: true, shallow: true });
	}
	// Trail after "Einstellungen / <level>": the page (the sections are the pills below).
	$effect(() => {
		queueMicrotask(() => {
			breadcrumbs.items =
				scope === 'server' ? [{ label: m.ia06_s_ai() }] : [{ label: m.ia06_s_assistant() }];
		});
	});

	// The emergency stop belongs to the tenant (0.6.0): its administrators switch it.
	const canToggle = $derived(session.can('assistant:manage'));
	const canManage = $derived(session.can('assistant:manage'));
	const canTokens = $derived(session.can('token:manage'));

	function fill(s: AssistantSettings) {
		settings = s;
		providerUrl = s.providerUrl;
		model = s.model;
		change = s.levels.change;
		critical = s.levels.critical;
		expiry = String(s.expiryMinutes);
		apiKey = '';
		clearKey = false;
		modelError = undefined;
		if (s.apiKeySet && !modelsAuto) {
			modelsAuto = true;
			void loadModels(false);
		}
	}

	async function loadModels(refresh: boolean) {
		modelsBusy = true;
		modelsError = '';
		try {
			const res = await call(
				api.POST('/assistant/models', {
					body: {
						providerUrl: providerUrl.trim() || undefined,
						apiKey: apiKey.trim() || undefined,
						refresh: refresh || undefined
					}
				})
			);
			models = res.models;
			customModel = !!model && !res.models.some((x) => x.id === model);
			modelsInfo = m.asst_models_loaded({
				count: res.models.length,
				at: formatDateTime(res.fetchedAt)
			});
		} catch (err) {
			modelsError = errorMessage(err);
			models = undefined;
			customModel = true;
		} finally {
			modelsBusy = false;
		}
	}

	function pickModel(v: string) {
		if (v === OTHER_MODEL) {
			customModel = true;
			model = '';
		} else model = v;
	}

	const modelLabel = (x: AssistantModel) =>
		x.displayName && x.displayName !== x.id ? `${x.displayName} (${x.id})` : x.id;

	async function loadAccounts() {
		if (!canTokens) return;
		try {
			const list = (await call(api.GET('/service-accounts'))).filter((u) => u.role === 'assistant');
			const all = await Promise.all(
				list.map((u) =>
					call(
						api.GET('/service-accounts/{userId}/tokens', { params: { path: { userId: u.id } } })
					).catch(() => [] as ApiToken[])
				)
			);
			tokens = Object.fromEntries(list.map((u, i) => [u.id, all[i] ?? []]));
			accounts = list;
			if (!list.some((u) => u.id === accountId)) accountId = list[0]?.id ?? '';
		} catch {
			accounts = [];
		}
	}

	async function load() {
		try {
			status = await call(api.GET('/assistant/status'));
			if (canManage) fill(await call(api.GET('/assistant/settings')));
			tools = await call(api.GET('/assistant/tools'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
		await loadAccounts();
	}
	$effect(() => {
		void load();
	});

	// Token counts change in the token dialog: reload when it closes.
	let tokensWasOpen = false;
	$effect(() => {
		if (tokensOpen) tokensWasOpen = true;
		else if (tokensWasOpen) {
			tokensWasOpen = false;
			untrack(() => void loadAccounts());
		}
	});

	async function setEnabled(enabled: boolean) {
		busy = true;
		try {
			status = await call(api.PUT('/assistant/enabled', { body: { enabled } }));
			offOpen = false;
			toasts.success(enabled ? m.ai_killswitch_on_toast() : m.ai_killswitch_off_toast());
			void approvalSummary.refresh();
		} catch (err) {
			toasts.error(m.ai_settings_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function put(body: components['schemas']['AssistantSettingsUpdate']) {
		busy = true;
		try {
			fill(await call(api.PUT('/assistant/settings', { body })));
			status = await call(api.GET('/assistant/status'));
			toasts.success(m.ai_settings_saved());
		} catch (err) {
			toasts.error(m.ai_settings_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	function saveRules(e: SubmitEvent) {
		e.preventDefault();
		void put({ levels: { change, critical }, expiryMinutes: Number(expiry) });
	}

	function saveProvider(e: SubmitEvent) {
		e.preventDefault();
		// The chat needs a model name; without one it stays switched off.
		if (!model.trim() && !clearKey) {
			modelError = m.asst_set_model_required();
			return;
		}
		modelError = undefined;
		void put({
			providerUrl: providerUrl.trim(),
			model: model.trim(),
			apiKey: apiKey.trim() || undefined,
			clearApiKey: clearKey || undefined
		});
	}

	function toggle() {
		if (!status || busy) return;
		if (status.enabled) offOpen = true;
		else void setEnabled(true);
	}

	function openTokens(create: boolean) {
		if (!account) {
			createAccountOpen = true;
			return;
		}
		tokensCreate = create;
		tokensOpen = true;
	}

	function onAccountCreated(created?: User) {
		void loadAccounts().then(() => {
			if (created) {
				accountId = created.id;
				tokensCreate = true;
				tokensOpen = true;
			}
		});
	}

	const account = $derived(accounts?.find((u) => u.id === accountId));
	const activeTokens = (id: string) => (tokens[id] ?? []).filter((t) => !t.expired);
	const allActive = $derived((accounts ?? []).flatMap((u) => activeTokens(u.id)));
	const accountTokens = $derived(account ? activeTokens(account.id) : []);
	const lastUsed = $derived(
		accountTokens
			.map((t) => t.lastUsedAt)
			.filter((v): v is string => !!v)
			.sort()
			.at(-1)
	);
	const validUntil = $derived.by(() => {
		if (!accountTokens.length) return undefined;
		if (accountTokens.some((t) => !t.expiresAt)) return m.asst_set_no_expiry();
		const latest = accountTokens
			.map((t) => t.expiresAt ?? '')
			.sort()
			.at(-1);
		return latest ? new Date(latest).toLocaleDateString(undefined) : undefined;
	});

	const toolsOf = (c: AssistantTool['category']) => tools.filter((t) => t.category === c);
	const toolList = (c: AssistantTool['category']) =>
		toolsOf(c)
			.map((t) => t.title)
			.join(', ');

	const claudeCodeCmd = $derived(
		status
			? `claude mcp add --transport http con10er ${status.mcpUrl} --header "Authorization: Bearer c10t_…"`
			: ''
	);
	const desktopJson = $derived(
		status
			? JSON.stringify(
					{
						mcpServers: {
							con10er: {
								type: 'http',
								url: status.mcpUrl,
								headers: { Authorization: 'Bearer c10t_…' }
							}
						}
					},
					null,
					2
				)
			: ''
	);

	const modeClass = {
		approval: 'bg-chip-warn text-[#92400e]',
		four_eyes: 'bg-chip-error text-danger-ink'
	};
</script>

{#snippet connState(tone: 'ok' | 'neutral' | 'error', label: string)}
	<span
		class="text-[11px] font-bold tracking-[0.04em] whitespace-nowrap uppercase {tone === 'ok'
			? 'text-success-ink'
			: tone === 'error'
				? 'text-danger-ink'
				: 'text-ink-muted'}"
	>
		{label}
	</span>
{/snippet}

{#snippet modeSelect(id: string, label: string, value: Mode, onchange: (v: Mode) => void)}
	<span class="relative inline-flex">
		<label class="sr-only" for={id}>{label}</label>
		<select
			{id}
			class="h-8 cursor-pointer appearance-none rounded-lg border-0 pr-8 pl-3 text-[13px] font-semibold {modeClass[
				value
			]}"
			{value}
			disabled={!canManage}
			onchange={(e) => onchange(e.currentTarget.value as Mode)}
		>
			<option value="approval">{m.asst_set_mode_one()}</option>
			<option value="four_eyes">{m.asst_set_mode_two()}</option>
		</select>
		<ChevronDown
			class="pointer-events-none absolute top-1/2 right-3 size-3 -translate-y-1/2"
			aria-hidden="true"
		/>
	</span>
{/snippet}

{#if failure}
	<Notice kind="error" title={m.ai_settings_load_failed()}>{failure}</Notice>
{/if}

{#if subs.length > 1}
	<nav class="mb-5 flex flex-wrap gap-1.5" aria-label={m.asst2_sub_nav()}>
		{#each subs as x (x.id)}
			<a
				href="{page.url.pathname}?sub={x.id}"
				class="inline-flex h-8 items-center rounded-full border px-3 text-[13px] {sub === x.id
					? 'border-brand-blue bg-[#eaf1fc] font-semibold text-brand-blue'
					: 'border-line bg-card font-medium text-ink hover:border-line-strong'}"
				aria-current={sub === x.id ? 'page' : undefined}
				onclick={(e) => {
					e.preventDefault();
					pickSub(x.id);
				}}
			>
				{x.label()}
			</a>
		{/each}
	</nav>
{/if}

{#if sub === 'rules'}
	<AssistantRulesPanel />
{:else if !status}
	{#if !failure}<Spinner label={m.common_loading()} />{/if}
{:else}
	<div class="flex flex-col gap-5">
		{#if sub === 'connection' && scope === 'tenant'}
			<!-- 0.8.0: whether the chat is set up, and an own provider of the tenant. -->
			<AssistantTenantConnection />
		{:else if sub === 'connection'}
			<div class="flex flex-wrap items-end justify-between gap-4">
				<div class="min-w-0">
					<h2
						class="flex flex-wrap items-center gap-3 font-display text-[28px] leading-tight font-bold"
					>
						{m.asst_set_title()}
						<PageHelpButton id="assistant.settings" compact />
					</h2>
					<p class="mt-1.5 max-w-[720px] text-sm text-ink-muted">{m.asst_set_intro()}</p>
				</div>
				<div class="flex flex-col items-end gap-1">
					<button
						type="button"
						role="switch"
						aria-checked={status.enabled}
						class="flex items-center gap-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-60"
						disabled={!canToggle || busy}
						title={canToggle ? undefined : m.ai_killswitch_no_permission()}
						onclick={toggle}
						data-testid="ai-state"
					>
						<span
							class="relative h-[22px] w-10 flex-none rounded-full transition-colors {status.enabled
								? 'bg-brand-blue'
								: 'bg-line-strong'}"
							aria-hidden="true"
						>
							<span
								class="absolute top-[3px] left-[3px] size-4 rounded-full bg-white transition-transform {status.enabled
									? 'translate-x-[18px]'
									: ''}"
							></span>
						</span>
						{status.enabled ? m.ai_state_on() : m.asst_set_locked()}
					</button>
					{#if status.changedBy && status.changedAt}
						<span class="text-xs text-ink-muted">
							{m.ai_killswitch_changed({
								user: status.changedBy,
								at: formatDateTime(status.changedAt)
							})}
						</span>
					{/if}
				</div>
			</div>

			{#if !status.enabled}
				<Notice kind="error" title={m.ai_killswitch_banner()}>
					{m.ai_killswitch_active_text()}
				</Notice>
			{/if}

			<!-- What the assistant may do belongs to the tenant (0.6.0): Mandant › KI-Assistent. -->
			<div class="grid items-start gap-4">
				<div class="flex flex-col gap-4">
					{#if canManage && settings}
						<form
							id="asst-provider"
							class="card flex scroll-mt-24 flex-col gap-4 p-5"
							onsubmit={saveProvider}
							aria-labelledby="asst-provider-title"
							novalidate
						>
							<div>
								<h3
									id="asst-provider-title"
									class="flex items-center gap-1.5 font-display text-base font-bold"
								>
									{m.asst_set_provider_title()}
									<HelpButton
										id="assistant.settings.provider"
										label={m.asst_set_provider_title()}
									/>
								</h3>
								<p class="mt-1 text-[13px] text-ink-muted">{m.ai_provider_text()}</p>
								<p class="mt-2 text-[13px]" data-testid="asst-chat-info">
									{m.asst_auto_chat_info()}
								</p>
							</div>
							<div class="grid gap-4 md:grid-cols-2">
								<Field
									label={m.ai_provider_url()}
									bind:value={providerUrl}
									hint={m.ai_provider_url_hint()}
								/>
								<div class="flex flex-col gap-1.5" data-testid="asst-model">
									<div class="flex items-end justify-between gap-2">
										<label for="asst-model-input" class="text-sm font-medium">
											{m.asst_set_model_label()}
										</label>
										<button
											type="button"
											class="inline-flex items-center gap-1 text-[13px] font-semibold text-brand-blue hover:underline disabled:opacity-60"
											disabled={modelsBusy}
											onclick={() => loadModels(!!models)}
										>
											<RefreshCw
												class="size-3.5 {modelsBusy ? 'animate-spin' : ''}"
												aria-hidden="true"
											/>{models ? m.asst_models_reload() : m.asst_models_load()}
										</button>
									</div>
									{#if models && models.length && !customModel}
										<select
											id="asst-model-input"
											class="input"
											value={model}
											aria-required="true"
											aria-invalid={modelError ? 'true' : undefined}
											onchange={(e) => pickModel(e.currentTarget.value)}
										>
											{#if !model}<option value="" disabled>{m.asst_models_choose()}</option>{/if}
											{#each models as x (x.id)}
												<option value={x.id}>{modelLabel(x)}</option>
											{/each}
											<option value={OTHER_MODEL}>{m.asst_models_other()}</option>
										</select>
									{:else}
										<input
											id="asst-model-input"
											class="input"
											bind:value={model}
											required
											aria-required="true"
											aria-invalid={modelError ? 'true' : undefined}
											autocomplete="off"
										/>
										{#if models && models.length}
											<button
												type="button"
												class="self-start text-xs font-semibold text-brand-blue hover:underline"
												onclick={() => (customModel = false)}
											>
												{m.asst_models_from_list()}
											</button>
										{/if}
									{/if}
									<p class="text-xs text-ink-faint">
										{modelsInfo && models ? modelsInfo : m.asst_set_model_hint()}
									</p>
									{#if modelsError}
										<p class="text-xs font-medium text-warning-ink" role="status">
											{m.asst_models_failed({ reason: modelsError })}
										</p>
									{/if}
									{#if modelError}
										<p class="text-xs font-medium text-danger-ink">{modelError}</p>
									{/if}
								</div>
								<Field
									label={m.ai_provider_key()}
									type="password"
									autocomplete="off"
									bind:value={apiKey}
									placeholder={settings.apiKeySet
										? m.ai_provider_key_set()
										: m.ai_provider_key_missing()}
									hint={m.ai_provider_key_hint()}
								/>
								{#if settings.apiKeySet}
									<label class="flex items-center gap-2 self-center text-sm">
										<input
											type="checkbox"
											class="size-4 accent-brand-blue"
											bind:checked={clearKey}
										/>
										{m.ai_provider_key_clear()}
									</label>
								{/if}
							</div>
							<div>
								<button type="submit" class="btn btn-primary btn-sm" disabled={busy}>
									<Save class="size-3.5" aria-hidden="true" />{m.common_save()}
								</button>
							</div>
						</form>
					{:else}
						<section class="card flex flex-col gap-2 p-5" aria-labelledby="asst-chat-ro">
							<h3 id="asst-chat-ro" class="font-display text-base font-bold">
								{m.asst_set_provider_title()}
							</h3>
							<p class="text-[13px] text-ink-muted">
								{status.chatConfigured
									? m.asst_set_state_connected()
									: m.asst_set_state_not_set_up()}
							</p>
							<p class="text-[13px]">{m.asst_auto_chat_info()}</p>
						</section>
					{/if}
					{#if canManage && isPlatformAdmin() && session.can('settings:manage')}
						<AssistantSharingPanel />
					{/if}
				</div>
			</div>
			<AssistantConnectPanel mcpUrl={status.mcpUrl} />

			<details class="card p-5" data-testid="asst-advanced">
				<summary class="cursor-pointer font-display text-base font-bold">
					{m.asst_advanced()}
				</summary>
				<p class="mt-1 max-w-[760px] text-[13px] text-ink-muted">{m.asst_advanced_text()}</p>
				<div class="mt-4 flex flex-col gap-4">
					<div class="grid grid-cols-[repeat(auto-fit,minmax(300px,1fr))] gap-4">
						<section
							class="flex flex-col gap-2.5 rounded-xl border-2 border-brand-blue bg-card p-[18px]"
							aria-labelledby="asst-mcp"
						>
							<div class="flex items-center justify-between gap-2">
								<h3 id="asst-mcp" class="flex items-center gap-1.5 text-[15px] font-bold">
									{m.asst_set_mcp_title()}
									<HelpButton id="assistant.settings.mcp" label={m.asst_set_mcp_title()} />
								</h3>
								{#if !status.enabled}
									{@render connState('error', m.asst_set_state_locked())}
								{:else if accounts && allActive.length === 0}
									{@render connState('neutral', m.asst_set_state_no_token())}
								{:else}
									{@render connState('ok', m.asst_set_state_ready())}
								{/if}
							</div>
							<p class="text-[13px] leading-[1.55] text-ink-muted">{m.asst_set_mcp_text()}</p>
							<div
								class="on-dark flex items-center gap-2 rounded-lg bg-brand-anthracite py-1.5 pr-1.5 pl-3 font-mono text-xs text-[#e2e8f0]"
							>
								<span class="min-w-0 flex-1 truncate" data-testid="mcp-url">{status.mcpUrl}</span>
								<CopyButton
									text={status.mcpUrl}
									label={m.asst_set_copy()}
									class="btn btn-sm h-7 shrink-0 bg-white/10 px-2 text-xs text-white hover:bg-white/20"
								/>
							</div>
							<button
								type="button"
								class="self-start text-[13px] font-semibold text-brand-blue hover:underline"
								aria-expanded={showClients}
								aria-controls="asst-clients"
								onclick={() => (showClients = !showClients)}
							>
								{showClients ? m.asst_set_clients_hide() : m.asst_set_clients_show()}
							</button>
						</section>

						<section
							class="flex flex-col gap-2.5 rounded-xl border border-line bg-card p-[18px]"
							aria-labelledby="asst-chat"
						>
							<div class="flex items-center justify-between gap-2">
								<h3 id="asst-chat" class="text-[15px] font-bold">{m.asst_set_chat_title()}</h3>
								{#if status.chatConfigured}
									{@render connState('ok', m.asst_set_state_connected())}
								{:else}
									{@render connState('neutral', m.asst_set_state_not_set_up())}
								{/if}
							</div>
							<p class="text-[13px] leading-[1.55] text-ink-muted">{m.asst_set_chat_text()}</p>
							<div class="flex flex-wrap gap-2 text-[13px]">
								<span class="rounded-md bg-page px-2.5 py-1.5">{m.asst_set_chat_kind_api()}</span>
								<span class="rounded-md bg-page px-2.5 py-1.5">{m.asst_set_chat_kind_local()}</span>
							</div>
							{#if canManage}
								<a
									href="#asst-provider"
									class="self-start text-[13px] font-semibold text-brand-blue hover:underline"
								>
									{m.asst_set_chat_configure()}
								</a>
							{/if}
						</section>

						<section
							class="flex flex-col gap-2.5 rounded-xl border border-line bg-card p-[18px]"
							aria-labelledby="asst-rest"
						>
							<div class="flex items-center justify-between gap-2">
								<h3 id="asst-rest" class="text-[15px] font-bold">{m.asst_set_rest_title()}</h3>
								{#if accounts && allActive.length}
									{@render connState(
										'ok',
										allActive.length === 1
											? m.asst_set_state_token_one()
											: m.asst_set_state_tokens({ count: allActive.length })
									)}
								{:else if accounts}
									{@render connState('neutral', m.asst_set_state_not_set_up())}
								{/if}
							</div>
							<p class="text-[13px] leading-[1.55] text-ink-muted">{m.asst_set_rest_text()}</p>
							{#if canTokens}
								<button
									type="button"
									class="self-start text-[13px] font-semibold text-brand-blue hover:underline"
									onclick={() => openTokens(true)}
								>
									{m.asst_set_token_create()}
								</button>
							{:else}
								<p class="text-xs text-ink-muted">{m.asst_set_token_no_permission()}</p>
							{/if}
						</section>
					</div>

					{#if showClients}
						<section
							id="asst-clients"
							class="card flex flex-col gap-3 p-5"
							aria-labelledby="asst-clients-title"
						>
							<h3 id="asst-clients-title" class="font-display text-base font-bold">
								{m.asst_set_clients_title()}
							</h3>
							<p class="text-[13px] text-ink-muted">{m.ai_mcp_text()}</p>
							<p class="text-[13px]" data-testid="mcp-claude-ai">{m.oauth_mcp_claude_ai()}</p>
							<div class="flex items-center justify-between gap-2">
								<p class="text-sm font-medium">{m.ai_mcp_claude_code()}</p>
								<CopyButton text={claudeCodeCmd} />
							</div>
							<pre
								class="overflow-auto rounded-lg border border-line bg-page px-3 py-2 font-mono text-[12.5px]">{claudeCodeCmd}</pre>
							<div class="flex items-center justify-between gap-2">
								<p class="text-sm font-medium">{m.ai_mcp_json()}</p>
								<CopyButton text={desktopJson} />
							</div>
							<pre
								class="overflow-auto rounded-lg border border-line bg-page px-3 py-2 font-mono text-[12.5px]">{desktopJson}</pre>
							<p class="text-xs text-ink-muted">{m.asst_set_clients_hint()}</p>
						</section>
					{/if}

					<section class="card flex flex-col gap-3.5 p-5" aria-labelledby="asst-account">
						<h3 id="asst-account" class="font-display text-base font-bold">
							{m.asst_set_account_title()}
						</h3>
						{#if !canTokens}
							<p class="text-[13px] text-ink-muted">{m.asst_set_account_no_permission()}</p>
						{:else if !accounts}
							<Spinner label={m.common_loading()} />
						{:else if accounts.length === 0}
							<p class="text-[13px] text-ink-muted">{m.asst_set_account_none()}</p>
							<button
								type="button"
								class="btn btn-secondary btn-sm self-start"
								onclick={() => (createAccountOpen = true)}
							>
								{m.asst_set_account_create()}
							</button>
						{:else}
							<label class="flex flex-col gap-1.5">
								<span class="text-xs font-semibold text-ink-muted">
									{m.asst_set_account_label()}
								</span>
								{#if accounts.length > 1}
									<select
										class="input h-10 border-line-strong font-mono text-[13px]"
										bind:value={accountId}
									>
										{#each accounts as u (u.id)}
											<option value={u.id}>{u.username}</option>
										{/each}
									</select>
								{:else}
									<span
										class="flex h-10 items-center rounded-lg border border-line-strong px-3 font-mono text-[13px]"
									>
										{account?.username}
									</span>
								{/if}
							</label>
							{#if account}
								<dl class="flex flex-col gap-3.5">
									<div class="flex flex-col gap-1.5">
										<dt class="text-xs font-semibold text-ink-muted">
											{m.asst_set_account_role()}
										</dt>
										<dd
											class="flex h-10 items-center rounded-lg border border-line-strong px-3 text-sm"
										>
											{roleLabel(account.role)}{#if account.disabled}<span
													class="ml-2 text-xs font-semibold text-danger-ink"
												>
													{m.asst_set_account_disabled()}
												</span>{/if}
										</dd>
									</div>
									<div class="flex flex-col gap-1.5">
										<dt class="text-xs font-semibold text-ink-muted">
											{m.asst_set_account_tokens()}
										</dt>
										<dd
											class="flex h-10 items-center rounded-lg border border-line-strong px-3 text-sm"
										>
											{accountTokens.length === 1
												? m.asst_set_tokens_one()
												: m.asst_set_tokens({ count: accountTokens.length })}{#if lastUsed}<span
													class="ml-auto text-xs text-ink-muted"
													title={formatDateTime(lastUsed)}
												>
													{m.asst_set_last_used({ when: formatRelative(lastUsed) })}
												</span>{/if}
										</dd>
									</div>
									<div class="flex flex-col gap-1.5">
										<dt class="text-xs font-semibold text-ink-muted">
											{m.asst_set_account_valid()}
										</dt>
										<dd
											class="flex h-10 items-center rounded-lg border border-line-strong px-3 text-sm"
										>
											{validUntil ?? '–'}
										</dd>
									</div>
								</dl>
								<div class="flex flex-wrap gap-2">
									<button
										type="button"
										class="btn btn-secondary btn-sm"
										onclick={() => openTokens(true)}
									>
										{m.asst_set_token_create()}
									</button>
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										onclick={() => openTokens(false)}
									>
										{m.asst_set_tokens_manage()}
									</button>
								</div>
								<p class="text-xs text-ink-muted">{m.asst_set_account_scope()}</p>
							{/if}
						{/if}
					</section>
				</div>
			</details>
		{:else if sub === 'levels'}
			<div class="flex max-w-[960px] flex-col gap-4">
				<AssistantRightsPanel />
				<form class="card p-5" onsubmit={saveRules} aria-labelledby="asst-rules">
					<h3 id="asst-rules" class="flex items-center gap-1.5 font-display text-base font-bold">
						{m.asst_set_rules_title()}
						<HelpButton id="assistant.settings.levels" label={m.asst_set_rules_title()} />
					</h3>
					<p class="mt-1 mb-1.5 text-[13px] text-ink-muted">{m.asst_set_rules_text()}</p>
					<div
						class="grid grid-cols-[140px_minmax(0,1fr)_auto] items-center gap-4 border-b border-line-soft py-3.5"
					>
						<span class="text-sm font-semibold">{categoryLabel('read')}</span>
						<span class="text-[13px] text-ink-muted" title={toolList('read')}>
							{m.asst_set_rule_read()}
						</span>
						<span
							class="inline-flex h-8 items-center rounded-lg bg-chip-ok px-3 text-[13px] font-semibold text-success-ink"
						>
							{m.asst_set_mode_auto()}
						</span>
					</div>
					<div
						class="grid grid-cols-[140px_minmax(0,1fr)_auto] items-center gap-4 border-b border-line-soft py-3.5"
					>
						<span class="text-sm font-semibold">{categoryLabel('change')}</span>
						<span class="text-[13px] text-ink-muted" title={toolList('change')}>
							{m.asst_set_rule_change()}
						</span>
						{@render modeSelect(
							'asst-mode-change',
							categoryLabel('change'),
							change,
							(v) => (change = v)
						)}
					</div>
					<div
						class="grid grid-cols-[140px_minmax(0,1fr)_auto] items-center gap-4 border-b border-line-soft py-3.5"
					>
						<span class="text-sm font-semibold">{m.asst_set_rule_critical_label()}</span>
						<span class="text-[13px] text-ink-muted" title={toolList('critical')}>
							{m.asst_set_rule_critical()}
						</span>
						{@render modeSelect(
							'asst-mode-critical',
							m.asst_set_rule_critical_label(),
							critical,
							(v) => (critical = v)
						)}
					</div>
					<div
						class="grid grid-cols-[140px_minmax(0,1fr)_auto] items-center gap-4 border-b border-line-soft py-3.5"
					>
						<span class="text-sm font-semibold">{m.asst_set_rule_blocked_label()}</span>
						<span class="text-[13px] text-ink-muted">{m.asst_set_rule_blocked()}</span>
						<span
							class="inline-flex h-8 items-center rounded-lg bg-[#f1f3f7] px-3 text-[13px] font-semibold text-[#344054]"
						>
							{m.asst_set_mode_never()}
						</span>
					</div>
					{#if canManage && settings}
						<div class="flex flex-wrap items-end justify-between gap-3 pt-4">
							<label class="flex items-center gap-3 text-[13px]">
								<span>{m.asst_set_expiry_before()}</span>
								<input
									class="input h-9 w-20"
									type="number"
									min="5"
									max="1440"
									bind:value={expiry}
								/>
								<span>{m.asst_set_expiry_after()}</span>
							</label>
							<button type="submit" class="btn btn-primary btn-sm" disabled={busy}>
								<Save class="size-3.5" aria-hidden="true" />{m.common_save()}
							</button>
						</div>
					{/if}
				</form>
			</div>
		{:else if sub === 'tools'}
			<section class="card overflow-hidden" aria-labelledby="asst2-tools">
				<div class="px-5 pt-[18px] pb-3.5">
					<h2 id="asst2-tools" class="flex items-center gap-1.5 font-display text-base font-bold">
						{m.ai_tools_title()}
						<HelpButton id="assistant.settings.tools" label={m.ai_tools_title()} />
					</h2>
					<p class="mt-1 text-[13px] text-ink-muted">{m.ai_tools_text()}</p>
				</div>
				<div class="overflow-x-auto">
					<table class="data-table">
						<thead>
							<tr>
								<th scope="col">{m.ai_tools_col_name()}</th>
								<th scope="col">{m.ai_tools_col_category()}</th>
								<th scope="col">{m.ai_tools_col_permission()}</th>
							</tr>
						</thead>
						<tbody>
							{#each tools as t (t.name)}
								<tr>
									<td>
										<div class="flex flex-col gap-0.5">
											<span class="font-mono text-[13px]">{t.name}</span>
											<span class="text-xs text-ink-muted">{t.title} – {t.description}</span>
										</div>
									</td>
									<td>
										<StatusChip
											small
											tone={t.category === 'read'
												? 'ok'
												: t.category === 'critical'
													? 'error'
													: 'warn'}
											label={categoryLabel(t.category)}
										/>
									</td>
									<td class="font-mono text-xs">{t.permission || '–'}</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			</section>
		{:else}
			{#if !status.enabled}
				<Notice kind="error" title={m.ai_killswitch_banner()}>
					{m.ai_killswitch_active_text()}
				</Notice>
			{/if}
			<div class="max-w-[640px]">
				<section
					class="flex flex-col gap-2.5 rounded-xl border border-[#f5b5b5] bg-card p-5"
					aria-labelledby="asst-kill"
				>
					<h3
						id="asst-kill"
						class="flex items-center gap-1.5 font-display text-base font-bold text-danger-ink"
					>
						{m.ai_killswitch_title()}
						<HelpButton id="assistant.settings.killswitch" label={m.ai_killswitch_title()} />
					</h3>
					<p class="text-[13px] leading-[1.55] text-ink-muted">{m.asst_set_kill_text()}</p>
					{#if canToggle}
						{#if status.enabled}
							<button
								type="button"
								class="btn btn-danger h-[38px]"
								disabled={busy}
								onclick={() => (offOpen = true)}
								data-testid="ai-killswitch-off"
							>
								{m.asst_set_kill()}
							</button>
						{:else}
							<button
								type="button"
								class="btn btn-primary h-[38px]"
								disabled={busy}
								onclick={() => setEnabled(true)}
								data-testid="ai-killswitch-on"
							>
								{m.ai_killswitch_turn_on()}
							</button>
						{/if}
					{:else}
						<p class="text-xs text-ink-muted">{m.ai_killswitch_no_permission()}</p>
					{/if}
				</section>
			</div>
		{/if}
	</div>

	<ConfirmDialog
		bind:open={offOpen}
		title={m.ai_killswitch_confirm_title()}
		confirmLabel={m.asst_set_kill()}
		danger
		{busy}
		onconfirm={() => setEnabled(false)}
	>
		{m.ai_killswitch_confirm_text()}
	</ConfirmDialog>

	{#if canTokens}
		<ServiceAccountDialog
			bind:open={createAccountOpen}
			defaultRole="assistant"
			ondone={onAccountCreated}
		/>
		<ServiceAccountTokensDialog bind:open={tokensOpen} {account} create={tokensCreate} />
	{/if}
{/if}
