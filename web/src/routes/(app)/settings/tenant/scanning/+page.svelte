<script lang="ts">
	import { ownHosts } from '#lib/cloudenv.ts';
	import { page } from '$app/state';
	import { ArrowRight, Plus, Sparkles } from '@lucide/svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import ModuleIcon from '#lib/components/scanmods/ModuleIcon.svelte';
	import AssessmentSetting from '#lib/components/scanmods/AssessmentSetting.svelte';
	import TenantScannerChoice from '#lib/components/scanmods/TenantScannerChoice.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type ScanModuleInfo,
		type ScanModuleStatus,
		type Schedule
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { euro, moduleName, monthName, priceUnit } from '#lib/scanmods.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	// Scanner of the tenant (0.9.0): booked modules with prices and usage, the choice of the
	// image scanner (0.7.2) and the schedules of the scans.
	useBreadcrumbs(() => [{ label: m.sm_set_nav_tenant() }]);

	type Tab = 'modules' | 'scanner' | 'schedule';
	const tab = $derived<Tab>(
		(['modules', 'scanner', 'schedule'] as const).find(
			(t) => t === page.url.searchParams.get('tab')
		) ?? 'modules'
	);

	let status = $state<ScanModuleStatus | undefined>();
	let failure = $state('');
	let busy = $state(false);

	async function load() {
		try {
			status = await call(api.GET('/scan-modules'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		void load();
	});

	const day = (s: string | undefined) =>
		s ? new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' }).format(new Date(s)) : '';

	// ---- booking ----
	let bookOpen = $state(false);
	let bookModule = $state<ScanModuleInfo | undefined>();
	let confirmed = $state(false);

	function openBook(i: ScanModuleInfo) {
		bookModule = i;
		confirmed = false;
		bookOpen = true;
	}

	async function book(e: SubmitEvent) {
		e.preventDefault();
		if (!bookModule) return;
		busy = true;
		try {
			await call(
				api.POST('/scan-modules/{module}/booking', {
					params: { path: { module: bookModule.key as 'secrets' } },
					body: { confirm: true }
				})
			);
			toasts.success(m.sm_booked_toast({ module: bookModule.name }));
			bookOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.sm_set_book_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function cancel(i: ScanModuleInfo) {
		busy = true;
		try {
			await call(
				api.DELETE('/scan-modules/{module}/booking', {
					params: { path: { module: i.key as 'secrets' } }
				})
			);
			toasts.success(m.sm_set_cancel_done({ module: i.name }));
			await load();
		} catch (err) {
			toasts.error(m.sm_set_book_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	let caps = $state<Record<string, string>>({});
	$effect(() => {
		for (const i of status?.modules ?? [])
			if (caps[i.key] === undefined)
				caps[i.key] = i.access.monthlyCapCents
					? (i.access.monthlyCapCents / 100).toFixed(2).replace('.', ',')
					: '';
	});
	async function saveCap(i: ScanModuleInfo) {
		const v = (caps[i.key] ?? '').trim();
		const cents = v ? Math.round(Number(v.replace(',', '.').replace(/[€\s]/g, '')) * 100) : 0;
		if (Number.isNaN(cents) || cents < 0) {
			toasts.error(m.sm_set_price_invalid());
			return;
		}
		busy = true;
		try {
			await call(
				api.PUT('/scan-modules/{module}/booking/cap', {
					params: { path: { module: i.key as 'config' } },
					body: { monthlyCapCents: cents }
				})
			);
			toasts.success(m.sm_set_cap_saved());
			await load();
		} catch (err) {
			toasts.error(m.sm_set_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const paid = $derived((status?.modules ?? []).filter((i) => !i.included && !i.soon));
	const soon = $derived((status?.modules ?? []).filter((i) => i.soon));
	const images = $derived(status?.modules.find((i) => i.included));

	function badge(i: ScanModuleInfo): [string, string] {
		if (!i.licensed || i.access.mode === 'none')
			return [m.sm_set_not_offered(), 'bg-chip-neutral text-ink-muted'];
		if (i.access.alwaysFree) return [m.sm_set_badge_own(), 'bg-chip-neutral text-ink-muted'];
		if (i.access.booked && i.access.cancelAt)
			return [
				m.sm_set_badge_cancelled({ date: day(i.access.cancelAt) }),
				'bg-chip-warn text-[#92400e]'
			];
		if (i.access.booked) return [m.sm_set_badge_booked(), 'bg-chip-ok text-success-ink'];
		return [m.sm_set_badge_available(), 'bg-chip-info text-[#075985]'];
	}

	function usage(i: ScanModuleInfo): string {
		if (!i.licensed || i.access.mode === 'none') return m.sm_set_usage_none();
		const scans = m.sm_scans_in_month({ n: i.month.scans, month: monthName() });
		if (i.access.alwaysFree) return scans;
		if (!i.access.booked) return m.sm_set_usage_offer();
		const since = m.sm_set_booked_since({ date: day(i.access.bookedAt) });
		return i.access.mode === 'flat'
			? `${since} · ${scans} · ${m.sm_set_unlimited()}`
			: `${since} · ${scans}`;
	}

	// ---- schedules ----
	let schedules = $state<Schedule[] | undefined>();
	let envs = $state<Environment[]>([]);
	let presetEnv = $state('');
	let preset = $state('host');
	$effect(() => {
		if (tab !== 'schedule') return;
		void Promise.all([call(api.GET('/schedules')), call(api.GET('/environments'))])
			.then(([s, e]) => {
				schedules = s.filter((x) => x.jobType === 'module_scan' || x.jobType === 'scan');
				envs = ownHosts(e);
				presetEnv ||= presetEnvs[0]?.id ?? '';
			})
			.catch((err) => (failure = errorMessage(err)));
	});
	const presets: Record<
		string,
		{ name: () => string; job: string; target: Record<string, unknown>; cron: string }
	> = {
		host: {
			name: m.sm_set_preset_host,
			job: 'module_scan',
			target: { module: 'host', host: true },
			cron: '0 3 * * 1'
		},
		secrets: {
			name: m.sm_set_preset_secrets,
			job: 'module_scan',
			target: { module: 'secrets', allStacks: true },
			cron: '15 2 * * *'
		},
		config: {
			name: m.sm_set_preset_config,
			job: 'module_scan',
			target: { module: 'config', allStacks: true },
			cron: '30 2 * * *'
		},
		sbom: {
			name: m.sm_set_preset_sbom,
			job: 'module_scan',
			target: { module: 'sbom', allStacks: true },
			cron: '45 2 * * 0'
		},
		kubernetes: {
			name: m.k8x_preset,
			job: 'module_scan',
			target: { module: 'kubernetes', cluster: true },
			cron: '0 6 * * *'
		},
		images: {
			name: m.sm_set_preset_images,
			job: 'scan',
			target: { allImages: true },
			cron: '0 2 * * *'
		}
	};
	// The Kubernetes check runs on clusters, the other presets on Docker hosts.
	const presetEnvs = $derived(
		envs.filter((x) => (preset === 'kubernetes') === (x.runtime === 'kubernetes'))
	);
	$effect(() => {
		if (!presetEnvs.some((x) => x.id === presetEnv)) presetEnv = presetEnvs[0]?.id ?? '';
	});
	const presetUsable = (k: string) =>
		k === 'images' || !!status?.modules.find((i) => i.key === k)?.usable;
	async function addSchedule(e: SubmitEvent) {
		e.preventDefault();
		const p = presets[preset];
		if (!p || !presetEnv) return;
		busy = true;
		try {
			await call(
				api.POST('/schedules', {
					body: {
						name: `${p.name()} · ${envs.find((x) => x.id === presetEnv)?.name ?? ''}`,
						jobType: p.job,
						environmentId: presetEnv,
						target: p.target,
						cron: p.cron,
						timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
						enabled: true
					}
				})
			);
			toasts.success(m.sm_set_schedule_added());
			schedules = (await call(api.GET('/schedules'))).filter(
				(x) => x.jobType === 'module_scan' || x.jobType === 'scan'
			);
		} catch (err) {
			toasts.error(m.sm_set_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
	const scheduleModule = (s: Schedule) =>
		s.jobType === 'scan'
			? moduleName('images')
			: moduleName(String((s.target as Record<string, unknown>)?.module ?? ''));
	const pillHref = (t: Tab) => (t === 'modules' ? '?' : `?tab=${t}`);
</script>

<svelte:head><title>{m.sm_set_nav_tenant()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-4">
	<PageHeader
		title={m.sm_set_nav_tenant()}
		subtitle={m.sm_set_tenant_sub({ tenant: status?.tenantName ?? '' })}
	/>

	<nav class="flex gap-1.5" aria-label={m.sm_set_nav_tenant()}>
		{#each [['modules', m.sm_set_pill_tenant_modules()], ['scanner', m.sm_set_pill_scanner()], ['schedule', m.sm_set_pill_schedule()]] as const as [t, label] (t)}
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
		<TenantScannerChoice />
		<AssessmentSetting />
	{:else if tab === 'schedule'}
		<section class="card overflow-hidden">
			<div class="flex flex-wrap items-center gap-3 px-4 py-3">
				<h2 class="text-base font-bold">{m.sm_set_schedules_title()}</h2>
				<span class="grow"></span>
				<a href="/schedules" class="flex items-center gap-1 text-xs font-semibold text-brand-blue">
					{m.sm_set_schedules_all()}<ArrowRight class="size-3" aria-hidden="true" />
				</a>
			</div>
			{#if !schedules}
				<div class="p-6"><Spinner label={m.common_loading()} /></div>
			{:else}
				<table class="data-table">
					<caption class="sr-only">{m.sm_set_schedules_title()}</caption>
					<thead>
						<tr>
							<th scope="col">{m.sm_set_col_name()}</th>
							<th scope="col">{m.sm_set_col_module()}</th>
							<th scope="col">{m.sm_set_col_when()}</th>
							<th scope="col">{m.sm_set_col_next()}</th>
						</tr>
					</thead>
					<tbody>
						{#each schedules as s (s.id)}
							<tr class={s.enabled ? '' : 'opacity-60'}>
								<td><b class="text-[13px]">{s.name}</b></td>
								<td>{scheduleModule(s)}</td>
								<td class="text-ink-muted">{s.description}</td>
								<td class="text-ink-muted">{s.nextRunAt ? formatDateTime(s.nextRunAt) : '–'}</td>
							</tr>
						{:else}
							<tr>
								<td colspan="4" class="py-8 text-center text-ink-muted">
									{m.sm_set_schedules_empty()}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
				{#if session.canAny(['job:manage'])}
					<form
						class="flex flex-wrap items-center gap-2 border-t border-line px-4 py-3"
						onsubmit={addSchedule}
					>
						<select class="input h-8 w-auto" bind:value={preset} aria-label={m.sm_set_col_module()}>
							{#each Object.entries(presets) as [k, p] (k)}
								<option value={k} disabled={!presetUsable(k)}>{p.name()}</option>
							{/each}
						</select>
						<select class="input h-8 w-auto" bind:value={presetEnv} aria-label={m.sm_scan_host()}>
							{#each presetEnvs as e (e.id)}<option value={e.id}>{e.name}</option>{/each}
						</select>
						<button
							type="submit"
							class="btn btn-secondary btn-sm"
							disabled={busy || !presetUsable(preset)}
						>
							<Plus class="size-3.5" aria-hidden="true" />{m.sm_set_schedule_add()}
						</button>
						<span class="text-xs text-ink-faint">{m.sm_set_schedule_hint()}</span>
					</form>
				{/if}
			{/if}
		</section>
	{:else if !status}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		<section class="card flex flex-wrap items-center gap-5 px-4.5 py-3">
			<div class="flex flex-col gap-0.5">
				<span class="text-xs text-ink-faint">{m.sm_set_month_so_far({ month: monthName() })}</span>
				<b class="font-display text-xl">{euro(status.month.amountCents)}</b>
			</div>
			<div class="flex flex-col gap-0.5">
				<span class="text-xs text-ink-faint">{m.sm_set_booked_label()}</span>
				<b class="text-[13px]">
					{m.sm_set_booked_of({ n: status.month.booked, total: paid.length })}
				</b>
			</div>
			<div class="flex flex-col gap-0.5">
				<span class="text-xs text-ink-faint">{m.sm_set_by_assistant()}</span>
				<b class="text-[13px]">
					{m.sm_set_assistant_scans({
						n: status.month.assistantScans,
						amount: euro(status.month.assistantAmountCents)
					})}
				</b>
			</div>
			<span class="grow"></span>
			<span class="text-right text-xs leading-[1.45] text-ink-muted">
				{#if status.ownTenant}
					{m.sm_set_own_tenant()}
				{:else}
					{m.sm_set_billed_by()}<br /><b class="text-ink">
						{status.billedBy ?? m.sm_set_operator()}
					</b>
				{/if}
			</span>
		</section>

		<section class="card flex flex-col overflow-hidden">
			<div class="flex items-center justify-between px-4.5 py-3">
				<h2 class="text-base font-bold">{m.sm_set_modules_title()}</h2>
				<span class="text-xs text-ink-faint">{m.sm_set_modules_hint()}</span>
			</div>
			{#if images}
				<div class="flex items-center gap-3.5 border-t border-line-soft px-4.5 py-3">
					<ModuleIcon module="images" size={34} />
					<div class="flex min-w-0 grow flex-col gap-0.5">
						<span class="flex items-center gap-2">
							<b class="text-[13px]">{images.name}</b><span
								class="rounded-full bg-chip-neutral px-2 py-px text-[10px] font-bold text-ink-muted uppercase"
							>
								{m.sm_mode_included()}
							</span>
						</span>
						<span class="text-xs text-ink-muted">{m.sm_set_images_usage()}</span>
					</div>
					<div class="flex w-[150px] flex-col items-end">
						<b class="text-[13px]">{m.sm_mode_included()}</b>
					</div>
					<div class="flex w-[110px] justify-end text-xs text-ink-faint">{m.sm_set_always()}</div>
				</div>
			{/if}
			{#each paid as i (i.key)}
				{@const [bl, bc] = badge(i)}
				{@const offered = i.licensed && i.access.mode !== 'none'}
				<div
					class="flex items-center gap-3.5 border-t border-line-soft px-4.5 py-3 {offered
						? ''
						: 'opacity-55'}"
				>
					<ModuleIcon module={i.key} size={34} locked={!i.access.booked} />
					<div class="flex min-w-0 grow flex-col gap-0.5">
						<span class="flex items-center gap-2">
							<b class="text-[13px]">{i.name}</b><span
								class="rounded-full px-2 py-px text-[10px] font-bold uppercase {bc}"
							>
								{bl}
							</span>
						</span>
						<span class="text-xs text-ink-muted">{usage(i)}</span>
						{#if i.access.booked && i.access.mode === 'per_scan' && !i.access.alwaysFree}
							{#if i.access.monthlyCapCents}
								<span class="mt-1 flex items-center gap-2">
									<div class="h-1.5 w-[180px] overflow-hidden rounded bg-line-soft">
										<div
											class="h-1.5 rounded bg-brand-blue"
											style="width:{Math.min(
												100,
												(i.month.amountCents / i.access.monthlyCapCents) * 100
											)}%"
										></div>
									</div>
									<span class="text-xs text-ink-faint">
										{m.sm_set_cap_used({
											used: euro(i.month.amountCents),
											cap: euro(i.access.monthlyCapCents)
										})}
									</span>
								</span>
							{/if}
							{#if status.canBook}
								<span class="mt-1 flex flex-wrap items-center gap-2 text-xs whitespace-nowrap">
									<span class="text-ink-muted">{m.sm_set_cap()}</span>
									<span
										class="inline-flex h-[26px] items-center gap-1 rounded-[7px] border border-line-kbd bg-white px-2"
									>
										<input
											class="w-14 bg-transparent text-xs outline-none"
											inputmode="decimal"
											bind:value={caps[i.key]}
											placeholder={m.sm_set_cap_none()}
											aria-label={m.sm_set_cap()}
										/>
										<span class="text-ink-faint">{m.sm_set_cap_unit()}</span>
									</span>
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										disabled={busy}
										onclick={() => saveCap(i)}
									>
										{m.common_save()}
									</button>
									<span class="text-ink-faint">{m.sm_set_cap_after()}</span>
								</span>
							{/if}
						{/if}
					</div>
					<div class="flex w-[150px] flex-col items-end gap-px">
						{#if i.access.alwaysFree}
							<b class="text-[13px]">{m.sm_mode_always()}</b>
						{:else if offered}
							<b class="text-[13px]">
								{i.access.mode === 'free' ? m.sm_mode_free() : euro(i.access.priceCents)}
							</b>
							<span class="text-xs text-ink-faint">{priceUnit(i.access.mode, i.key)}</span>
						{/if}
					</div>
					<div class="flex w-[110px] justify-end">
						{#if !status.canBook || i.access.alwaysFree || !offered}
							<span></span>
						{:else if i.access.booked && !i.access.cancelAt}
							<button
								type="button"
								class="btn btn-secondary btn-sm"
								disabled={busy}
								onclick={() => cancel(i)}
							>
								{m.sm_set_cancel()}
							</button>
						{:else}
							<button
								type="button"
								class="btn btn-primary btn-sm"
								disabled={busy}
								onclick={() => openBook(i)}
							>
								{i.access.cancelAt ? m.sm_set_rebook() : m.sm_book()}
							</button>
						{/if}
					</div>
				</div>
			{/each}
			{#if soon.length}
				<div class="flex items-center gap-3.5 border-t border-line-soft px-4.5 py-3 opacity-55">
					<ModuleIcon module="kubernetes" size={34} locked />
					<div class="flex flex-col gap-0.5">
						<span class="flex flex-wrap items-center gap-2">
							{#each soon as s (s.key)}
								<b class="text-[13px]">{s.name}</b><span
									class="mr-3 rounded-full bg-chip-neutral px-2 py-px text-[10px] font-bold text-[#6b7488] uppercase"
								>
									{m.sm_soon()}
								</span>
							{/each}
						</span>
						<span class="text-xs text-ink-muted">{m.sm_set_soon_text()}</span>
					</div>
				</div>
			{/if}
		</section>
		<div
			class="flex items-start gap-2.5 rounded-xl border border-chip-info-line bg-chip-info px-3.5 py-2.5 text-[12.5px] text-[#075985]"
		>
			<Sparkles class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
			<span>{m.sm_set_assistant_note()}</span>
		</div>
	{/if}
</div>

<Modal
	bind:open={bookOpen}
	title={bookModule ? m.sm_set_book_title({ module: bookModule.name }) : ''}
	size="sm"
>
	<form id="book-form" class="flex flex-col gap-3" onsubmit={book}>
		{#if bookModule}
			<div class="rounded-xl border-2 border-brand-blue bg-[#f4f7fc] px-4 py-3">
				<b class="font-display text-2xl">
					{bookModule.access.mode === 'free'
						? m.sm_mode_free()
						: euro(bookModule.access.priceCents)}
				</b>
				<span class="text-[13px] text-ink-muted">
					{priceUnit(bookModule.access.mode, bookModule.key)}
				</span>
			</div>
			<p class="text-xs text-ink-muted">{m.sm_set_book_text()}</p>
			<label class="flex items-start gap-2.5 text-[13px]">
				<input type="checkbox" class="mt-0.5" bind:checked={confirmed} />
				<span>
					{m.sm_lk_confirm({ module: bookModule.name, tenant: status?.tenantName ?? '' })}
				</span>
			</label>
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (bookOpen = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="book-form" class="btn btn-primary" disabled={!confirmed || busy}>
			{m.sm_book()}
		</button>
	{/snippet}
</Modal>
