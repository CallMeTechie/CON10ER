<script lang="ts">
	import { ingress, itext } from '#lib/ingress.svelte.ts';
	import { goto } from '$app/navigation';
	import { Check, ChevronDown, Info } from '@lucide/svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import DotLabel from '#lib/components/domains/DotLabel.svelte';
	import ModeSelect from '#lib/components/domains/ModeSelect.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { modeLabel } from '#lib/gatecontrol.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import {
		bareAddress,
		providerName,
		recordView,
		shortHost,
		shortReason,
		type DomainMode,
		type StackDomainApplyResult,
		type StackDomainChoice,
		type StackDomainProposal,
		type StackDomainService
	} from '#lib/stack-domains.ts';

	let {
		open = $bindable(false),
		stackId,
		stackName,
		hostName,
		initialDomain = '',
		onapplied
	}: {
		open?: boolean;
		stackId: string;
		stackName: string;
		hostName: string;
		initialDomain?: string;
		onapplied?: (res: StackDomainApplyResult) => void;
	} = $props();

	const uid = $props.id();
	let step = $state(1);
	let domain = $state('');
	let proposal = $state<StackDomainProposal | undefined>();
	let edits = $state<Record<string, StackDomainChoice>>({});
	let failure = $state('');
	let loading = $state(false);
	let applying = $state(false);
	let backup = $state(true);
	let result = $state<StackDomainApplyResult | undefined>();
	let now = $state(Date.now());

	// Fresh start every time the wizard opens, and only then: the stack page
	// refreshes every few seconds and must not clear the domain being typed.
	onOpen(
		() => open,
		() => {
			step = 1;
			edits = {};
			result = undefined;
			failure = '';
			domain = initialDomain;
			proposal = undefined;
			void loadInitial();
		}
	);

	async function loadInitial() {
		try {
			const p = await call(api.GET('/stacks/{stackId}/domains', { params: { path: { stackId } } }));
			proposal = p;
			if (!domain && p.domain) domain = p.domain;
			backup = p.backup.available;
			if (domain) await propose(true);
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	let timer: ReturnType<typeof setTimeout> | undefined;
	function schedule(delay = 450) {
		clearTimeout(timer);
		timer = setTimeout(() => void propose(false), delay);
	}

	async function propose(refresh: boolean) {
		const d = domain.trim();
		if (!d) return;
		loading = true;
		try {
			proposal = await call(
				api.POST('/stacks/{stackId}/domains/proposal', {
					params: { path: { stackId } },
					body: { domain: d, services: Object.values(edits), refresh }
				})
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			loading = false;
		}
	}

	// "Jetzt setzen": CON10ER sets the missing records with the zone's provider token (M28).
	let setting = $state(false);
	// "Hetzner DNS" → "Hetzner" for "über das Hetzner-Token".
	function shortProvider(p: string | undefined): string {
		return providerName(p).replace(/ DNS$/, '');
	}

	async function setRecords() {
		const d = domain.trim();
		if (!d || setting) return;
		setting = true;
		try {
			await call(
				api.POST('/stacks/{stackId}/domains/dns-records', {
					params: { path: { stackId } },
					body: { domain: d, services: Object.values(edits) }
				})
			);
			toasts.success(m.dom_wz_set_done());
			await propose(true);
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			setting = false;
		}
	}

	// Live check while the DNS step is open.
	$effect(() => {
		if (!open || step !== 1 || result) return;
		const poll = setInterval(() => {
			if (domain.trim()) void propose(true);
		}, 15_000);
		const tick = setInterval(() => (now = Date.now()), 1_000);
		return () => {
			clearInterval(poll);
			clearInterval(tick);
		};
	});

	function setMode(s: StackDomainService, mode: DomainMode) {
		const next = { ...edits, [s.service]: { service: s.service, mode } };
		if (mode === 'main') {
			for (const o of proposal?.services ?? []) {
				if (o.service !== s.service && (next[o.service]?.mode ?? o.mode) === 'main') {
					next[o.service] = { service: o.service, mode: 'subdomain' };
				}
			}
		}
		edits = next;
		void propose(false);
	}

	function setStrip(s: StackDomainService, on: boolean) {
		edits = {
			...edits,
			[s.service]: {
				...(edits[s.service] ?? { service: s.service, mode: s.mode }),
				stripPrefix: on
			}
		};
		void propose(false);
	}

	/** Additional hostnames of a service ("www.example.de, example.com"), optionally redirected. */
	function aliasText(svc: StackDomainService): string {
		return (edits[svc.service]?.aliases ?? svc.aliases ?? []).join(', ');
	}

	function setAliases(svc: StackDomainService, text: string, redirect?: boolean) {
		const aliases = text
			.split(/[\s,;]+/)
			.map((a) => a.trim().toLowerCase().replace(/\.$/, ''))
			.filter(Boolean);
		const cur = edits[svc.service] ?? { service: svc.service, mode: svc.mode };
		const before = cur.aliases ?? svc.aliases ?? [];
		edits = {
			...edits,
			[svc.service]: {
				...cur,
				aliases,
				// The first alias redirects by default (www → main name).
				redirectAliases:
					redirect ??
					(before.length === 0 ? true : (cur.redirectAliases ?? svc.redirectAliases ?? true))
			}
		};
		void propose(false);
	}

	async function apply() {
		if (!proposal) return;
		applying = true;
		try {
			// Records CON10ER can set with the zone's token are set first, as the summary says.
			if (canSetDns && missing.length) {
				await call(
					api.POST('/stacks/{stackId}/domains/dns-records', {
						params: { path: { stackId } },
						body: { domain: proposal.domain, services: Object.values(edits) }
					})
				);
			}
			const res = await call(
				api.POST('/stacks/{stackId}/domains', {
					params: { path: { stackId } },
					body: {
						domain: proposal.domain,
						services: Object.values(edits),
						backup: backup && proposal.backup.available
					}
				})
			);
			if (res.deployAwaitsApproval) {
				toasts.push('info', m.dom4e_held_toast({ domain: res.domain }), m.dom4e_held_detail());
			} else {
				toasts.success(m.dom_applied({ domain: res.domain }));
			}
			onapplied?.(res);
			open = false;
			void goto(`/stacks/${encodeURIComponent(stackId)}?tab=domains`);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			applying = false;
		}
	}

	const records = $derived(proposal?.dnsRecords ?? []);
	const missing = $derived(records.filter((r) => r.status !== 'ok'));
	const canSetDns = $derived(!!proposal?.dnsCanSet && session.can('dns:manage'));
	const ago = $derived(
		proposal?.checkedAt
			? Math.max(0, Math.round((now - new Date(proposal.checkedAt).getTime()) / 1000))
			: 0
	);
	const services = $derived(proposal?.services ?? []);
	const httpPublic = $derived(services.filter((s) => s.mode !== 'internal' && s.mode !== 'tcp'));
	const tcpPublic = $derived(services.filter((s) => s.mode === 'tcp'));
	const internal = $derived(services.filter((s) => s.mode === 'internal'));
	const routeLogin = $derived(services.filter((s) => s.mode !== 'internal' && s.routeLogin));
	const pv = $derived(proposal?.preview);
	// Entrance: GateControl (gateway per host), CON10ER Edge or none (0.4.1).
	const ingressMode = $derived(proposal?.ingress ?? ingress.value?.mode);
	const viaGC = $derived(ingressMode === 'gatecontrol' || ingressMode == null);
	const gcHost = $derived(
		viaGC
			? (proposal?.gatecontrolUrl?.replace(/^https?:\/\//, '') ?? '')
			: ingressMode === 'edge'
				? [proposal?.addresses.ipv4, proposal?.addresses.ipv6].filter(Boolean).join(', ')
				: ''
	);
	const certText = $derived.by(() => {
		const c = proposal?.certificate;
		if (!c || c.mode === 'none') return m.dom_wz_cert_none();
		return itext('dom_wz_cert_single', { how: 'HTTP-01' });
	});
	const subtitle = $derived(
		result
			? m.dom_wz_done_sub()
			: step === 1
				? itext('dom_wz_sub1')
				: step === 2
					? m.dom_wz_sub2({ domain: proposal?.domain ?? domain })
					: m.dom_wz_sub3()
	);
	const canNext = $derived(
		!!proposal && !!proposal.domain && proposal.supported && !proposal.error && !loading
	);
	const stepNames = [m.dom_wz_step_domain(), m.dom_wz_step_services(), m.dom_wz_step_apply()];

	function addrList(list: string[]): string {
		if (list.length <= 1) return list.join('');
		return `${list.slice(0, -1).join(', ')}${m.dom_and()}${list[list.length - 1]}`;
	}
</script>

<Modal bind:open size="wide" top title={m.dom_wz_title({ name: stackName })} description={subtitle}>
	{#snippet subheader()}
		<ol class="mt-3.5 flex items-center gap-3" aria-label={m.dom_wz_steps()}>
			{#each stepNames as name, i (name)}
				{@const n = i + 1}
				{@const done = n < step || !!result}
				<li
					class="flex items-center gap-2.5 {n < 3 ? 'flex-1' : ''}"
					aria-current={n === step ? 'step' : undefined}
				>
					<span
						class="grid size-6 flex-none place-items-center rounded-full text-xs font-bold {done
							? 'bg-chip-ok text-success-ink'
							: n === step
								? 'bg-brand-blue text-white'
								: 'bg-line-soft text-ink-muted'}"
					>
						{#if done}<Check class="size-3.5" aria-hidden="true" />{:else}{n}{/if}
					</span>
					<span class="text-sm whitespace-nowrap {n === step ? 'font-bold' : 'font-medium'}">
						{name}
					</span>
					{#if n < 3}<span class="h-px flex-1 bg-line-strong" aria-hidden="true"></span>{/if}
				</li>
			{/each}
		</ol>
	{/snippet}

	{#if !proposal && !failure}
		<Spinner label={m.common_loading()} />
	{:else if step === 1}
		<div class="flex flex-col gap-3.5">
			<div class="grid grid-cols-[minmax(0,1fr)_270px] gap-3">
				<label class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold">{m.dom_wz_domain_for({ name: stackName })}</span>
					<input
						class="h-[46px] rounded-lg border-2 border-brand-blue px-3 font-mono text-base text-ink"
						bind:value={domain}
						oninput={() => schedule()}
						placeholder="shop.example.de"
						spellcheck="false"
						autocomplete="off"
					/>
				</label>
				{#if !shellData.cloudOnly}
					<label class="flex flex-col gap-1.5">
						<span class="text-xs font-semibold">{itext('dom_proxy_host')}</span>
						<span class="sel">
							<select disabled>
								<option>
									{hostName}{viaGC && proposal?.gateway?.mode
										? ` · ${modeLabel(proposal.gateway.mode)}`
										: ''}
								</option>
							</select>
							<ChevronDown class="size-3.5 text-ink-muted" aria-hidden="true" />
						</span>
					</label>
				{/if}
			</div>
			{#if proposal?.domain}
				<div class="flex flex-wrap items-center gap-2 text-xs">
					{#if proposal.zone}
						<span class="font-semibold text-ink-muted">{m.dom_wz_zone()}</span>
						<span class="font-mono">{proposal.zone}</span>
						<span class="rounded-md bg-select px-2 py-0.5 text-brand-blue">
							{proposal.dnsZoneMode === 'authoritative'
								? m.dom_wz_zone_own()
								: proposal.dnsZoneMode === 'provider'
									? m.dom_wz_zone_wildcard({ provider: providerName(proposal.zoneProvider) })
									: providerName(proposal.zoneProvider)}
						</span>
						<a href="/domains/dns" class="font-semibold text-brand-blue">
							{m.dom_wz_zone_change()}
						</a>
					{:else}
						<span class="font-semibold text-ink-muted">{m.dom_wz_no_zone()}</span>
						<a href="/domains/dns" class="font-semibold text-brand-blue">{m.dom_wz_zone_add()}</a>
					{/if}
				</div>
			{/if}
			{#if proposal && ingressMode === 'none'}
				<p class="rounded-lg border border-line bg-brand-light p-3 text-xs text-ink-muted">
					{m.v041_wz_no_ingress()}
				</p>
			{:else if proposal && viaGC && !proposal.gatecontrolConnected}
				<p class="rounded-lg border border-line bg-brand-light p-3 text-xs text-ink-muted">
					{m.gcb_wz_no_gc()}
				</p>
			{/if}
			{#if records.length}
				<div class="overflow-hidden rounded-[10px] border border-line">
					<div
						class="flex items-center justify-between gap-3 border-b border-line bg-brand-light px-3 py-2.5 text-xs font-semibold"
					>
						<span id="{uid}-rec">
							{m.dom_wz_records()}{gcHost
								? ` · ${itext('gc_wz_dns_target', { host: gcHost })}`
								: ''}
						</span>
						<span class="text-ink-muted">
							{proposal?.dnsVia
								? m.dom_wz_checked_via({ via: addrList(proposal.dnsVia.split(', ')), ago })
								: m.dom_wz_checked({ ago })}
						</span>
					</div>
					<table class="w-full table-fixed text-xs" aria-labelledby="{uid}-rec">
						<tbody>
							{#each records as r (r.name + r.type)}
								{@const rv = recordView(r.status)}
								<tr class="border-b border-line-soft last:border-0">
									<td class="w-[232px] px-3 py-2.5 font-mono">{r.name}</td>
									<td class="w-[70px] px-3 py-2.5 font-bold">{r.type}</td>
									<td class="px-3 py-2.5 font-mono">
										{#if r.status === 'ok'}
											{r.value}
										{:else if r.status === 'mismatch'}
											{r.found[0] ?? ''} → {r.value}
										{:else}
											{m.dom_wz_not_set()}
										{/if}
									</td>
									<td class="w-[130px] px-3 py-2.5 text-right">
										<DotLabel tone={rv.tone} label={rv.label} />
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
			{#if proposal?.dnsRecordsAutomatic && records.length}
				<div
					class="flex items-start gap-2.5 rounded-[10px] border border-chip-info-line bg-chip-info px-3.5 py-3 text-[13px]"
				>
					<Info class="mt-0.5 size-4 flex-none text-brand-blue" aria-hidden="true" />
					<span>{m.dom_wz_records_auto({ zone: proposal.zone ?? '' })}</span>
				</div>
			{:else}
				{#each missing.slice(0, 1) as r (r.name + r.type)}
					{@const canSet = !!proposal?.dnsCanSet && session.can('dns:manage')}
					<div
						class="flex items-center gap-2.5 rounded-[10px] border border-chip-info-line bg-chip-info px-3.5 py-3 text-[13px]"
					>
						<Info class="size-4 flex-none text-brand-blue" aria-hidden="true" />
						<span class="min-w-0">
							{#if canSet}
								{missing.length === 1 && r.name.startsWith('*.')
									? m.par3_wz_can_set_wildcard({
											family: r.type === 'AAAA' ? 'IPv6' : 'IPv4',
											type: r.type,
											provider: shortProvider(proposal?.zoneProvider)
										})
									: missing.length === 1
										? m.dom_wz_can_set_one({
												type: r.type,
												name: r.name,
												provider: shortProvider(proposal?.zoneProvider)
											})
										: m.dom_wz_can_set({
												count: missing.length,
												provider: shortProvider(proposal?.zoneProvider)
											})}
							{:else}
								{missing.length === 1
									? m.dom_wz_missing_one({ type: r.type, name: r.name, value: r.value })
									: m.dom_wz_missing({ count: missing.length })}
							{/if}
						</span>
						{#if canSet}
							<button
								type="button"
								class="btn btn-secondary btn-sm h-7 flex-none bg-white px-2 text-xs"
								disabled={setting}
								onclick={setRecords}
							>
								{m.dom_wz_set_now()}
							</button>
						{/if}
					</div>
				{/each}
			{/if}
			<p class="text-xs leading-normal text-ink-muted">{m.dom_wz_no_zone_text()}</p>
			{#if failure}<p class="text-sm text-danger-ink" role="alert">{failure}</p>{/if}
			{#if proposal?.error}<p class="text-sm text-danger-ink" role="alert">{proposal.error}</p>{/if}
			{#if proposal && !proposal.supported}
				<p class="text-sm text-danger-ink">{proposal.unsupportedReason}</p>
			{/if}
		</div>
	{:else if step === 2}
		<div class="flex flex-col gap-3.5">
			<p class="text-sm">{m.dom_wz_services_intro({ count: services.length })}</p>
			<div class="overflow-hidden rounded-[10px] border border-line">
				<div class="overflow-x-auto">
					<table class="w-full text-[13px]">
						<caption class="sr-only">{m.dom_wz_step_services()}</caption>
						<thead class="bg-brand-light text-left text-xs font-semibold text-ink-muted">
							<tr>
								<th scope="col" class="w-[18%] px-3 py-2.5">{m.dom_col_service()}</th>
								<th scope="col" class="w-[22%] px-3 py-2.5">{m.dom_col_mode()}</th>
								<th scope="col" class="px-3 py-2.5">{m.dom_wz_col_address()}</th>
							</tr>
						</thead>
						<tbody>
							{#each services as s (s.service)}
								<tr class="border-t border-line-soft">
									<th scope="row" class="px-3 py-2 text-left font-bold">{s.service}</th>
									<td class="px-3 py-2">
										<ModeSelect
											wide
											value={s.mode}
											label={m.dom_mode_for({ service: s.service })}
											onchange={(mo) => setMode(s, mo)}
										/>
									</td>
									<td class="px-3 py-2">
										<span class="block font-mono text-xs">
											{s.mode === 'internal' ? '–' : bareAddress(s)}
										</span>
										<span class="block text-[11px] text-ink-muted">{shortReason(s)}</span>
										{#if s.mode === 'main' || s.mode === 'subdomain'}
											{@const aliasId = `${uid}-alias-${s.service}`}
											<label
												for={aliasId}
												class="mt-1.5 block text-[11px] font-semibold text-ink-muted"
											>
												{m.v041_aliases_label()}
											</label>
											<input
												id={aliasId}
												class="input mt-0.5 h-8 w-full font-mono text-xs"
												value={aliasText(s)}
												placeholder={m.v041_aliases_placeholder({
													host: (s.hostname ?? proposal?.domain ?? 'example.de').replace(
														/^www\./,
														''
													)
												})}
												spellcheck="false"
												autocomplete="off"
												onchange={(e) => setAliases(s, e.currentTarget.value)}
											/>
											{#if (s.aliases?.length ?? 0) > 0}
												<label class="mt-1 flex items-center gap-1.5 text-[11px] text-ink-muted">
													<input
														type="checkbox"
														class="accent-brand-blue"
														checked={!!s.redirectAliases}
														onchange={(e) => setAliases(s, aliasText(s), e.currentTarget.checked)}
													/>
													{m.v041_aliases_redirect({ host: s.hostname ?? '' })}
												</label>
												{#if viaGC}
													<span class="mt-0.5 block text-[11px] text-warning-ink">
														{m.v041_aliases_edge_only()}
													</span>
												{/if}
											{/if}
										{/if}
										{#if s.mode === 'path'}
											<label class="mt-1 flex items-center gap-1.5 text-[11px] text-ink-muted">
												<input
													type="checkbox"
													class="accent-brand-blue"
													checked={!!s.stripPrefix}
													onchange={(e) => setStrip(s, e.currentTarget.checked)}
												/>
												{m.gc_strip_prefix()}
											</label>
										{/if}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			</div>
			{#each routeLogin as s (s.service)}
				<p class="rounded-lg bg-page px-3 py-2.5 text-[13px] text-ink-muted">
					{itext('gcb_wz_route_login', { service: s.service })}
				</p>
			{/each}
			{#if failure}<p class="text-sm text-danger-ink" role="alert">{failure}</p>{/if}
			{#if proposal?.error}<p class="text-sm text-danger-ink" role="alert">{proposal.error}</p>{/if}
		</div>
	{:else if proposal && pv}
		<div class="flex flex-col gap-4">
			<div class="grid grid-cols-3 gap-2.5">
				<div class="kpi">
					<span>{m.dom_wz_public()}</span>
					<b>
						{httpPublic.length + tcpPublic.length === 1
							? m.dom_wz_addresses_one()
							: m.dom_wz_addresses({ count: httpPublic.length + tcpPublic.length })}
					</b>
					<small>{m.dom_wz_mix({ http: httpPublic.length, tcp: tcpPublic.length })}</small>
				</div>
				<div class="kpi">
					<span>{m.dom_wz_internal()}</span>
					<b>
						{internal.length === 1
							? m.dom_wz_services_one()
							: m.dom_wz_services({ count: internal.length })}
					</b>
					<small class="truncate">{internal.map((s) => s.service).join(', ') || '–'}</small>
				</div>
				<div class="kpi">
					<span>{m.dom_cert()}</span>
					<b>
						{proposal.certificate.mode === 'single' ? m.dom_wz_kpi_single() : m.dom_wz_kpi_none()}
					</b>
					<small class="truncate">
						{proposal.certificate.mode === 'none' ? '–' : itext('gcb_cert_by_gc')}
					</small>
				</div>
			</div>
			<ul class="flex flex-col gap-2.5 text-[13px]">
				{#if pv.routes.length}
					{@const http = pv.routes
						.filter((r) => r.kind === 'http')
						.map((r) => shortHost(r.hostname, proposal?.domain ?? '') + (r.path ?? ''))
						.join(', ')}
					{@const tcp = addrList(
						pv.routes.filter((r) => r.kind === 'tcp').map((r) => String(r.entryPort ?? ''))
					)}
					<li class="flex gap-3">
						<b class="plus">+</b>
						<span>
							{http && tcp
								? itext('dom_wz_routes', { host: proposal.environmentName, http, tcp })
								: http
									? itext('dom_wz_routes_http', { host: proposal.environmentName, http })
									: itext('dom_wz_routes_tcp', { host: proposal.environmentName, tcp })}
						</span>
					</li>
				{/if}
				{#each httpPublic.filter((x) => x.aliases?.length) as a (a.service)}
					<li class="flex gap-3">
						<b class="plus">+</b>
						<span>
							{a.redirectAliases
								? m.v041_wz_aliases_redirect({
										names: addrList(a.aliases ?? []),
										host: a.hostname ?? ''
									})
								: m.v041_wz_aliases_same({
										names: addrList(a.aliases ?? []),
										host: a.hostname ?? ''
									})}
						</span>
					</li>
				{/each}
				{#each missing as r (r.name + r.type)}
					<li class="flex gap-3">
						<b class="plus">+</b><span>
							{canSetDns
								? itext('par3_wz_dns_set', {
										type: r.type,
										name: r.name,
										ip: r.value,
										provider: providerName(proposal?.zoneProvider)
									})
								: m.dom_wz_dns_todo({ type: r.type, name: r.name })}
						</span>
					</li>
				{/each}
				{#if pv.certificates.length}
					<li class="flex gap-3">
						<b class="plus">+</b><span>
							{pv.certificates.length === 1
								? itext('gc_wz_cert_one', { name: pv.certificates[0] ?? '' })
								: itext('gc_wz_certs', { count: pv.certificates.length })}
						</span>
					</li>
				{/if}
				{#if viaGC && proposal.gatecontrolConnected}
					{#if proposal.conflicts?.length}
						<li class="flex gap-3 text-[#92400e]">
							<b class="minus">!</b>
							<span>
								{m.gc_wz_conflicts({
									names: addrList(
										proposal.conflicts.map((c) =>
											c.kind === 'tcp' && c.entryPort ? String(c.entryPort) : c.hostname
										)
									)
								})}
							</span>
						</li>
					{:else}
						<li class="flex gap-3">
							<b class="check">✓</b><span>{m.gc_wz_no_conflicts()}</span>
						</li>
					{/if}
				{/if}
				{#if pv.removedPorts.length}
					<li class="flex gap-3">
						<b class="minus">−</b>
						<span>
							{m.dom_wz_ports({
								ports: addrList(pv.removedPorts.map((p) => p.port)),
								rev: pv.revision ?? 0
							})}
						</span>
					</li>
				{/if}
				{#if pv.recreated.length}
					<li class="flex gap-3">
						<b class="tilde">~</b>
						<span>{m.dom_wz_recreated({ names: addrList(pv.recreated) })}</span>
					</li>
				{/if}
				{#each pv.removedRoutes as rr (rr)}
					<li class="flex gap-3">
						<b class="minus">−</b><span>{m.dom_pv_route_removed({ name: rr })}</span>
					</li>
				{/each}
			</ul>
			<label class="flex items-center gap-2.5 text-[13px]">
				<input
					type="checkbox"
					class="size-4 accent-brand-blue"
					bind:checked={backup}
					disabled={!proposal.backup.available || !pv.composeChanged}
				/>
				<span>
					{#if proposal.backup.available}
						{proposal.backup.volumes.length
							? m.dom_wz_backup_with({ what: proposal.backup.volumes.join(', ') })
							: m.dom_wz_backup()}
					{:else}
						{m.dom_wz_backup_none()}
					{/if}
				</span>
			</label>
			{#if pv.lostPorts.length}
				<p
					class="rounded-lg border border-[#fcd34d] bg-[#fffbeb] px-3.5 py-2.5 text-[13px] text-[#92400e]"
				>
					{pv.lostPorts.length === 1
						? m.dom_wz_lost_one({ port: pv.lostPorts[0] ?? '' })
						: m.dom_wz_lost({ ports: addrList(pv.lostPorts) })}
				</p>
			{/if}
			{#if pv.draftDiffers}
				<p class="text-xs text-[#92400e]">{m.dom_pv_draft_differs()}</p>
			{/if}
			{#if failure}<p class="text-sm text-danger-ink" role="alert">{failure}</p>{/if}
		</div>
	{/if}

	{#snippet footer()}
		{#if result}
			<button
				type="button"
				class="btn btn-primary"
				onclick={() => {
					open = false;
					void goto(`/stacks/${encodeURIComponent(stackId)}?tab=domains`);
				}}
			>
				{m.dom_wz_to_stack()}
			</button>
		{:else if step === 1}
			<span class="mr-auto text-xs text-ink-muted">{m.dom_wz_footer_cert({ text: certText })}</span>
			<button type="button" class="btn btn-ghost text-[15px]" onclick={() => (open = false)}>
				{m.common_cancel()}
			</button>
			<button
				type="button"
				class="btn btn-primary h-10"
				disabled={!canNext}
				onclick={() => (step = 2)}
			>
				{m.dom_wz_next_services()}
			</button>
		{:else if step === 2}
			<button type="button" class="btn btn-ghost text-[15px]" onclick={() => (step = 1)}>
				{m.dom_wz_back()}
			</button>
			<button
				type="button"
				class="btn btn-primary h-10"
				disabled={!canNext}
				onclick={() => (step = 3)}
			>
				{m.dom_wz_next_apply()}
			</button>
		{:else}
			<span class="mr-auto text-xs text-ink-muted">{m.dom_wz_footer_duration()}</span>
			<button type="button" class="btn btn-ghost text-[15px]" onclick={() => (step = 2)}>
				{m.dom_wz_back()}
			</button>
			<button
				type="button"
				class="btn btn-primary h-10"
				disabled={!canNext || applying}
				onclick={apply}
			>
				{applying ? m.dom_applying() : m.dom_wz_assign()}
			</button>
		{/if}
	{/snippet}
</Modal>

<style>
	.sel {
		position: relative;
		display: flex;
		align-items: center;
	}
	.sel select {
		appearance: none;
		width: 100%;
		height: 42px;
		padding: 0 32px 0 12px;
		border: 1px solid var(--color-line-strong);
		border-radius: 8px;
		background: #fff;
		font-size: 14px;
		color: var(--color-ink);
		opacity: 1;
	}
	.sel :global(svg) {
		position: absolute;
		right: 12px;
		pointer-events: none;
	}
	.kpi {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
		padding: 12px;
		border-radius: 10px;
		border: 1px solid var(--color-line);
		background: var(--color-brand-light);
	}
	.kpi span {
		font-size: 12px;
		color: var(--color-ink-muted);
	}
	.kpi b {
		font-family: var(--font-display);
		font-size: 18px;
	}
	.kpi small {
		font-size: 12px;
		color: var(--color-ink-muted);
	}
	.plus {
		color: var(--color-success-ink);
		font-family: var(--font-mono);
	}
	.minus {
		color: var(--color-danger-ink);
		font-family: var(--font-mono);
	}
	.tilde {
		color: var(--color-warning-ink);
		font-family: var(--font-mono);
	}
	.check {
		color: var(--color-success-ink);
		font-size: 12px;
	}
</style>
