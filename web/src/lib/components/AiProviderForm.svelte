<script lang="ts">
	import { RefreshCw } from '@lucide/svelte';
	import { errorMessage, type AssistantModel } from '#lib/api/client.ts';
	import type { components } from '../api/schema';
	import { plainField, secretField } from '#lib/autofill.ts';
	import { AI_PROVIDERS, providerFor, type AiProviderId } from '#lib/ai-providers.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	type ModelList = components['schemas']['AssistantModelList'];

	/**
	 * The connection to a model provider (0.8.1), shared by Einstellungen › Server › KI-Anbindung
	 * and Einstellungen › Mandant › KI-Assistent › Verbindung: first the provider (preset with
	 * its address, or an own/compatible one with an editable address), then the API key, then
	 * the model from the provider's list ("Anderes Modell" for free input). The fields carry
	 * no login semantics, so browsers do not fill in the saved CON10ER login.
	 */
	let {
		idPrefix,
		providerUrl = $bindable(''),
		model = $bindable(''),
		apiKey = $bindable(''),
		clearKey = $bindable(false),
		apiKeySet,
		keyPlaceholder,
		keyHint,
		modelError,
		modelHint,
		disabled = false,
		listModels
	}: {
		/** Prefix of the element ids (two forms may be on one page). */
		idPrefix: string;
		providerUrl?: string;
		model?: string;
		apiKey?: string;
		clearKey?: boolean;
		apiKeySet: boolean;
		keyPlaceholder: string;
		keyHint: string;
		modelError?: string;
		/** Hint under the model (default: the operator's, the chat needs a model). */
		modelHint?: string;
		disabled?: boolean;
		/** Asks the provider for its models, with the address and key of the form. */
		listModels: (body: {
			providerUrl?: string;
			apiKey?: string;
			refresh?: boolean;
		}) => Promise<ModelList>;
	} = $props();

	const OTHER_MODEL = '__other__';
	// The provider is chosen once from the stored address; afterwards only by the person.
	let provider = $state<AiProviderId>(providerFor(providerUrl));
	const preset = $derived(AI_PROVIDERS.find((p) => p.id === provider));
	let models = $state<AssistantModel[] | undefined>();
	let modelsBusy = $state(false);
	let modelsError = $state('');
	let modelsInfo = $state('');
	let customModel = $state(false);
	let autoLoaded = false;

	$effect(() => {
		// With a stored key the list is there right away (once).
		if (apiKeySet && !autoLoaded) {
			autoLoaded = true;
			void loadModels(false);
		}
	});

	function pickProvider(id: AiProviderId) {
		provider = id;
		const p = AI_PROVIDERS.find((x) => x.id === id);
		if (p?.url) providerUrl = p.url;
		else if (AI_PROVIDERS.some((x) => x.url && x.url === providerUrl.trim())) providerUrl = '';
		// The list belongs to the provider it came from.
		models = undefined;
		modelsInfo = '';
		modelsError = '';
	}

	async function loadModels(refresh: boolean) {
		modelsBusy = true;
		modelsError = '';
		try {
			const res = await listModels({
				providerUrl: preset?.url || providerUrl.trim() || undefined,
				apiKey: apiKey.trim() || undefined,
				refresh: refresh || undefined
			});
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
	const canLoad = $derived(!disabled && (!!apiKey.trim() || (apiKeySet && !clearKey)));
</script>

<div class="grid gap-4 md:grid-cols-2" data-testid="{idPrefix}-provider-form">
	<div class="flex flex-col gap-1.5">
		<label for="{idPrefix}-ai-provider" class="text-sm font-medium">{m.aiform_provider()}</label>
		<select
			id="{idPrefix}-ai-provider"
			class="input"
			value={provider}
			{disabled}
			{...plainField('ai-provider')}
			onchange={(e) => pickProvider(e.currentTarget.value as AiProviderId)}
		>
			{#each AI_PROVIDERS as p (p.id)}
				<option value={p.id}>{p.label()}</option>
			{/each}
		</select>
		<p class="text-xs text-ink-faint">{m.aiform_provider_hint()}</p>
	</div>
	<div class="flex flex-col gap-1.5">
		<label for="{idPrefix}-ai-url" class="text-sm font-medium">{m.ai_provider_url()}</label>
		{#if preset?.url}
			<input
				id="{idPrefix}-ai-url"
				class="input font-mono text-[13px]"
				value={preset.url}
				readonly
				{...plainField('ai-base-url')}
			/>
		{:else}
			<input
				id="{idPrefix}-ai-url"
				class="input font-mono text-[13px]"
				type="url"
				inputmode="url"
				placeholder="https://…"
				bind:value={providerUrl}
				{disabled}
				{...plainField('ai-base-url')}
				oninput={() => (models = undefined)}
			/>
		{/if}
		<p class="text-xs text-ink-faint">
			{preset?.url ? m.aiform_url_preset() : m.ai_provider_url_hint()}
		</p>
	</div>
	<div class="flex flex-col gap-1.5">
		<label for="{idPrefix}-ai-key" class="text-sm font-medium">{m.ai_provider_key()}</label>
		<input
			id="{idPrefix}-ai-key"
			class="input font-mono text-[13px]"
			bind:value={apiKey}
			placeholder={keyPlaceholder}
			{disabled}
			{...secretField('ai-api-key')}
		/>
		<p class="text-xs text-ink-faint">{keyHint}</p>
		{#if apiKeySet && !disabled}
			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={clearKey} />
				{m.ai_provider_key_clear()}
			</label>
		{/if}
	</div>
	<div class="flex flex-col gap-1.5" data-testid="{idPrefix}-model">
		<div class="flex items-end justify-between gap-2">
			<label for="{idPrefix}-ai-model" class="text-sm font-medium">
				{m.asst_set_model_label()}
			</label>
			<button
				type="button"
				class="inline-flex items-center gap-1 text-[13px] font-semibold text-brand-blue hover:underline disabled:opacity-60 disabled:hover:no-underline"
				disabled={modelsBusy || !canLoad}
				title={canLoad ? undefined : m.aiform_models_need_key()}
				onclick={() => loadModels(!!models)}
			>
				<RefreshCw class="size-3.5 {modelsBusy ? 'animate-spin' : ''}" aria-hidden="true" />{models
					? m.asst_models_reload()
					: m.asst_models_load()}
			</button>
		</div>
		{#if models && models.length && !customModel}
			<select
				id="{idPrefix}-ai-model"
				class="input"
				value={model}
				aria-required="true"
				aria-invalid={modelError ? 'true' : undefined}
				{disabled}
				{...plainField('ai-model')}
				onchange={(e) => pickModel(e.currentTarget.value)}
			>
				{#if !model}<option value="" disabled>{m.asst_models_choose()}</option>{/if}
				{#each models as x (x.id)}
					<option value={x.id}>{modelLabel(x)}</option>
				{/each}
				<option value={OTHER_MODEL}>{m.asst_models_other()}</option>
			</select>
		{:else if models || modelsError || model}
			<input
				id="{idPrefix}-ai-model"
				class="input"
				bind:value={model}
				placeholder={m.aitenant_model_placeholder()}
				aria-required="true"
				aria-invalid={modelError ? 'true' : undefined}
				{disabled}
				{...plainField('ai-model')}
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
		{:else}
			<select id="{idPrefix}-ai-model" class="input" disabled {...plainField('ai-model')}>
				<option>{canLoad ? m.aiform_models_press_load() : m.aiform_models_need_key()}</option>
			</select>
		{/if}
		<p class="text-xs text-ink-faint">
			{modelsInfo && models ? modelsInfo : (modelHint ?? m.asst_set_model_hint())}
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
</div>
