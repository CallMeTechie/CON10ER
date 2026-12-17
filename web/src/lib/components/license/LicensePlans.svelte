<script lang="ts">
	import EditionBadge from '#lib/components/EditionBadge.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		featureLabel,
		formatPrice,
		plans,
		shopLink,
		type FeatureKey,
		type LicenseStatus
	} from '#lib/license.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { getLocale, m } from '#lib/i18n.ts';

	let {
		status,
		onback,
		onchange
	}: {
		status: LicenseStatus;
		onback: () => void;
		onchange: (s: LicenseStatus) => void;
	} = $props();

	type Term = 'month' | 'year' | 'lifetime';
	let term = $state<Term>('month');
	let shopUrl = $state('');
	let saving = $state(false);
	const uid = $props.id();

	$effect(() => {
		shopUrl = status.shopUrl === status.customerUrl ? '' : status.shopUrl;
	});

	const locale = $derived(getLocale());
	const eur = (n: number) => formatPrice(n, locale);

	/** The card of the own licence ("Dein Plan"). */
	const current = $derived.by((): 'community' | 'pro' | 'provider' | 'unlimited' | 'operator' => {
		if (status.state === 'none') return 'community';
		const plan = status.plan ?? '';
		if (status.licensedEdition === 'operator') return 'operator';
		if (status.licensedEdition === 'provider')
			return plan.includes('unlimited') ? 'unlimited' : 'provider';
		if (status.licensedEdition === 'pro') return 'pro';
		return 'community';
	});

	const proPrice = $derived(
		term === 'month' ? plans.pro.month : term === 'year' ? plans.pro.year : plans.pro.lifetime
	);
	const proPer = $derived(
		term === 'month' ? m.lic_per_month() : term === 'year' ? m.lic_per_year() : m.lic_once()
	);
	const proAlt = $derived(
		term === 'month'
			? m.lic_pro_alt_month()
			: term === 'year'
				? m.lic_pro_alt_year()
				: m.lic_pro_alt_lifetime()
	);
	const proPlan = $derived(
		term === 'month'
			? 'con10er-pro-monthly'
			: term === 'year'
				? 'con10er-pro-yearly'
				: 'con10er-pro-lifetime'
	);

	type Cell = number | boolean;
	const rows: { label: string; cells: [Cell, Cell, Cell, Cell] }[] = [
		{ label: featureLabel('max_hosts'), cells: [plans.community.hosts, plans.pro.hosts, -1, -1] },
		{ label: featureLabel('max_tenants'), cells: [false, false, plans.provider.tenants, -1] },
		...(
			[
				['tenant_ips', false, false],
				['sso', false, true],
				['four_eyes', false, true],
				['monitoring_alerts', false, true],
				['app_catalog_git', false, true],
				['wildcard_certs', false, true],
				['custom_branding', false, false],
				['priority_support', false, false]
			] as [FeatureKey, boolean, boolean][]
		).map(([k, c, p]) => ({
			label: k === 'sso' ? m.lic_plans_sso() : featureLabel(k),
			cells: [c, p, true, true] as [Cell, Cell, Cell, Cell]
		})),
		{ label: m.lic_f_basics(), cells: [true, true, true, true] }
	];

	async function saveShop(e: SubmitEvent) {
		e.preventDefault();
		saving = true;
		try {
			onchange(await call(api.PUT('/license/settings', { body: { shopUrl: shopUrl.trim() } })));
			toasts.success(m.lic_shop_saved());
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			saving = false;
		}
	}
</script>

