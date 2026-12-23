<script lang="ts">
	import { ArrowRight } from '@lucide/svelte';
	import ActionMeter from '../ActionMeter.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import Toggle from '../Toggle.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { assistantUsage } from '#lib/approvals.svelte.ts';
	import {
		assistantAutonomy,
		autonomyLevels,
		autonomyName,
		autonomyText,
		type AutonomyLevel
	} from '#lib/assistantautonomy.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { assistantState } from '#lib/shell.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * The gear of the assistant: the person's own level, and the settings of the tenant that
	 * matter in the chat. People without `assistant:manage` read them.
	 */
	const canManage = $derived(session.can('assistant:manage'));
	const autonomy = $derived(assistantAutonomy.value);
	const usage = $derived(assistantUsage.usage);
	const status = $derived(assistantState.status);
	const max = $derived(autonomyLevels.indexOf(autonomy?.max ?? 'auto'));

	let failure = $state('');
	let busy = $state(false);
	let limit = $state<number | null>(null);
	let limitFor = $state<number | undefined>();
	const id = $props.id();

	$effect(() => {
		if (!assistantAutonomy.open) return;
		failure = '';
		void assistantAutonomy.load(session.user?.id ?? '', true);
		void assistantUsage.refresh();
	});
	$effect(() => {
		if (usage && usage.limit !== limitFor) limit = limitFor = usage.limit;
	});

	async function choose(level: AutonomyLevel) {
		if (busy || level === autonomy?.level) return;
		await save(() => assistantAutonomy.setLevel(level));
	}
	async function rules(body: { backupBeforeChange?: boolean; dailyLimit?: number }) {
		await save(async () => {
			await call(api.PUT('/assistant/rules', { body }));
			await assistantUsage.refresh();
		});
	}
	async function save(run: () => Promise<void>) {
		busy = true;
		failure = '';
		try {
			await run();
			toasts.success(m.ai_settings_saved());
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
	const limitOk = $derived(
		limit !== null && Number.isInteger(limit) && limit >= 1 && limit <= 100000
	);
	const close = () => (assistantAutonomy.open = false);
</script>

<Modal
	bind:open={() => assistantAutonomy.open, (v) => (assistantAutonomy.open = v)}
	size="md"
	title={m.asst_quick_title()}
>
	<div class="flex flex-col gap-5" data-testid="assistant-settings">
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<fieldset class="flex flex-col gap-2" disabled={busy}>
			<legend class="mb-2 text-sm font-semibold">{m.asst_level_title()}</legend>
			{#if !autonomy}
				<Spinner label={m.common_loading()} />
			{:else}
				{#each autonomyLevels as l, i (l)}
					{@const off = i > max}
					<label
						class="flex items-start gap-3 rounded-lg border px-3 py-2.5 {off
							? 'cursor-not-allowed opacity-60'
							: 'cursor-pointer'} {autonomy.level === l
							? 'border-brand-blue bg-select'
							: 'border-line hover:border-line-strong'}"
					>
						<input
							type="radio"
							name="{id}-level"
							value={l}
							checked={autonomy.level === l}
							disabled={off}
							class="mt-0.5 size-4 flex-none accent-brand-blue"
							aria-describedby="{id}-{l}"
							onchange={() => void choose(l)}
							data-testid="autonomy-{l}"
						/>
						<span>
							<span class="block text-[13px] font-semibold">
								{autonomyName(l)}{#if l === 'auto'}<span
										class="ml-1.5 text-xs font-normal text-ink-muted"
									>
										{m.asst_rights_default()}
									</span>{/if}
							</span>
							<span id="{id}-{l}" class="block text-xs text-ink-muted">{autonomyText(l)}</span>
						</span>
					</label>
				{/each}
				{#if autonomy.limitedBy}
					<p class="text-xs text-ink-muted" data-testid="autonomy-limited">
						{autonomy.limitedBy === 'tenant'
							? m.asst_level_limited({ level: autonomyName(autonomy.effective) })
							: m.asst_level_limited_second()}
					</p>
				{:else if max < 2}
					<p class="text-xs text-ink-muted">
						{m.asst_level_max({ level: autonomyName(autonomy.max) })}
					</p>
				{/if}
				<p class="text-xs text-ink-muted">{m.asst_level_always()}</p>
			{/if}
		</fieldset>

		<section class="flex flex-col gap-3 border-t border-line pt-4" aria-labelledby="{id}-all">
			<div>
				<h3 id="{id}-all" class="text-sm font-semibold">{m.asst_quick_tenant()}</h3>
				{#if !canManage}
					<p class="text-xs text-ink-muted">{m.asst_quick_readonly()}</p>
				{/if}
			</div>
			{#if usage}
				<div class="flex items-center justify-between gap-3 text-[13px]">
					<span>{m.asst_quick_backup()}</span>
					{#if canManage}
						<Toggle
							checked={usage.backupBeforeChange}
							label={m.asst_quick_backup()}
							disabled={busy}
							onchange={(on) => void rules({ backupBeforeChange: on })}
						/>
					{:else}
						<b class="font-semibold">
							{usage.backupBeforeChange ? m.asst_quick_on() : m.asst_quick_off()}
						</b>
					{/if}
				</div>
				<ActionMeter used={usage.used} limit={usage.limit} />
				{#if canManage}
					<form
						class="flex items-center justify-between gap-3 text-[13px]"
						onsubmit={(e) => {
							e.preventDefault();
							if (limitOk && limit !== null) void rules({ dailyLimit: limit });
						}}
					>
						<label for="{id}-limit">{m.asst_quick_limit()}</label>
						<span class="flex items-center gap-2">
							<input
								id="{id}-limit"
								type="number"
								min="1"
								max="100000"
								class="input h-9 w-24 text-right"
								bind:value={limit}
							/>
							<button
								type="submit"
								class="btn btn-secondary btn-sm h-9"
								disabled={busy || !limitOk || limit === usage.limit}
							>
								{m.common_save()}
							</button>
						</span>
					</form>
				{/if}
			{/if}
			{#if status?.model}
				<div class="flex items-center justify-between gap-3 text-[13px]">
					<span>{m.asst_quick_model()}</span>
					<b class="min-w-0 truncate font-semibold">{status.model}</b>
				</div>
			{/if}
			{#if canManage}
				<a
					href="/settings/tenant/assistant"
					class="inline-flex items-center gap-1 self-start text-[13px] font-semibold text-brand-blue hover:underline"
					onclick={close}
				>
					{m.asst_quick_all()}<ArrowRight class="size-3.5" aria-hidden="true" />
				</a>
			{/if}
		</section>
	</div>
</Modal>
