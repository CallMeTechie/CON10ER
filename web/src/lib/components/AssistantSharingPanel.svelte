<script lang="ts">
	import { Info, Save } from '@lucide/svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '../api/schema';
	import { tenantInitials } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatEuro, formatMonth, m } from '#lib/i18n.ts';

	type Sharing = components['schemas']['AssistantSharing'];
	type Row = components['schemas']['AssistantSharingTenant'];

	/**
	 * "Für Mandanten freigeben" (0.8.0, Einstellungen › Server › KI-Assistent): which tenants
	 * use the operator's provider key, their monthly limits and this month's estimated cost.
	 */
	let data = $state<Sharing | undefined>();
	let failure = $state('');
	let busy = $state(false);
	// Form state per tenant and for the defaults (limits as text, euros).
	let share = $state<Record<string, boolean>>({});
	let limit = $state<Record<string, string>>({});
	let defShare = $state(true);
	let defLimit = $state('');
	let priceIn = $state('');
	let priceOut = $state('');

	const euros = (n: number) => (n > 0 ? String(n).replace('.', ',') : '');
	const parse = (s: string) => {
		const v = Number(s.trim().replace(',', '.') || '0');
		return Number.isFinite(v) && v >= 0 ? v : NaN;
	};

	function fill(s: Sharing) {
		data = s;
		share = Object.fromEntries(s.tenants.map((t) => [t.id, t.share]));
		limit = Object.fromEntries(s.tenants.map((t) => [t.id, euros(t.limit)]));
		defShare = s.defaults.share;
		defLimit = euros(s.defaults.limit);
		priceIn = String(s.prices.inputPer1k).replace('.', ',');
		priceOut = String(s.prices.outputPer1k).replace('.', ',');
	}

	async function load() {
		try {
			fill(await call(api.GET('/assistant/sharing')));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		void load();
	});

	const invalid = $derived(
		[defLimit, priceIn, priceOut, ...Object.values(limit)].some((v) => Number.isNaN(parse(v)))
	);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!data || invalid) return;
		busy = true;
		try {
			fill(
				await call(
					api.PUT('/assistant/sharing', {
						body: {
							prices: { inputPer1k: parse(priceIn), outputPer1k: parse(priceOut) },
							defaults: { share: defShare, limit: parse(defLimit) },
							tenants: data.tenants
								.filter((t) => !t.operator)
								.map((t) => ({
									id: t.id,
									share: share[t.id] ?? t.share,
									limit: parse(limit[t.id] ?? '')
								}))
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

	const kindLabel = (t: Row) =>
		t.operator
			? m.aishare_kind_own()
			: t.provider
				? m.aishare_kind_provider()
				: t.sub
					? m.aishare_kind_sub()
					: m.aishare_kind_tenant();
	const pct = (t: Row) => (t.limit > 0 ? Math.min(100, Math.round((t.used / t.limit) * 100)) : 0);
	const swClass = (on: boolean) =>
		`relative block h-[22px] w-10 flex-none rounded-full transition-colors ${on ? 'bg-brand-blue' : 'bg-line-strong'}`;
	const knobClass = (on: boolean) =>
		`absolute top-[3px] left-[3px] size-4 rounded-full bg-white transition-transform ${on ? 'translate-x-[18px]' : ''}`;
</script>

{#if failure}
	<Notice kind="error" title={m.aishare_title()}>{failure}</Notice>
{:else if !data}
	<Spinner label={m.common_loading()} />
{:else}
	<form
		class="card overflow-hidden"
		onsubmit={save}
		aria-labelledby="aishare-title"
		data-testid="assistant-sharing"
		novalidate
	>
		<div class="flex flex-col gap-1 px-5 pt-4 pb-3">
			<div class="flex flex-wrap items-center justify-between gap-2">
				<h3 id="aishare-title" class="font-display text-base font-bold">{m.aishare_title()}</h3>
				<span class="text-xs text-ink-faint">
					{m.aishare_month({ month: formatMonth(data.month), days: data.daysLeft })}
				</span>
			</div>
			<p class="text-[13px] text-ink-muted">{m.aishare_text()}</p>
			<p class="text-[13px] text-ink-muted" data-testid="aishare-total">
				{m.aishare_total()} <b class="text-ink">{formatEuro(data.totalCost)}</b>
			</p>
		</div>
		<div class="overflow-x-auto">
			<table class="data-table w-full">
				<thead>
					<tr>
						<th>{m.aishare_col_tenant()}</th>
						<th>{m.aishare_col_own()}</th>
						<th>{m.aishare_col_share()}</th>
						<th>{m.aishare_col_limit()}</th>
						<th>{m.aishare_col_used({ month: formatMonth(data.month).split(' ')[0] ?? '' })}</th>
					</tr>
				</thead>
				<tbody>
					{#each data.tenants as t (t.id)}
						{@const on = t.operator || (share[t.id] ?? t.share)}
						<tr data-testid="aishare-row">
							<td class="whitespace-nowrap">
								<span class="flex items-center gap-2.5">
									<span
										class="grid size-[26px] flex-none place-items-center rounded-md bg-[#475467] text-[10.5px] font-bold text-white"
										aria-hidden="true"
									>
										{tenantInitials(t.name)}
									</span>
									<span class="flex flex-col">
										<b class="text-[13px]">{t.name}</b>
										<span class="text-xs text-ink-faint">{kindLabel(t)}</span>
									</span>
								</span>
							</td>
							<td>
								{#if t.ownKey}
									<span
										class="rounded-full bg-chip-ok px-2 py-0.5 text-[11px] font-bold tracking-[0.04em] text-success-ink uppercase"
									>
										{m.aishare_own_set()}
									</span>
								{:else}
									<span class="text-xs text-ink-faint">{m.aishare_own_none()}</span>
								{/if}
							</td>
							<td>
								<span class="flex items-center gap-2">
									<button
										type="button"
										role="switch"
										aria-checked={on}
										aria-label={m.aishare_share_label({ tenant: t.name })}
										class="disabled:cursor-not-allowed disabled:opacity-50"
										disabled={t.operator || busy}
										onclick={() => (share[t.id] = !(share[t.id] ?? t.share))}
										data-testid="aishare-toggle"
									>
										<span class={swClass(on)} aria-hidden="true">
											<span class={knobClass(on)}></span>
										</span>
									</button>
									<span class="text-xs {on && !t.operator ? 'font-semibold' : 'text-ink-faint'}">
										{t.operator ? m.aishare_always() : on ? m.aishare_on() : m.aishare_off()}
									</span>
								</span>
							</td>
							<td>
								{#if t.operator}
									<span class="text-xs text-ink-faint">{m.aishare_no_limit()}</span>
								{:else if !on}
									<span class="text-xs text-ink-faint">–</span>
								{:else}
									<label class="inline-flex items-center gap-1.5">
										<span class="sr-only">{m.aishare_limit_label({ tenant: t.name })}</span>
										<input
											class="input h-[30px] w-20 px-2.5 text-[13px]"
											inputmode="decimal"
											placeholder="–"
											bind:value={limit[t.id]}
											aria-invalid={Number.isNaN(parse(limit[t.id] ?? '')) ? 'true' : undefined}
											data-testid="aishare-limit"
										/>
										<span class="text-xs text-ink-faint">{m.aishare_per_month()}</span>
									</label>
								{/if}
							</td>
							<td>
								{#if t.ownKey}
									<span class="text-xs text-ink-faint">{m.aishare_uses_own()}</span>
								{:else if !on}
									<span class="text-xs text-ink-faint">–</span>
								{:else}
									<span class="flex flex-col gap-1">
										<span class="text-xs">
											<b>{formatEuro(t.used)}</b>{#if t.limit > 0}
												{' '}{m.aishare_of({ limit: formatEuro(t.limit) })}{/if}
											{#if t.paused}
												<span class="ml-1 font-semibold text-danger-ink">{m.aishare_paused()}</span>
											{/if}
										</span>
										{#if t.limit > 0}
											<span
												class="h-1.5 w-24 overflow-hidden rounded-full bg-line"
												aria-hidden="true"
											>
												<span
													class="block h-full rounded-full {pct(t) >= 100
														? 'bg-danger-strong'
														: pct(t) >= 80
															? 'bg-[#f59e0b]'
															: 'bg-brand-blue'}"
													style:width="{pct(t)}%"
												></span>
											</span>
										{/if}
									</span>
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		<div
			class="flex flex-wrap items-center gap-3 border-t border-line bg-[#fafbfd] px-5 py-3"
			data-testid="aishare-defaults"
		>
			<button
				type="button"
				role="switch"
				aria-checked={defShare}
				aria-label={m.aishare_default_title()}
				disabled={busy}
				onclick={() => (defShare = !defShare)}
			>
				<span class={swClass(defShare)} aria-hidden="true">
					<span class={knobClass(defShare)}></span>
				</span>
			</button>
			<span class="flex min-w-0 flex-1 flex-col">
				<b class="text-[13px]">{m.aishare_default_title()}</b>
				<span class="text-xs text-ink-faint">{m.aishare_default_text()}</span>
			</span>
			<label class="inline-flex items-center gap-1.5 text-xs text-ink-muted">
				{m.aishare_default_limit()}
				<input
					class="input h-[30px] w-20 px-2.5 text-[13px]"
					inputmode="decimal"
					placeholder="–"
					bind:value={defLimit}
				/>
				{m.aishare_per_month()}
			</label>
		</div>
		<div class="flex flex-wrap items-end gap-3 border-t border-line px-5 py-3">
			<span class="flex min-w-0 flex-[1_1_220px] flex-col">
				<b class="text-[13px]">{m.aishare_prices_title()}</b>
				<span class="text-xs text-ink-faint">{m.aishare_prices_text()}</span>
			</span>
			<label class="flex flex-col gap-1 text-xs text-ink-muted">
				{m.aishare_price_in()}
				<input
					class="input h-[30px] w-24 px-2.5 text-[13px]"
					inputmode="decimal"
					bind:value={priceIn}
				/>
			</label>
			<label class="flex flex-col gap-1 text-xs text-ink-muted">
				{m.aishare_price_out()}
				<input
					class="input h-[30px] w-24 px-2.5 text-[13px]"
					inputmode="decimal"
					bind:value={priceOut}
				/>
			</label>
			<button
				type="submit"
				class="btn btn-primary btn-sm"
				disabled={busy || invalid}
				data-testid="aishare-save"
			>
				<Save class="size-3.5" aria-hidden="true" />{m.common_save()}
			</button>
		</div>
	</form>
	<div
		class="flex items-start gap-2.5 rounded-[10px] border border-[#bae6fd] bg-[#f0f9ff] px-3.5 py-2.5 text-[12.8px] text-[#075985]"
	>
		<Info class="mt-px size-4 flex-none" aria-hidden="true" />
		<span>{m.aishare_limit_info()}</span>
	</div>
{/if}
