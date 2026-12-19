<script lang="ts">
	import { onMount } from 'svelte';
	import {
		BookOpen,
		Check,
		Clock,
		ExternalLink,
		FileCheck,
		KeyRound,
		TriangleAlert,
		X
	} from '@lucide/svelte';
	import { page } from '$app/state';
	import { replaceState } from '$app/navigation';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import CopyButton from '#lib/components/CopyButton.svelte';
	import EditionBadge from '#lib/components/EditionBadge.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { handbookHref } from '#lib/handbook.ts';
	import {
		cardRank,
		editionName,
		featureLabel,
		formatPrice,
		licenseInfo,
		offerUrl,
		planCard,
		planInterval,
		plans,
		type FeatureKey,
		type Interval,
		type LicenseFeature,
		type LicenseStatus,
		type PlanCard
	} from '#lib/license.svelte.ts';
	import { formatDay, formatWhen } from '#lib/sysupdate.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { getLocale, m } from '#lib/i18n.ts';

	let st = $state<LicenseStatus | undefined>();
	let failure = $state('');
	let checking = $state(false);
	let activating = $state(false);
	let removing = $state(false);
	let confirmRemove = $state(false);
	let uploading = $state('');
	let newKey = $state('');
	const uid = $props.id();

	/** Coming back from the shop: checking → done (or slow, failed, no key). */
	type ReturnPhase = 'idle' | 'checking' | 'slow' | 'done' | 'failed' | 'nokey' | 'offline';
	let phase = $state<ReturnPhase>('idle');
	let returnText = $state('');
	let returnGain = $state<FeatureKey[]>([]);
	let returnError = $state('');
	/** Set when a shop link was opened: the next focus of the window checks again. */
	let awaitingShop = false;

	const locale = $derived(getLocale());
	const eur = (n: number) => formatPrice(n, locale);

	function set(s: LicenseStatus) {
		st = s;
		void licenseInfo.refresh();
	}

	async function load(): Promise<LicenseStatus | undefined> {
		try {
			const s = await call(api.GET('/license'));
			set(s);
			failure = '';
			return s;
		} catch (err) {
			failure = errorMessage(err);
			return undefined;
		}
	}

	const failedCheck = (s: LicenseStatus) => !!s.lastError && s.lastCheckAt !== s.lastCheckOk;

	async function check() {
		checking = true;
		try {
			const s = await call(
				api.POST('/license/check', { params: { query: { trigger: 'manual' } } })
			);
			set(s);
			if (failedCheck(s)) toasts.error(m.lic_check_error({ error: s.lastError ?? '' }));
			else toasts.success(m.lic_checked_ok());
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			checking = false;
		}
	}

	/** Effective values that the new licence switched on or raised. */
	function gained(before: LicenseStatus, after: LicenseStatus): FeatureKey[] {
		const out: FeatureKey[] = [];
		for (const f of after.features) {
			const old = before.features.find((x) => x.key === f.key)?.value ?? 0;
			const more = f.numeric
				? old !== -1 && (f.value === -1 || f.value > old)
				: f.value !== 0 && old === 0;
			if (more) out.push(f.key);
		}
		return out;
	}

	async function returnCheck() {
		awaitingShop = false;
		const before = st ?? (await load());
		if (!before) return;
		returnError = '';
		returnGain = [];
		if (before.offline) {
			phase = 'offline';
			return;
		}
		if (!before.hasKey) {
			phase = 'nokey';
			return;
		}
		phase = 'checking';
		const slow = setTimeout(() => {
			if (phase === 'checking') phase = 'slow';
		}, 30_000);
		try {
			const s = await call(
				api.POST('/license/check', { params: { query: { trigger: 'return' } } })
			);
			set(s);
			if (failedCheck(s)) {
				returnError = s.lastError ?? '';
				phase = 'failed';
				return;
			}
			returnGain = gained(before, s);
			returnText = [planName(s), intervalWord(s)].filter(Boolean).join(' ');
			phase = 'done';
		} catch (err) {
			returnError = errorMessage(err);
			phase = 'failed';
		} finally {
			clearTimeout(slow);
		}
	}

	onMount(() => {
		void (async () => {
			if (page.url.searchParams.get('license') === 'return') {
				const url = new URL(page.url.href);
				url.searchParams.delete('license');
				replaceState(url, page.state);
				await load();
				await returnCheck();
			} else {
				await load();
			}
		})();
		const onFocus = () => {
			if (awaitingShop && document.visibilityState === 'visible') void returnCheck();
		};
		window.addEventListener('focus', onFocus);
		document.addEventListener('visibilitychange', onFocus);
		return () => {
			window.removeEventListener('focus', onFocus);
			document.removeEventListener('visibilitychange', onFocus);
		};
	});

	/** A shop link opens in a new tab; coming back to this tab checks again. */
	function toShop() {
		awaitingShop = true;
	}

	async function activate(e: SubmitEvent) {
		e.preventDefault();
		if (!newKey.trim()) return;
		activating = true;
		try {
			const s = await call(api.PUT('/license/key', { body: { key: newKey.trim() } }));
			set(s);
			newKey = '';
			phase = 'idle';
			toasts.success(m.lic_activated({ edition: editionName(s.licensedEdition) }));
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			activating = false;
		}
	}

	async function remove() {
		removing = true;
		try {
			const s = await call(api.DELETE('/license/key'));
			set(s);
			confirmRemove = false;
			if (s.warning) toasts.error(s.warning);
			else toasts.success(m.lic_removed());
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			removing = false;
		}
	}

	type Upload = 'licence' | 'keys' | 'eol';
	async function upload(kind: Upload, e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		input.value = '';
		if (!file) return;
		uploading = kind;
		try {
			const content = await file.text();
			const body = { body: { content } };
			const s =
				kind === 'licence'
					? await call(api.POST('/license/file', body))
					: kind === 'keys'
						? await call(api.POST('/license/keys-file', body))
						: await call(api.POST('/license/eol-file', body));
			set(s);
			toasts.success(
				kind === 'licence'
					? m.lic_file_imported()
					: kind === 'keys'
						? m.lics_keys_imported()
						: m.lics_eol_imported()
			);
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			uploading = '';
		}
	}

	const feature = (key: string): LicenseFeature | undefined =>
		st?.features.find((f) => f.key === key);

	function planName(s: LicenseStatus): string {
		if (s.state === 'none') return m.lic_ed_community();
		if (planCard(s) === 'unlimited') return m.lic_provider_unlimited();
		return editionName(s.licensedEdition);
	}

	function intervalOf(s: LicenseStatus): Interval | undefined {
		return planInterval(s.plan) ?? (s.planType === 'lifetime' ? 'lifetime' : undefined);
	}

	function intervalWord(s: LicenseStatus): string {
		if (s.offline || s.state === 'none') return '';
		switch (intervalOf(s)) {
			case 'month':
				return m.lic_sub_monthly();
			case 'year':
				return m.lic_sub_yearly();
			case 'lifetime':
				return m.lic_sub_lifetime();
			default:
				return '';
		}
	}

	const current = $derived(st ? planCard(st) : undefined);
	const currentInterval = $derived(st ? intervalOf(st) : undefined);

	/** "monatlich · 9,90 € pro Monat", "kostenlos · bis 3 Hosts", "Offline-Lizenz". */
	const subtitle = $derived.by(() => {
		if (!st) return '';
		if (st.state === 'none') return m.lics_sub_free({ hosts: plans.community.hosts });
		if (st.offline) return m.lic_sub_offline();
		let price = '';
		if (current === 'pro' && currentInterval === 'month')
			price = m.lics_price_month({ price: eur(plans.pro.month) });
		else if (current === 'pro' && currentInterval === 'year')
			price = m.lics_price_year({ price: eur(plans.pro.year) });
		else if (current === 'pro' && currentInterval === 'lifetime')
			price = m.lics_price_once({ price: eur(plans.pro.lifetime) });
		else if (current === 'provider')
			price = m.lics_price_year_net({ price: eur(plans.provider.year) });
		else if (current === 'unlimited')
			price = m.lics_price_year_net({ price: eur(plans.providerUnlimited.year) });
		return [intervalWord(st), price].filter(Boolean).join(' · ');
	});

	const busyPlan = $derived(phase === 'checking' || phase === 'slow');

	const stateChip = $derived.by(() => {
		if (busyPlan)
			return { label: m.lics_state_checking(), cls: 'bg-line-soft text-ink-muted', dot: '' };
		switch (st?.state) {
			case 'valid':
				return { label: m.lic_state_valid(), cls: 'bg-chip-ok text-success-ink', dot: 'bg-dot-ok' };
			case 'grace':
				return {
					label: m.lic_state_grace(),
					cls: 'bg-chip-warn text-warning-ink',
					dot: 'bg-status-warning'
				};
			case 'expired':
				return {
					label: m.lic_state_expired(),
					cls: 'bg-chip-error text-danger-ink',
					dot: 'bg-status-danger'
				};
			case 'invalid':
				return {
					label: m.lic_state_invalid(),
					cls: 'bg-chip-error text-danger-ink',
					dot: 'bg-status-danger'
				};
			case 'unverified':
				return {
					label: m.lic_state_unverified(),
					cls: 'bg-chip-warn text-warning-ink',
					dot: 'bg-status-warning'
				};
			default:
				return {
					label: m.lic_state_none(),
					cls: 'bg-chip-neutral text-ink',
					dot: 'bg-dot-neutral'
				};
		}
	});

	const lastCheckText = $derived.by(() => {
		if (!st) return '–';
		if (st.offline) return m.lic_offline_nocheck();
		if (!st.lastCheckAt) return m.lic_never();
		if (st.lastCheckOk && st.lastCheckOk === st.lastCheckAt)
			return m.lic_check_ok({ when: formatWhen(st.lastCheckAt) });
		return m.lic_check_failed({ when: formatWhen(st.lastCheckAt) });
	});

	const graceText = $derived.by(() => {
		if (!st) return '–';
		if (st.eol?.lifetime) return m.lics_grace_eol();
		if (st.state === 'grace') return m.lic_grace_running({ date: formatDay(st.graceUntil) });
		if (st.state === 'expired') return m.lic_grace_over({ date: formatDay(st.graceUntil) });
		if (st.state === 'invalid') return m.lic_grace_invalid();
		return m.lic_grace_not_needed({ days: st.graceDays });
	});

	const subscription = $derived(!!st && st.planType === 'subscription' && !st.offline);

	function usage(f: LicenseFeature | undefined): { used: number; limit: number; pct: number } {
		const used = f?.used ?? 0;
		const limit = f?.value ?? 0;
		if (limit === -1) return { used, limit, pct: Math.min(100, Math.max(4, used)) };
		return {
			used,
			limit,
			pct: limit > 0 ? Math.min(100, Math.round((used / limit) * 100)) : 100
		};
	}
	const limitText = (n: number) => (n === -1 ? m.lic_unlimited() : String(n));
	/** "Mandanten (25)", "Hosts (unbegrenzt)", "Eigenes Branding". */
	function gainLabel(k: FeatureKey): string {
		const f = feature(k);
		return f?.numeric ? `${featureLabel(k)} (${limitText(f.value)})` : featureLabel(k);
	}
	const hostUse = $derived(usage(feature('max_hosts')));
	const tenantUse = $derived(usage(feature('max_tenants')));
	const shopHost = $derived.by(() => {
		try {
			return new URL(st?.shopUrl ?? '').host;
		} catch {
			return st?.shopUrl ?? '';
		}
	});
	const canUpdates = $derived(session.can('system:update'));
	const eolText = $derived(
		st?.eol ? (locale.startsWith('en') ? st.eol.message.en : st.eol.message.de) : ''
	);

	/** Button of a plan card: the own plan is managed, higher ones are an upgrade, lower ones a change. */
	function cardAction(card: PlanCard): 'none' | 'manage' | 'upgrade' | 'change' {
		if (card === 'community') return 'none';
		if (current === undefined) return 'manage';
		if (card === current) return 'manage';
		return cardRank[card] > cardRank[current] ? 'upgrade' : 'change';
	}
	function cardName(card: PlanCard): string {
		switch (card) {
			case 'community':
				return m.lic_ed_community();
			case 'pro':
				return m.lic_ed_pro();
			case 'provider':
				return m.lic_ed_provider();
			default:
				return m.lic_provider_unlimited();
		}
	}
	function cardBullets(card: PlanCard): string[] {
		switch (card) {
			case 'community':
				return [m.lics_hosts({ count: plans.community.hosts }), m.lics_basics()];
			case 'pro':
				return [m.lics_hosts({ count: plans.pro.hosts }), m.lics_pro_b1(), m.lics_pro_b2()];
			case 'provider':
				return [
					m.lics_provider_b1(),
					m.lics_tenants({ count: plans.provider.tenants }),
					m.lic_f_tenant_ips(),
					m.lics_provider_b2()
				];
			default:
				return [m.lics_unlimited_b1(), m.lics_unlimited_b2()];
		}
	}
	const cards: PlanCard[] = ['community', 'pro', 'provider', 'unlimited'];

	const proShown = $derived<Interval>(
		current === 'pro' && currentInterval ? currentInterval : 'month'
	);
	const proAlt = $derived(
		(['month', 'year', 'lifetime'] as Interval[]).filter((i) => i !== proShown)
	);
	function proPrice(i: Interval): number {
		return i === 'month' ? plans.pro.month : i === 'year' ? plans.pro.year : plans.pro.lifetime;
	}
	function proPer(i: Interval): string {
		return i === 'month'
			? m.lics_per_month()
			: i === 'year'
				? m.lics_per_year()
				: m.lics_lifetime();
	}

	const keysText = $derived.by(() => {
		if (!st) return '';
		const count = st.keys.keyIds.length;
		switch (st.keys.source) {
			case 'uploaded':
				return m.lics_keys_uploaded({ date: formatDay(st.keys.updatedAt), count });
			case 'fetched':
				return m.lics_keys_fetched({ date: formatDay(st.keys.updatedAt), count });
			default:
				return m.lics_keys_none();
		}
	});
	const offlineText = $derived.by(() => {
		if (!st?.offline) return m.lics_offline_none();
		const until = st.validUntil ?? st.tokenExpiresAt;
		return until
			? m.lics_offline_active({ date: formatDay(st.activatedAt), until: formatDay(until) })
			: m.lics_offline_active_noend({ date: formatDay(st.activatedAt) });
	});
	const eolStatus = $derived.by(() => {
		if (!st?.eol) return '';
		return st.eol.source === 'upload'
			? m.lics_eol_uploaded({ date: formatDay(st.eol.at) })
			: m.lics_eol_fetched({ date: formatDay(st.eol.at) });
	});
