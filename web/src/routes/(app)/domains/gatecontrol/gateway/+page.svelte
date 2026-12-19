<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { CircleCheck } from '@lucide/svelte';
	import HelpButton from '#lib/components/HelpButton.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import DnsCopy from '#lib/components/dns/DnsCopy.svelte';
	import DnsHelpAside from '#lib/components/dns/DnsHelpAside.svelte';
	import DnsStepper from '#lib/components/dns/DnsStepper.svelte';
	import GatewayChecks from '#lib/components/gatecontrol/GatewayChecks.svelte';
	import ModeChip from '#lib/components/gatecontrol/ModeChip.svelte';
	import PairingSteps from '#lib/components/gatecontrol/PairingSteps.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		ago,
		countedChecks,
		gcHandbook,
		modeLabel,
		shortInstallation,
		type GatewayDetail,
		type GatewayMode,
		type GatewaySuggestion
	} from '#lib/gatecontrol.ts';
	import type { HelpId } from '#lib/help.ts';
	import { m } from '#lib/i18n.ts';
	import type { GateControlConnection, Gateway } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// Wizard "Gateway einrichten" (mockups GatewayWizard1–5): host, mode, pairing with live
	// progress, connection test by GateControl, done. The URL carries host and step.
	const step = $derived(Math.min(5, Math.max(1, Number(page.url.searchParams.get('step')) || 1)));
	const envParam = $derived(page.url.searchParams.get('env') ?? '');

	let conn = $state<GateControlConnection | undefined>();
	let hosts = $state<Gateway[]>([]);
	let suggestions = $state<Record<string, GatewaySuggestion>>({});
	let selected = $state('');
	let mode = $state<GatewayMode | ''>('');
	let port = $state('8443');
	let endpointHost = $state('');
	let detail = $state<GatewayDetail | undefined>();
	let busy = $state(false);
	let failure = $state('');
	let checking = $state(false);

	useBreadcrumbs(() => [
		{ label: m.px_title(), href: '/domains' },
		{ label: m.gc_tab(), href: '/domains/gatecontrol' },
		{ label: m.gc_wz_title() }
	]);

	const host = $derived(hosts.find((h) => h.environmentId === selected));
	const hostName = $derived(host?.environmentName ?? '');
	const sug = $derived(selected ? suggestions[selected] : undefined);
	const gcHost = $derived(conn?.url ? new URL(conn.url).host : '');
	const gcIp = $derived(conn?.publicIpv4 || conn?.publicIpv6 || '');
	const image = $derived((conn?.gatewayImage ?? '').split('/').pop() ?? '');
	const installation = $derived(conn ? shortInstallation(conn.installationId) : '');
	// Hosts to choose from: those without a gateway (or the one in the URL), then the ones that
	// cannot run a gateway yet.
	const choices = $derived(
		hosts
			.filter((h) => (!h.configured || h.environmentId === envParam) && h.supported)
			.filter((h) => session.canEnv('proxy:manage', h.environmentId))
	);
	const later = $derived(hosts.filter((h) => !h.supported));
	const withGateway = $derived(
		hosts.filter((h) => h.configured && h.environmentId !== envParam).map((h) => h.environmentName)
	);

	async function load() {
		try {
			[conn, hosts] = await Promise.all([
				call(api.GET('/gatecontrol')),
				call(api.GET('/gatecontrol/gateways'))
			]);
			const list = await Promise.all(
				hosts.map((h) =>
					call(
						api.GET('/environments/{envId}/gateway/suggestion', {
							params: { path: { envId: h.environmentId } }
						})
					).catch(() => undefined)
				)
			);
			suggestions = Object.fromEntries(
				list.filter((s): s is GatewaySuggestion => !!s).map((s) => [s.environmentId, s])
			);
			if (!selected) selected = envParam || choices[0]?.environmentId || '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	void load();

	// Defaults of step 2 from the proposal (or the current mode when changing it).
	$effect(() => {
		const s = sug;
		if (!s || mode) return;
		const cur = hosts.find((h) => h.environmentId === s.environmentId);
		mode = cur?.configured && cur.mode ? cur.mode : s.mode;
		port = String(cur?.endpointPort ?? s.defaultPort ?? 8443);
		endpointHost = cur?.endpointHost ?? s.hostIpv4 ?? '';
	});

	function go(n: number) {
		const url = new URL(page.url.href);
		url.searchParams.set('step', String(n));
		if (selected) url.searchParams.set('env', selected);
		void goto(url.pathname + url.search);
	}

	async function loadDetail() {
		if (!selected) return;
		try {
			detail = await call(
				api.GET('/environments/{envId}/gateway', { params: { path: { envId: selected } } })
			);
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	// Live progress of the pairing (step 3) and the heartbeat (steps 4 and 5).
	$effect(() => {
		if (step < 3 || !selected) return;
		void loadDetail();
		const t = setInterval(loadDetail, step === 3 ? 2000 : 10_000);
		return () => clearInterval(t);
	});

	// Step 4 starts the test by GateControl right away.
	$effect(() => {
		if (step === 4 && selected) void test();
	});

	async function test() {
		checking = true;
		try {
			detail = await call(
				api.POST('/environments/{envId}/gateway/check', { params: { path: { envId: selected } } })
			);
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			checking = false;
		}
	}

	async function pair() {
		if (!mode || busy) return;
		busy = true;
		failure = '';
		try {
			detail = await call(
				api.PUT('/environments/{envId}/gateway', {
					params: { path: { envId: selected } },
					body: {
						mode,
						endpointPort: Number(port) || 8443,
						endpointHost: mode === 'direct' ? endpointHost.trim() || undefined : undefined
					}
				})
			);
			go(3);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	const steps = $derived(detail?.steps.filter((s) => s.state !== 'skipped') ?? []);
	const stepsDone = $derived(steps.filter((s) => s.state === 'done').length);
	const checks = $derived(detail ? countedChecks(detail.checks) : []);
	const allOk = $derived(checks.length > 0 && checks.every((c) => c.state === 'ok'));
	const portNum = $derived(Number(port) || 8443);
	const latency = $derived(detail?.checks.find((c) => c.id === 'gc_to_gateway')?.latencyMs);

	function runtimeChip(h: Gateway): { label: string; cls: string } {
		switch (h.runtime) {
			case 'podman':
				return { label: 'Podman', cls: 'bg-[#f3eefc] text-[#5b21b6]' };
			case 'swarm':
				return { label: 'Swarm', cls: 'bg-chip-info text-[#075985]' };
			case 'kubernetes':
				return { label: 'Kubernetes', cls: 'bg-[#eef2ff] text-[#3730a3]' };
		}
		const kind: Record<string, string> = {
			tcp: 'TCP',
			agent: m.env_kind_agent(),
			socket: 'Socket',
			local: m.env_kind_local()
		};
		return { label: kind[h.kind ?? ''] ?? 'Docker', cls: 'bg-[#f1f3f7] text-[#344054]' };
	}
	function hostText(h: Gateway): string {
		if (!h.supported) return h.runtime === 'kubernetes' ? m.gc_wz_host_k8s() : m.gc_wz_host_swarm();
		const loc = location(h);
		const state = h.configured
			? m.gc_wz_host_has({ mode: modeLabel(h.mode) })
			: m.gc_wz_host_none();
		return loc ? `${loc}. ${state}` : state;
	}
	let locations = $state<Record<string, string>>({});
	$effect(() => {
		call(api.GET('/environments'))
			.then((list) => {
				locations = Object.fromEntries(list.map((e) => [e.id, e.location ?? '']));
			})
			.catch(() => {});
	});
	function location(h: Gateway): string {
		return (locations[h.environmentId] ?? '').replace(/\.$/, '');
	}
	function hostIp(h: Gateway): string {
		const s = suggestions[h.environmentId];
		return s?.hostIpv4 || s?.hostIpv6 || m.gc_wz_ip_none();
	}

	const reason = $derived.by(() => {
		if (!sug) return '';
		switch (sug.reason) {
			case 'same_host':
				return m.gc_wz_reason_same({ host: hostName });
			case 'public_ipv4':
				return m.gc_wz_reason_public({ host: hostName });
			default:
				return m.gc_wz_reason_none({ host: hostName });
		}
	});
	const flows: Record<GatewayMode, () => string> = {
		direct: () =>
			m.gc_wz_flow_direct({ target: `${endpointHost || m.gc_wz_flow_host()}:${portNum}` }),
		tunnel: () => m.gc_wz_flow_tunnel(),
		local: () => m.gc_wz_flow_local()
	};
	const modeText: Record<GatewayMode, () => string> = {
		direct: () => m.gc_wz_mode_direct_text(),
		tunnel: () => m.gc_wz_mode_tunnel_text(),
		local: () => m.gc_wz_mode_local_text()
	};

	const titles = $derived([
		m.gc_wz_s1_title(),
		m.gc_wz_s2_title(),
		m.gc_wz_s3_title(),
		m.gc_wz_s4_title(),
		m.gc_wz_s5_title()
	]);
	const subtitles = $derived([
		m.gc_wz_s1_sub(),
		sug ? m.gc_wz_s2_sub({ host: hostName, mode: modeLabel(sug.mode) }) : '',
		m.gc_wz_s3_sub(),
		allOk ? m.gc_wz_s4_sub_ok({ host: hostName }) : m.gc_wz_s4_sub(),
		detail?.gateway.state === 'running' ? m.gc_wz_s5_sub() : m.gc_wz_s5_sub_wait()
	]);
	const helpIds: HelpId[] = ['gc.host', 'gc.mode', 'gc.pairing', 'gc.test', 'gc.done'];
	const help = $derived.by(() => {
		const h = hostName || 'build-vm';
		const s = sug ? modeLabel(sug.mode) : modeLabel('direct');
		switch (step) {
			case 1:
				return {
					text: m.gc_wz_h1_text(),
					bullets: [m.gc_wz_h1_b1(), m.gc_wz_h1_b2()],
					q: m.gc_wz_h1_q(),
					a: m.gc_wz_h1_a({ host: h, mode: s })
				};
			case 2:
				return {
					text: m.gc_wz_h2_text({ gc: gcHost }),
					bullets: [m.gc_wz_h2_b1(), m.gc_wz_h2_b2()],
					q: m.gc_wz_h2_q(),
					a: m.gc_wz_h2_a()
				};
			case 3:
				return {
					text: m.gc_wz_h3_text(),
					bullets: [m.gc_wz_h3_b1(), m.gc_wz_h3_b2()],
					q: m.gc_wz_h3_q(),
					a: m.gc_wz_h3_a()
				};
			case 4:
				return {
					text: m.gc_wz_h4_text(),
					bullets: [m.gc_wz_h4_b1(), m.gc_wz_h4_b2()],
					q: latency !== undefined ? m.gc_wz_h4_q_ms({ ms: latency }) : m.gc_wz_h4_q(),
					a: m.gc_wz_h4_a()
				};
			default:
				return {
					text: m.gc_wz_h5_text({ host: h }),
					bullets: [m.gc_wz_h5_b1(), m.gc_wz_h5_b2()],
					q: m.gc_wz_h5_q(),
					a: m.gc_wz_h5_a()
				};
		}
	});
</script>

<svelte:head><title>{m.gc_wz_title()} · {m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-[18px]">
	<PageHeader title={m.gc_wz_title()} subtitle={m.gc_wz_subtitle()}>
		{#snippet actions()}
			<a href="/domains/gatecontrol" class="self-center text-sm font-semibold text-brand-blue">
				{m.common_cancel()}
			</a>
		{/snippet}
	</PageHeader>

	<DnsStepper
		current={step}
		labels={[m.gc_wz_l1(), m.gc_wz_l2(), m.gc_wz_l3(), m.gc_wz_l4(), m.gc_wz_l5()]}
	/>

	{#if failure}
		<p class="card p-4 text-sm text-danger-ink" role="alert">{failure}</p>
	{/if}

	{#if !conn && !failure}
		<div class="card p-6"><Spinner label={m.common_loading()} /></div>
	{:else if conn && !conn.connected}
		<div class="card flex flex-col items-start gap-3 p-6 text-sm">
			<p>{m.gc_wz_not_connected()}</p>
			<a href="/domains/gatecontrol" class="btn btn-primary">{m.gc_connect()}</a>
		</div>
	{:else if conn}
		<div class="grid items-start gap-4 @main-lg:grid-cols-[minmax(0,1fr)_330px]">
			<section class="card flex min-w-0 flex-col" aria-labelledby="wiz-title">
				<div class="flex flex-col gap-1 px-6 pt-5">
					<span class="text-xs font-semibold tracking-[.04em] text-ink-muted">
						{m.dns_step_of({ step: String(step), total: '5' })}
					</span>
					<h2 id="wiz-title" class="flex items-center gap-2 font-display text-[22px] font-bold">
						{titles[step - 1]}
						<HelpButton id={helpIds[step - 1] ?? 'gc.host'} label={titles[step - 1] ?? ''} />
					</h2>
					<p class="mt-0.5 text-sm leading-[1.6] text-ink-muted">{subtitles[step - 1]}</p>
				</div>

				<div class="flex flex-col gap-4 px-6 py-[18px]">
					{#if step === 1}
						<div class="grid gap-3 sm:grid-cols-2" role="radiogroup" aria-labelledby="wiz-title">
							{#each choices as h (h.environmentId)}
								{@const chip = runtimeChip(h)}
								{@const on = selected === h.environmentId}
								<label
									class="flex cursor-pointer flex-col gap-2 rounded-xl {on
										? 'border-2 border-brand-blue bg-[#f4f7fc] p-[15px]'
										: 'border border-line p-4 hover:border-line-strong'}"
								>
									<span class="flex items-center justify-between gap-2">
										<span class="flex items-center gap-2.5">
											<input
												type="radio"
												name="host"
												class="accent-brand-blue"
												value={h.environmentId}
												bind:group={selected}
												onchange={() => (mode = '')}
											/>
											<b class="text-[15px]">{h.environmentName}</b>
										</span>
										<span class="rounded-md px-2 py-0.5 text-xs whitespace-nowrap {chip.cls}">
											{chip.label}
										</span>
									</span>
									<span class="text-[13px] leading-[1.6] text-[#1f2937]">{hostText(h)}</span>
									<span class="text-xs text-ink-muted">
										{m.gc_wz_public_ip()}
										<span class="font-mono">{hostIp(h)}</span>
									</span>
								</label>
							{/each}
							{#each later as h (h.environmentId)}
								{@const chip = runtimeChip(h)}
								<label
									class="flex flex-col gap-2 rounded-xl border border-dashed border-line-strong bg-brand-light p-4 opacity-70"
								>
									<span class="flex items-center justify-between gap-2">
										<span class="flex items-center gap-2.5">
											<input type="radio" name="host" disabled />
											<b class="text-[15px]">{h.environmentName}</b>
										</span>
										<span class="rounded-md px-2 py-0.5 text-xs whitespace-nowrap {chip.cls}">
											{chip.label}
										</span>
									</span>
									<span class="text-[13px] leading-[1.6] text-[#1f2937]">{hostText(h)}</span>
									<span class="text-xs text-ink-muted">
										{m.gc_wz_public_ip()}
										<span class="font-mono">{hostIp(h)}</span>
									</span>
								</label>
							{/each}
						</div>
						{#if !choices.length}
							<p class="text-[13px] text-ink-muted">{m.gc_wz_no_hosts()}</p>
						{/if}
						{#if withGateway.length}
							<span class="text-[13px] text-ink-muted">
								{m.gc_wz_hosts_with({ hosts: withGateway.join(', ') })}
							</span>
						{/if}
					{:else if step === 2}
						{#if !sug}
							<Spinner label={m.common_loading()} />
						{:else}
							{#each ['direct', 'tunnel', 'local'] as const as md (md)}
								{@const possible = md !== 'local' || sug.localPossible}
								{@const on = mode === md}
								<label
									class="flex flex-col gap-2 rounded-xl {!possible
										? 'border border-dashed border-line-strong bg-brand-light p-4 opacity-70'
										: on
											? 'cursor-pointer border-2 border-brand-blue bg-[#f4f7fc] p-[15px]'
											: 'cursor-pointer border border-line p-4 hover:border-line-strong'}"
								>
									<span class="flex items-center justify-between gap-2">
										<span class="flex items-center gap-2.5">
											<input
												type="radio"
												name="mode"
												class="accent-brand-blue"
												value={md}
												disabled={!possible}
												bind:group={mode}
											/>
											<b class="text-[15px]">{modeLabel(md)}</b>
										</span>
										{#if sug.mode === md}
											<span
												class="rounded bg-chip-ok px-1.5 py-0.5 text-[11px] font-bold tracking-[.04em] text-success-ink"
											>
												{m.gc_wz_recommended()}
											</span>
										{/if}
									</span>
									<span class="text-[13px] leading-[1.6] text-[#1f2937]">{modeText[md]()}</span>
									<span
										class="overflow-x-auto rounded-md bg-brand-light px-2 py-1.5 font-mono text-xs whitespace-nowrap text-[#344054]"
									>
										{flows[md]()}
									</span>
									{#if sug.mode === md && reason}
										<span class="text-xs text-ink-muted">{reason}</span>
									{:else if !possible}
										<span class="text-xs text-ink-muted">
											{m.gc_wz_local_impossible({ host: hostName })}
										</span>
									{/if}
								</label>
							{/each}
							{#if mode === 'direct'}
								<div class="grid gap-3 sm:grid-cols-[160px_minmax(0,1fr)] sm:items-start">
									<label class="flex flex-col gap-1.5">
										<span class="text-xs font-semibold text-ink-muted">{m.gc_wz_port()}</span>
										<input class="input h-10" bind:value={port} inputmode="numeric" />
									</label>
									<span class="text-xs leading-normal text-ink-muted sm:pt-6">
										{m.gc_wz_port_hint()}
									</span>
								</div>
								{#if !sug.hostIpv4}
									<label class="flex flex-col gap-1.5 sm:w-1/2">
										<span class="text-xs font-semibold text-ink-muted">{m.gc_wz_endpoint()}</span>
										<input
											class="input h-10 font-mono text-[13px]"
											bind:value={endpointHost}
											placeholder="198.51.100.44"
										/>
										<span class="text-xs text-ink-muted">{m.gc_wz_endpoint_hint()}</span>
									</label>
								{/if}
							{/if}
						{/if}
					{:else if step === 3}
						{#if !detail}
							<Spinner label={m.common_loading()} />
						{:else}
							<section class="overflow-hidden rounded-[10px] border border-line">
								<h3 class="border-b border-line bg-brand-light px-3.5 py-2.5 text-xs font-semibold">
									{m.gc_wz_auto_pairing()}
								</h3>
								<PairingSteps {detail} {installation} {image} />
							</section>
							{#if detail.firewall.length}
								<div class="flex flex-col gap-2">
									<b class="text-sm">
										{m.gc_fw_title({ port: detail.gateway.endpointPort ?? 8443 })}
									</b>
									<div class="overflow-hidden rounded-[10px]">
										<div
											class="flex items-center justify-between gap-2 bg-nav-raised px-3 py-2 text-xs text-nav-ink"
										>
											<span>{m.gc_fw_where({ host: hostName })}</span>
											<DnsCopy
												text={detail.firewall.join('\n')}
												class="h-[26px] rounded-md border border-nav-accent-line px-2.5 text-xs font-semibold text-[#e2e8f0]"
											/>
										</div>
										<pre
											class="overflow-x-auto bg-term-bar px-3.5 py-2.5 font-mono text-[13px] leading-[1.8] text-[#e2e8f0]">{detail.firewall.join(
												'\n'
											)}</pre>
									</div>
									<span class="text-xs text-ink-muted">{m.gc_fw_note()}</span>
								</div>
							{/if}
							<details class="text-[13px]">
								<summary class="cursor-pointer font-semibold">{m.gc_wz_manual()}</summary>
								<p class="mt-2 leading-relaxed text-ink-muted">{m.gc_wz_manual_text()}</p>
							</details>
						{/if}
					{:else if step === 4}
						{#if !detail}
							<Spinner label={m.common_loading()} />
						{:else}
							<GatewayChecks {detail} gcUrl={conn.url ?? ''} extended={!!conn.extended} />
							<div class="grid gap-3 sm:grid-cols-3">
								<div
									class="flex flex-col gap-1 rounded-[10px] border border-line-soft bg-brand-light px-3 py-2.5"
								>
									<span class="text-xs text-ink-muted">{m.gcb_col_mode()}</span>
									<span class="flex items-center gap-1.5 text-base font-bold">
										<ModeChip mode={detail.gateway.mode} />
										{detail.gateway.mode === 'direct'
											? `mTLS :${detail.gateway.endpointPort ?? 8443}`
											: detail.gateway.mode === 'local'
												? 'con10er-gc'
												: 'WireGuard'}
									</span>
								</div>
								<div
									class="flex flex-col gap-1 rounded-[10px] border border-line-soft bg-brand-light px-3 py-2.5"
								>
									<span class="text-xs text-ink-muted">{m.gc_wz_gw_version()}</span>
									<span class="font-mono text-sm font-bold">{detail.gateway.version ?? '–'}</span>
								</div>
								<div
									class="flex flex-col gap-1 rounded-[10px] border border-line-soft bg-brand-light px-3 py-2.5"
								>
									<span class="text-xs text-ink-muted">{m.gc_wz_last_heartbeat()}</span>
									<span class="text-base font-bold">{ago(detail.gateway.lastSeen)}</span>
								</div>
							</div>
						{/if}
					{:else if detail}
						{@const g = detail.gateway}
						<div
							class="flex items-center gap-3 rounded-[10px] border px-[22px] py-4 {g.state ===
							'running'
								? 'border-[#99e6d8] bg-chip-ok text-success-ink'
								: 'border-[#f6ddb0] bg-[#fffaf0] text-[#92400e]'}"
						>
							<CircleCheck class="size-5 flex-none" aria-hidden="true" />
							<b class="text-[15px]">
								{g.state === 'running'
									? m.gc_wz_done_banner({ host: hostName })
									: m.gc_wz_done_wait({ host: hostName })}
							</b>
						</div>
						<dl class="grid grid-cols-[150px_minmax(0,1fr)] gap-x-3 gap-y-2.5 text-sm">
							<dt class="text-ink-muted">{m.gc_col_host()}</dt>
							<dd>{hostName}{g.endpointHost ? ` · ${g.endpointHost}` : ''}</dd>
							<dt class="text-ink-muted">{m.gcb_col_mode()}</dt>
							<dd>
								{g.mode === 'direct'
									? m.gc_wz_done_mode_direct({ port: g.endpointPort ?? 8443 })
									: modeLabel(g.mode)}
							</dd>
							<dt class="text-ink-muted">GateControl</dt>
							<dd>{gcHost} · <span class="font-mono text-xs">{gcIp}</span></dd>
							<dt class="text-ink-muted">{m.gc_wz_done_in_gc()}</dt>
							<dd>
								„{hostName}“ · {m.gc_wz_done_managed()}
								{#if detail.gatecontrolUiUrl}
									<a
										href={detail.gatecontrolUiUrl}
										target="_blank"
										rel="noopener noreferrer"
										class="font-semibold text-brand-blue"
									>
										{m.gc_open()}
									</a>
								{/if}
							</dd>
							<dt class="text-ink-muted">{m.gcb_col_routes()}</dt>
							<dd>{g.routes ? String(g.routes) : m.gc_wz_done_no_routes()}</dd>
						</dl>
						<div class="flex flex-col gap-1.5 rounded-[10px] border border-line px-3.5 py-3">
							<b class="text-sm">{m.gc_wz_next_title()}</b>
							<p class="text-[13px] leading-[1.65]">
								{m.gc_wz_next_text({ host: hostName })}
								<span class="font-mono text-xs">({gcIp})</span>{m.gc_wz_next_text2({
									host: hostName
								})}
							</p>
						</div>
					{/if}
				</div>

				<div
					class="flex flex-wrap items-center gap-2 rounded-b-xl border-t border-line bg-brand-light px-6 py-4"
				>
					{#if step === 1}
						<span class="flex-1"></span>
						<button
							type="button"
							class="btn btn-primary"
							disabled={!selected}
							onclick={() => go(2)}
						>
							{m.gc_wz_next_mode()}
						</button>
					{:else if step === 5}
						<a href="/domains/gatecontrol" class="text-sm font-semibold text-brand-blue">
							{m.gc_wz_to_overview()}
						</a>
						<span class="flex-1"></span>
						<a href="/stacks" class="btn btn-primary">{m.gc_wz_assign()}</a>
					{:else}
						<button type="button" class="btn btn-ghost" onclick={() => go(step - 1)}>
							{m.dns_back()}
						</button>
						<span class="flex-1"></span>
						{#if step === 2}
							<button
								type="button"
								class="btn btn-primary"
								disabled={busy || !mode || (mode === 'direct' && !endpointHost.trim())}
								onclick={pair}
							>
								{m.gc_wz_next_pair()}
							</button>
						{:else if step === 3}
							<span class="text-[13px] text-ink-muted">
								{m.gc_wz_steps_done({ done: stepsDone, total: steps.length })}
							</span>
							<button
								type="button"
								class="btn btn-primary"
								disabled={!steps.length || stepsDone < steps.length}
								onclick={() => go(4)}
							>
								{m.dns_next()}
							</button>
						{:else}
							<button type="button" class="btn btn-neutral" disabled={checking} onclick={test}>
								{m.gc_retest()}
							</button>
							<button type="button" class="btn btn-primary" onclick={() => go(5)}>
								{m.dns_next()}
							</button>
						{/if}
					{/if}
				</div>
			</section>

			<DnsHelpAside
				text={help.text}
				bullets={help.bullets}
				handbook={step === 2 ? gcHandbook.modes : gcHandbook.gateway}
				handbookLabel={m.gc_wz_handbook()}
				question={help.q}
				answer={help.a}
				prompt={`${help.q} (${m.gc_wz_prompt_context({ host: hostName || '–', step: titles[step - 1] ?? '' })})`}
			/>
		</div>
	{/if}
</div>
