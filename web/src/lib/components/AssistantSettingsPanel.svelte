<script lang="ts">
	import { Power, Save } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import CopyButton from './CopyButton.svelte';
	import Field from './Field.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import StatusChip from './StatusChip.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		approvalSummary,
		categoryLabel,
		type AssistantSettings,
		type AssistantStatus,
		type AssistantTool
	} from '#lib/approvals.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	type Mode = 'approval' | 'four_eyes';

	let status = $state<AssistantStatus | undefined>();
	let settings = $state<AssistantSettings | undefined>();
	let tools = $state<AssistantTool[]>([]);
	let failure = $state('');
	let busy = $state(false);
	let offOpen = $state(false);

	// Form state
	let providerUrl = $state('');
	let model = $state('');
	let apiKey = $state('');
	let clearKey = $state(false);
	let change = $state<Mode>('approval');
	let critical = $state<Mode>('four_eyes');
	let expiry = $state('30');

	const canToggle = $derived(session.can('settings:manage'));
	const canManage = $derived(session.can('assistant:manage'));

	function fill(s: AssistantSettings) {
		settings = s;
		providerUrl = s.providerUrl;
		model = s.model;
		change = s.levels.change;
		critical = s.levels.critical;
		expiry = String(s.expiryMinutes);
		apiKey = '';
		clearKey = false;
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
	}
	$effect(() => {
		void load();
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

	async function save(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		try {
			const s = await call(
				api.PUT('/assistant/settings', {
					body: {
						providerUrl: providerUrl.trim(),
						model: model.trim(),
						apiKey: apiKey.trim() || undefined,
						clearApiKey: clearKey || undefined,
						levels: { change, critical },
						expiryMinutes: Number(expiry)
					}
				})
			);
			fill(s);
			status = await call(api.GET('/assistant/status'));
			toasts.success(m.ai_settings_saved());
		} catch (err) {
			toasts.error(m.ai_settings_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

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
</script>

{#if failure}
	<Notice kind="error" title={m.ai_settings_load_failed()}>{failure}</Notice>
{/if}

{#if !status}
	{#if !failure}<Spinner label={m.common_loading()} />{/if}
{:else}
	<div class="flex flex-col gap-5">
		<section
			class="card flex flex-col gap-4 border-2 p-5 {status.enabled
				? 'border-line'
				: 'border-status-danger'}"
			aria-labelledby="ai-killswitch"
		>
			<div class="flex flex-wrap items-center justify-between gap-3">
				<div class="flex flex-col gap-1">
					<h2 id="ai-killswitch" class="flex items-center gap-2 font-display text-lg font-semibold">
						<Power class="size-5" aria-hidden="true" />{m.ai_killswitch_title()}
					</h2>
					<p class="text-sm text-ink-muted">{m.ai_killswitch_text()}</p>
				</div>
				<span data-testid="ai-state">
					<StatusChip
						tone={status.enabled ? 'ok' : 'error'}
						label={status.enabled ? m.ai_state_on() : m.ai_state_off()}
					/>
				</span>
			</div>
			{#if !status.enabled}
				<div
					class="rounded-lg border-2 border-status-danger bg-chip-error px-4 py-3 text-sm font-semibold"
					role="status"
				>
					{m.ai_killswitch_active_text()}
				</div>
			{/if}
			{#if status.changedBy && status.changedAt}
				<p class="text-xs text-ink-muted">
					{m.ai_killswitch_changed({
						user: status.changedBy,
						at: formatDateTime(status.changedAt)
					})}
				</p>
			{/if}
			{#if canToggle}
				<div>
					{#if status.enabled}
						<button
							type="button"
							class="btn btn-danger"
							disabled={busy}
							onclick={() => (offOpen = true)}
							data-testid="ai-killswitch-off"
						>
							<Power class="size-4" aria-hidden="true" />{m.ai_killswitch_turn_off()}
						</button>
					{:else}
						<button
							type="button"
							class="btn btn-primary"
							disabled={busy}
							onclick={() => setEnabled(true)}
							data-testid="ai-killswitch-on"
						>
							<Power class="size-4" aria-hidden="true" />{m.ai_killswitch_turn_on()}
						</button>
					{/if}
				</div>
			{:else}
				<p class="text-xs text-ink-muted">{m.ai_killswitch_no_permission()}</p>
			{/if}
		</section>

		{#if canManage && settings}
			<form class="card flex flex-col gap-4 p-5" onsubmit={save} aria-labelledby="ai-provider">
				<h2 id="ai-provider" class="font-display text-lg font-semibold">{m.ai_provider_title()}</h2>
				<p class="text-sm text-ink-muted">{m.ai_provider_text()}</p>
				<div class="grid gap-4 md:grid-cols-2">
					<Field
						label={m.ai_provider_url()}
						bind:value={providerUrl}
						hint={m.ai_provider_url_hint()}
					/>
					<Field label={m.ai_provider_model()} bind:value={model} />
					<Field
						label={m.ai_provider_key()}
						type="password"
						autocomplete="off"
						bind:value={apiKey}
						placeholder={settings.apiKeySet ? m.ai_provider_key_set() : m.ai_provider_key_missing()}
						hint={m.ai_provider_key_hint()}
					/>
					{#if settings.apiKeySet}
						<label class="flex items-center gap-2 self-end text-sm">
							<input type="checkbox" bind:checked={clearKey} />{m.ai_provider_key_clear()}
						</label>
					{/if}
				</div>

				<h2 class="mt-2 font-display text-lg font-semibold">{m.ai_levels_title()}</h2>
				<p class="text-sm text-ink-muted">{m.ai_levels_text()}</p>
				<div class="grid gap-4 md:grid-cols-3">
					<label class="flex flex-col gap-1.5 text-sm">
						<span class="font-medium">{categoryLabel('change')}</span>
						<select class="input" bind:value={change}>
							<option value="approval">{m.ai_level_approval()}</option>
							<option value="four_eyes">{m.ai_level_four_eyes()}</option>
						</select>
					</label>
					<label class="flex flex-col gap-1.5 text-sm">
						<span class="font-medium">{categoryLabel('critical')}</span>
						<select class="input" bind:value={critical}>
							<option value="approval">{m.ai_level_approval()}</option>
							<option value="four_eyes">{m.ai_level_four_eyes()}</option>
						</select>
					</label>
					<Field
						label={m.ai_expiry()}
						type="number"
						min="5"
						max="1440"
						bind:value={expiry}
						hint={m.ai_expiry_hint()}
					/>
				</div>
				<div>
					<button type="submit" class="btn btn-primary" disabled={busy}>
						<Save class="size-4" aria-hidden="true" />{m.common_save()}
					</button>
				</div>
			</form>
		{/if}

		<section class="card flex flex-col gap-3 p-5" aria-labelledby="ai-mcp">
			<h2 id="ai-mcp" class="font-display text-lg font-semibold">{m.ai_mcp_title()}</h2>
			<p class="text-sm text-ink-muted">{m.ai_mcp_text()}</p>
			<div class="flex flex-wrap items-center gap-2 text-sm">
				<span class="label-caps">{m.ai_mcp_url()}</span>
				<code class="rounded bg-line-soft px-2 py-1 font-mono text-[13px]" data-testid="mcp-url">
					{status.mcpUrl}
				</code>
				<CopyButton text={status.mcpUrl} />
			</div>
			<p class="text-sm font-medium">{m.ai_mcp_claude_code()}</p>
			<pre
				class="overflow-auto rounded-lg border border-line bg-line-soft px-3 py-2 font-mono text-[12.5px]">{claudeCodeCmd}</pre>
			<p class="text-sm font-medium">{m.ai_mcp_json()}</p>
			<pre
				class="overflow-auto rounded-lg border border-line bg-line-soft px-3 py-2 font-mono text-[12.5px]">{desktopJson}</pre>
			<p class="text-xs text-ink-muted">{m.ai_mcp_hint()}</p>
		</section>

		{#if tools.length}
			<section class="card overflow-x-auto" aria-labelledby="ai-tools">
				<h2 id="ai-tools" class="px-5 pt-5 font-display text-lg font-semibold">
					{m.ai_tools_title()}
				</h2>
				<p class="px-5 pt-1 text-sm text-ink-muted">{m.ai_tools_text()}</p>
				<table class="data-table mt-3 min-w-[700px]">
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
									<span class="font-mono text-[13px]">{t.name}</span>
									<div class="text-xs text-ink-muted">{t.title}</div>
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
			</section>
		{/if}
	</div>

	<ConfirmDialog
		bind:open={offOpen}
		title={m.ai_killswitch_confirm_title()}
		confirmLabel={m.ai_killswitch_turn_off()}
		danger
		{busy}
		onconfirm={() => setEnabled(false)}
	>
		{m.ai_killswitch_confirm_text()}
	</ConfirmDialog>
{/if}
