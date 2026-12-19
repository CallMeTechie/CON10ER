<script lang="ts">
	import { Check, PlugZap, Save, Sparkles } from '@lucide/svelte';
	import Field from './Field.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '../api/schema';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	type Provider = components['schemas']['AssistantTenantProvider'];

	/**
	 * Einstellungen › Mandant › KI-Assistent › Verbindung (0.8.0): whether the built-in chat is
	 * set up for the tenant and an optional own provider. An own key has precedence; where the
	 * assistant's connection comes from otherwise is not the tenant's concern.
	 */
	let data = $state<Provider | undefined>();
	let failure = $state('');
	let busy = $state(false);
	let providerUrl = $state('');
	let model = $state('');
	let apiKey = $state('');
	let clearKey = $state(false);
	let tested = $state('');
	const canManage = $derived(session.can('assistant:manage'));

	function fill(p: Provider) {
		data = p;
		providerUrl = p.own.providerUrl;
		model = p.own.model;
		apiKey = '';
		clearKey = false;
	}

	$effect(() => {
		void (async () => {
			try {
				fill(await call(api.GET('/assistant/provider')));
			} catch (err) {
				failure = errorMessage(err);
			}
		})();
	});

	const dirty = $derived(
		!!data &&
			(providerUrl.trim() !== data.own.providerUrl ||
				model.trim() !== data.own.model ||
				!!apiKey.trim() ||
				clearKey)
	);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		try {
			fill(
				await call(
					api.PUT('/assistant/provider', {
						body: {
							providerUrl: providerUrl.trim(),
							model: model.trim(),
							apiKey: apiKey.trim() || undefined,
							clearApiKey: clearKey || undefined
						}
					})
				)
			);
			toasts.success(m.ai_settings_saved());
		} catch (err) {
			toasts.error(m.ai_settings_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function test() {
		busy = true;
		tested = '';
		try {
			const r = await call(
				api.POST('/assistant/provider/test', {
					body: {
						providerUrl: providerUrl.trim() || undefined,
						apiKey: apiKey.trim() || undefined
					}
				})
			);
			tested = m.aitenant_tested({ count: r.models, at: formatDateTime(r.checkedAt) });
		} catch (err) {
			toasts.error(m.aitenant_test_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

{#if failure}
	<Notice kind="error" title={m.aitenant_title()}>{failure}</Notice>
{:else if !data}
	<Spinner label={m.common_loading()} />
{:else}
	<section
		class="card flex items-center gap-3.5 p-5"
		aria-labelledby="aitenant-chat"
		data-testid="aitenant-chat"
	>
		<span
			class="grid size-10 flex-none place-items-center rounded-[11px] bg-gradient-to-br from-brand-blue to-brand-cyan"
			aria-hidden="true"
		>
			<Sparkles class="size-5 text-white" />
		</span>
		<div class="flex min-w-0 flex-1 flex-col gap-0.5">
			<div class="flex flex-wrap items-center gap-2.5">
				<h3 id="aitenant-chat" class="font-display text-base font-bold">{m.aitenant_chat()}</h3>
				{#if data.paused}
					<span
						class="rounded-full bg-chip-warn px-2 py-0.5 text-[11px] font-bold text-[#92400e]"
						data-testid="aitenant-state"
					>
						{m.aitenant_paused()}
					</span>
				{:else if data.configured}
					<span
						class="inline-flex items-center gap-1 rounded-full bg-chip-ok px-2 py-0.5 text-[11px] font-bold text-success-ink"
						data-testid="aitenant-state"
					>
						<Check class="size-3" aria-hidden="true" />{m.aitenant_configured()}
					</span>
				{:else}
					<span
						class="rounded-full bg-chip-neutral px-2 py-0.5 text-[11px] font-bold text-ink-muted"
						data-testid="aitenant-state"
					>
						{m.aitenant_not_configured()}
					</span>
				{/if}
			</div>
			<p class="text-[13px] text-ink-muted">
				{data.paused
					? m.aitenant_paused_text({ date: formatDateTime(data.pausedUntil) })
					: data.configured
						? m.aitenant_configured_text()
						: m.aitenant_not_configured_text()}
			</p>
		</div>
	</section>

	<form
		class="card flex flex-col gap-4 p-5"
		onsubmit={save}
		aria-labelledby="aitenant-own"
		novalidate
		data-testid="aitenant-own"
	>
		<div>
			<h3 id="aitenant-own" class="font-display text-base font-bold">
				{m.aitenant_own_title()}
				<span class="text-[13px] font-medium text-ink-faint">{m.aitenant_optional()}</span>
			</h3>
			<p class="mt-1 text-[13px] text-ink-muted">{m.aitenant_own_text()}</p>
		</div>
		<div class="grid gap-4 md:grid-cols-3">
			<Field
				label={m.aitenant_url()}
				bind:value={providerUrl}
				placeholder="https://…"
				hint={m.aitenant_url_hint()}
				disabled={!canManage}
			/>
			<Field
				label={m.aitenant_model()}
				bind:value={model}
				placeholder={m.aitenant_model_placeholder()}
				hint={m.aitenant_model_hint()}
				disabled={!canManage}
			/>
			<Field
				label={m.ai_provider_key()}
				type="password"
				autocomplete="off"
				bind:value={apiKey}
				placeholder={data.own.apiKeySet ? m.ai_provider_key_set() : m.aitenant_key_missing()}
				hint={m.aitenant_key_hint()}
				disabled={!canManage}
			/>
		</div>
		{#if data.own.apiKeySet && canManage}
			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={clearKey} />
				{m.ai_provider_key_clear()}
			</label>
		{/if}
		{#if canManage}
			<div class="flex flex-wrap items-center gap-2.5">
				<button type="submit" class="btn btn-primary btn-sm" disabled={busy || !dirty}>
					<Save class="size-3.5" aria-hidden="true" />{m.common_save()}
				</button>
				<button
					type="button"
					class="btn btn-secondary btn-sm"
					disabled={busy || (!apiKey.trim() && !data.own.apiKeySet)}
					onclick={test}
				>
					<PlugZap class="size-3.5" aria-hidden="true" />{m.aitenant_test()}
				</button>
				{#if tested}<span class="text-xs text-success-ink" role="status">{tested}</span>{/if}
			</div>
		{/if}
	</form>
{/if}
