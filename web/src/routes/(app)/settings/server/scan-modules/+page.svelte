<script lang="ts">
	import { page } from '$app/state';
	import { Download, ExternalLink, ShoppingBag, TriangleAlert } from '@lucide/svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import AddonKeys from '#lib/components/scanmods/AddonKeys.svelte';
	import ModuleIcon from '#lib/components/scanmods/ModuleIcon.svelte';
	import ServerScannerChoice from '#lib/components/scanmods/ServerScannerChoice.svelte';
	import {
		api,
		call,
		errorMessage,
		type ScanModuleAdmin,
		type ScanModuleBilling,
		type ScanModuleOffer,
		type ScanModuleTemplate,
		type ScanModuleTenantRow
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { attachmentName } from '#lib/scanexport.ts';
	import { downloadBlob } from '#lib/download.ts';
	import {
		euro,
		euroShort,
		moduleName,
		moduleShort,
		MODULE_ICONS,
		PAID_MODULES
	} from '#lib/scanmods.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatMonth, m } from '#lib/i18n.ts';

	// Scanner modules of the server (0.9.0): what the licence contains, the offer per tenant
	// (free, flat rate, per scan, no access), the template for new tenants, what happens when
	// a quota is empty and the monthly export for the operator's own invoicing.
	useBreadcrumbs(() => [{ label: m.sm_set_nav_server() }]);

	type Tab = 'modules' | 'usage' | 'scanner';
	const tab = $derived<Tab>(
		(['modules', 'usage', 'scanner'] as const).find(
			(t) => t === page.url.searchParams.get('tab')
		) ?? 'modules'
	);

	const thisMonth = new Date().toISOString().slice(0, 7);
	let data = $state<ScanModuleAdmin | undefined>();
	let billing = $state<ScanModuleBilling | undefined>();
	let failure = $state('');
	let month = $state(thisMonth);
	let exportFormat = $state<'csv' | 'json'>('csv');
	let busy = $state(false);

	const months = $derived.by(() => {
		const out: string[] = [];
		const d = new Date();
		for (let i = 0; i < 12; i++) {
			out.push(
				new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() - i, 1)).toISOString().slice(0, 7)
			);
		}
		return out;
	});

	async function load() {
		try {
			data = await call(
				api.GET('/scan-modules/admin', { params: { query: { month: thisMonth } } })
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		void load();
	});
	$effect(() => {
		if (tab !== 'usage') return;
		const mo = month;
		void call(api.GET('/scan-modules/admin/billing', { params: { query: { month: mo } } }))
			.then((b) => (billing = b))
			.catch((err) => (failure = errorMessage(err)));
	});

	const licensed = (k: string) => !!data?.licence.find((l) => l.module === k)?.licensed;
	const modeLabel = (o: ScanModuleOffer) =>
		({
			always: m.sm_mode_always(),
			free: m.sm_mode_free(),
			flat: m.sm_mode_flat(),
			per_scan: m.sm_mode_per_scan(),
			none: m.sm_mode_none()
		})[o.mode];
	const kindLabel = (r: ScanModuleTenantRow) =>
		r.kind === 'own'
			? m.sm_set_kind_own()
			: r.kind === 'provider'
				? m.sm_set_kind_provider()
				: r.kind === 'sub'
					? m.sm_set_kind_sub_short()
					: m.sm_set_kind_tenant();
	const initials = (n: string) => {
		const w = n.split(/\s+/).filter(Boolean);
		return (w.length > 1 ? w[0]![0]! + w[1]![0]! : n.slice(0, 2)).toUpperCase();
	};
	const palette = ['#9333EA', '#4338CA', '#0F766E', '#C2410C', '#1F4B99', '#BE123C'];

	// ---- edit an offer ----
	let editOpen = $state(false);
	let editRow = $state<ScanModuleTenantRow | undefined>();
	let editOffer = $state<ScanModuleOffer | undefined>();
	let editMode = $state<'free' | 'flat' | 'per_scan' | 'none'>('none');
	let editPrice = $state('');

	function openEdit(r: ScanModuleTenantRow, o: ScanModuleOffer) {
		editRow = r;
		editOffer = o;
		editMode = o.mode === 'always' ? 'free' : o.mode;
		editPrice = o.priceCents ? (o.priceCents / 100).toFixed(2).replace('.', ',') : '';
		editOpen = true;
	}

	const priceCents = (s: string) =>
		Math.round(Number(s.replace(/\s|€/g, '').replace(',', '.')) * 100);

	async function saveOffer(e: SubmitEvent) {
		e.preventDefault();
		if (!editRow || !editOffer) return;
		const cents = editMode === 'flat' || editMode === 'per_scan' ? priceCents(editPrice) : 0;
		if (Number.isNaN(cents) || cents < 0) {
			toasts.error(m.sm_set_price_invalid());
			return;
		}
		busy = true;
		try {
			data = await call(
				api.PUT('/scan-modules/admin/offers/{tenantId}/{module}', {
					params: {
						path: { tenantId: editRow.tenantId, module: editOffer.module as 'secrets' }
					},
					body: { mode: editMode, priceCents: cents }
				})
			);
			toasts.success(m.sm_set_offer_saved({ tenant: editRow.name }));
			editOpen = false;
		} catch (err) {
			toasts.error(m.sm_set_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	// ---- template ----
	let tplOpen = $state(false);
	let tpl = $state<Record<string, { mode: 'free' | 'flat' | 'per_scan' | 'none'; price: string }>>(
		{}
	);

	function openTemplate() {
		const t = data?.template;
		tpl = Object.fromEntries(
			PAID_MODULES.map((k) => {
				const o = t?.offers.find((x) => x.module === k);
				return [
					k,
					{
						mode: o?.mode ?? 'none',
						price: o?.priceCents ? (o.priceCents / 100).toFixed(2).replace('.', ',') : ''
					}
				];
			})
		);
		tplOpen = true;
	}

	// Short column names of the price table (six modules side by side).
	const colLabel = (k: string) =>
		k === 'kubernetes'
			? 'K8s'
			: k === 'sbom'
				? 'SBOM'
				: k === 'config'
					? m.sm_set_col_config_short()
					: moduleShort(k);

	async function saveSettings(body: {
		template?: ScanModuleTemplate;
		emptyQuota?: 'overdraft' | 'unchecked';
		externalRunner?: 'remote' | 'local';
	}) {
		busy = true;
		try {
			data = await call(api.PUT('/scan-modules/admin/settings', { body }));
			toasts.success(m.sm_set_saved());
			return true;
		} catch (err) {
			toasts.error(m.sm_set_save_failed(), errorMessage(err));
			return false;
		} finally {
			busy = false;
		}
	}

	async function saveTemplate(e: SubmitEvent) {
		e.preventDefault();
		const offers = PAID_MODULES.filter((k) => tpl[k] && tpl[k].mode !== 'none').map((k) => ({
			module: k,
			mode: tpl[k]!.mode,
			priceCents:
				tpl[k]!.mode === 'flat' || tpl[k]!.mode === 'per_scan' ? priceCents(tpl[k]!.price) || 0 : 0
		}));
		if (await saveSettings({ template: { enabled: data?.template.enabled ?? true, offers } }))
			tplOpen = false;
	}

	const templateText = $derived.by(() => {
		const offers = data?.template.offers ?? [];
		if (!offers.length) return m.sm_set_tpl_empty();
		return m.sm_set_tpl_text({ modules: offers.map((o) => moduleName(o.module)).join(', ') });
	});

	async function exportBilling() {
		busy = true;
		try {
			let name = `con10er-scanner-module-${month}.${exportFormat}`;
			const blob = await call(
				api
					.GET('/scan-modules/admin/billing/export', {
						params: { query: { month, format: exportFormat } },
						parseAs: 'blob'
					})
					.then((r) => {
						name = attachmentName(r.response.headers.get('Content-Disposition'), name);
						return r;
					})
			);
			downloadBlob(name, blob as Blob);
		} catch (err) {
			toasts.error(m.sm_export_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
	const pillHref = (t: Tab) => (t === 'modules' ? '?' : `?tab=${t}`);
</script>

<svelte:head><title>{m.sm_set_nav_server()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-4">
	<PageHeader title={m.sm_set_nav_server()} subtitle={m.sm_set_server_sub()}>
		{#snippet actions()}
			{#if data}
				<a
					class="btn btn-secondary btn-sm"
					href={data.shopUrl}
					target="_blank"
					rel="noopener noreferrer"
				>
					<ShoppingBag class="size-3.5" aria-hidden="true" />{m.sm_set_shop()}<ExternalLink
						class="size-3"
						aria-hidden="true"
					/>
				</a>
			{/if}
		{/snippet}
	</PageHeader>

	<nav class="flex gap-1.5" aria-label={m.sm_set_nav_server()}>
		{#each [['modules', m.sm_set_pill_modules()], ['usage', m.sm_set_pill_usage()], ['scanner', m.sm_set_pill_scanner()]] as const as [t, label] (t)}
			<a
				href={pillHref(t)}
				aria-current={tab === t ? 'page' : undefined}
				class="btn btn-sm rounded-full {tab === t
					? 'border-brand-blue bg-brand-blue text-white'
					: 'btn-secondary font-medium'}"
			>
				{label}
			</a>
		{/each}
	</nav>

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	{#if tab === 'scanner'}
		<ServerScannerChoice />
	{:else if !data}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else if tab === 'usage'}
		<section class="card overflow-hidden">
			<div class="flex flex-wrap items-center gap-3 px-4 py-3">
				<h2 class="text-base font-bold">{m.sm_set_usage_title()}</h2>
				<span class="grow"></span>
				<select class="input h-8 w-auto" bind:value={month} aria-label={m.sm_set_month()}>
					{#each months as mo (mo)}<option value={mo}>{formatMonth(mo)}</option>{/each}
				</select>
			</div>
			{#if billing}
				<table class="data-table">
					<caption class="sr-only">{m.sm_set_usage_title()}</caption>
					<thead>
						<tr>
							<th scope="col">{m.sm_set_col_tenant()}</th>
							<th scope="col">{m.sm_set_col_module()}</th>
							<th scope="col">{m.sm_set_col_mode()}</th>
							<th scope="col" class="text-right">{m.sm_set_col_scans()}</th>
							<th scope="col" class="text-right">{m.sm_set_col_billable()}</th>
							<th scope="col" class="text-right">{m.sm_set_col_overdraft()}</th>
							<th scope="col" class="text-right">{m.sm_set_col_flat()}</th>
							<th scope="col" class="text-right">{m.sm_set_col_total()}</th>
						</tr>
					</thead>
					<tbody>
						{#each billing.rows as r (r.tenantId + r.module)}
							<tr>
								<td><b class="text-[13px]">{r.tenantName}</b></td>
								<td>{moduleName(r.module)}</td>
								<td class="text-ink-muted">
									{r.mode === 'per_scan'
										? m.sm_mode_per_scan_price({ price: euro(r.priceCents) })
										: r.mode === 'flat'
											? m.sm_mode_flat_price({ price: euro(r.priceCents) })
											: r.mode === 'always'
												? m.sm_mode_always()
												: r.mode === 'free'
													? m.sm_mode_free()
													: m.sm_mode_none()}
								</td>
								<td class="text-right tabular-nums">{r.scans}</td>
								<td class="text-right tabular-nums">{r.billableScans}</td>
								<td class="text-right tabular-nums {r.overdraftScans ? 'text-warning-ink' : ''}">
									{r.overdraftScans}
								</td>
								<td class="text-right tabular-nums">{euro(r.flatCents)}</td>
								<td class="text-right font-semibold tabular-nums">{euro(r.totalCents)}</td>
							</tr>
						{:else}
							<tr>
								<td colspan="8" class="py-10 text-center text-ink-muted">
									{m.sm_set_usage_empty()}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
				<div class="flex justify-end gap-4 border-t border-line px-4 py-3 text-[13px]">
					{#if billing.overdraftScans}
						<span class="flex items-center gap-1.5 text-warning-ink">
							<TriangleAlert class="size-3.5" aria-hidden="true" />{m.sm_set_overdraft_note({
								n: billing.overdraftScans
							})}
						</span>
					{/if}
					<b>{m.sm_set_month_total({ amount: euro(billing.totalCents) })}</b>
				</div>
			{:else}
				<div class="p-6"><Spinner label={m.common_loading()} /></div>
			{/if}
		</section>
	{:else}
		<div class="grid grid-cols-3 items-stretch gap-2.5">
			{#each data.licence as l (l.module)}
				<section class="card flex min-w-0 flex-col gap-1.5 px-3.5 py-3">
					<span class="flex items-center gap-2">
						<ModuleIcon module={l.module} size={24} locked={!l.licensed} />
						<b class="truncate text-[13px]">{moduleName(l.module)}</b>
						{#if l.module === 'kubernetes' || l.module === 'external'}
							<span
								class="rounded-full bg-chip-info px-1.5 py-px text-[9.5px] font-bold text-[#075985] uppercase"
							>
								{m.sm_set_new()}
							</span>
						{/if}
					</span>
					<span class="flex items-center justify-between gap-2 text-xs">
						{#if !l.licensed}
							<span
								class="rounded-full bg-chip-neutral px-2 py-px text-[10px] font-bold text-ink-muted uppercase"
							>
								{m.sm_lk_not_in_licence()}
							</span>
							<a
								href={data.shopUrl}
								target="_blank"
								rel="noopener noreferrer"
								class="flex items-center gap-1 font-semibold text-brand-blue hover:underline"
							>
								{m.sm_set_in_shop()}<ExternalLink class="size-3" aria-hidden="true" />
							</a>
						{:else}
							<span
								class="rounded-full px-2 py-px text-[10px] font-bold whitespace-nowrap uppercase {l.kind ===
								'flat'
									? 'bg-chip-ok text-success-ink'
									: 'bg-chip-info text-[#075985]'}"
							>
								{l.kind === 'flat' ? m.sm_set_lic_flat() : m.sm_set_lic_packs()}
							</span>
							{#if l.source === 'addon' || l.source === 'both'}
								<span
									class="rounded-full bg-chip-neutral px-2 py-px text-[10px] font-bold whitespace-nowrap text-ink-muted uppercase"
								>
									{m.sm_set_lic_addon()}
								</span>
							{/if}
							<span class="whitespace-nowrap text-ink-muted">
								{l.kind === 'flat'
									? m.sm_set_unlimited()
									: m.sm_set_left({ left: l.remaining, quota: l.quota })}
							</span>
						{/if}
					</span>
					{#if l.licensed && l.kind === 'packs'}
						<div class="h-1.5 overflow-hidden rounded bg-line-soft" aria-hidden="true">
							<div
								class="h-1.5 rounded {l.level === 100
									? 'bg-danger-strong'
									: l.level === 80
										? 'bg-status-warning'
										: 'bg-brand-blue'}"
								style="width:{l.quota ? (l.remaining / l.quota) * 100 : 0}%"
							></div>
						</div>
					{/if}
				</section>
			{/each}
		</div>

		<AddonKeys {data} onchange={(d) => (data = d)} />

		<section class="card flex flex-col overflow-hidden">
			<div class="flex flex-wrap items-baseline gap-3 px-4 py-3">
				<h2 class="text-base font-bold whitespace-nowrap">{m.sm_set_prices_title()}</h2>
				<span class="text-xs text-ink-muted">{m.sm_set_prices_sub()}</span>
			</div>
			<div class="overflow-x-auto">
				<table class="w-full text-[13px]">
					<caption class="sr-only">{m.sm_set_prices_title()}</caption>
					<thead>
						<tr
							class="border-y border-line bg-[#fafbfd] text-left text-[11px] font-semibold tracking-[.06em] text-ink-muted uppercase"
						>
							<th scope="col" class="px-4 py-2.5">{m.sm_set_col_tenant()}</th>
							{#each PAID_MODULES as k (k)}
								{@const Icon = MODULE_ICONS[k]!}
								<th scope="col" class="px-1.5 py-2.5">
									<span class="flex items-center gap-1.5">
										<Icon class="size-3.5" aria-hidden="true" />{colLabel(k)}
									</span>
								</th>
							{/each}
							<th scope="col" class="px-4 py-2.5 text-right">{m.sm_set_col_month()}</th>
						</tr>
					</thead>
					<tbody>
						{#each data.tenants as r, i (r.tenantId)}
							<tr class="border-b border-line-soft">
								<td class="px-4 py-2.5 whitespace-nowrap">
									<span class="flex items-center gap-2.5">
										<span
											class="grid size-[26px] place-items-center rounded-md text-[10.5px] font-bold text-white"
											style="background:{r.kind === 'own'
												? '#475467'
												: palette[i % palette.length]}"
										>
											{initials(r.name)}
										</span>
										<span class="flex flex-col">
											<b>{r.name}</b><span class="text-xs text-ink-faint">{kindLabel(r)}</span>
										</span>
									</span>
								</td>
								{#each r.offers as o (o.module)}
									<td class="px-1.5 py-2.5">
										<div class="flex flex-col gap-1">
											<button
												type="button"
												class="flex h-[30px] w-[94px] items-center justify-between gap-1.5 rounded-[7px] border px-2.5 text-left text-[12.5px] whitespace-nowrap {o.mode ===
													'always' || o.mode === 'none'
													? 'border-line-strong bg-[#f8fafc] text-ink-faint'
													: 'border-line-strong bg-white font-semibold'} disabled:opacity-60"
												disabled={o.mode === 'always' || !licensed(o.module)}
												onclick={() => openEdit(r, o)}
												aria-label={m.sm_set_edit_offer({
													tenant: r.name,
													module: moduleName(o.module)
												})}
											>
												<span class="truncate">
													{modeLabel(o)}
													{#if o.mode === 'flat' || o.mode === 'per_scan'}<span
															class="font-medium text-ink-muted"
														>
															{euroShort(o.priceCents)}
														</span>{/if}
												</span>
											</button>
											{#if o.mode === 'always'}
												<span class="text-xs text-ink-faint">&nbsp;</span>
											{:else if o.booked}
												<span
													class="flex items-center gap-1 text-xs font-semibold whitespace-nowrap text-success-ink"
												>
													<span class="size-[7px] rounded-full bg-dot-ok"
													></span>{m.sm_set_booked()}{o.mode === 'per_scan' && o.monthScans
														? ' · ' + m.sm_set_scans({ n: o.monthScans })
														: ''}{o.cancelAt ? ' · ' + m.sm_set_cancelled() : ''}
												</span>
											{:else if o.mode === 'none'}
												<span class="text-xs whitespace-nowrap text-ink-faint">
													{licensed(o.module) ? m.sm_set_hidden() : m.sm_lk_not_in_licence()}
												</span>
											{:else}
												<span class="text-xs whitespace-nowrap text-ink-faint">
													{m.sm_set_offered()}
												</span>
											{/if}
										</div>
									</td>
								{/each}
								<td class="px-4 py-2.5 text-right whitespace-nowrap">
									<b>{r.kind === 'own' ? '–' : euro(r.monthAmountCents)}</b>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
			<div class="flex items-center gap-3 border-t border-line bg-[#fafbfd] px-4 py-2.5">
				<Toggle
					checked={data.template.enabled}
					label={m.sm_set_tpl_title()}
					onchange={(on) => {
						if (data) void saveSettings({ template: { ...data.template, enabled: on } });
					}}
				/>
				<div class="flex grow flex-col gap-px">
					<b class="text-[13px]">{m.sm_set_tpl_title()}</b>
					<span class="text-xs text-ink-faint">{templateText}</span>
				</div>
				<button type="button" class="btn btn-secondary btn-sm" onclick={openTemplate}>
					{m.sm_set_tpl_edit()}
				</button>
			</div>
		</section>

		<section
			class="flex flex-col gap-2 rounded-xl border border-[#bae6fd] bg-[#f0f9ff] px-4 py-3 text-[13px] leading-[1.55]"
			aria-label={m.ext_runner_title()}
		>
			<p>{m.sm_set_k8s_ext_note()}</p>
			<div class="flex flex-wrap items-center gap-3">
				<b class="text-[13px]">{m.ext_runner_title()}</b>
				<select
					class="input h-8 w-auto"
					value={data.externalRunner ?? 'remote'}
					disabled={busy}
					aria-label={m.ext_runner_title()}
					onchange={(e) =>
						void saveSettings({
							externalRunner: (e.currentTarget as HTMLSelectElement).value as 'remote' | 'local'
						})}
				>
					<option value="remote">{m.ext_runner_remote()}</option>
					<option value="local">{m.ext_runner_local()}</option>
				</select>
				{#if data.externalRunner === 'local'}
					<span class="text-xs text-warning-ink">{m.ext_runner_local_hint()}</span>
				{:else if data.externalEndpoint}
					<span class="font-mono text-xs text-ink-faint">{data.externalEndpoint}</span>
				{/if}
			</div>
		</section>

		<div class="grid grid-cols-2 items-stretch gap-3.5">
			<section class="card flex flex-col gap-2 px-4 py-3">
				<span class="flex items-center gap-2">
					<TriangleAlert class="size-4 text-warning-ink" aria-hidden="true" /><b
						class="text-[13px]"
					>
						{m.sm_set_empty_title()}
					</b>
				</span>
				<span class="text-xs leading-[1.45] text-ink-muted">
					{data.emptyQuota === 'overdraft'
						? m.sm_set_empty_overdraft_text()
						: m.sm_set_empty_unchecked_text()}
				</span>
				<select
					class="input h-[30px] text-[12.5px] font-semibold"
					value={data.emptyQuota}
					aria-label={m.sm_set_empty_title()}
					disabled={busy}
					onchange={(e) =>
						void saveSettings({ emptyQuota: e.currentTarget.value as 'overdraft' | 'unchecked' })}
				>
					<option value="overdraft">{m.sm_set_empty_overdraft()}</option>
					<option value="unchecked">{m.sm_set_empty_unchecked()}</option>
				</select>
			</section>
			<section class="card flex flex-col gap-2 px-4 py-3">
				<span class="flex items-center gap-2">
					<Download class="size-4 text-brand-blue" aria-hidden="true" /><b class="text-[13px]">
						{m.sm_set_export_title()}
					</b>
				</span>
				<span class="text-xs leading-[1.45] text-ink-muted">{m.sm_set_export_text()}</span>
				<span class="flex gap-2">
					<select
						class="input h-[30px] flex-1 text-[12.5px] font-semibold"
						bind:value={month}
						aria-label={m.sm_set_month()}
					>
						{#each months as mo (mo)}<option value={mo}>{formatMonth(mo)}</option>{/each}
					</select>
					<select
						class="input h-[30px] w-[78px] text-[12.5px] font-semibold"
						bind:value={exportFormat}
						aria-label={m.sm_set_format()}
					>
						<option value="csv">CSV</option>
						<option value="json">JSON</option>
					</select>
					<button
						type="button"
						class="btn btn-primary btn-sm"
						disabled={busy}
						onclick={exportBilling}
					>
						<Download class="size-3.5" aria-hidden="true" />{m.sm_set_export_btn()}
					</button>
				</span>
			</section>
		</div>
	{/if}
</div>

<Modal
	bind:open={editOpen}
	title={editRow && editOffer
		? m.sm_set_edit_offer({ tenant: editRow.name, module: moduleName(editOffer.module) })
		: ''}
	size="sm"
>
	<form id="offer-form" class="flex flex-col gap-3" onsubmit={saveOffer}>
		<fieldset class="flex flex-col gap-2 text-sm">
			<legend class="mb-1 font-medium">{m.sm_set_col_mode()}</legend>
			{#each [['free', m.sm_mode_free()], ['flat', m.sm_set_mode_flat_long()], ['per_scan', m.sm_set_mode_scan_long()], ['none', m.sm_set_mode_none_long()]] as const as [v, l] (v)}
				<label class="flex items-center gap-2">
					<input type="radio" bind:group={editMode} value={v} />{l}
				</label>
			{/each}
		</fieldset>
		{#if editMode === 'flat' || editMode === 'per_scan'}
			<label class="flex flex-col gap-1.5 text-sm">
				<span class="font-medium">
					{editMode === 'flat' ? m.sm_set_price_month() : m.sm_set_price_scan()}
				</span>
				<input
					class="input w-40"
					inputmode="decimal"
					bind:value={editPrice}
					placeholder="9,00"
					required
				/>
			</label>
		{/if}
		<p class="text-xs text-ink-faint">{m.sm_set_offer_hint()}</p>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (editOpen = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="offer-form" class="btn btn-primary" disabled={busy}>
			{m.common_save()}
		</button>
	{/snippet}
</Modal>

<Modal bind:open={tplOpen} title={m.sm_set_tpl_title()} description={m.sm_set_tpl_desc()} size="md">
	<form id="tpl-form" class="flex flex-col gap-3" onsubmit={saveTemplate}>
		{#each PAID_MODULES as k (k)}
			{#if tpl[k]}
				<div class="grid grid-cols-[160px_1fr_110px] items-center gap-2 text-sm">
					<span class="font-medium">{moduleName(k)}</span>
					<select class="input h-8" bind:value={tpl[k].mode} disabled={!licensed(k)}>
						<option value="none">{m.sm_mode_none()}</option>
						<option value="free">{m.sm_mode_free()}</option>
						<option value="flat">{m.sm_mode_flat()}</option>
						<option value="per_scan">{m.sm_mode_per_scan()}</option>
					</select>
					<input
						class="input h-8"
						inputmode="decimal"
						bind:value={tpl[k].price}
						placeholder="0,00"
						disabled={tpl[k].mode !== 'flat' && tpl[k].mode !== 'per_scan'}
						aria-label={m.sm_set_price()}
					/>
				</div>
			{/if}
		{/each}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (tplOpen = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="tpl-form" class="btn btn-primary" disabled={busy}>
			{m.common_save()}
		</button>
	{/snippet}
</Modal>