{#snippet yourPlan()}
	<span
		class="rounded-full bg-brand-blue px-2 py-[3px] text-[11px] font-bold tracking-[.04em] text-white uppercase"
	>
		{m.lic_your_plan()}
	</span>
{/snippet}

{#snippet cell(v: Cell)}
	{#if v === true}
		<svg
			width="16"
			height="16"
			viewBox="0 0 24 24"
			fill="none"
			stroke="#0F766E"
			stroke-width="2.6"
			stroke-linecap="round"
			class="ml-auto"
			role="img"
			aria-label={m.lic_f_included()}
		>
			<path d="M5 12.5l4.5 4.5L19 7.5" />
		</svg>
	{:else if v === false}
		<span class="text-dot-neutral" role="img" aria-label={m.lic_f_missing()}>–</span>
	{:else if v === -1}
		{m.lic_unlimited()}
	{:else}
		{v}
	{/if}
{/snippet}

<div class="flex flex-col gap-5">
	<div class="flex flex-wrap items-center justify-between gap-2">
		<span class="flex items-center gap-2.5">
			<h2 class="font-display text-base font-bold">{m.lic_plans_title()}</h2>
			<button type="button" class="text-[13px] font-semibold text-brand-blue" onclick={onback}>
				{m.lic_back()}
			</button>
		</span>
		<span class="text-[13px] text-ink-muted">{m.lic_prices_euro()}</span>
	</div>

	<div class="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
		<!-- Community -->
		<article
			class="plan flex min-w-0 flex-col gap-3 rounded-[14px] bg-white p-5 {current === 'community'
				? 'border-2 border-brand-blue'
				: 'border border-line'}"
		>
			<div class="flex items-center justify-between gap-2">
				<span class="flex items-center gap-2">
					<b class="font-display text-lg">{m.lic_ed_community()}</b><EditionBadge
						edition="community"
					/>
				</span>
				{#if current === 'community'}{@render yourPlan()}{/if}
			</div>
			<div class="flex items-baseline gap-1.5">
				<span class="font-display text-[30px] font-bold">{eur(0)}</span><span
					class="text-[13px] text-ink-muted"
				>
					{m.lic_forever()}
				</span>
			</div>
			<span class="text-[13px] leading-[1.55] text-[#1f2937]">{m.lic_community_desc()}</span>
			<span class="text-[13px] font-semibold">
				{m.lic_up_to_hosts({ count: plans.community.hosts })}
			</span>
			<div class="mt-auto flex flex-col gap-2">
				<span
					class="grid h-10 place-items-center rounded-lg bg-page text-[13px] font-semibold text-ink-muted"
				>
					{m.lic_no_licence_needed()}
				</span>
			</div>
		</article>

		<!-- Pro -->
		<article
			class="plan flex min-w-0 flex-col gap-3 rounded-[14px] bg-white p-5 {current === 'pro'
				? 'border-2 border-brand-blue'
				: 'border border-line'}"
		>
			<div class="flex items-center justify-between gap-2">
				<span class="flex items-center gap-2">
					<b class="font-display text-lg">{m.lic_ed_pro()}</b><EditionBadge edition="pro" />
				</span>
				{#if current === 'pro'}{@render yourPlan()}{/if}
			</div>
			<div class="flex items-baseline gap-1.5">
				<span class="font-display text-[30px] font-bold">{eur(proPrice)}</span><span
					class="text-[13px] text-ink-muted"
				>
					{proPer}
				</span>
			</div>
			<div
				role="radiogroup"
				aria-label={m.lic_term()}
				class="grid grid-cols-3 gap-0.5 rounded-[9px] bg-[#f1f3f7] p-[3px]"
			>
				{#each [['month', m.lic_term_month()], ['year', m.lic_term_year()], ['lifetime', m.lic_term_lifetime()]] as [t, label] (t)}
					<button
						type="button"
						role="radio"
						aria-checked={term === t}
						class="h-7 rounded-[7px] text-xs {term === t
							? 'bg-white font-semibold shadow-[0_1px_2px_rgba(16,24,40,.12)]'
							: 'font-medium text-ink-muted'}"
						onclick={() => (term = t as Term)}
					>
						{label}
					</button>
				{/each}
			</div>
			<span class="text-xs text-ink-muted">{proAlt}</span>
			<span class="text-[13px] leading-[1.55] text-[#1f2937]">{m.lic_pro_desc()}</span>
			<span class="text-[13px] font-semibold">{m.lic_up_to_hosts({ count: plans.pro.hosts })}</span>
			<div class="mt-auto flex flex-col gap-2">
				{#if current === 'pro'}
					<a
						href={shopLink(status.shopUrl, proPlan)}
						target="_blank"
						rel="noopener noreferrer"
						class="btn btn-secondary w-full text-[13px]"
					>
						{m.lic_renew()}
					</a>
				{:else}
					<a
						href={shopLink(status.shopUrl, proPlan)}
						target="_blank"
						rel="noopener noreferrer"
						class="btn btn-primary w-full text-[13px]"
					>
						{m.lic_buy()}
					</a>
					<a
						href={shopLink(status.shopUrl, 'con10er-pro-monthly', true)}
						target="_blank"
						rel="noopener noreferrer"
						class="btn btn-secondary w-full text-[13px]"
					>
						{m.lic_try({ days: plans.pro.trialDays })}
					</a>
				{/if}
			</div>
		</article>

		<!-- Provider -->
		<article
			class="plan flex min-w-0 flex-col gap-3 rounded-[14px] bg-white p-5 {current === 'provider'
				? 'border-2 border-brand-blue'
				: 'border border-line'}"
		>
			<div class="flex items-center justify-between gap-2">
				<span class="flex items-center gap-2">
					<b class="font-display text-lg">{m.lic_ed_provider()}</b><EditionBadge
						edition="provider"
					/>
				</span>
				{#if current === 'provider'}{@render yourPlan()}{/if}
			</div>
			<div class="flex items-baseline gap-1.5">
				<span class="font-display text-[30px] font-bold">{eur(plans.provider.year)}</span><span
					class="text-[13px] text-ink-muted"
				>
					{m.lic_per_year_net()}
				</span>
			</div>
			<span class="text-[13px] leading-[1.55] text-[#1f2937]">{m.lic_provider_desc()}</span>
			<span class="text-[13px] font-semibold">
				{m.lic_tenants_count({ count: plans.provider.tenants })}
			</span>
			<div class="mt-auto flex flex-col gap-2">
				<a
					href={shopLink(status.shopUrl, 'con10er-provider-yearly')}
					target="_blank"
					rel="noopener noreferrer"
					class="btn w-full text-[13px] {current === 'provider' ? 'btn-secondary' : 'btn-primary'}"
				>
					{current === 'provider' ? m.lic_renew() : m.lic_buy()}
				</a>
			</div>
		</article>

		<!-- Provider Unlimited -->
		<article
			class="plan flex min-w-0 flex-col gap-3 rounded-[14px] bg-white p-5 {current === 'unlimited'
				? 'border-2 border-brand-blue'
				: 'border border-line'}"
		>
			<div class="flex items-center justify-between gap-2">
				<span class="flex items-center gap-2">
					<b class="font-display text-lg">{m.lic_provider_unlimited()}</b>
				</span>
				{#if current === 'unlimited'}{@render yourPlan()}{:else}<EditionBadge
						edition="provider"
					/>{/if}
			</div>
			<div class="flex items-baseline gap-1.5">
				<span class="font-display text-[30px] font-bold">
					{eur(plans.providerUnlimited.year)}
				</span><span class="text-[13px] text-ink-muted">{m.lic_per_year_net()}</span>
			</div>
			<span class="text-[13px] leading-[1.55] text-[#1f2937]">{m.lic_unlimited_desc()}</span>
			<span class="text-[13px] font-semibold">{m.lic_unlimited_tenants()}</span>
			<div class="mt-auto flex flex-col gap-2">
				<a
					href={shopLink(status.shopUrl, 'con10er-provider-unlimited-yearly')}
					target="_blank"
					rel="noopener noreferrer"
					class="btn w-full text-[13px] {current === 'unlimited' ? 'btn-secondary' : 'btn-primary'}"
				>
					{current === 'unlimited' ? m.lic_renew() : m.lic_buy()}
				</a>
			</div>
		</article>
	</div>

	<section class="card overflow-hidden rounded-xl" aria-labelledby="{uid}-cmp">
		<div class="border-b border-line px-[18px] py-3.5">
			<h2 id="{uid}-cmp" class="font-display text-base font-bold">{m.lic_compare_title()}</h2>
		</div>
		<table class="cmp w-full text-[13px]">
			<thead>
				<tr>
					<th scope="col" class="w-[36%]">{m.lic_col_feature()}</th>
					<th scope="col" class="w-[16%] text-right">{m.lic_ed_community()}</th>
					<th scope="col" class="w-[16%] text-right">{m.lic_ed_pro()}</th>
					<th scope="col" class="w-[16%] text-right">{m.lic_ed_provider()}</th>
					<th scope="col" class="w-[16%] text-right">{m.lic_provider_unlimited()}</th>
				</tr>
			</thead>
			<tbody>
				{#each rows as r (r.label)}
					<tr>
						<th scope="row" class="font-medium">{r.label}</th>
						{#each r.cells as c, i (i)}
							<td class="text-right">{@render cell(c)}</td>
						{/each}
					</tr>
				{/each}
			</tbody>
		</table>
	</section>
	<p class="text-xs text-ink-muted">{m.lic_plans_footer()}</p>

	<form class="flex flex-col gap-1.5 text-[13px] sm:max-w-xl" onsubmit={saveShop}>
		<label for="{uid}-shop" class="text-xs font-semibold text-ink-muted">
			{m.lic_shop_label()}
		</label>
		<span class="flex gap-2">
			<input
				id="{uid}-shop"
				bind:value={shopUrl}
				type="url"
				placeholder={status.customerUrl}
				class="input h-9 min-w-0 flex-1"
			/>
			<button type="submit" class="btn btn-neutral h-9 px-3.5 text-[13px]" disabled={saving}>
				{m.lic_shop_save()}
			</button>
		</span>
		<span class="text-xs text-ink-muted">{m.lic_shop_hint()}</span>
	</form>
</div>

<style>
	.cmp thead th {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: var(--color-brand-light);
		border-bottom: 1px solid var(--color-line);
	}
	.cmp thead th.text-right {
		text-align: right;
	}
	.cmp tbody th {
		text-align: left;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
	}
	.cmp td {
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
	}
	.cmp tbody tr:last-child td,
	.cmp tbody tr:last-child th {
		border-bottom: 0;
	}
</style>