</script>

{#snippet fileButton(kind: Upload, cls: string)}
	<label class="btn {cls} h-9 cursor-pointer px-3.5 text-[13px] whitespace-nowrap">
		{#if uploading === kind}<Spinner />{/if}{m.lics_upload()}
		<input
			type="file"
			accept={kind === 'licence' ? '.license,.json,application/json' : '.json,application/json'}
			class="sr-only"
			disabled={!!uploading}
			onchange={(e) => upload(kind, e)}
		/>
	</label>
{/snippet}

<div class="flex flex-col gap-4">
	{#if st?.eol}
		<div
			role="status"
			class="flex items-start gap-3 rounded-[10px] border border-[#f8d9a0] bg-chip-warn px-4 py-3.5 text-[13.5px] leading-[1.55]"
		>
			<TriangleAlert
				class="mt-px size-[18px] shrink-0 text-[#b45309]"
				strokeWidth={2}
				aria-hidden="true"
			/>
			<span class="flex-1">
				<b>{m.lics_eol_title()}</b>
				{eolText}
				{#if st.eol.lifetime}{m.lics_eol_lifetime()}{/if}
			</span>
			{#if canUpdates}
				<a href="/settings/server/updates" class="font-semibold whitespace-nowrap text-brand-blue">
					{m.lics_eol_updates()}
				</a>
			{/if}
		</div>
	{/if}

	{#if busyPlan}
		<div
			role="status"
			class="flex items-center gap-3 rounded-[10px] border border-chip-info-line bg-chip-info px-4 py-3.5 text-[13.5px] leading-normal"
		>
			<svg
				class="lic-spin size-5 shrink-0"
				viewBox="0 0 24 24"
				fill="none"
				stroke="#1F4B99"
				stroke-width="2.4"
				stroke-linecap="round"
				aria-hidden="true"
			>
				<path d="M12 3a9 9 0 109 9" />
			</svg>
			<span class="flex-1">
				<b>{m.lics_return_checking_title()}</b>
				{phase === 'slow' ? m.lics_return_slow() : m.lics_return_checking()}
			</span>
			{#if phase === 'slow'}
				<button type="button" class="btn btn-neutral h-8 px-3 text-[13px]" onclick={returnCheck}>
					{m.lics_return_retry()}
				</button>
			{/if}
		</div>
	{:else if phase === 'done' && st}
		<div
			role="status"
			class="flex items-center gap-3 rounded-[10px] border border-[#99e6d8] bg-chip-ok px-4 py-3.5 text-[13.5px] leading-normal"
		>
			<span class="grid size-[22px] shrink-0 place-items-center rounded-full bg-[#14b8a6]">
				<Check class="size-[13px] text-white" strokeWidth={3} aria-hidden="true" />
			</span>
			<span class="flex-1">
				<b>{m.lics_return_active({ plan: returnText })}</b>
				{#if st.validUntil && subscription}
					{m.lics_return_billed({ date: formatDay(st.validUntil) })}
				{:else if !st.validUntil}
					{m.lics_return_noend()}
				{/if}
				{#if returnGain.length}
					{m.lics_return_gained({ list: returnGain.map(gainLabel).join(', ') })}
					{#if returnGain.includes('max_tenants') || returnGain.includes('tenant_ips')}
						<a href="/settings/server/tenants" class="font-semibold text-brand-blue">
							{m.lics_return_tenants()}
						</a>
					{/if}
				{:else}
					{m.lics_return_unchanged()}
				{/if}
			</span>
			<button
				type="button"
				aria-label={m.lics_return_close()}
				class="grid size-7 place-items-center text-success-ink"
				onclick={() => (phase = 'idle')}
			>
				<X class="size-4" aria-hidden="true" />
			</button>
		</div>
	{:else if phase === 'failed' || phase === 'nokey' || phase === 'offline'}
		<Notice kind={phase === 'failed' ? 'error' : 'info'}>
			{#if phase === 'failed'}
				{m.lics_return_failed({ error: returnError })}
				<button type="button" class="font-semibold text-brand-blue" onclick={returnCheck}>
					{m.lics_return_retry()}
				</button>
			{:else if phase === 'nokey'}
				{m.lics_return_nokey()}
			{:else}
				{m.lics_return_offline()}
			{/if}
		</Notice>
	{/if}

	{#if failure}
		<Notice kind="error">{failure}</Notice>
	{:else if !st}
		<div class="card flex justify-center p-8"><Spinner /></div>
	{:else}
		<div class="grid items-start gap-4 @main-lg:grid-cols-[minmax(0,1fr)_320px]">
			<div class="flex min-w-0 flex-col gap-4">
				<!-- Current plan -->
				<section
					class="card flex flex-col gap-3.5 rounded-xl p-5 {busyPlan ? 'opacity-60' : ''}"
					aria-labelledby="{uid}-plan"
					aria-busy={busyPlan}
				>
					<div class="flex flex-wrap items-start justify-between gap-3">
						<div class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{m.lics_current()}</span>
							<span class="flex flex-wrap items-center gap-2.5">
								<span id="{uid}-plan" class="font-display text-[26px] font-bold">
									{planName(st)}
								</span>
								{#if st.state !== 'none' && !busyPlan}<EditionBadge
										edition={st.licensedEdition}
									/>{/if}
								<span class="text-[13px] text-ink-muted">
									{busyPlan ? intervalWord(st) : subtitle}
								</span>
							</span>
						</div>
						<span
							class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[.04em] whitespace-nowrap uppercase {stateChip.cls}"
						>
							{#if stateChip.dot}<span
									class="size-1.5 rounded-full {stateChip.dot}"
									aria-hidden="true"
								></span>{/if}
							{stateChip.label}
						</span>
					</div>

					<dl
						class="grid grid-cols-[150px_minmax(0,1fr)] gap-x-3.5 gap-y-2.5 rounded-[10px] border border-line-soft bg-brand-light p-3.5 text-[13px] @main-xl:grid-cols-[150px_minmax(0,1fr)_170px_minmax(0,1fr)]"
					>
						<dt class="text-ink-muted">
							{subscription ? m.lics_renewal() : m.lic_valid_until()}
						</dt>
						<dd>
							{#if st.validUntil}
								<b>{formatDay(st.validUntil)}</b>
							{:else if st.state === 'none'}
								–
							{:else}
								<b>{m.lic_no_end()}</b>
							{/if}
						</dd>
						<dt class="text-ink-muted">{m.lic_last_check()}</dt>
						<dd>{lastCheckText}</dd>
						<dt class="text-ink-muted">{m.lics_key()}</dt>
						<dd class="font-mono text-xs">{st.keyMasked ?? '–'}</dd>
						<dt class="text-ink-muted">{m.lics_grace()}</dt>
						<dd>{graceText}</dd>
					</dl>
					{#if st.lastError && st.lastCheckAt !== st.lastCheckOk && phase !== 'failed'}
						<p class="text-[13px] text-danger-ink">{m.lic_last_error({ error: st.lastError })}</p>
					{/if}

					<div class="grid gap-[18px] sm:grid-cols-2">
						<div class="flex flex-col gap-[5px]">
							<div class="flex justify-between text-[13px]">
								<span class="text-ink-muted">{m.lic_usage_hosts()}</span>
								<b>
									{hostUse.used}
									<span class="font-medium text-ink-muted">
										{m.lic_of({ limit: limitText(hostUse.limit) })}
									</span>
								</b>
							</div>
							<progress
								class="lic-bar"
								max="100"
								value={hostUse.pct}
								aria-label={m.lic_usage_hosts()}
							></progress>
						</div>
						<div class="flex flex-col gap-[5px]">
							<div class="flex justify-between text-[13px]">
								<span class="text-ink-muted">{m.lic_usage_tenants()}</span>
								<b>
									{tenantUse.used}
									<span class="font-medium text-ink-muted">
										{tenantUse.limit === 1
											? m.lics_tenants_single()
											: m.lic_of({ limit: limitText(tenantUse.limit) })}
									</span>
								</b>
							</div>
							<progress
								class="lic-bar {tenantUse.limit === 1 ? 'lic-off' : ''}"
								max="100"
								value={tenantUse.limit === 1 ? 100 : tenantUse.pct}
								aria-label={m.lic_usage_tenants()}
							></progress>
						</div>
					</div>

					<div class="flex flex-wrap items-center gap-2">
						{#if busyPlan}
							<button type="button" class="btn btn-neutral h-9 px-3.5 text-[13px]" disabled>
								{m.lics_manage()}
							</button>
						{:else}
							<a
								href={st.customerUrl}
								target="_blank"
								rel="noopener noreferrer"
								class="btn btn-primary h-9 gap-1.5 px-3.5 text-[13px]"
								onclick={toShop}
							>
								{m.lics_manage()}<ExternalLink
									class="size-3.5"
									strokeWidth={2}
									aria-hidden="true"
								/>
							</a>
						{/if}
						{#if st.hasKey && !st.offline}
							<button
								type="button"
								class="btn btn-neutral h-9 px-3.5 text-[13px]"
								disabled={checking || busyPlan}
								onclick={check}
							>
								{#if checking}<Spinner />{/if}{m.lic_check_now()}
							</button>
						{/if}
						<span class="text-[12.5px] text-ink-muted">
							{m.lics_manage_hint({ host: shopHost })}
						</span>
					</div>
				</section>

				<!-- Plans -->
				<section class="card flex flex-col gap-3.5 rounded-xl p-5" aria-labelledby="{uid}-plans">
					<div class="flex items-baseline justify-between gap-3">
						<h2 id="{uid}-plans" class="font-display text-base font-bold">{m.lics_plans()}</h2>
						<span class="text-[12.5px] text-ink-muted">{m.lics_vat()}</span>
					</div>
					<div class="grid gap-3 sm:grid-cols-2 @main-xl:grid-cols-4">
						{#each cards as card (card)}
							{@const act = cardAction(card)}
							{@const mine = current === card}
							<div
								class="flex min-w-0 flex-col gap-2 rounded-[10px] p-4 {mine
									? 'border-2 border-brand-blue bg-[#f4f8fe]'
									: 'border border-line bg-white'}"
							>
								<b class="flex items-start justify-between gap-2 font-display text-[15px]">
									{cardName(card)}
									{#if mine}
										<span
											class="rounded bg-brand-blue px-[7px] py-0.5 font-sans text-[10.5px] font-bold tracking-[.05em] whitespace-nowrap text-white uppercase"
										>
											{m.lics_current_badge()}
										</span>
									{:else if card === 'provider'}
										<span class="font-sans"><EditionBadge edition="provider" /></span>
									{/if}
								</b>
								<span class="text-xl font-bold">
									{#if card === 'community'}
										{eur(0)}
									{:else if card === 'pro'}
										{eur(proPrice(proShown))}
										<small class="text-xs font-medium text-ink-muted">{proPer(proShown)}</small>
									{:else}
										{eur(card === 'provider' ? plans.provider.year : plans.providerUnlimited.year)}
										<small class="text-xs font-medium text-ink-muted">
											{m.lics_per_year_net()}
										</small>
									{/if}
								</span>
								<ul class="m-0 flex-1 list-disc pl-4 text-[12.5px] leading-[1.6] text-ink-muted">
									{#each cardBullets(card) as b (b)}
										<li>{b}</li>
									{/each}
								</ul>
								{#if card === 'pro'}
									<span class="text-[12.5px] text-ink-muted">
										{m.lics_also()}
										{#each proAlt as i, n (i)}
											{#if n > 0}{' '}{m.lics_or()}{' '}{/if}
											{#if act === 'upgrade'}
												<a
													href={offerUrl(st, 'pro', i)}
													target="_blank"
													rel="noopener noreferrer"
													class="text-brand-blue"
													onclick={toShop}
												>
													{eur(proPrice(i))}
													{proPer(i)}
												</a>
											{:else}
												{eur(proPrice(i))} {proPer(i)}
											{/if}
										{/each}
									</span>
								{/if}
								{#if act === 'none'}
									<span class="flex h-9 items-center text-[12.5px] text-ink-muted">
										{m.lics_no_key()}
									</span>
								{:else if act === 'upgrade'}
									<a
										href={offerUrl(
											st,
											card === 'unlimited'
												? 'provider-unlimited'
												: card === 'pro'
													? 'pro'
													: 'provider',
											card === 'pro' ? proShown : 'year'
										)}
										target="_blank"
										rel="noopener noreferrer"
										class="btn btn-primary h-9 px-3.5 text-[13px]"
										onclick={toShop}
									>
										{m.lics_upgrade()}
									</a>
								{:else}
									<a
										href={st.customerUrl}
										target="_blank"
										rel="noopener noreferrer"
										class="btn btn-secondary h-9 px-3.5 text-[13px]"
										onclick={toShop}
									>
										{act === 'manage' ? m.lics_manage_short() : m.lics_change()}
									</a>
								{/if}
							</div>
						{/each}
					</div>
					<span class="text-[12.5px] text-ink-muted">{m.lics_plans_footer()}</span>
				</section>

				<!-- Licence key -->
				<section class="card flex flex-col gap-3.5 rounded-xl p-5" aria-labelledby="{uid}-key">
					<div class="flex items-baseline justify-between gap-3">
						<h2 id="{uid}-key" class="font-display text-base font-bold">{m.lic_key_title()}</h2>
						{#if st.hasKey || st.offline}
							<button
								type="button"
								class="text-[12.5px] font-semibold text-danger-ink"
								onclick={() => (confirmRemove = true)}
							>
								{m.lic_remove_confirm()}
							</button>
						{/if}
					</div>
					<form class="flex flex-col gap-1.5" onsubmit={activate}>
						<label for="{uid}-new" class="text-xs font-semibold text-ink-muted">
							{m.lic_key_new()}
						</label>
						<span class="flex gap-2">
							<input
								id="{uid}-new"
								bind:value={newKey}
								placeholder="CNTR-XXXX-XXXX-XXXX-XXXX"
								autocomplete="off"
								spellcheck="false"
								class="input h-10 min-w-0 flex-1 border-line-strong font-mono"
							/>
							<button
								type="submit"
								class="btn btn-primary h-10 px-4 text-[13px]"
								disabled={activating || !newKey.trim()}
							>
								{#if activating}<Spinner />{/if}{m.lic_key_activate()}
							</button>
						</span>
					</form>
				</section>

				<!-- Without internet -->
				<section class="card flex flex-col gap-3.5 rounded-xl p-5" aria-labelledby="{uid}-off">
					<div class="flex flex-col gap-1">
						<h2 id="{uid}-off" class="font-display text-base font-bold">
							{m.lics_offline_title()}
						</h2>
						<span class="text-[13px] leading-[1.55] text-ink-muted">{m.lics_offline_text()}</span>
					</div>
					<div
						class="flex items-center justify-between gap-2.5 rounded-lg bg-page px-3 py-2.5 text-[13px]"
					>
						<span class="min-w-0 break-all">
							{m.lic_install_id()}
							<span class="font-mono text-xs">{st.installationId}</span>
						</span>
						<CopyButton
							text={st.installationId}
							class="btn btn-neutral h-[30px] px-3.5 text-[13px]"
						/>
					</div>
					<div class="up">
						<span class="ic">
							<FileCheck class="size-[18px] text-brand-blue" strokeWidth={1.8} aria-hidden="true" />
						</span>
						<span>
							<b>{m.lics_file_title()}</b>
							<small>{m.lics_file_text()} {offlineText}</small>
						</span>
						{@render fileButton('licence', 'btn-secondary')}
					</div>
					<div class="up">
						<span class="ic">
							<KeyRound class="size-[18px] text-brand-blue" strokeWidth={1.8} aria-hidden="true" />
						</span>
						<span>
							<b>{m.lics_keys_title()}</b>
							<small>{m.lics_keys_text()} {keysText}</small>
						</span>
						{@render fileButton('keys', 'btn-secondary')}
					</div>
					<div class="up up-dashed">
						<span class="ic">
							<Clock class="size-[18px] text-[#b45309]" strokeWidth={1.8} aria-hidden="true" />
						</span>
						<span>
							<b>{m.lics_eolfile_title()}</b>
							<small>{eolStatus || m.lics_eolfile_text()}</small>
						</span>
						{@render fileButton('eol', 'btn-neutral')}
					</div>
				</section>
			</div>

			<aside aria-label={m.lic_help_title()} class="flex flex-col gap-4">
				<section class="card flex flex-col gap-2.5 rounded-xl px-[18px] py-4">
					<b class="flex items-center gap-2 text-sm text-brand-blue">
						<BookOpen class="size-4" strokeWidth={1.9} aria-hidden="true" />{m.lic_help_title()}
					</b>
					<ul class="list-disc pl-[18px] text-[13px] leading-[1.65] text-[#1f2937]">
						<li>{m.lics_help_b1({ host: shopHost })}</li>
						<li>{m.lics_help_b2()}</li>
						<li>{m.lics_help_b3({ days: st.graceDays })}</li>
						<li>{m.lics_help_b4()}</li>
					</ul>
					<a
						href={handbookHref('lizenz/editionen')}
						class="text-[13px] font-semibold text-brand-blue"
					>
						{m.lic_help_handbook()}
					</a>
				</section>
			</aside>
		</div>
	{/if}
</div>

<ConfirmDialog
	bind:open={confirmRemove}
	title={m.lic_remove_title()}
	description={m.lic_remove_text()}
	confirmLabel={m.lic_remove_confirm()}
	danger
	busy={removing}
	onconfirm={remove}
/>

<style>
	.lic-bar {
		display: block;
		width: 100%;
		height: 6px;
		border: 0;
		border-radius: 3px;
		overflow: hidden;
		appearance: none;
		background: var(--color-line-soft);
		--bar: var(--color-brand-blue);
	}
	.lic-off {
		--bar: #cbd5e1;
	}
	.lic-bar::-webkit-progress-bar {
		background: var(--color-line-soft);
		border-radius: 3px;
	}
	.lic-bar::-webkit-progress-value {
		background: var(--bar);
		border-radius: 3px;
	}
	.lic-bar::-moz-progress-bar {
		background: var(--bar);
		border-radius: 3px;
	}
	.up {
		display: grid;
		grid-template-columns: 36px minmax(0, 1fr) auto;
		gap: 12px;
		align-items: center;
		padding: 14px;
		border-radius: 10px;
		border: 1px solid var(--color-line-soft);
		background: var(--color-brand-light);
	}
	.up-dashed {
		background: #fff;
		border-style: dashed;
	}
	.up .ic {
		width: 36px;
		height: 36px;
		border-radius: 8px;
		background: #fff;
		border: 1px solid var(--color-line);
		display: grid;
		place-items: center;
	}
	.up b {
		font-size: 13.5px;
	}
	.up small {
		display: block;
		font-size: 12.5px;
		color: var(--color-ink-muted);
		line-height: 1.5;
		margin-top: 2px;
	}
	.lic-spin {
		animation: lic-spin 1s linear infinite;
	}
	@keyframes lic-spin {
		to {
			transform: rotate(360deg);
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.lic-spin {
			animation: none;
		}
	}
</style>
