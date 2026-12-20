<script lang="ts">
	import {
		Check,
		ExternalLink,
		Lock,
		Package,
		RefreshCw,
		ShieldCheck,
		ShoppingBag,
		Users
	} from '@lucide/svelte';
	import Notice from '#lib/components/Notice.svelte';
	import {
		api,
		call,
		errorMessage,
		type ScanModuleInfo,
		type ScanModuleStatus
	} from '#lib/api/client.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { euro, moduleName, moduleShort, PAID_MODULES, priceUnit } from '#lib/scanmods.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import ModuleIcon from './ModuleIcon.svelte';

	/**
	 * Page of a module that is not available yet: what it can do, an example result and how to
	 * get it – in the shop (operator, module not in the licence) or from the operator (tenant).
	 */
	let {
		info,
		status,
		hostName,
		onbooked
	}: {
		info: ScanModuleInfo;
		status: ScanModuleStatus;
		hostName?: string;
		onbooked: () => void;
	} = $props();

	const key = $derived(info.key);
	const shop = $derived(info.reason === 'licence');
	const operator = $derived(status.operator);
	let confirmed = $state(false);
	let busy = $state(false);
	let failure = $state('');
	let licenceKey = $state('');

	$effect(() => {
		if (shop && operator && session.can('settings:manage'))
			void call(api.GET('/license'))
				.then((l) => (licenceKey = l.keyMasked ?? ''))
				.catch(() => {});
	});

	const can: Record<string, (() => string)[]> = {
		host: [m.sm_can_host_1, m.sm_can_host_2, m.sm_can_host_3, m.sm_can_assistant, m.sm_can_export],
		secrets: [m.sm_can_sec_1, m.sm_can_sec_2, m.sm_can_sec_3, m.sm_can_assistant, m.sm_can_export],
		config: [m.sm_can_cfg_1, m.sm_can_cfg_2, m.sm_can_cfg_3, m.sm_can_assistant, m.sm_can_export],
		sbom: [m.sm_can_sbom_1, m.sm_can_sbom_2, m.sm_can_sbom_3, m.sm_can_sbom_4, m.sm_can_export],
		kubernetes: [m.k8x_can_1, m.k8x_can_2, m.k8x_can_3, m.sm_can_assistant, m.sm_can_export],
		external: [m.ext_can_1, m.ext_can_2, m.ext_can_3, m.ext_can_4]
	};
	const sub = $derived(
		key === 'host'
			? operator
				? m.sm_lk_sub_host_op()
				: m.sm_lk_sub_host_t({ host: hostName ?? '' })
			: key === 'secrets'
				? m.sm_lk_sub_secrets()
				: key === 'config'
					? m.sm_lk_sub_config()
					: key === 'kubernetes'
						? m.k8x_lk_sub()
						: key === 'external'
							? m.ext_lk_sub()
							: m.sm_lk_sub_sbom()
	);
	const others = $derived(
		status.modules.filter((x) => x.key !== key && (PAID_MODULES as string[]).includes(x.key))
	);

	async function book() {
		busy = true;
		failure = '';
		try {
			await call(
				api.POST('/scan-modules/{module}/booking', {
					params: { path: { module: key as 'host' } },
					body: { confirm: true }
				})
			);
			toasts.success(m.sm_booked_toast({ module: moduleName(key) }));
			onbooked();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
	const perScan = $derived(info.access.mode === 'per_scan');
	const examples: Record<string, [string, string, string][]> = {
		secrets: [
			['high', m.sm_lk_example_sec_1(), 'Som••••••••4!'],
			['medium', m.sm_lk_example_sec_2(), '••••••••Hq7Z']
		],
		config: [
			['critical', m.sm_lk_example_cfg_1(), 'runner'],
			['high', m.sm_lk_example_cfg_2(), '0.0.0.0:3000']
		],
		kubernetes: [
			['critical', m.k8x_example_1(), 'ci/gitea-runner'],
			['high', m.k8x_example_2(), 'shop']
		],
		external: [
			['critical', m.ext_example_1(), '9090'],
			['high', m.ext_example_2(), 'TLS 1.0']
		]
	};
</script>

<div class="flex min-h-0 items-stretch gap-4">
	<section class="card flex min-w-0 flex-1 flex-col gap-4 px-6 py-5">
		<div class="flex items-center gap-3.5">
			<ModuleIcon module={key} size={52} />
			<div class="flex flex-col gap-1">
				<div class="flex items-center gap-2.5">
					<h2 class="font-display text-[22px] font-bold">{info.name}</h2>
					<span
						class="inline-flex items-center gap-1 rounded-full bg-brand-anthracite px-2 py-0.5 text-[11.5px] font-semibold text-white"
					>
						<Lock class="size-3 text-brand-cyan" strokeWidth={2.2} aria-hidden="true" />
						{shop ? m.sm_lk_not_in_licence() : m.sm_not_booked()}
					</span>
				</div>
				<span class="text-[13px] text-ink-muted">{sub}</span>
			</div>
		</div>
		<div class="flex flex-col gap-2">
			<b class="text-xs tracking-[.05em] text-ink-muted uppercase">{m.sm_lk_can()}</b>
			<ul class="flex flex-col gap-2">
				{#each can[key] ?? [] as t, i (i)}
					<li class="flex items-start gap-2 text-[13.5px] leading-[1.5]">
						<Check
							class="mt-0.5 size-4 shrink-0 text-success-ink"
							strokeWidth={2.4}
							aria-hidden="true"
						/>{t()}
					</li>
				{/each}
			</ul>
		</div>
		<section
			class="relative flex flex-col gap-2.5 overflow-hidden rounded-xl border border-line px-4 py-3.5"
			aria-label={m.sm_lk_example()}
		>
			<div class="flex items-center justify-between">
				<span
					class="rounded-full bg-chip-neutral px-2 py-px text-[10.5px] font-bold tracking-[.05em] text-[#6b7488] uppercase"
				>
					{m.sm_lk_example()}
				</span>
				<span class="text-xs text-ink-faint">{m.sm_lk_example_sub()}</span>
			</div>
			{#if key === 'host'}
				<div class="flex items-baseline gap-2.5">
					<span class="font-display text-[28px] font-bold">81 %</span>
					<span class="text-xs text-ink-muted">{m.sm_lk_example_host()}</span>
				</div>
				{#each [['1', 75, 17, 8], ['2', 55, 18, 27], ['3', 100, 0, 0], ['5', 87, 6, 7]] as [s, a, b, c] (s)}
					<div class="flex items-center gap-2.5 text-xs">
						<span class="w-[150px]">
							{(
								{
									'1': m.sm_hsec_1(),
									'2': m.sm_hsec_2(),
									'3': m.sm_hsec_3(),
									'5': m.sm_hsec_5()
								} as Record<string, string>
							)[s as string]}
						</span>
						<div class="flex h-2 flex-1 overflow-hidden rounded bg-line-soft">
							<i class="block h-2 bg-dot-ok" style="width:{a}%"></i><i
								class="block h-2 bg-status-warning"
								style="width:{b}%"
							></i><i class="block h-2 bg-danger-strong" style="width:{c}%"></i>
						</div>
					</div>
				{/each}
				<div class="flex items-center gap-2 rounded-lg bg-chip-error px-2.5 py-2 text-[12.5px]">
					<span
						class="rounded-full bg-white/60 px-2 text-[11px] font-bold text-danger-ink uppercase"
					>
						{m.sm_res_fail()}
					</span>
					<span>2.14 {m.sm_lk_example_host_fail()}</span>
				</div>
			{:else if key === 'sbom'}
				{#each [['MIT', 70], ['Apache-2.0', 32], ['GPL-2.0 / 3.0', 45], [m.sm_fam_review(), 2]] as [n, w] (n)}
					<div class="flex items-center gap-2.5 text-xs">
						<span class="w-[118px]">{n}</span>
						<div class="h-2 flex-1 rounded bg-[#f1f3f7]">
							<div class="h-2 rounded bg-brand-blue" style="width:{w}%"></div>
						</div>
					</div>
				{/each}
			{:else}
				{#each examples[key] ?? examples.config as [s, t, v] (t)}
					<div class="flex items-center gap-2.5 text-[12.5px]">
						<span
							class="rounded-full px-2 py-px text-[10.5px] font-bold uppercase {s === 'critical'
								? 'bg-chip-error text-danger-ink'
								: s === 'high'
									? 'bg-[#ffedd5] text-[#c2410c]'
									: 'bg-chip-warn text-[#92400e]'}"
						>
							{s}
						</span>
						<b>{t}</b>
						<span class="font-mono text-xs text-ink-faint">{v}</span>
					</div>
				{/each}
			{/if}
		</section>
		<div class="mt-auto flex flex-col gap-2 border-t border-line-soft pt-3.5">
			<span class="text-xs font-semibold text-ink-muted">{m.sm_lk_all_modules()}</span>
			<div class="flex flex-wrap gap-1.5">
				{#each others as o (o.key)}
					<span
						class="flex items-center gap-1.5 rounded-lg border border-line bg-white px-2 py-1 text-xs whitespace-nowrap {o.soon
							? 'opacity-55'
							: ''}"
					>
						<ModuleIcon module={o.key} size={18} locked={o.soon || !o.usable} />
						<b>{moduleShort(o.key)}</b>
						{#if o.soon}
							<span
								class="rounded-full bg-chip-neutral px-1.5 text-[9.5px] font-bold text-[#6b7488] uppercase"
							>
								{m.sm_soon()}
							</span>
						{:else if o.usable}
							<Check
								class="size-3.5 text-success-ink"
								strokeWidth={2.6}
								aria-label={m.sm_active()}
							/>
						{/if}
					</span>
				{/each}
			</div>
		</div>
	</section>

	<section class="card flex w-[400px] shrink-0 flex-col gap-3.5 px-5 py-5">
		{#if shop}
			{#if operator}
				<div class="flex flex-col gap-1">
					<h2 class="text-base font-bold">{m.sm_lk_unlock()}</h2>
					<span class="text-xs text-ink-muted">
						{licenceKey ? m.sm_lk_unlock_sub_key({ key: licenceKey }) : m.sm_lk_unlock_sub()}
					</span>
				</div>
				<div class="flex flex-col gap-2.5">
					<div
						class="flex flex-col gap-2 rounded-xl border-2 border-brand-blue bg-[#f4f7fc] px-4 py-3.5"
					>
						<b class="text-[13px]">{m.sm_lk_flat()}</b>
						<span class="text-xs leading-[1.5] text-ink-muted">{m.sm_lk_flat_text()}</span>
					</div>
					<div class="flex flex-col gap-2 rounded-xl border border-line bg-white px-4 py-3.5">
						<b class="text-[13px]">{m.sm_lk_pack()}</b>
						<span class="text-xs leading-[1.5] text-ink-muted">{m.sm_lk_pack_text()}</span>
					</div>
				</div>
				<a
					class="btn btn-primary h-[42px]"
					href={status.shopUrl}
					target="_blank"
					rel="noopener noreferrer"
				>
					<ShoppingBag class="size-4" aria-hidden="true" />{m.sm_lk_shop_btn()}<ExternalLink
						class="size-3.5"
						aria-hidden="true"
					/>
				</a>
				<div class="flex flex-col gap-2 text-xs leading-[1.5] text-ink-muted">
					<span class="flex items-start gap-2">
						<RefreshCw class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />{m.sm_lk_after_buy()}
					</span>
					<span class="flex items-start gap-2">
						<Users class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
						<span>
							{m.sm_lk_pass_on()}
							<a class="font-semibold text-brand-blue" href={SETTINGS.scanModules}>
								{m.sm_lk_settings_server()}
							</a>
						</span>
					</span>
				</div>
				<div
					class="mt-auto flex items-center gap-2.5 rounded-xl border border-[#dce6f7] bg-[#f4f7fc] px-3.5 py-3"
				>
					<Package class="size-[18px] text-brand-blue" aria-hidden="true" />
					<span class="flex grow flex-col gap-px">
						<b class="text-[13px]">{m.sm_lk_bundle()}</b><span class="text-xs text-ink-muted">
							{m.sm_lk_bundle_sub()}
						</span>
					</span>
					<a
						class="flex items-center gap-1 text-xs font-semibold whitespace-nowrap text-brand-blue"
						href={status.shopUrl}
						target="_blank"
						rel="noopener noreferrer"
					>
						{m.sm_lk_shop()}<ExternalLink class="size-3" aria-hidden="true" />
					</a>
				</div>
			{:else}
				<h2 class="text-base font-bold">{m.sm_lk_unavailable()}</h2>
				<p class="text-[13px] text-ink-muted">{m.sm_lk_unavailable_text()}</p>
			{/if}
		{:else}
			<div class="flex flex-col gap-1">
				<h2 class="text-base font-bold">{m.sm_lk_book_at_op()}</h2>
				<span class="text-xs text-ink-muted">{m.sm_lk_op_sets()}</span>
			</div>
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<div
				class="flex flex-col gap-2 rounded-xl border-2 border-brand-blue bg-[#f4f7fc] px-4 py-3.5"
			>
				<div class="flex items-center justify-between gap-2">
					<b class="text-[13px]">
						{perScan
							? priceUnit('per_scan', key)
							: info.access.mode === 'flat'
								? m.sm_mode_flat()
								: m.sm_mode_free()}
					</b>
					<span
						class="rounded-full bg-chip-info px-2 py-px text-[10px] font-bold tracking-[.04em] text-[#075985] uppercase"
					>
						{m.sm_lk_offer()}
					</span>
				</div>
				<span class="flex items-baseline gap-1.5">
					<span class="font-display text-[26px] font-bold">
						{info.access.mode === 'free' ? m.sm_mode_free() : euro(info.access.priceCents)}
					</span>
					{#if info.access.mode !== 'free'}
						<span class="text-[13px] font-medium text-ink-muted">
							{perScan
								? key === 'host'
									? m.sm_lk_per_check_unit()
									: m.sm_lk_per_scan_unit()
								: m.sm_lk_per_month_unit()}
						</span>
					{/if}
				</span>
				{#if perScan && key === 'host' && hostName}
					<span class="text-xs leading-[1.5] text-ink-muted">
						{m.sm_lk_estimate({
							host: hostName,
							min: euro(info.access.priceCents * 4),
							max: euro(info.access.priceCents * 5)
						})}
					</span>
				{/if}
			</div>
			<dl class="grid grid-cols-[110px_minmax(0,1fr)] gap-x-2.5 gap-y-1.5 text-[12.8px]">
				<dt class="text-ink-muted">{m.sm_lk_active_from()}</dt>
				<dd>{m.sm_lk_active_now()}</dd>
				<dt class="text-ink-muted">{m.sm_lk_billing()}</dt>
				<dd>{m.sm_lk_billing_text()}</dd>
				<dt class="text-ink-muted">{m.sm_lk_cancel()}</dt>
				<dd>{m.sm_lk_cancel_text()}</dd>
			</dl>
			{#if status.canBook}
				<label class="flex items-start gap-2.5 text-[13px] leading-[1.45]">
					<input type="checkbox" class="mt-0.5" bind:checked={confirmed} />
					<span>{m.sm_lk_confirm({ module: info.name, tenant: status.tenantName })}</span>
				</label>
				<button
					type="button"
					class="btn btn-primary h-[42px]"
					disabled={!confirmed || busy}
					onclick={book}
				>
					<Check class="size-4" aria-hidden="true" />{m.sm_lk_book_btn()}
				</button>
				<span class="flex items-start gap-2 text-xs leading-[1.5] text-ink-muted">
					<ShieldCheck class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />{m.sm_lk_admins()}
				</span>
			{:else}
				<Notice kind="info">{m.sm_lk_no_right()}</Notice>
			{/if}
			{#if status.billedBy}
				<div
					class="mt-auto flex items-center gap-2.5 rounded-xl border border-line-soft bg-[#f8fafc] px-3.5 py-3"
				>
					<span class="flex grow flex-col gap-px">
						<b class="text-[13px]">{m.sm_lk_questions()}</b><span class="text-xs text-ink-muted">
							{status.billedBy}
						</span>
					</span>
				</div>
			{/if}
		{/if}
	</section>
</div>
