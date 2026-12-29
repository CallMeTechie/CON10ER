<script lang="ts">
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { ingress, ingressHostText, itext } from '#lib/ingress.svelte.ts';
	import { page } from '$app/state';
	import { Search } from '@lucide/svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import DotLabel from '#lib/components/domains/DotLabel.svelte';
	import KindChip from '#lib/components/domains/KindChip.svelte';
	import ModeChip from '#lib/components/gatecontrol/ModeChip.svelte';
	import RouteDialog from '#lib/components/domains/RouteDialog.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { zoneForHost, type DnsZone } from '#lib/dns.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { stepStackId } from '#lib/assistantaccess.ts';
	import { assistantChanges } from '#lib/assistantdock.svelte.ts';
	import AssistantIcon from '#lib/components/icons/AssistantIcon.svelte';
	import {
		baseDomain,
		certServed,
		certView,
		certViewOf,
		daysLeft,
		edgeReaches,
		noCertText,
		routeConflict,
		routeHint,
		routeName,
		routeWarning,
		targetText,
		type EdgeHostInfo,
		type GateControlConnection,
		type Gateway,
		type ProxyRoute,
		type RouteCertificate
	} from '#lib/proxy.ts';
	import CertCell from '#lib/components/domains/CertCell.svelte';
	import { session } from '#lib/session.svelte.ts';
	import { dnsDetail, dnsView } from '#lib/stack-domains.ts';

	const uid = $props.id();
	let routes = $state<ProxyRoute[] | undefined>();
	let hosts = $state<Gateway[]>([]);
	let conn = $state<GateControlConnection | undefined>();
	// DNS zones (M28) for the zone card and filter; undefined without dns:read.
	let dnsZones = $state<DnsZone[] | undefined>();
	let failure = $state('');
	let text = $state('');
	let project = $state('');
	let hostFilter = $state(page.url.searchParams.get('host') ?? '');
	let zone = $state('');
	let warningsOnly = $state(false);
	let showAll = $state(false);
	let dialogOpen = $state(false);
	let editing = $state<ProxyRoute | undefined>();

	const PAGE = 11;
	const canManage = $derived(canAnywhere('proxy:manage'));

	useBreadcrumbs(() => [{ label: m.px_title() }]);

	async function load() {
		try {
			[routes, hosts, conn, dnsZones] = await Promise.all([
				call(api.GET('/proxy/routes', { params: { query: { dns: true } } })),
				call(api.GET('/gatecontrol/gateways')),
				call(api.GET('/gatecontrol')),
				session.can('dns:read')
					? call(api.GET('/dns/zones')).catch(() => undefined)
					: Promise.resolve(undefined),
				ingress.load(true)
			]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 20_000);

	// Routes the assistant just added or changed (0.8.0): reload at once and mark them.
	let assistantStacks = $state<string[]>([]);
	let seenChange = 0;
	$effect(() => {
		const c = assistantChanges.last;
		if (!c || c.seq === seenChange || c.target.kind !== 'domain') return;
		seenChange = c.seq;
		const stackId = stepStackId(c.step);
		if (stackId && !assistantStacks.includes(stackId))
			assistantStacks = [...assistantStacks, stackId];
		void refresh();
	});
	const byAssistant = (r: { stackId?: string }) =>
		!!r.stackId && assistantStacks.includes(r.stackId);

	// Order of the overview: what the assistant just changed (never on a later page), conflicts with GateControl first, then the CON10ER interface, then by
	// creation, so the hostnames of one project stay together in the order of its services.
	const all = $derived(
		[...(routes ?? [])].sort(
			(a, b) =>
				Number(byAssistant(b)) - Number(byAssistant(a)) ||
				Number(routeConflict(b)) - Number(routeConflict(a)) ||
				Number(b.target.kind === 'ui') - Number(a.target.kind === 'ui') ||
				a.createdAt.localeCompare(b.createdAt) ||
				a.hostname.split('.').length - b.hostname.split('.').length
		)
	);
	const projects = $derived(
		[...new Set(all.map((r) => r.target.project).filter((p): p is string => !!p))].sort()
	);
	// Zones: those set up in the DNS module, else the base domains of the routes.
	const zoneOf = (host: string) =>
		dnsZones?.length ? (zoneForHost(host, dnsZones)?.name ?? '') : baseDomain(host);
	const zones = $derived(
		dnsZones?.length
			? dnsZones.map((z) => z.name).sort((a, b) => a.length - b.length || a.localeCompare(b))
			: [...new Set(all.map((r) => baseDomain(r.hostname)))].sort()
	);
	// With CON10ER Edge as the entrance the host column and hints follow how Edge reaches the
	// host (directly on this server, through an agent), not the gateways of GateControl.
	const edgeMode = $derived(ingress.value?.mode === 'edge');
	const ingressHosts = $derived(
		new Map((ingress.value?.hosts ?? []).map((h) => [h.environmentId, h]))
	);
	function edgeOf(r: ProxyRoute): EdgeHostInfo | undefined {
		if (!edgeMode) return undefined;
		const h = ingressHosts.get(r.environmentId);
		return h ? { state: h.state, message: h.message } : undefined;
	}
	// Aliases are hostnames of their own (Edge serves them with an own certificate).
	function aliasRows(r: ProxyRoute): { name: string; cert: RouteCertificate }[] {
		return (r.aliases ?? []).map((name, i) => ({
			name,
			cert: r.aliasCertificates?.[i] ?? { status: r.tls === 'none' ? 'none' : 'pending', name }
		}));
	}
	const warnings = $derived(all.filter((r) => routeWarning(r, edgeOf(r))));
	const filtered = $derived(
		(warningsOnly ? warnings : all).filter((r) => {
			const q = text.trim().toLowerCase();
			if (
				q &&
				![r.hostname, ...(r.aliases ?? []), r.target.project ?? '', r.target.service ?? ''].some(
					(s) => s.toLowerCase().includes(q)
				)
			)
				return false;
			if (project && r.target.project !== project) return false;
			if (hostFilter && r.environmentId !== hostFilter) return false;
			if (zone && zoneOf(r.hostname) !== zone) return false;
			return true;
		})
	);
	const shown = $derived(showAll ? filtered : filtered.slice(0, PAGE));

	// Stat cards: aliases count as hostnames with a certificate of their own.
	const hostnames = $derived(new Set(all.flatMap((r) => [r.hostname, ...(r.aliases ?? [])])).size);
	const aliasCount = $derived(new Set(all.flatMap((r) => r.aliases ?? [])).size);
	const projectCount = $derived(projects.length);
	const certs = $derived(
		all
			.flatMap((r) => [r.certificate, ...aliasRows(r).map((a) => a.cert)])
			.filter(
				(c, i, a) =>
					c.status !== 'none' &&
					c.status !== 'pending' &&
					a.findIndex((x) => x.name === c.name) === i
			)
	);
	const expiring = $derived(certs.filter((c) => c.status === 'expiring'));
	// "nicht ausgestellt": names without a valid certificate (a failed renewal of a certificate
	// that is still served does not count).
	const failed = $derived(certs.filter((c) => c.status === 'failed'));
	const renewFailed = $derived(certs.filter((c) => certServed(c) && !!c.error));
	const soonest = $derived(
		Math.min(...expiring.map((c) => daysLeft(c.notAfter)), Number.MAX_SAFE_INTEGER)
	);
	const edgeHosts = $derived(
		(ingress.value?.hosts ?? []).filter((h) => all.some((r) => r.environmentId === h.environmentId))
	);
	const edgeUnreachable = $derived(edgeHosts.filter((h) => !edgeReaches(h.state)));
	const gateways = $derived(hosts.filter((h) => h.configured));
	const offline = $derived(gateways.filter((h) => h.state === 'offline' || h.state === 'error'));
	const conflicts = $derived(all.filter(routeConflict));
	const lastSeen = $derived(new Map(hosts.map((h) => [h.environmentId, h.lastSeen])));
	const subtitle = $derived(
		meCloud() // also with own hosts: the entrance is the cloud, not "this server"
			? m.cloud_domains_subtitle()
			: ingress.value?.mode === 'edge'
				? itext('gc_ov_subtitle', { ip: ingress.value.flow?.address || '–' })
				: ingress.value?.mode === 'none'
					? itext('gc_ov_subtitle', { ip: '–' })
					: conn?.connected
						? itext('gc_ov_subtitle', { ip: conn.publicIpv4 || conn.publicIpv6 || '–' })
						: m.gc_ov_subtitle_none()
	);

	/** In CON10ER Cloud there is no host to name. */
	const cloudOnly = $derived(shellData.cloudOnly);
	function openNew() {
		editing = undefined;
		dialogOpen = true;
	}
	function openEdit(r: ProxyRoute) {
		if (!canManage) return;
		editing = r;
		dialogOpen = true;
	}
</script>

<svelte:head><title>{m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-[18px]">
	<PageHeader title={m.px_title()} {subtitle}>
		{#snippet actions()}
			<a
				href={session.can('dns:manage') ? '/domains/dns/new' : '/domains/dns'}
				class="btn btn-secondary h-10 px-3.5 text-sm"
			>
				{m.px_add_zone()}
			</a>
			{#if canManage}
				<button type="button" class="btn btn-primary h-10 text-sm" onclick={openNew}>
					{m.px_add_domain()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>
	<DomainsNav />

	{#if failure}
		<p class="card p-4 text-sm text-danger-ink" role="alert">{failure}</p>
	{/if}

	{#if !routes && !failure}
		<div class="card p-6"><Spinner label={m.common_loading()} /></div>
	{:else if routes}
		<div
			class="grid grid-cols-2 gap-4 {cloudOnly ? '@main-lg:grid-cols-3' : '@main-lg:grid-cols-4'}"
		>
			<div class="card flex flex-col gap-1 rounded-xl px-4 py-3.5">
				<span class="label-caps">{m.px_stat_hostnames()}</span>
				<span class="font-display text-[22px] leading-tight font-bold">{hostnames}</span>
				<span class="text-xs font-semibold text-ink-muted">
					{[
						m.px_stat_in_projects({ count: projectCount }),
						aliasCount === 1
							? m.v06c_stat_aliases_one()
							: aliasCount
								? m.v06c_stat_aliases({ count: aliasCount })
								: ''
					]
						.filter(Boolean)
						.join(' · ')}
				</span>
			</div>
			<div class="card flex flex-col gap-1 rounded-xl px-4 py-3.5">
				<span class="label-caps">{m.px_stat_zones()}</span>
				<span class="font-display text-[22px] leading-tight font-bold">{zones.length}</span>
				<span class="truncate text-xs font-semibold text-ink-muted">
					{zones.join(' · ') || '–'}
				</span>
			</div>
			<div class="card flex flex-col gap-1 rounded-xl px-4 py-3.5">
				<span class="label-caps">{m.px_stat_certs()}</span>
				<span class="font-display text-[22px] leading-tight font-bold">{certs.length}</span>
				{#if expiring.length}
					<span class="text-xs font-semibold text-[#92400e]">
						{m.px_stat_certs_expiring({ count: expiring.length, days: soonest })}
					</span>
				{:else if failed.length}
					<span class="text-xs font-semibold text-danger-ink">
						{m.px_stat_certs_failed({ count: failed.length })}
					</span>
				{:else if renewFailed.length}
					<span class="text-xs font-semibold text-[#92400e]">
						{m.v06c_stat_certs_renew_failed({ count: renewFailed.length })}
					</span>
				{:else if certs.length}
					<span class="text-xs font-semibold text-success-ink">{itext('gc_stat_certs_ok')}</span>
				{:else}
					<span class="text-xs font-semibold text-ink-muted">{m.px_stat_certs_none()}</span>
				{/if}
			</div>
			{#if !cloudOnly}
				<div class="card flex flex-col gap-1 rounded-xl px-4 py-3.5">
					<span class="label-caps">{itext('gc_stat_gateways')}</span>
					{#if edgeMode}
						<span class="font-display text-[22px] leading-tight font-bold">
							{edgeHosts.length === 1
								? m.px_stat_proxies_host_one()
								: m.px_stat_proxies_hosts({ count: edgeHosts.length })}
						</span>
						{#if edgeUnreachable.length}
							<span class="text-xs font-semibold text-[#92400e]">
								{m.v06c_stat_hosts_unreachable({ count: edgeUnreachable.length })}
							</span>
						{:else}
							<span class="text-xs font-semibold text-ink-muted">{itext('gc_stat_no_gc')}</span>
						{/if}
					{:else}
						<span class="font-display text-[22px] leading-tight font-bold">
							{gateways.length === 1
								? m.px_stat_proxies_host_one()
								: m.px_stat_proxies_hosts({ count: gateways.length })}
						</span>
						{#if !conn?.connected}
							<span class="text-xs font-semibold text-ink-muted">{itext('gc_stat_no_gc')}</span>
						{:else if !gateways.length}
							<span class="text-xs font-semibold text-ink-muted">{m.px_stat_proxies_none()}</span>
						{:else if offline.length || conflicts.length}
							<span class="text-xs font-semibold text-[#92400e]">
								{[
									offline.length ? m.gc_stat_offline({ count: offline.length }) : '',
									conflicts.length === 1
										? m.gc_origin_conflicts_one()
										: conflicts.length
											? m.gc_origin_conflicts({ count: conflicts.length })
											: ''
								]
									.filter(Boolean)
									.join(' · ')}
							</span>
						{:else}
							<span class="text-xs font-semibold text-success-ink">
								{m.gc_stat_all_connected()}
							</span>
						{/if}
					{/if}
				</div>
			{/if}
		</div>

		<div class="flex flex-wrap items-center gap-2">
			<label
				class="flex h-[38px] min-w-60 flex-1 items-center gap-2 rounded-lg border border-line-strong bg-card px-3 text-ink-faint focus-within:outline-2 focus-within:outline-brand-blue"
			>
				<Search class="size-[15px] shrink-0" aria-hidden="true" />
				<input
					class="min-w-0 flex-1 bg-transparent text-[13px] text-ink outline-none"
					placeholder={m.px_filter_placeholder()}
					aria-label={m.px_filter_label()}
					bind:value={text}
				/>
			</label>
			{#each [{ label: m.px_filter_project(), get: () => project, set: (v: string) => (project = v), options: projects.map( (p) => ({ v: p, l: p }) ) }, { label: m.px_filter_host(), get: () => hostFilter, set: (v: string) => (hostFilter = v), options: hosts.map( (h) => ({ v: h.environmentId, l: h.environmentName }) ) }, { label: m.px_filter_zone(), get: () => zone, set: (v: string) => (zone = v), options: zones.map( (z) => ({ v: z, l: z }) ) }].filter((f) => !cloudOnly || f.label !== m.px_filter_host()) as f (f.label)}
				<label class="filter-select">
					<span class="sr-only">{f.label}</span>
					<select value={f.get()} onchange={(e) => f.set(e.currentTarget.value)}>
						<option value="">{f.label}: {m.px_filter_all()}</option>
						{#each f.options as o (o.v)}
							<option value={o.v}>{f.label}: {o.l}</option>
						{/each}
					</select>
				</label>
			{/each}
			<span
				role="group"
				aria-label={m.px_filter_status()}
				class="inline-flex gap-0.5 rounded-[9px] bg-[#e9edf3] p-[3px]"
			>
				<button
					type="button"
					aria-pressed={!warningsOnly}
					class="seg {!warningsOnly ? 'seg-on' : ''}"
					onclick={() => (warningsOnly = false)}
				>
					{m.px_filter_everything({ count: all.length })}
				</button>
				<button
					type="button"
					aria-pressed={warningsOnly}
					class="seg text-[#92400e] {warningsOnly ? 'seg-on' : ''}"
					onclick={() => (warningsOnly = true)}
				>
					{m.px_filter_warnings({ count: warnings.length })}
				</button>
			</span>
		</div>

		<section class="card relative overflow-x-auto rounded-xl" aria-labelledby="{uid}-cap">
			<table class="dt w-full min-w-[900px] table-fixed border-collapse">
				<caption id="{uid}-cap" class="sr-only">
					{cloudOnly ? m.px_title() : itext('px_routes_caption')}
				</caption>
				<thead>
					<tr>
						<th scope="col" class="w-[22%]">{m.px_col_hostname()}</th>
						<th scope="col" class="w-[24%]">{m.px_col_target()}</th>
						<th scope="col" class="w-[13%]">{m.px_col_dns()}</th>
						<th scope="col" class="w-[14%]">{m.px_col_cert()}</th>
						{#if !cloudOnly}<th scope="col" class="w-[11%]">{itext('gc_col_gateway')}</th>{/if}
						<th scope="col" class="w-[16%]">{m.gc_col_origin()}</th>
					</tr>
				</thead>
				<tbody>
					{#each shown as r (r.id)}
						{@const cv = certView(r)}
						{@const dv = dnsView(r.dns)}
						{@const eh = edgeOf(r)}
						{@const ih = ingressHosts.get(r.environmentId)}
						{@const warn = routeWarning(r, eh)}
						{@const hint = routeHint(r, lastSeen.get(r.environmentId), eh)}
						{@const conflict = routeConflict(r)}
						<tr
							class={byAssistant(r)
								? 'bg-[#eefaf2] shadow-[inset_3px_0_0_#16a34a]'
								: warn
									? 'bg-[#fffaf0]'
									: ''}
							data-assistant-highlight={byAssistant(r) || undefined}
						>
							<th scope="row" class="font-normal">
								{#if canManage}
									<button
										type="button"
										class="text-left font-mono text-[13px] font-medium break-all hover:underline"
										onclick={() => openEdit(r)}
									>
										{routeName(r)}
									</button>
								{:else}
									<span class="font-mono text-[13px] font-medium break-all">{routeName(r)}</span>
								{/if}
								{#if byAssistant(r)}
									<span
										class="mt-1 inline-flex items-center gap-1 rounded-full bg-[#d3f0dd] px-2 py-px text-[11px] font-semibold text-[#166534]"
									>
										<AssistantIcon class="size-3" />{m.dock_route_by_assistant()}
									</span>
								{/if}
							</th>
							<td>
								<span class="flex items-center gap-1.5">
									<KindChip kind={r.target.kind === 'ui' ? 'ui' : r.kind} />
									{#if r.stackId}
										<a
											href="/stacks/{encodeURIComponent(r.stackId)}?tab=domains"
											class="text-[13px] hover:text-brand-blue hover:underline"
										>
											{targetText(r)}
										</a>
									{:else}
										<span class="text-[13px]">{targetText(r)}</span>
									{/if}
								</span>
							</td>
							<td>
								{#if dv}
									<DotLabel
										tone={dv.tone}
										label={dv.label}
										detail={dnsDetail(r.dns, r.dns?.expected)}
									/>
								{:else}
									<span class="text-xs text-ink-muted" title={m.px_dns_unknown()}>–</span>
								{/if}
							</td>
							<td>
								{#if cv && !conflict}
									<CertCell view={cv} />
								{:else}
									<span class="text-xs text-ink-muted">{noCertText(r)}</span>
								{/if}
							</td>
							{#if !cloudOnly}
								<td>
									{#if edgeMode && ih && !conflict}
										<span class="flex flex-col items-start gap-[3px] text-[13px]">
											<span>{r.environmentName}</span>
											<span
												class="text-[11px] font-semibold {edgeReaches(ih.state)
													? 'text-ink-muted'
													: 'text-[#92400e]'}"
											>
												{ingressHostText(ih)}{ih.connection === 'local'
													? ` · ${m.v06c_host_local()}`
													: ''}
											</span>
										</span>
									{:else if conflict || !r.gateway?.configured}
										<span class="text-[13px]">–</span>
									{:else}
										<span class="flex flex-col items-start gap-[3px] text-[13px]">
											<span>{r.environmentName}</span>
											<ModeChip mode={r.gateway.mode} />
										</span>
									{/if}
								</td>
							{/if}
							<td>
								<span
									class="line-clamp-3 text-xs leading-normal break-words text-ink-muted"
									title={hint.text}
								>
									{#if hint.lead}<b class="text-[#92400e]">{hint.lead}</b>{/if}
									{#if hint.managed}<span
											class="rounded bg-select px-1.5 py-0.5 text-[11px] font-semibold whitespace-nowrap text-brand-blue"
										>
											{m.gc_managed_chip()}
										</span>{/if}{hint.managed && hint.text ? ' · ' : ''}{hint.text}
								</span>
							</td>
						</tr>
						{#each aliasRows(r) as a (a.name)}
							{@const av = certViewOf(a.cert)}
							<tr
								class="alias {a.cert.status === 'failed' ||
								a.cert.status === 'expiring' ||
								a.cert.error
									? 'bg-[#fffaf0]'
									: ''}"
							>
								<th scope="row" class="font-normal">
									<span class="flex flex-col gap-1 pl-4">
										<span class="font-mono text-[13px] break-all">
											<span class="text-ink-faint" aria-hidden="true">↳ </span>{a.name}
										</span>
										<span
											class="w-fit rounded bg-select px-1.5 py-0.5 text-[11px] font-semibold text-brand-blue"
										>
											{r.redirectAliases
												? m.v06c_alias_redirect({ host: r.hostname })
												: m.v06c_alias_same({ host: r.hostname })}
										</span>
									</span>
								</th>
								<td>
									<span class="text-[13px] text-ink-muted">
										{r.redirectAliases
											? m.v06c_alias_target_redirect({ host: r.hostname })
											: targetText(r)}
									</span>
								</td>
								<td><span class="text-xs text-ink-muted">–</span></td>
								<td>
									{#if av}
										<CertCell view={av} />
									{:else}
										<span class="text-xs text-ink-muted">{noCertText(r)}</span>
									{/if}
								</td>
								<td><span class="text-[13px] text-ink-muted">–</span></td>
								<td></td>
							</tr>
						{/each}
					{:else}
						<tr>
							<td colspan={cloudOnly ? 5 : 6} class="py-8 text-center text-ink-muted">
								{all.length ? m.px_routes_none_match() : m.px_routes_empty()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
			{#if filtered.length}
				<div class="border-t border-line px-4 py-2.5 text-xs text-ink-muted">
					{m.px_routes_footer({ shown: shown.length, total: filtered.length })}
					{#if filtered.length > PAGE && !showAll}
						·
						<button
							type="button"
							class="font-semibold text-brand-blue"
							onclick={() => (showAll = true)}
						>
							{m.px_show_all()}
						</button>
					{/if}
				</div>
			{/if}
		</section>
	{/if}
</div>

<RouteDialog bind:open={dialogOpen} route={editing} {hosts} onsaved={refresh} />

<style>
	.filter-select select {
		height: 38px;
		padding: 0 14px;
		border-radius: 8px;
		border: 1px solid var(--color-line);
		background: #fff;
		font-size: 13px;
		font-weight: 500;
		color: var(--color-ink);
		appearance: none;
		cursor: pointer;
		/* As wide as the chosen value, like the filter buttons of the mockup. */
		field-sizing: content;
	}
	.dt thead th {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: var(--color-brand-light);
		border-bottom: 1px solid var(--color-line);
	}
	.dt tbody th {
		text-align: left;
		font-weight: 400;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
		background: inherit;
	}
	.dt td {
		font-size: 13px;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.dt tbody tr.alias th,
	.dt tbody tr.alias td {
		padding-top: 8px;
		padding-bottom: 8px;
	}
	.dt tbody tr:last-child td,
	.dt tbody tr:last-child th {
		border-bottom: 0;
	}
	.seg {
		height: 30px;
		padding: 0 12px;
		border-radius: 7px;
		font-size: 13px;
		font-weight: 500;
	}
	.seg-on {
		background: #fff;
		font-weight: 600;
		box-shadow: 0 1px 2px rgba(16, 24, 40, 0.12);
	}
</style>
