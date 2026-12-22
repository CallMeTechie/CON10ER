<script lang="ts">
	import { secretField } from '#lib/autofill.ts';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { untrack } from 'svelte';
	import EditionBadge from '#lib/components/EditionBadge.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import DnsCopy from '#lib/components/dns/DnsCopy.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import WildcardLiveGrid from '#lib/components/wildcard/WildcardLiveGrid.svelte';
	import WildcardProviderAccess from '#lib/components/wildcard/WildcardProviderAccess.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { hasApi, providerLabel, type DnsZone } from '#lib/dns.ts';
	import { getLocale, m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import {
		WILDCARD_HANDBOOK,
		normDomain,
		ownZoneOf,
		providerZoneOf,
		toneDot,
		toneText,
		wildcardState,
		zoneWhere,
		type EdgeWildcard,
		type EdgeWildcardCheck,
		type EdgeWildcardInput,
		type EdgeWildcardList,
		type WildcardMethod
	} from '#lib/wildcards.ts';

	/**
	 * Domains › DNS & Zertifikate › Wildcard (mock-WildcardCert, M36): one certificate for
	 * *.domain and domain with DNS-01 for CON10ER Edge. The way is chosen per domain; the live
	 * check proves it before Let's Encrypt is asked.
	 */
	let list = $state<EdgeWildcardList | undefined>();
	let zones = $state<DnsZone[]>([]);
	let failure = $state('');
	let busy = $state(false);
	let check = $state<EdgeWildcardCheck | undefined>();
	let checking = $state(false);
	let choice = $state<WildcardMethod | undefined>();
	let deleg = $state('');
	let otherDomain = $state('');
	let removeOpen = $state(false);
	let rfc = $state({
		server: '',
		zone: '',
		keyName: '',
		algorithm: 'hmac-sha256' as 'hmac-sha256' | 'hmac-sha384' | 'hmac-sha512',
		secret: ''
	});
	let rfcFor = '';

	const canManage = $derived(session.can('dns:manage'));
	const locale = $derived(getLocale() === 'en' ? 'en-GB' : 'de-DE');
	const ownZones = $derived(zones.filter((z) => z.mode === 'authoritative'));

	/** The domain of the page: ?domain=, else the first one being set up, else the first zone. */
	const domain = $derived.by(() => {
		const q = normDomain(page.url.searchParams.get('domain') ?? '');
		if (q) return q;
		const items = list?.items ?? [];
		return (
			items.find((w) => w.state === 'setup')?.domain ??
			items[0]?.domain ??
			zones.find((z) => z.mode !== 'authoritative')?.name ??
			zones[0]?.name ??
			''
		);
	});
	const current = $derived(list?.items.find((w) => w.domain === domain));
	const ownZone = $derived(ownZoneOf(domain, zones));
	const apiZone = $derived(providerZoneOf(domain, zones));
	const method = $derived<WildcardMethod>(
		choice ?? current?.method ?? (ownZone ? 'con10er_dns' : 'provider_api')
	);
	const locked = $derived(!list?.licensed);
	const onEdge = $derived(list?.ingress === 'edge');

	useBreadcrumbs(() => [
		{ label: m.px_title(), href: '/domains' },
		{ label: m.px_tab_dns(), href: '/domains/dns' },
		{ label: m.wc_crumb() }
	]);

	async function load() {
		try {
			const [l, z] = await Promise.all([
				call(api.GET('/edge/wildcards')),
				call(api.GET('/dns/zones')).catch(() => [] as DnsZone[])
			]);
			list = l;
			zones = z;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	usePolling(load, 30_000);

	async function runCheck() {
		const w = current;
		if (!w || checking) return;
		checking = true;
		try {
			check = await call(
				api.POST('/edge/wildcards/{wildcardId}/check', { params: { path: { wildcardId: w.id } } })
			);
		} catch (err) {
			toasts.error(m.wc_check_failed(), errorMessage(err));
		} finally {
			checking = false;
		}
	}
	// Live check every 30 s while the way is being set up or waits; the last result otherwise.
	const liveKey = $derived(current ? `${current.id}/${current.method}/${current.state}` : '');
	$effect(() => {
		const key = liveKey;
		const w = untrack(() => current);
		untrack(() => (check = w?.lastCheck));
		if (!key || !w) return;
		const live = w.state === 'setup' || w.state === 'pending' || w.state === 'failed';
		untrack(() => void runCheck());
		if (!live) return;
		const t = setInterval(() => {
			// The way through the API is proven once; every further check would write at the provider.
			if (current?.method === 'provider_api' && check?.ok) return;
			if (document.visibilityState === 'visible') void runCheck();
		}, 30_000);
		return () => clearInterval(t);
	});
	// Reset the choice and the RFC 2136 form when the domain changes.
	$effect(() => {
		if (!list || rfcFor === domain) return;
		rfcFor = domain;
		choice = undefined;
		const r = current?.rfc2136;
		rfc = {
			server: r?.server ?? '',
			zone: r?.zone ?? '',
			keyName: r?.keyName ?? '',
			algorithm: r?.algorithm ?? 'hmac-sha256',
			secret: ''
		};
		deleg = current?.zoneId ?? '';
	});

	async function save(body: EdgeWildcardInput, ok?: string): Promise<EdgeWildcard | undefined> {
		busy = true;
		try {
			const w = current
				? await call(
						api.PUT('/edge/wildcards/{wildcardId}', {
							params: { path: { wildcardId: current.id } },
							body
						})
					)
				: await call(api.POST('/edge/wildcards', { body: { ...body, domain } }));
			if (ok) toasts.success(ok);
			await load();
			return w;
		} catch (err) {
			toasts.error(m.wc_save_failed(), errorMessage(err));
			return undefined;
		} finally {
			busy = false;
		}
	}

	function wayBody(mth: WildcardMethod): EdgeWildcardInput {
		const body: EdgeWildcardInput = { method: mth, enabled: current?.enabled ?? false };
		if (mth === 'cname' && deleg) body.zoneId = deleg;
		if (mth === 'rfc2136')
			body.rfc2136 = {
				server: rfc.server.trim(),
				zone: rfc.zone.trim() || undefined,
				keyName: rfc.keyName.trim(),
				algorithm: rfc.algorithm,
				secret: rfc.secret.trim() || undefined
			};
		return body;
	}

	async function pick(mth: WildcardMethod) {
		if (!canManage || locked || busy) return;
		choice = mth;
		check = undefined;
		// RFC 2136 needs the access first; the other ways are saved at once.
		if (mth === 'rfc2136' || current?.method === mth) return;
		if (mth === 'con10er_dns' && !ownZone) return;
		if (mth === 'provider_api' && !(apiZone?.hasToken && hasApi(apiZone.provider))) return;
		if (mth === 'cname' && ownZones.length === 0) return;
		const w = await save(wayBody(mth));
		if (w) choice = undefined;
	}

	/** The provider accepted (or refused) the access: take the way or check it again. */
	async function accessSaved(zone: DnsZone) {
		await load();
		if (!zone.tokenOk) return;
		if (current?.method === 'provider_api' && current.zoneId === zone.id) return void runCheck();
		const w = await save({ ...wayBody('provider_api'), zoneId: zone.id }, m.wc_saved());
		if (w) choice = undefined;
	}

	async function saveRfc(e: SubmitEvent) {
		e.preventDefault();
		const w = await save(wayBody('rfc2136'), m.wc_saved());
		if (w) {
			rfc.secret = '';
			choice = undefined;
		}
	}

	async function changeDeleg() {
		if (current && current.method === 'cname' && deleg && deleg !== current.zoneId)
			await save(wayBody('cname'));
	}

	async function issueNow() {
		if (!current) return;
		busy = true;
		try {
			await call(
				api.POST('/edge/wildcards/{wildcardId}/issue', {
					params: { path: { wildcardId: current.id } }
				})
			);
			toasts.success(m.wc_issue_started());
			await load();
		} catch (err) {
			toasts.error(m.wc_issue_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function later() {
		if (!current) return;
		const w = await save({ ...wayBody(current.method), enabled: true }, m.wc_later_saved());
		if (w) choice = undefined;
	}

	async function remove() {
		if (!current) return;
		try {
			await call(
				api.DELETE('/edge/wildcards/{wildcardId}', {
					params: { path: { wildcardId: current.id } }
				})
			);
			toasts.success(m.wc_removed());
			check = undefined;
			await load();
		} catch (err) {
			toasts.error(m.wc_save_failed(), errorMessage(err));
		}
	}

	function open(d: string) {
		const v = normDomain(d);
		if (!v) return;
		otherDomain = '';
		void goto(`/domains/dns/wildcard?domain=${encodeURIComponent(v)}`);
	}

	/** Rows of "Zonen und Wildcards": every zone, then wildcards of other domains (RFC 2136). */
	const rows = $derived.by(() => {
		const out: { name: string; where: string; w: EdgeWildcard | undefined }[] = zones.map((z) => ({
			name: z.name,
			where: zoneWhere(z),
			w: list?.items.find((w) => w.domain === z.name)
		}));
		for (const w of list?.items ?? []) {
			if (!zones.some((z) => z.name === w.domain))
				out.push({
					name: w.domain,
					where: w.method === 'rfc2136' ? 'RFC 2136' : (w.provider ?? m.wc_where_provider()),
					w
				});
		}
		return out;
	});

	const provider = $derived(
		current?.provider ?? (apiZone?.provider ? providerLabel(apiZone.provider) : '')
	);
	const cnameLine = $derived(
		current?.cnameTarget ? `${current.challengeName}. CNAME ${current.cnameTarget}.` : ''
	);
	const certTone = $derived(current ? wildcardState(current, locale) : undefined);
</script>

<svelte:head><title>{m.wc_crumb()} · {m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.px_title()} subtitle={m.wc_subtitle()} />
	<DomainsNav />

	{#if failure}
		<p class="card p-4 text-sm text-danger-ink" role="alert">{failure}</p>
	{/if}

	<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_300px]">
		<div class="flex min-w-0 flex-col gap-4">
			{#if !list && !failure}
				<div class="card grid place-items-center p-10"><Spinner /></div>
			{:else if list && !domain}
				<section class="card flex flex-col items-start gap-3 p-5">
					<h2 class="font-display text-base font-bold">{m.wc_empty_title()}</h2>
					<p class="text-[13px] text-ink-muted">{m.wc_empty_text()}</p>
				</section>
			{:else if list}
				<section class="card flex flex-col gap-3.5 p-5" aria-labelledby="wc-title">
					<div class="flex items-center justify-between gap-3">
						<h2 id="wc-title" class="font-display text-base font-bold break-all">
							{m.wc_title({ domain })}
						</h2>
						<EditionBadge edition="pro" />
					</div>
					<span class="text-[13px] text-ink-muted">
						{m.wc_intro_a()}
						<span class="font-mono text-[13px]">*.{domain}</span>
						{m.wc_intro_b()}
						<span class="font-mono text-[13px]">{domain}</span>{m.wc_intro_c()}
					</span>

					{#if locked}
						<Notice kind="warning" title={m.wc_license_title()}>
							{m.wc_license_text()}
							<a href="/settings/server/license" class="font-semibold text-brand-blue">
								{m.wc_license_link()}
							</a>
						</Notice>
					{/if}
					{#if !onEdge}
						<Notice kind="info" title={m.wc_gc_title()}>
							{m.wc_gc_text()}
							<a href="/domains/ingress" class="font-semibold text-brand-blue">{m.wc_gc_link()}</a>
						</Notice>
					{/if}

					<div role="radiogroup" aria-label={m.wc_way()} class="grid gap-3 sm:grid-cols-2">
						{#each [{ id: 'provider_api', title: m.wc_way_api(), text: m.wc_way_api_text() }, { id: 'con10er_dns', title: m.wc_way_own(), text: m.wc_way_own_text( { zone: ownZone?.name ?? ownZones[0]?.name ?? 'apps.example.de' } ) }, { id: 'rfc2136', title: m.wc_way_rfc(), text: m.wc_way_rfc_text() }, { id: 'cname', title: m.wc_way_cname(), text: m.wc_way_cname_text( { provider: provider || m.wc_provider_generic() } ) }] as way (way.id)}
							{@const sel = method === way.id}
							<label
								class="flex cursor-pointer flex-col gap-2 rounded-xl {sel
									? 'border-2 border-brand-blue bg-[#f4f7fc] p-[15px]'
									: 'border border-line p-4'} {locked || !canManage ? 'cursor-default' : ''}"
							>
								<span class="flex items-center gap-2.5">
									<input
										type="radio"
										name="wc-way"
										class="m-0 accent-brand-blue"
										checked={sel}
										disabled={locked || !canManage || busy}
										onchange={() => pick(way.id as WildcardMethod)}
									/>
									<b class="text-sm">{way.title}</b>
								</span>
								<span class="text-[12.5px] leading-[1.55] text-ink-muted">{way.text}</span>
							</label>
						{/each}
					</div>

					<!-- Step 1 -->
					{#if method === 'provider_api'}
						<WildcardProviderAccess
							{domain}
							{zones}
							canEdit={canManage && !locked}
							onready={accessSaved}
						/>
					{:else if method === 'cname'}
						<div class="flex flex-col gap-2">
							<b class="text-sm">
								{provider ? m.wc_step1_at({ provider }) : m.wc_step1_generic()}
							</b>
							{#if ownZones.length === 0}
								<Notice kind="warning">
									{m.wc_need_own_zone()}
									<a href="/domains/dns/new" class="font-semibold text-brand-blue">
										{m.dns_setup_guided()}
									</a>
								</Notice>
							{:else if !current || current.method !== 'cname'}
								<p class="text-[13px] text-ink-muted">{m.wc_pick_first()}</p>
							{:else}
								<div
									class="grid grid-cols-[64px_minmax(0,1fr)_auto] items-center gap-2.5 rounded-[10px] border border-line px-3 py-2.5 text-[13px]"
								>
									<b>CNAME</b>
									<span class="break-words">
										<span class="font-mono text-[12.5px]">{current.challengeName}.</span>
										→
										<span class="font-mono text-[12.5px]">{current.cnameTarget}.</span>
									</span>
									<DnsCopy
										text={cnameLine}
										class="btn btn-neutral btn-sm h-[30px] px-3.5 text-[13px]"
									/>
								</div>
								{#if ownZones.length > 1 && canManage && !locked}
									<label class="flex items-center gap-2 text-[12.5px] text-ink-muted">
										{m.wc_deleg_zone()}
										<select
											class="input h-8 w-auto text-[13px]"
											bind:value={deleg}
											onchange={changeDeleg}
										>
											{#each ownZones as z (z.id)}<option value={z.id}>{z.name}</option>{/each}
										</select>
									</label>
								{/if}
							{/if}
						</div>
					{:else if method === 'con10er_dns'}
						<div class="flex flex-col gap-2">
							<b class="text-sm">{m.wc_step1_own()}</b>
							{#if !ownZone}
								<Notice kind="warning">{m.wc_not_in_own({ domain })}</Notice>
							{:else}
								<div
									class="flex flex-wrap items-center justify-between gap-2 rounded-[10px] border border-line px-3 py-2.5 text-[13px]"
								>
									<span>
										<span class="font-mono text-[12.5px]">{ownZone.name}</span> · {m.wc_where_own()}
									</span>
									<span class="text-ink-muted">{m.wc_own_nothing()}</span>
								</div>
							{/if}
						</div>
					{:else}
						<form class="flex flex-col gap-2" onsubmit={saveRfc}>
							<b class="text-sm">{m.wc_step1_rfc()}</b>
							<div class="grid gap-2.5 rounded-[10px] border border-line p-3 sm:grid-cols-2">
								<label class="flex flex-col gap-1 text-[12.5px] font-medium">
									{m.wc_rfc_server()}
									<input
										class="input font-mono text-[13px]"
										required
										placeholder="ns1.example.de:53"
										bind:value={rfc.server}
										disabled={!canManage || locked}
									/>
								</label>
								<label class="flex flex-col gap-1 text-[12.5px] font-medium">
									{m.wc_rfc_zone()}
									<input
										class="input font-mono text-[13px]"
										placeholder={domain}
										bind:value={rfc.zone}
										disabled={!canManage || locked}
									/>
								</label>
								<label class="flex flex-col gap-1 text-[12.5px] font-medium">
									{m.wc_rfc_key()}
									<input
										class="input font-mono text-[13px]"
										required
										placeholder="acme-con10er"
										bind:value={rfc.keyName}
										disabled={!canManage || locked}
									/>
								</label>
								<label class="flex flex-col gap-1 text-[12.5px] font-medium">
									{m.wc_rfc_algorithm()}
									<select
										class="input text-[13px]"
										bind:value={rfc.algorithm}
										disabled={!canManage || locked}
									>
										<option value="hmac-sha256">hmac-sha256</option>
										<option value="hmac-sha384">hmac-sha384</option>
										<option value="hmac-sha512">hmac-sha512</option>
									</select>
								</label>
								<label class="flex flex-col gap-1 text-[12.5px] font-medium sm:col-span-2">
									{m.wc_rfc_secret()}
									<input
										class="input font-mono text-[13px]"
										{...secretField('dns-tsig-secret')}
										required={!current?.rfc2136?.hasSecret}
										placeholder={current?.rfc2136?.hasSecret ? m.wc_rfc_secret_kept() : 'base64'}
										bind:value={rfc.secret}
										disabled={!canManage || locked}
									/>
								</label>
							</div>
							<p class="text-xs text-ink-muted">{m.wc_rfc_hint()}</p>
							{#if canManage && !locked}
								<button type="submit" class="btn btn-secondary self-start" disabled={busy}>
									{m.wc_rfc_save()}
								</button>
							{/if}
						</form>
					{/if}

					<!-- Step 2 -->
					{#if current && current.method === method}
						<WildcardLiveGrid wildcard={current} {check} {checking} />
					{/if}

					<!-- Step 3 -->
					<div class="flex flex-col gap-2">
						<b class="text-sm">{m.wc_step3()}</b>
						<span class="text-[13px] text-ink-muted">{m.wc_step3_text()}</span>
						{#if current?.enabled && certTone}
							<p class="flex flex-wrap items-center gap-x-2 gap-y-1 text-[13px]" role="status">
								<span
									class="inline-flex items-center gap-1.5 text-xs font-semibold {toneText[
										certTone.tone
									]}"
								>
									<span class="size-[7px] rounded-full {toneDot[certTone.tone]}" aria-hidden="true"
									></span>
									{certTone.text}
								</span>
								{#if current.certificate.issuer}<span class="text-ink-muted">
										· {current.certificate.issuer}
									</span>{/if}
								<span class="text-ink-muted">· {m.wc_routes({ count: current.routes ?? 0 })}</span>
							</p>
							{#if current.certificate.error}
								<p class="text-[12.5px] text-danger-ink">{current.certificate.error}</p>
							{/if}
						{/if}
						{#if canManage}
							<div class="flex flex-wrap gap-2">
								<button
									type="button"
									class="btn btn-primary h-9 text-[13px]"
									disabled={!current || current.method !== method || locked || !onEdge || busy}
									onclick={issueNow}
								>
									{current?.enabled ? m.wc_renew_now() : m.wc_issue_now()}
								</button>
								{#if !current?.enabled}
									<button
										type="button"
										class="btn btn-neutral h-9 text-[13px]"
										disabled={!current || current.method !== method || locked || busy}
										onclick={later}
									>
										{m.wc_later()}
									</button>
								{/if}
								{#if current}
									<button
										type="button"
										class="btn btn-ghost h-9 text-[13px] text-danger-ink"
										disabled={busy}
										onclick={() => (removeOpen = true)}
									>
										{m.wc_remove()}
									</button>
								{/if}
							</div>
						{/if}
					</div>
				</section>
			{/if}

			{#if list}
				<section class="card flex flex-col gap-3.5 p-[18px]" aria-labelledby="wc-zones">
					<h2 id="wc-zones" class="font-display text-base font-bold">{m.wc_zones_title()}</h2>
					{#if rows.length === 0}
						<p class="text-[13px] text-ink-muted">{m.wc_zones_empty()}</p>
					{/if}
					<ul class="flex flex-col gap-3.5">
						{#each rows as r, i (r.name)}
							{@const st = wildcardState(r.w, locale)}
							<li class={i < rows.length - 1 ? 'border-b border-line-soft' : ''}>
								<a
									href={`/domains/dns/wildcard?domain=${encodeURIComponent(r.name)}`}
									aria-current={r.name === domain ? 'true' : undefined}
									class="flex flex-wrap items-center justify-between gap-2 py-1.5 text-[13px] text-ink hover:text-ink"
								>
									<span>
										<span class="font-mono text-[12.5px]">
											{r.name}
										</span>
										· {r.where}
									</span>
									<span
										class="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap {toneText[
											st.tone
										]}"
									>
										<span
											class="size-[7px] flex-none rounded-full {toneDot[st.tone]}"
											aria-hidden="true"
										></span>
										{st.text}
									</span>
								</a>
							</li>
						{/each}
					</ul>
					{#if canManage && !locked}
						<form
							class="flex flex-wrap items-center gap-2 border-t border-line-soft pt-3"
							onsubmit={(e) => {
								e.preventDefault();
								open(otherDomain);
							}}
						>
							<label for="wc-other" class="text-[12.5px] text-ink-muted">
								{m.wc_other_label()}
							</label>
							<input
								id="wc-other"
								class="input h-8 w-56 font-mono text-[13px]"
								placeholder="example.de"
								bind:value={otherDomain}
							/>
							<button type="submit" class="btn btn-secondary btn-sm h-8">
								{m.wc_other_open()}
							</button>
						</form>
					{/if}
				</section>
			{/if}
		</div>

		<LiveHelp
			text={m.wc_help_text()}
			bullets={[m.wc_help_b1(), m.wc_help_b2()]}
			handbook={WILDCARD_HANDBOOK}
			handbookLabel={m.wc_help_link()}
			question={method === 'provider_api'
				? m.wc_ai_q_api()
				: method === 'con10er_dns'
					? m.wc_ai_q_own()
					: method === 'rfc2136'
						? m.wc_ai_q_rfc()
						: m.wc_ai_q({ provider: provider || m.wc_provider_generic_short() })}
			answer={method === 'provider_api'
				? m.wc_ai_a_api()
				: method === 'con10er_dns'
					? m.wc_ai_a_own()
					: method === 'rfc2136'
						? m.wc_ai_a_rfc({ domain })
						: current?.cnameTarget && method === 'cname'
							? m.wc_ai_a({ target: current.cnameTarget })
							: m.wc_ai_a_generic()}
			prompt={m.wc_ai_prompt({ domain: domain || 'example.de' })}
		/>
	</div>
</div>

<ConfirmDialog
	bind:open={removeOpen}
	title={m.wc_remove_title({ domain })}
	description={m.wc_remove_text()}
	confirmLabel={m.wc_remove()}
	danger
	onconfirm={remove}
/>
