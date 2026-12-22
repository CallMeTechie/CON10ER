<script lang="ts">
	import { ingress, itext } from '#lib/ingress.svelte.ts';
	import { ChevronDown, Pencil } from '@lucide/svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import DotLabel from '#lib/components/domains/DotLabel.svelte';
	import ModeSelect from '#lib/components/domains/ModeSelect.svelte';
	import {
		api,
		call,
		errorMessage,
		type StackDetail,
		type StackOperation
	} from '#lib/api/client.ts';
	import { approvalHref, type ApprovalRequest } from '#lib/approvals.svelte.ts';
	import { modeLabel as gatewayModeLabel } from '#lib/gatecontrol.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import {
		addressText,
		certCell,
		dnsView,
		modeLabel,
		providerName,
		reasonText,
		routeCertView,
		shortHost,
		type DomainMode,
		type StackDomainChoice,
		type StackDomainProposal,
		type StackDomainService
	} from '#lib/stack-domains.ts';

	let {
		stack,
		hostName,
		canManage,
		busy,
		reloadKey = 0,
		pending = $bindable(false),
		onstarted
	}: {
		stack: StackDetail;
		hostName: string;
		canManage: boolean;
		busy: boolean;
		reloadKey?: number;
		pending?: boolean;
		onstarted: (op: StackOperation) => void;
	} = $props();

	const uid = $props.id();
	const stackId = $derived(stack.id ?? '');

	let proposal = $state<StackDomainProposal | undefined>();
	let saved = $state<StackDomainProposal | undefined>();
	let failure = $state('');
	let domain = $state('');
	let edits = $state<Record<string, StackDomainChoice>>({});
	let proposing = $state(false);
	let applying = $state(false);
	// Deploy of a domain change that waits for a four-eyes approval.
	let held = $state<ApprovalRequest | undefined>();

	function heldDeploy(list: ApprovalRequest[]): ApprovalRequest | undefined {
		return list.find((a) =>
			a.steps.some(
				(s) =>
					s.tool === 'four_eyes_deploy' &&
					s.arguments?.stackId === stackId &&
					typeof s.arguments?.domain === 'string'
			)
		);
	}

	async function loadHeld() {
		try {
			held = heldDeploy(
				await call(api.GET('/approvals', { params: { query: { status: 'pending' } } }))
			);
		} catch {
			held = undefined;
		}
	}

	async function load(refresh = false) {
		void loadHeld();
		try {
			const p = await call(
				api.GET('/stacks/{stackId}/domains', {
					params: { path: { stackId }, query: refresh ? { refresh: true } : {} }
				})
			);
			const wasDirty = dirty;
			saved = p;
			if (!wasDirty) {
				proposal = p;
				domain = p.domain;
			}
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void reloadKey;
		void load();
	});

	const dirty = $derived(
		Object.keys(edits).length > 0 || (!!saved && domain.trim().toLowerCase() !== saved.domain)
	);
	// Routes that already target the stack (created under Domains or with the routes API).
	const existing = $derived(saved?.existingRoutes ?? []);
	const adoptable = $derived(
		!!saved && !saved.configured && existing.length > 0 && !!saved.adoptDomain && !saved.adoptError
	);
	$effect(() => {
		pending = !!saved && ((!saved.configured && existing.length === 0) || saved.stale || dirty);
	});
	/** The domain typed differs from the one the existing routes form. */
	const replacesRoutes = $derived.by(() => {
		if (!saved || !existing.length) return false;
		const d = domain.trim().toLowerCase();
		const current = saved.configured ? saved.domain : (saved.adoptDomain ?? '');
		return !!d && d !== current;
	});
	let adopting = $state(false);

	async function adoptRoutes() {
		adopting = true;
		try {
			const p = await call(
				api.POST('/stacks/{stackId}/domains/adopt', { params: { path: { stackId } } })
			);
			edits = {};
			saved = p;
			proposal = p;
			domain = p.domain;
			toasts.success(m.domad_done({ domain: p.domain, name: stack.name }));
		} catch (err) {
			toasts.error(m.domad_failed(), errorMessage(err));
		} finally {
			adopting = false;
		}
	}

	let timer: ReturnType<typeof setTimeout> | undefined;
	function schedulePropose(delay = 400) {
		clearTimeout(timer);
		timer = setTimeout(() => void propose(), delay);
	}

	async function propose(refresh = false) {
		const d = domain.trim();
		if (!d) {
			proposal = saved;
			return;
		}
		proposing = true;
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
			proposing = false;
		}
	}

	function setMode(s: StackDomainService, mode: DomainMode) {
		const next = { ...edits, [s.service]: { service: s.service, mode } };
		// Only one service can have the main domain: the previous one becomes a subdomain.
		if (mode === 'main') {
			for (const o of proposal?.services ?? []) {
				if (o.service !== s.service && (next[o.service]?.mode ?? o.mode) === 'main') {
					next[o.service] = { service: o.service, mode: 'subdomain' };
				}
			}
		}
		edits = next;
		void propose();
	}

	function setDetail(s: StackDomainService, patch: Partial<StackDomainChoice>) {
		const base = edits[s.service] ?? { service: s.service, mode: s.mode };
		edits = { ...edits, [s.service]: { ...base, ...patch } };
		schedulePropose(600);
	}

	function reset() {
		edits = {};
		domain = saved?.domain ?? '';
		proposal = saved;
	}

	async function repropose() {
		// Back to what CON10ER proposes for the current services.
		edits = Object.fromEntries(
			(proposal?.services ?? []).map((s) => [
				s.service,
				{ service: s.service, mode: s.proposedMode }
			])
		);
		await propose(true);
	}

	async function apply() {
		if (!proposal) return;
		applying = true;
		try {
			const res = await call(
				api.POST('/stacks/{stackId}/domains', {
					params: { path: { stackId } },
					body: {
						domain: proposal.domain,
						services: Object.values(edits),
						backup: proposal.backup.available
					}
				})
			);
			edits = {};
			if (res.operation) onstarted(res.operation);
			if (res.deployAwaitsApproval && res.approval) {
				held = res.approval;
				toasts.push('info', m.dom4e_held_toast({ domain: res.domain }), m.dom4e_held_detail());
			} else {
				toasts.success(m.dom_applied({ domain: res.domain }));
			}
			await load();
		} catch (err) {
			toasts.error(m.dom_apply_failed(), errorMessage(err));
		} finally {
			applying = false;
		}
	}

	const services = $derived(proposal?.services ?? []);
	const httpPublic = $derived(services.filter((s) => s.mode !== 'internal' && s.mode !== 'tcp'));
	const tcpPublic = $derived(services.filter((s) => s.mode === 'tcp'));
	const internal = $derived(services.filter((s) => s.mode === 'internal'));
	const pv = $derived(proposal?.preview);
	const showPreview = $derived(
		!!proposal &&
			!!proposal.domain &&
			canManage &&
			// Existing routes that can be taken over are the current state:
			// "Bestehende Route übernehmen" is the action, not applying.
			(dirty || (!proposal.configured && !adoptable) || proposal.stale) &&
			(httpPublic.length + tcpPublic.length > 0 || (pv?.removedRoutes.length ?? 0) > 0)
	);
	const wildcardRecord = $derived(
		proposal?.dnsRecords.find((r) => r.name.startsWith('*.') && r.status === 'ok')
	);
	const missingRecords = $derived(proposal?.dnsRecords.filter((r) => r.status !== 'ok') ?? []);
	const gcPorts = $derived(['443', ...tcpPublic.map((s) => String(s.entryPort ?? ''))].join('/'));
	const gcHost = $derived(
		proposal?.gatecontrolUrl ? proposal.gatecontrolUrl.replace(/^https?:\/\//, '') : ''
	);
	// Entrance of the installation: GateControl (gateway per host), CON10ER Edge or none.
	const ingressMode = $derived(proposal?.ingress ?? ingress.value?.mode);
	const viaGC = $derived(ingressMode === 'gatecontrol' || ingressMode == null);
	const gatewayText = $derived(
		viaGC && proposal?.gateway?.configured
			? `${hostName} · ${gatewayModeLabel(proposal.gateway.mode)}`
			: ingressMode === 'edge'
				? hostName
				: `${hostName} · ${itext('gc_sd_no_gateway')}`
	);
	const entranceName = $derived(
		viaGC ? 'GateControl' : ingressMode === 'edge' ? m.v041_flow_edge() : m.v041_flow_none()
	);
	const entranceHost = $derived(
		viaGC
			? gcHost || itext('gc_sd_not_connected')
			: ingressMode === 'edge'
				? proposal?.addresses.ipv4 || proposal?.addresses.ipv6 || itext('gc_sd_not_connected')
				: itext('gc_sd_not_connected')
	);
	let editing = $state<Record<string, boolean>>({});
	function list(names: string[]): string {
		if (names.length <= 1) return names.join('');
		return `${names.slice(0, -1).join(', ')}${m.dom_and()}${names[names.length - 1]}`;
	}
	const keptInternal = $derived(
		internal.filter((s) => pv?.keptPorts.some((k) => k.service === s.service))
	);
	const httpRoutes = $derived(pv?.routes.filter((r) => r.kind === 'http') ?? []);
	const tcpRoutes = $derived(pv?.routes.filter((r) => r.kind === 'tcp') ?? []);
	const applied = $derived(!!proposal?.configured && !dirty);

	function routeName(host: string, path?: string) {
		return shortHost(host, proposal?.domain ?? '') + (path ?? '');
	}
</script>

{#if !proposal}
	{#if failure}
		<p class="card p-4 text-sm text-danger-ink" role="alert">{failure}</p>
	{:else}
		<div class="card p-6"><Spinner label={m.common_loading()} /></div>
	{/if}
{:else}
	<div class="flex flex-col gap-4">
		{#if proposal.stale && !dirty}
			<div class="banner" role="status">
				<span>
					{#if proposal.newServices.length}
						{m.dom_stale_new({ names: proposal.newServices.join(', ') })}
					{:else if proposal.removedServices.length}
						{m.dom_stale_removed({ names: proposal.removedServices.join(', ') })}
					{:else}
						{m.dom_stale()}
					{/if}
				</span>
				{#if canManage}
					<button type="button" class="btn btn-secondary btn-sm" onclick={repropose}>
						{m.dom_repropose()}
					</button>
				{/if}
			</div>
		{/if}
		{#if saved && !saved.configured && existing.length > 0}
			<section
				class="card flex flex-col gap-3 rounded-xl px-[18px] py-4"
				aria-labelledby="{uid}-ex"
			>
				<div class="grid items-start gap-3 lg:grid-cols-[minmax(0,1fr)_auto]">
					<div class="max-w-3xl">
						<h2 id="{uid}-ex" class="font-display text-base font-bold">{m.domad_title()}</h2>
						<p class="mt-1 text-[13px] text-ink-muted">{m.domad_text()}</p>
					</div>
					{#if canManage && adoptable}
						<div class="flex flex-col gap-1 lg:items-end">
							<button
								type="button"
								class="btn btn-primary h-9 px-3.5 text-[13px]"
								disabled={adopting || busy}
								onclick={adoptRoutes}
							>
								{m.domad_button()}
							</button>
							<span class="max-w-80 text-xs text-ink-muted lg:text-right">
								{m.domad_button_hint({ domain: saved.adoptDomain ?? '' })}
							</span>
						</div>
					{/if}
				</div>
				{#if saved.adoptError}
					<p class="text-[13px] text-ink-muted" role="status">
						{m.domad_error({ reason: saved.adoptError })}
					</p>
				{/if}
				<div class="overflow-x-auto">
					<table class="t w-full min-w-[760px]">
						<caption class="sr-only">{m.domad_title()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.domad_col_hostname()}</th>
								<th scope="col">{m.domad_col_target()}</th>
								<th scope="col">{m.dom_col_dns()}</th>
								<th scope="col">{m.dom_col_cert()}</th>
								<th scope="col">{m.domad_col_source()}</th>
							</tr>
						</thead>
						<tbody>
							{#each existing as r (r.id)}
								{@const dv = dnsView(r.dns)}
								{@const cv = routeCertView(r.certificate)}
								<tr>
									<th scope="row" class="text-left">
										<span class="font-mono text-[13px]">
											{r.kind === 'tcp'
												? `${r.hostname}:${r.entryPort}`
												: r.hostname + (r.pathPrefix ?? '')}
										</span>
										{#if r.aliases.length}
											<span
												class="block font-mono text-[11px] font-normal text-ink-muted"
												title={r.aliases.join(', ')}
											>
												{m.domad_aliases({ count: r.aliases.length })}{r.redirectAliases
													? ` · ${m.domad_redirect()}`
													: ''}: {r.aliases.join(', ')}
											</span>
										{/if}
									</th>
									<td class="font-mono text-[13px]">{r.service}:{r.port}</td>
									<td>
										{#if dv}<DotLabel tone={dv.tone} label={dv.label} />{:else}–{/if}
									</td>
									<td>
										{#if cv}<DotLabel tone={cv.tone} label={cv.label} />{:else}–{/if}
									</td>
									<td class="text-[13px] whitespace-nowrap text-ink-muted">
										{r.source === 'stack'
											? m.domad_source_stack()
											: m.domad_source_manual()}{r.enabled ? '' : ` · ${m.domad_disabled()}`}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			</section>
		{/if}
		{#if replacesRoutes && canManage}
			<div class="banner" role="status">
				<span>
					{m.domad_replace_warn({
						hosts: existing.map((r) => r.hostname).join(', '),
						domain: domain.trim()
					})}
				</span>
			</div>
		{/if}
		{#if held}
			<div class="banner" role="status">
				<span>{m.dom4e_held_banner()}</span>
				<a class="btn btn-secondary btn-sm" href={approvalHref(held.id)}>{m.dom4e_held_open()}</a>
			</div>
		{/if}
		{#if !proposal.supported}
			<p class="card p-4 text-sm text-ink-muted">{proposal.unsupportedReason}</p>
		{/if}
		{#if failure}
			<p class="card p-4 text-sm text-danger-ink" role="alert">{failure}</p>
		{/if}
		{#if proposal.error}
			<p class="card p-4 text-sm text-danger-ink" role="alert">{proposal.error}</p>
		{/if}

		<div class="grid grid-cols-1 gap-4 @main-xl:grid-cols-[minmax(0,1fr)_minmax(0,1.35fr)]">
			<section
				class="card flex flex-col gap-3 rounded-xl px-[18px] py-4"
				aria-labelledby="{uid}-dom"
			>
				<div class="grid gap-3 {shellData.cloudOnly ? '' : 'grid-cols-[minmax(0,1fr)_200px]'}">
					<label class="flex flex-col gap-1.5">
						<span id="{uid}-dom" class="text-xs font-semibold text-ink-muted">
							{m.dom_project_domain()}
						</span>
						<input
							class="h-10 rounded-lg border border-line-strong px-3 font-mono text-sm text-ink"
							bind:value={domain}
							placeholder={saved?.adoptDomain ?? 'shop.example.de'}
							disabled={!canManage || !proposal.supported}
							oninput={() => schedulePropose()}
							spellcheck="false"
							autocomplete="off"
						/>
					</label>
					{#if !shellData.cloudOnly}
						<label class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold text-ink-muted">{itext('dom_proxy_host')}</span>
							<span class="host-select">
								<select disabled aria-describedby="{uid}-hosthint">
									<option>{gatewayText}</option>
								</select>
								<ChevronDown class="size-3 text-ink-muted" aria-hidden="true" />
							</span>
							<span id="{uid}-hosthint" class="sr-only">{itext('dom_proxy_host_hint')}</span>
						</label>
					{/if}
				</div>
				<div class="info group/ip">
					<span class="text-ink-muted">{m.dom_dns()}</span>
					<span class="flex flex-wrap items-center gap-1.5">
						{#if !proposal.domain}
							<span class="text-ink-muted">{m.dom_no_domain()}</span>
						{:else if !proposal.dnsRecords.length}
							<span class="text-ink-muted">{m.dom_dns_nothing()}</span>
						{:else if wildcardRecord}
							<DotLabel tone="ok" label={m.dom_wildcard_found()} />
							<span class="font-mono text-xs">
								{wildcardRecord.name}
								{wildcardRecord.type}
								{wildcardRecord.value}
							</span>
						{:else if !missingRecords.length}
							<DotLabel tone="ok" label={m.dom_records_found()} />
						{:else}
							<DotLabel
								tone={missingRecords.some((r) => r.status === 'mismatch') ? 'error' : 'warn'}
								label={missingRecords.length === 1
									? m.fx050_records_missing_one()
									: m.dom_records_missing({ count: missingRecords.length })}
							/>
							<span class="font-mono text-xs">
								{missingRecords.map((r) => `${r.name} ${r.type}`).join(', ')}
							</span>
						{/if}
						{#if proposal.zone}
							<span class="text-ink-muted">
								· {proposal.dnsZoneMode === 'authoritative'
									? m.dom_zone_own({ zone: proposal.zone })
									: m.dom_zone_at({
											zone: proposal.zone,
											provider: providerName(proposal.zoneProvider)
										})}
							</span>
						{/if}
					</span>
					<span class="text-ink-muted">{m.dom_cert()}</span>
					<span>
						{#if proposal.certificate.mode === 'single'}
							{itext('dom_cert_single', { how: 'HTTP-01' })}
						{:else}
							<span class="text-ink-muted">{m.dom_cert_none()}</span>
						{/if}
					</span>
					<span class="text-ink-muted">{m.dom_target_ip()}</span>
					<span class="flex flex-wrap items-center gap-1.5">
						{#if proposal.addresses.ipv4 || proposal.addresses.ipv6}
							{viaGC ? 'GateControl' : m.v041_ip_target_edge()}
							<span class="font-mono text-xs">
								{[proposal.addresses.ipv4, proposal.addresses.ipv6].filter(Boolean).join(' · ')}
							</span>
						{:else}
							<span class="text-ink-muted">{m.dom_ip_unset()}</span>
						{/if}
					</span>
				</div>
			</section>

			<section
				class="card flex flex-col gap-3 rounded-xl px-[18px] py-4"
				aria-labelledby="{uid}-flow"
			>
				<h2 id="{uid}-flow" class="text-sm font-bold">{m.dom_flow_title()}</h2>
				<div class="flex items-center gap-2 max-sm:flex-wrap">
					<div class="node">
						<b>{m.dom_flow_internet()}</b>
						<span>
							{proposal.addresses.ipv4 || proposal.addresses.ipv6
								? m.dom_flow_dns({
										ip: proposal.addresses.ipv4 ?? proposal.addresses.ipv6 ?? ''
									})
								: m.dom_flow_dns_unknown()}
						</span>
					</div>
					<svg width="26" height="12" viewBox="0 0 26 12" aria-hidden="true" class="flex-none">
						<path d="M0 6h20" stroke="#64748B" stroke-width="2" />
						<path d="M18 1l7 5-7 5z" fill="#64748B" />
					</svg>
					<div class="node node-gc">
						<b>{entranceName}</b>
						<span>{entranceHost} · {gcPorts}</span>
					</div>
					<svg width="26" height="12" viewBox="0 0 26 12" aria-hidden="true" class="flex-none">
						<path d="M0 6h20" stroke="#64748B" stroke-width="2" />
						<path d="M18 1l7 5-7 5z" fill="#64748B" />
					</svg>
					{#if !shellData.cloudOnly}
						<div class="node node-proxy">
							<b>{itext('dom_flow_proxy')}</b>
							<span>{gatewayText}</span>
						</div>
						<svg width="26" height="12" viewBox="0 0 26 12" aria-hidden="true" class="flex-none">
							<path d="M0 6h20" stroke="#64748B" stroke-width="2" />
							<path d="M18 1l7 5-7 5z" fill="#64748B" />
						</svg>
					{/if}
					<div class="flex min-w-24 flex-1 flex-col gap-1.5">
						{#if httpPublic.length}
							<div class="node node-svc">
								<b>HTTP</b>
								<span>{httpPublic.map((s) => s.service).join(', ')}</span>
							</div>
						{/if}
						{#each tcpPublic as s (s.service)}
							<div class="node node-svc">
								<b>TCP {s.entryPort}</b>
								<span>{s.service}</span>
							</div>
						{/each}
						{#if !httpPublic.length && !tcpPublic.length}
							<div class="node node-svc">
								<b>–</b>
								<span>{m.dom_flow_none()}</span>
							</div>
						{/if}
					</div>
				</div>
				{#if internal.length}
					<div class="internal">
						<span class="size-[7px] flex-none rounded-full bg-dot-neutral" aria-hidden="true"
						></span>
						<span>
							<b class="text-ink">{m.dom_flow_internal()}</b>
							{internal.map((s) => s.service).join(', ')} ·
							{keptInternal.length
								? m.dom_flow_kept({ names: keptInternal.map((s) => s.service).join(', ') })
								: shellData.cloudOnly
									? m.cloud_dom_internal()
									: m.dom_flow_no_host_ports()}
						</span>
					</div>
				{/if}
			</section>
		</div>

		<section class="card overflow-hidden rounded-xl" aria-labelledby="{uid}-prop">
			<div class="flex items-center justify-between gap-3 border-b border-line px-[18px] py-3.5">
				<div>
					<h2 id="{uid}-prop" class="font-display text-base font-bold">{m.dom_proposal_title()}</h2>
					<p class="mt-1 text-[13px] text-ink-muted">{m.dom_proposal_subtitle()}</p>
				</div>
				{#if canManage && proposal.supported}
					<button
						type="button"
						class="btn btn-neutral h-9 flex-none px-3.5 text-[13px]"
						onclick={repropose}
						disabled={proposing}
					>
						{m.dom_repropose()}
					</button>
				{/if}
			</div>
			<div class="overflow-x-auto">
				<table class="t w-full min-w-[980px] table-fixed">
					<caption class="sr-only">{m.dom_proposal_title()}</caption>
					<thead>
						<tr>
							<th scope="col" class="w-[15%]">{m.dom_col_service()}</th>
							<th scope="col" class="w-[14%]">{m.dom_col_mode()}</th>
							<th scope="col" class="w-[23%]">{m.dom_col_address()}</th>
							<th scope="col" class="w-[26%]">{m.dom_col_why()}</th>
							<th scope="col" class="w-[8%]">{m.dom_col_dns()}</th>
							<th scope="col" class="w-[14%]">{m.dom_col_cert()}</th>
						</tr>
					</thead>
					<tbody>
						{#each services as s (s.service)}
							{@const dv = dnsView(s.dns)}
							{@const cv = certCell(s, applied)}
							<tr class="group">
								<th scope="row">
									<div class="flex flex-col gap-0.5">
										<b class="text-[13px]">
											{s.service}
											{#if s.new}<span class="new">{m.dom_new()}</span>{/if}
										</b>
										<span class="font-mono text-[11px] break-words">{s.image}</span>
									</div>
								</th>
								<td>
									<ModeSelect
										value={s.mode}
										label={m.dom_mode_for({ service: s.service })}
										disabled={!canManage || !proposal.supported || !proposal.domain}
										onchange={(mo) => setMode(s, mo)}
									/>
								</td>
								<td>
									<div class="flex flex-col gap-1 {s.mode === 'internal' ? 'text-ink-muted' : ''}">
										{#if s.mode === 'internal'}
											<span class="text-xs">{addressText(s)}</span>
										{:else if !proposal.domain}
											<span class="text-xs text-ink-muted">{m.dom_needs_domain()}</span>
										{:else}
											<span class="font-mono text-xs break-all">
												{addressText(s)}
												{#if canManage && (s.mode === 'subdomain' || s.mode === 'tcp' || s.mode === 'path') && !editing[s.service]}
													<!-- Fine-tuning appears on hover or keyboard focus, so the table stays as calm as the proposal. -->
													<button
														type="button"
														class="ml-1 inline-flex align-middle text-brand-blue opacity-0 group-focus-within:opacity-100 group-hover:opacity-100 focus-visible:opacity-100"
														title={m.dom_adjust()}
														onclick={() => (editing = { ...editing, [s.service]: true })}
													>
														<Pencil class="size-3" aria-hidden="true" />
														<span class="sr-only">{m.dom_adjust()}: {s.service}</span>
													</button>
												{/if}
											</span>
										{/if}
										{#if canManage && proposal.domain && (s.mode === 'subdomain' || s.mode === 'tcp' || s.mode === 'path') && editing[s.service]}
											<span class="flex flex-wrap gap-1">
												{#if s.mode === 'path'}
													<input
														class="mini w-24"
														aria-label={m.dom_path_for({ service: s.service })}
														value={s.path ?? ''}
														onchange={(e) => setDetail(s, { path: e.currentTarget.value })}
													/>
													<label class="flex items-center gap-1 text-[11px] text-ink-muted">
														<input
															type="checkbox"
															class="accent-brand-blue"
															checked={!!s.stripPrefix}
															onchange={(e) =>
																setDetail(s, { stripPrefix: e.currentTarget.checked })}
														/>
														{m.gc_strip_prefix_short()}
													</label>
												{:else}
													<input
														class="mini w-24"
														aria-label={m.dom_label_for({ service: s.service })}
														value={s.label ?? ''}
														onchange={(e) => setDetail(s, { label: e.currentTarget.value })}
													/>
												{/if}
												{#if s.mode === 'tcp'}
													<input
														class="mini w-16"
														type="number"
														aria-label={itext('dom_entry_for', { service: s.service })}
														value={s.entryPort ?? ''}
														onchange={(e) =>
															setDetail(s, { entryPort: Number(e.currentTarget.value) })}
													/>
												{/if}
											</span>
										{/if}
										{#if s.mode !== 'internal' && (s.routeLogin || s.ipAllow.length || (s.mode === 'path' && s.stripPrefix))}
											<span class="flex flex-wrap gap-1">
												{#if s.mode === 'path' && s.stripPrefix}<span class="opt">
														{m.gc_strip_prefix_chip()}
													</span>{/if}
												{#if s.routeLogin}<span class="opt">{itext('gcb_route_login')}</span>{/if}
												{#each s.ipAllow as ip (ip)}
													<span class="opt">IP: {ip}</span>
												{/each}
											</span>
										{/if}
									</div>
								</td>
								<td>
									<span class="text-xs leading-normal text-ink-muted">
										{reasonText(s)}
										{#if s.mode !== s.proposedMode}
											<span class="block font-semibold text-ink">
												{m.dom_changed_by_you({ mode: modeLabel(s.proposedMode) })}
											</span>
										{/if}
									</span>
								</td>
								<td>
									{#if dv && s.mode !== 'internal'}
										<DotLabel tone={dv.tone} label={dv.label} />
									{:else}
										<span class="text-xs text-ink-faint">–</span>
									{/if}
								</td>
								<td>
									{#if cv}
										<DotLabel tone={cv.tone} label={cv.label} />
									{:else}
										<span class="text-xs text-ink-faint">–</span>
									{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		</section>

		{#if showPreview && pv}
			<section
				class="card flex flex-col gap-3 rounded-xl border-line-strong p-[18px]"
				aria-labelledby="{uid}-pv"
			>
				<h2 id="{uid}-pv" class="font-display text-base font-bold">{m.dom_preview_title()}</h2>
				<div class="grid gap-x-6 gap-y-2 text-[13px] leading-normal md:grid-cols-2">
					<ul class="flex flex-col gap-2">
						{#each pv.removedPorts as rp (rp.service + rp.port)}
							<li class="flex gap-2">
								<b class="minus">−</b>
								<span>
									{m.dom_pv_port_pre({ service: rp.service })}
									<span class="font-mono text-xs">{rp.port}</span>
									{m.dom_pv_port_post()}
								</span>
							</li>
						{/each}
						{#each pv.removedRoutes as rr (rr)}
							<li class="flex gap-2">
								<b class="minus">−</b><span>{m.dom_pv_route_removed({ name: rr })}</span>
							</li>
						{/each}
						{#if !pv.removedPorts.length && !pv.removedRoutes.length}
							<li class="flex gap-2 text-ink-muted">
								<b class="font-mono">·</b><span>{m.dom_pv_no_ports()}</span>
							</li>
						{/if}
					</ul>
					<ul class="flex flex-col gap-2">
						{#if httpRoutes.length}
							<li class="flex gap-2">
								<b class="plus">+</b>
								<span>
									{httpRoutes.length === 1
										? itext('dom_pv_http_one', {
												names: routeName(httpRoutes[0]?.hostname ?? '', httpRoutes[0]?.path),
												host: hostName
											})
										: itext('dom_pv_http', {
												count: httpRoutes.length,
												names: httpRoutes.map((r) => routeName(r.hostname, r.path)).join(', '),
												host: hostName
											})}
								</span>
							</li>
						{/if}
						{#each tcpRoutes as r (r.hostname + r.entryPort)}
							<li class="flex gap-2">
								<b class="plus">+</b>
								<span>
									{m.dom_pv_tcp()}
									<span class="font-mono text-xs">{r.entryPort} → {r.service}:{r.port}</span>
								</span>
							</li>
						{/each}
						{#if pv.certificates.length}
							<li class="flex gap-2">
								<b class="plus">+</b><span>
									{pv.certificates.length === 1
										? itext('dom_pv_cert', { name: pv.certificates[0] ?? '' })
										: itext('gc_sd_certs', { names: list(pv.certificates) })}
								</span>
							</li>
						{/if}
					</ul>
				</div>
				<p class="rounded-lg bg-page p-2.5 text-xs leading-normal text-ink-muted">
					{#if pv.composeChanged}
						{m.dom_pv_revision({ rev: pv.revision ?? 0 })}
					{:else}
						{m.dom_pv_no_revision()}
					{/if}
					{#if pv.network}
						{itext('dom_pv_network_pre', { host: hostName })}
						<span class="font-mono text-xs">{pv.network}</span>
						{itext('dom_pv_network_post')}
					{/if}
					{#if pv.composeChanged}
						{pv.recreated.length
							? m.dom_pv_recreated({ names: list(pv.recreated) })
							: m.dom_pv_no_downtime()}
					{/if}
					{#if proposal.backup.available && pv.composeChanged}
						{m.dom_pv_backup({ target: proposal.backup.repositoryName ?? '' })}
					{/if}
					{#if pv.draftDiffers}
						<b class="text-[#92400e]">{m.dom_pv_draft_differs()}</b>
					{/if}
				</p>
				<div class="flex flex-wrap items-center justify-end gap-2">
					<span class="flex-1 text-xs text-[#92400e]">
						{#if pv.lostPorts.length === 1}
							{m.dom_pv_lost_one({ port: pv.lostPorts[0] ?? '' })}
						{:else if pv.lostPorts.length > 1}
							{m.dom_pv_lost({ ports: pv.lostPorts.join(', ') })}
						{/if}
					</span>
					<button
						type="button"
						class="btn btn-neutral h-10 px-3.5 text-[13px]"
						onclick={reset}
						disabled={!dirty || applying}
					>
						{m.dom_discard()}
					</button>
					<button
						type="button"
						class="btn btn-primary h-10 text-[13px]"
						onclick={apply}
						disabled={applying || busy || proposing || !!proposal.error || !proposal.supported}
					>
						{applying ? m.dom_applying() : m.dom_apply()}
					</button>
				</div>
			</section>
		{/if}
	</div>
{/if}

<style>
	.t thead th {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: var(--color-brand-light);
		border-bottom: 1px solid var(--color-line);
	}
	.t tbody th {
		text-align: left;
		font-weight: 400;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.t td {
		font-size: 13px;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.t tbody tr:last-child td,
	.t tbody tr:last-child th {
		border-bottom: 0;
	}
	.info {
		display: grid;
		grid-template-columns: 110px minmax(0, 1fr);
		gap: 8px 12px;
		font-size: 13px;
		padding: 12px;
		border-radius: 8px;
		background: var(--color-brand-light);
		border: 1px solid var(--color-line-soft);
	}
	.host-select {
		position: relative;
		display: flex;
		align-items: center;
	}
	.host-select select {
		appearance: none;
		width: 100%;
		height: 40px;
		padding: 0 30px 0 12px;
		border: 1px solid var(--color-line-strong);
		border-radius: 8px;
		background: #fff;
		font-size: 14px;
		color: var(--color-ink);
		opacity: 1;
	}
	.host-select :global(svg) {
		position: absolute;
		right: 12px;
		pointer-events: none;
	}
	.node {
		display: flex;
		flex-direction: column;
		gap: 1px;
		min-width: 0;
		padding: 8px 10px;
		border-radius: 10px;
		background: var(--color-brand-light);
		border: 1.5px solid var(--color-line);
	}
	.node b {
		font-size: 12.5px;
	}
	.node span {
		font-size: 11px;
		color: var(--color-ink-muted);
	}
	.node:not(.node-svc) {
		flex: none;
	}
	.node:not(.node-svc) span {
		white-space: nowrap;
	}
	.node-proxy {
		background: var(--color-select);
		border-color: var(--color-brand-blue);
	}
	.node-gc {
		background: var(--color-brand-anthracite);
		border-color: var(--color-brand-anthracite);
	}
	.node-gc b {
		color: #fff;
	}
	.node-gc span {
		color: var(--color-nav-ink);
	}
	.node-svc {
		background: #fff;
		border-color: var(--color-line-strong);
	}
	.internal {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 8px 10px;
		border-radius: 8px;
		border: 1px dashed var(--color-line-strong);
		font-size: 12px;
		color: var(--color-ink-muted);
	}
	.opt {
		display: inline-flex;
		align-items: center;
		font-size: 11px;
		font-weight: 600;
		padding: 2px 6px;
		border-radius: 4px;
		background: #f1f3f7;
		color: #344054;
	}
	.mini {
		height: 26px;
		padding: 0 6px;
		border-radius: 6px;
		border: 1px solid var(--color-line-strong);
		font-family: var(--font-mono);
		font-size: 11px;
	}
	.new {
		margin-left: 4px;
		font-size: 10px;
		font-weight: 700;
		padding: 1px 5px;
		border-radius: 4px;
		background: var(--color-chip-info);
		color: var(--color-brand-blue);
	}
	.minus {
		color: var(--color-danger-ink);
		font-family: var(--font-mono);
	}
	.plus {
		color: var(--color-success-ink);
		font-family: var(--font-mono);
	}
	.banner {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 10px 14px;
		border-radius: 10px;
		border: 1px solid #fcd34d;
		background: #fffbeb;
		font-size: 13px;
		color: #92400e;
	}
</style>
