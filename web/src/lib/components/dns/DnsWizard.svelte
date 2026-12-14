<script module lang="ts">
	import { m as msg } from '#lib/i18n.ts';

	/** Instructions per provider for the delegation (three steps each). */
	export function provStep(p: string, n: number, v: Record<string, string>): string {
		type Fn = (v: Record<string, string>) => string;
		const t = {
			hetzner: [msg.dns_prov_hetzner_1, msg.dns_prov_hetzner_2, msg.dns_prov_hetzner_3],
			inwx: [msg.dns_prov_inwx_1, msg.dns_prov_inwx_2, msg.dns_prov_inwx_3],
			ionos: [msg.dns_prov_ionos_1, msg.dns_prov_ionos_2, msg.dns_prov_ionos_3],
			cloudflare: [msg.dns_prov_cf_1, msg.dns_prov_cf_2, msg.dns_prov_cf_3],
			strato: [msg.dns_prov_strato_1, msg.dns_prov_strato_2, msg.dns_prov_strato_3],
			other: [msg.dns_prov_other_1, msg.dns_prov_other_2, msg.dns_prov_other_3]
		} as unknown as Record<string, Fn[]>;
		const list = t[p] ?? t.other ?? [];
		return list[n - 1]?.(v) ?? '';
	}
</script>

<script lang="ts">
	import { Check, Info, LoaderCircle, X } from '@lucide/svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import HelpButton from '#lib/components/HelpButton.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import DnsCodeBlock from './DnsCodeBlock.svelte';
	import DnsCopy from './DnsCopy.svelte';
	import DnsHelpAside from './DnsHelpAside.svelte';
	import DnsLiveGrid from './DnsLiveGrid.svelte';
	import DnsRich from './DnsRich.svelte';
	import DnsStepper from './DnsStepper.svelte';
	import DnsWayCards from './DnsWayCards.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		bindExample,
		clock,
		delegationRecords,
		loadZone,
		parentOf,
		patchZone,
		rowState,
		runCheck,
		staleTTL,
		type DnsCheckItem,
		type DnsRecordList,
		type DnsServerStatus,
		type DnsZone,
		type DnsZoneCheck
	} from '#lib/dns.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatRelative, m } from '#lib/i18n.ts';

	/** Guided setup of a zone with CON10ER as its DNS server (6 steps, M28). */

	const step = $derived(
		Math.min(6, Math.max(1, Number(page.url.searchParams.get('step') ?? 1) || 1))
	);
	const zoneId = $derived(page.url.searchParams.get('zone') ?? '');

	let server = $state<DnsServerStatus | undefined>();
	let zone = $state<DnsZone | undefined>();
	let busy = $state(false);
	let way = $state<'provider' | 'authoritative'>('authoritative');

	// Step 2
	let whole = $state(false);
	let label = $state('apps');
	let domain = $state('');

	// Step 3, 4, 5, 6
	let prereq = $state<DnsZoneCheck | undefined>();
	let delegation = $state<DnsZoneCheck | undefined>();
	let transfer = $state<DnsZoneCheck | undefined>();
	let final = $state<DnsZoneCheck | undefined>();
	let records = $state<DnsRecordList | undefined>();
	let checking = $state(false);
	let nextIn = $state(0);
	let fwTab = $state('ufw');
	let provTab = $state('hetzner');
	let secondary = $state<'connect' | 'later'>('connect');
	let ns2 = $state('');
	let ns2ips = $state('');
	let tsig = $state(true);
	let tsigSecret = $state('');

	$effect(() => {
		void call(api.GET('/dns/server'))
			.then((s) => (server = s))
			.catch(() => {});
	});

	$effect(() => {
		const id = zoneId;
		if (!id) {
			zone = undefined;
			return;
		}
		void loadZone(id)
			.then((z) => {
				zone = z;
				const p = parentOf(z.name);
				if (!domain) {
					whole = z.name.split('.').length <= 2;
					label = whole ? 'apps' : (z.name.split('.')[0] ?? 'apps');
					domain = whole ? z.name : p;
				}
				if (!ns2) ns2 = z.secondaryName ?? `ns2.${z.name}`;
				if (!ns2ips) ns2ips = z.secondaryIps.join(', ');
				tsig = z.transferTsig;
				if (z.secondaryIps.length) secondary = 'connect';
			})
			.catch((err) => toasts.error(errorMessage(err)));
	});

	function go(n: number, id = zoneId) {
		const url = new URL(page.url.href);
		url.searchParams.set('step', String(n));
		if (id) url.searchParams.set('zone', id);
		void goto(url.pathname + url.search);
	}

	const zoneName = $derived(
		zone?.name ??
			(whole
				? domain.trim().toLowerCase()
				: `${label.trim().toLowerCase()}.${domain.trim().toLowerCase()}`)
	);
	const parent = $derived(zone?.parentZone ?? parentOf(zoneName));
	const host = $derived(server?.host ?? 'server');

	async function createZone() {
		busy = true;
		try {
			const name = zoneName.replace(/\.$/, '');
			if (zone && zone.name === name) {
				go(3, zone.id);
				return;
			}
			if (zone && zone.state === 'setup') {
				await call(api.DELETE('/dns/zones/{zoneId}', { params: { path: { zoneId: zone.id } } }));
			}
			const z = await call(api.POST('/dns/zones', { body: { name, mode: 'authoritative' } }));
			zone = z;
			go(3, z.id);
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	// Live checks: prerequisites every 10 s on step 3, delegation every 30 s on step 4.
	$effect(() => {
		const s = step;
		const id = zone?.id;
		if (!id || (s !== 3 && s !== 4 && s !== 6)) return;
		const every = s === 3 ? 10 : s === 4 ? 30 : 0;
		let stop = false;
		let left = 0;
		const run = async () => {
			checking = true;
			try {
				if (s === 3) prereq = await runCheck(id, 'prerequisites');
				else if (s === 4) delegation = await runCheck(id, 'delegation');
				else {
					final = await runCheck(id, 'final');
					records = await call(
						api.GET('/dns/zones/{zoneId}/records', { params: { path: { zoneId: id } } })
					);
				}
			} catch (err) {
				if (!stop) toasts.error(errorMessage(err));
			} finally {
				checking = false;
				left = every;
			}
		};
		void run();
		if (!every) return () => (stop = true);
		const t = setInterval(() => {
			if (checking || document.hidden) return;
			left -= 1;
			nextIn = Math.max(0, left);
			if (left <= 0) void run();
		}, 1000);
		return () => {
			stop = true;
			clearInterval(t);
		};
	});

	const item = (c: DnsZoneCheck | undefined, id: string) => c?.items.find((i) => i.id === id);
	const udpOk = $derived(item(prereq, 'udp')?.state === 'ok');
	const tcpOk = $derived(item(prereq, 'tcp')?.state === 'ok');
	const doneRows = $derived(delegation?.rows.filter((r) => rowState(r) === 'done').length ?? 0);
	const stale = $derived.by(() => {
		const rows = (delegation?.rows ?? []).filter((r) => rowState(r) !== 'done' && r.staleUntil);
		if (!rows.length) return undefined;
		const r = rows.reduce((a, b) => ((a.staleUntil ?? '') > (b.staleUntil ?? '') ? a : b));
		return {
			name: r.name.replace('.' + parent, ''),
			ttl: staleTTL(r),
			until: clock(r.staleUntil),
			negative: !r.cells.some((c) => c.state === 'different')
		};
	});

	function prereqText(i: DnsCheckItem | undefined, id: string): { title: string; detail: string } {
		const values = i?.values?.join(' und ') ?? '';
		switch (id) {
			case 'public_ip':
				return {
					title: i?.state === 'error' ? m.dns_pre_ip_missing() : m.dns_pre_ip(),
					detail:
						i?.state === 'error'
							? m.dns_pre_ip_missing_detail()
							: `${i?.server ?? host}: ${values}, ${i?.detail === 'nat' ? m.dns_pre_nat() : m.dns_pre_no_nat()}`
				};
			case 'listener':
				return {
					title: i?.state === 'ok' ? m.dns_pre_listener() : m.dns_pre_listener_bad(),
					detail:
						i?.state === 'ok'
							? m.dns_pre_listener_detail({ addrs: i.values?.join(', ') ?? '' })
							: i?.detail === 'disabled'
								? m.dns_pre_listener_disabled()
								: i?.detail === 'not_started'
									? m.dns_pre_listener_pending()
									: m.dns_pre_listener_error({ error: i?.detail ?? '' })
				};
			default: {
				const proto = id === 'udp' ? 'UDP' : 'TCP';
				let detail = '';
				if (i?.detail === 'no_public_ip') detail = m.dns_pre_wait_ip();
				else if (!i || i.state === 'pending') detail = m.dns_pre_pending();
				else if (i.method === 'resolver')
					detail =
						i.state === 'ok'
							? m.dns_pre_resolver_ok({ servers: i.server ?? '', ms: String(i.ms ?? 0) })
							: m.dns_pre_resolver_bad({ servers: i.server ?? '' });
				else
					detail =
						i.state === 'ok'
							? m.dns_pre_self_ok({ addr: i.server ?? '', ms: String(i.ms ?? 0) })
							: m.dns_pre_self_bad({ addr: i.server ?? '', error: i.detail ?? '' });
				return { title: m.dns_pre_port({ proto }), detail };
			}
		}
	}

	function stateLabel(s: string | undefined): string {
		switch (s) {
			case 'ok':
				return m.dns_ok();
			case 'warning':
				return m.dns_warning();
			case 'error':
				return m.dns_blocked_short();
			default:
				return m.dns_checking();
		}
	}

	const firewall = $derived<Record<string, string>>({
		ufw: 'ufw allow 53/udp\nufw allow 53/tcp',
		iptables:
			'iptables -A INPUT -p udp --dport 53 -j ACCEPT\niptables -A INPUT -p tcp --dport 53 -j ACCEPT\nip6tables -A INPUT -p udp --dport 53 -j ACCEPT\nip6tables -A INPUT -p tcp --dport 53 -j ACCEPT',
		hcloud:
			'hcloud firewall add-rule <firewall> --direction in --protocol udp --port 53 \\\n  --source-ips 0.0.0.0/0 --source-ips ::/0\nhcloud firewall add-rule <firewall> --direction in --protocol tcp --port 53 \\\n  --source-ips 0.0.0.0/0 --source-ips ::/0',
		docker:
			'# docker run: Port 53 veröffentlichen\n-p 53:53/udp -p 53:53/tcp --cap-add NET_BIND_SERVICE\n# docker-compose.yml\nports:\n  - "53:53/udp"\n  - "53:53/tcp"'
	});

	// Step 4 enters ns1 only; the second name server follows in step 5.
	const recs = $derived(
		zone
			? delegationRecords({
					...zone,
					nameservers: zone.nameservers.slice(0, 1),
					secondaryIps: [],
					secondaryName: undefined
				})
			: []
	);
	const allRecs = $derived(recs.map((r) => `${r.name} ${r.type} ${r.value}`).join('\n'));

	const providerTabs = ['hetzner', 'inwx', 'ionos', 'cloudflare', 'strato', 'other'];
	function provLabel(p: string): string {
		return (
			{
				hetzner: 'Hetzner',
				inwx: 'INWX',
				ionos: 'IONOS',
				cloudflare: 'Cloudflare',
				strato: 'Strato'
			}[p] ?? m.dns_provider_other()
		);
	}
	/** Names of menus and buttons in the providers' interfaces. */
	function provUi(p: string): Record<string, string> {
		const ui: Record<string, Record<string, string>> = {
			hetzner: { console: 'DNS Console', add: 'Add record' },
			inwx: { menu: 'Nameserver' },
			ionos: { menu: 'Domains & SSL', dns: 'DNS' },
			cloudflare: { menu: 'DNS › Records', add: 'Add record', dnsonly: 'DNS only' },
			strato: { menu: 'Domains › Domainverwaltung' }
		};
		return ui[p] ?? {};
	}
	const relNs = $derived(recs.find((r) => r.type === 'NS')?.name ?? 'apps');
	const glueName = $derived(
		recs.find((r) => r.type === 'A' || r.type === 'AAAA')?.name ?? 'ns1.apps'
	);
	const nsTarget = $derived(recs.find((r) => r.type === 'NS')?.value ?? '');

	async function applyDelegation() {
		if (!zone) return;
		busy = true;
		try {
			await call(
				api.POST('/dns/zones/{zoneId}/delegation-apply', { params: { path: { zoneId: zone.id } } })
			);
			toasts.success(m.dns_apply_done());
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function saveSecondary(): Promise<boolean> {
		if (!zone) return false;
		try {
			const ips = secondary === 'connect' ? ns2ips.split(/[\s,]+/).filter(Boolean) : [];
			zone = await patchZone(zone.id, {
				secondaryName: secondary === 'connect' ? ns2.trim() : '',
				secondaryIps: ips,
				transferTsig: tsig
			});
			return true;
		} catch (err) {
			toasts.error(errorMessage(err));
			return false;
		}
	}

	async function testTransfer() {
		if (!zone || !(await saveSecondary())) return;
		busy = true;
		try {
			transfer = await runCheck(zone.id, 'transfer');
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function revealKey() {
		if (!zone) return;
		try {
			const k = await call(
				api.POST('/dns/zones/{zoneId}/tsig-key', {
					params: { path: { zoneId: zone.id } },
					body: { purpose: 'transfer' }
				})
			);
			tsigSecret = k.secret;
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	async function finish() {
		if (!zone) return;
		busy = true;
		try {
			await patchZone(zone.id, { state: 'active' });
			toasts.success(m.dns_finished_toast({ zone: zone.name }));
			void goto('/domains/dns');
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const transferIp = $derived(item(transfer, 'transfer'));
	const serials = $derived(transfer?.items.filter((i) => i.id === 'serial') ?? []);
	const projectRecs = $derived((records?.records ?? []).filter((r) => r.source === 'project'));
	const finalOk = $derived(final?.items.filter((i) => i.state === 'ok').length ?? 0);

	function finalValue(i: DnsCheckItem): string {
		if (i.id === 'axfr' && i.detail === 'no_public_ip') return m.dns_axfr_no_ip();
		if (!i.values?.length && i.id !== 'axfr') return i.detail || m.dns_no_answer();
		if (i.id === 'axfr')
			return i.detail === 'refused'
				? m.dns_axfr_refused()
				: i.detail === 'open'
					? m.dns_axfr_open()
					: (i.detail ?? '');
		if (i.id === 'soa' && i.values?.length === 2) return `${i.values[0]} · Serial ${i.values[1]}`;
		if (i.type === 'TXT') return (i.values ?? []).map((v) => `„${v}“`).join(' ');
		if (i.id === 'ns') return (i.values ?? []).map((v) => v.split('.')[0]).join(' + ');
		return (i.values ?? []).join(', ') || (i.detail ?? '–');
	}

	const help = $derived(
		[
			{
				text: m.dns_h1_text(),
				bullets: [m.dns_h1_b1(), m.dns_h1_b2()],
				ref: 'dns/weg-waehlen',
				q: m.dns_q1(),
				a: m.dns_a1()
			},
			{
				text: m.dns_h2_text(),
				bullets: [m.dns_h2_b1(), m.dns_h2_b2()],
				ref: 'dns/delegation#subdomain',
				q: m.dns_q2({ domain: domain || 'example.de' }),
				a: m.dns_a2({ zone: `apps.${domain || 'example.de'}` })
			},
			{
				text: m.dns_h3_text({ zone: zoneName }),
				bullets: [m.dns_h3_b1(), m.dns_h3_b2()],
				ref: 'dns/dns-server#port-53',
				q: m.dns_q3(),
				a: m.dns_a3()
			},
			{
				text: m.dns_h4_text({ zone: zoneName, parent }),
				bullets: [m.dns_h4_b1(), m.dns_h4_b2()],
				ref: 'dns/dns-server#anbieter',
				q: m.dns_q4({ provider: provLabel(provTab) }),
				a: m.dns_a4({ glue: glueName, parent })
			},
			{
				text: m.dns_h5_text(),
				bullets: [m.dns_h5_b1(), m.dns_h5_b2()],
				ref: 'dns/zweiter-nameserver',
				q: m.dns_q5(),
				a: m.dns_a5()
			},
			{
				text: m.dns_h6_text(),
				bullets: [m.dns_h6_b1(), m.dns_h6_b2()],
				ref: 'dns/dns-server#test',
				q: m.dns_q6(),
				a: m.dns_a6({ zone: zoneName })
			}
		][step - 1] ?? {
			text: '',
			bullets: [],
			ref: 'dns/dns-server',
			q: '',
			a: ''
		}
	);
	const helpIds = [
		'dns.way',
		'dns.zone',
		'dns.prerequisites',
		'dns.provider',
		'dns.secondary',
		'dns.test'
	] as const;
	const titles = $derived([
		m.dns_s1_title(),
		m.dns_s2_title(),
		m.dns_s3_title(),
		m.dns_s4_title(),
		m.dns_s5_title(),
		m.dns_s6_title()
	]);
	const subtitles = $derived([
		m.dns_s1_sub(),
		m.dns_s2_sub(),
		m.dns_s3_sub(),
		m.dns_s4_sub({ parent }),
		m.dns_s5_sub(),
		m.dns_s6_sub()
	]);
</script>

<div class="flex flex-col gap-[18px]">
	<div class="flex flex-wrap items-end justify-between gap-4">
		<div>
			<h1 class="font-display text-[28px] leading-tight font-bold">{m.dns_wizard_title()}</h1>
			<p class="mt-1.5 text-sm text-ink-muted">{m.dns_wizard_subtitle()}</p>
		</div>
		<a href="/domains/dns" class="self-center text-sm font-semibold text-brand-blue">
			{m.dns_cancel()}
		</a>
	</div>

	<DnsStepper
		current={step}
		labels={[m.dns_st1(), m.dns_st2(), m.dns_st3(), m.dns_st4(), m.dns_st5(), m.dns_st6()]}
	/>

	<div class="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_330px]">
		<section class="card flex min-w-0 flex-col" aria-labelledby="wiz-title">
			<div class="flex flex-col gap-1 px-6 pt-5">
				<span class="text-xs font-semibold tracking-[.04em] text-ink-muted">
					{m.dns_step_of({ step: String(step), total: '6' })}
				</span>
				<h2 id="wiz-title" class="flex items-center gap-2 font-display text-[22px] font-bold">
					{titles[step - 1]}
					<HelpButton id={helpIds[step - 1] ?? 'dns.way'} label={titles[step - 1] ?? ''} />
				</h2>
				<p class="mt-0.5 text-sm leading-[1.6] text-ink-muted">{subtitles[step - 1]}</p>
			</div>

			<div class="flex flex-col gap-4 px-6 py-[18px]">
				{#if step === 1}
					<DnsWayCards name="way" large value={way} onchange={(w) => (way = w)} />
					{#if server}
						<div
							class="flex items-start gap-2.5 rounded-[10px] border border-chip-info-line bg-chip-info px-3.5 py-3 text-[13px] leading-[1.55]"
						>
							<Info class="mt-0.5 size-4 flex-none text-[#075985]" aria-hidden="true" />
							<span>
								<b>{m.dns_why_title()}</b>
								{#if server.publicIpv4 && !server.natSuspected}
									{m.dns_why_public({
										host,
										ip: server.publicIpv4,
										stacks: String(shellData.counts.stacks ?? 0)
									})}
								{:else if server.publicIpv4}
									{m.dns_why_nat({ ip: server.publicIpv4 })}
								{:else}
									{m.dns_why_unknown()}
								{/if}
							</span>
						</div>
					{/if}
					<span class="text-[13px] text-ink-muted">{m.dns_change_later()}</span>
				{:else if step === 2}
					<label
						class="flex cursor-pointer flex-col gap-2 rounded-xl {!whole
							? 'border-2 border-brand-blue p-[15px]'
							: 'border border-line p-4'}"
					>
						<span class="flex items-center gap-2.5">
							<input
								type="radio"
								name="zone-kind"
								checked={!whole}
								onchange={() => (whole = false)}
								class="accent-brand-blue"
							/><b class="text-[15px]">{m.dns_sub_title()}</b>
						</span>
						<span class="text-[13px] leading-[1.6] text-[#1f2937]">{m.dns_sub_text()}</span>
						<span class="flex overflow-hidden rounded-lg border-2 border-brand-blue/80">
							<input
								class="w-36 border-0 border-r border-line px-3 py-2.5 font-mono text-[15px] outline-none"
								aria-label={m.dns_sub_label()}
								bind:value={label}
								disabled={whole}
							/>
							<span class="flex flex-1 items-center bg-white font-mono text-[15px]">
								<span class="pl-3 text-ink-muted">.</span><input
									class="w-full border-0 py-2.5 pr-3 font-mono text-[15px] outline-none"
									aria-label={m.dns_domain_label()}
									placeholder="example.de"
									bind:value={domain}
								/>
							</span>
						</span>
						<span class="text-xs text-ink-muted">
							<DnsRich
								render={(v) =>
									m.dns_sub_hint({ example: v.example ?? '', domain: domain || 'example.de' })}
								values={{ example: `grafana.${label || 'apps'}.${domain || 'example.de'}` }}
								mono={['example']}
							/>
						</span>
						<span
							class="self-start rounded-md bg-chip-ok px-2 py-0.5 text-[11px] font-bold tracking-[.04em] text-success-ink"
						>
							{m.dns_recommended()}
						</span>
					</label>
					<label
						class="flex cursor-pointer flex-col gap-2 rounded-xl {whole
							? 'border-2 border-brand-blue p-[15px]'
							: 'border border-line p-4'}"
					>
						<span class="flex items-center gap-2.5">
							<input
								type="radio"
								name="zone-kind"
								checked={whole}
								onchange={() => (whole = true)}
								class="accent-brand-blue"
							/><b class="text-[15px]">{m.dns_whole_title()}</b>
						</span>
						<span class="text-[13px] leading-[1.6] text-[#1f2937]">
							{m.dns_whole_text({ domain: domain || 'example.de' })}
						</span>
						<span
							class="flex gap-2 rounded-lg border border-status-warning/50 bg-[#fffbeb] px-3 py-2.5 text-[12.5px] leading-[1.55] text-warning-ink"
						>
							<b>{m.dns_attention()}</b>
							<span>{m.dns_whole_warning({ domain: domain || 'example.de' })}</span>
						</span>
					</label>
				{:else if step === 3}
					<div class="overflow-hidden rounded-[10px] border border-line">
						<div
							class="flex items-center justify-between gap-2 border-b border-line bg-brand-light px-3.5 py-2.5 text-xs font-semibold text-ink-muted"
						>
							<span>
								{item(prereq, 'udp')?.method === 'resolver'
									? m.dns_pre_head_resolver()
									: m.dns_pre_head_self()}
							</span>
							<span class="font-medium">{m.dns_every({ s: '10' })}</span>
						</div>
						<ul>
							{#each ['public_ip', 'listener', 'udp', 'tcp'] as id (id)}
								{@const it = item(prereq, id)}
								{@const t = prereqText(it, id)}
								<li
									class="flex items-center gap-3 border-b border-line-soft px-3.5 py-3 last:border-0"
								>
									<span class="grid size-5 flex-none place-items-center">
										{#if !it || it.state === 'pending' || (checking && !it)}
											<LoaderCircle
												class="size-4 animate-spin text-brand-blue"
												aria-hidden="true"
											/>
										{:else if it.state === 'ok'}
											<span
												class="grid size-5 place-items-center rounded-full bg-chip-ok text-success-ink"
											>
												<Check class="size-3" strokeWidth={3} aria-hidden="true" />
											</span>
										{:else}
											<span
												class="grid size-5 place-items-center rounded-full bg-chip-error text-danger-ink"
											>
												<X class="size-3" strokeWidth={3} aria-hidden="true" />
											</span>
										{/if}
									</span>
									<span class="min-w-0 flex-1">
										<b class="block text-sm">{t.title}</b>
										<span class="block text-xs text-ink-muted">{t.detail}</span>
									</span>
									<span
										class="flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap {it?.state ===
										'ok'
											? 'text-success-ink'
											: it?.state === 'error'
												? 'text-danger-ink'
												: it?.state === 'warning'
													? 'text-warning-ink'
													: 'text-brand-blue'}"
									>
										<span
											class="size-[7px] rounded-full {it?.state === 'ok'
												? 'bg-dot-ok'
												: it?.state === 'error'
													? 'bg-status-danger'
													: it?.state === 'warning'
														? 'bg-status-warning'
														: 'bg-brand-blue'}"
											aria-hidden="true"
										></span>{stateLabel(it?.state)}
									</span>
								</li>
							{/each}
						</ul>
					</div>
					{#if item(prereq, 'udp')?.method === 'self'}
						<p class="text-xs text-ink-muted">{m.dns_pre_self_note()}</p>
					{/if}
					<h3 class="text-sm font-semibold">{m.dns_fw_title()}</h3>
					<div class="flex gap-1 border-b border-line" role="tablist" aria-label={m.dns_fw_title()}>
						{#each [['ufw', 'ufw'], ['iptables', 'iptables'], ['hcloud', 'Hetzner Cloud Firewall'], ['docker', 'Docker']] as [id, lab] (id)}
							<button
								type="button"
								role="tab"
								aria-selected={fwTab === id}
								class="px-3 py-2 text-[13px] {fwTab === id
									? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
									: 'text-ink-muted'}"
								onclick={() => (fwTab = id ?? 'ufw')}
							>
								{lab}
							</button>
						{/each}
					</div>
					<DnsCodeBlock text={firewall[fwTab] ?? ''}>
						{#snippet head()}{fwTab === 'hcloud'
								? m.dns_fw_head_cloud()
								: fwTab === 'docker'
									? m.dns_fw_head_docker()
									: m.dns_fw_head({ host })}{/snippet}
					</DnsCodeBlock>
					<p class="text-xs leading-[1.55] text-ink-muted">{m.dns_fw_note()}</p>
				{:else if step === 4}
					<div class="overflow-hidden rounded-[10px] border border-line">
						<table class="w-full text-[13px]">
							<thead>
								<tr class="text-left text-xs font-semibold text-ink-muted">
									<th class="border-b border-line px-3.5 py-2.5">{m.dns_col_type()}</th>
									<th class="border-b border-line px-3.5 py-2.5">{m.dns_col_name()}</th>
									<th class="border-b border-line px-3.5 py-2.5">{m.dns_col_value()}</th>
									<th class="border-b border-line px-3.5 py-2.5">TTL</th>
									<th class="border-b border-line px-3.5 py-2 text-right">
										<DnsCopy text={allRecs} label={m.dns_copy_all()} />
									</th>
								</tr>
							</thead>
							<tbody>
								{#each recs as r (r.type + r.name + r.value)}
									<tr class="border-b border-line-soft last:border-0">
										<td class="px-3.5 py-3 font-bold">{r.type}</td>
										<td class="px-3.5 py-3 font-mono text-xs">{r.name}</td>
										<td class="px-3.5 py-3 font-mono text-xs">{r.value}</td>
										<td class="px-3.5 py-3 text-xs text-ink-muted">300</td>
										<td class="px-3.5 py-2 text-right"><DnsCopy text={r.value} /></td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
					<p class="-mt-1 text-xs leading-[1.5] text-ink-muted">{m.dns_glue_note()}</p>
					<h3 class="text-sm font-semibold">{m.dns_prov_title()}</h3>
					<div
						class="flex gap-1 border-b border-line"
						role="tablist"
						aria-label={m.dns_prov_title()}
					>
						{#each providerTabs as p (p)}
							<button
								type="button"
								role="tab"
								aria-selected={provTab === p}
								class="px-3 py-2 text-[13px] {provTab === p
									? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
									: 'text-ink-muted'}"
								onclick={() => (provTab = p)}
							>
								{provLabel(p)}
							</button>
						{/each}
					</div>
					<ol class="list-decimal pl-5 text-[13.5px] leading-[1.75]">
						{#each [1, 2, 3] as n (n)}
							<li>
								<DnsRich
									render={(v) => provStep(provTab, n, v)}
									values={{
										zone: parent,
										rel: relNs,
										target: nsTarget.replace(/\.$/, ''),
										glue: glueName,
										ns: 'NS',
										...provUi(provTab)
									}}
									mono={['rel', 'target', 'glue']}
								/>
							</li>
						{/each}
					</ol>
					{#if zone?.delegationVia}
						<p class="text-xs text-ink-muted">
							{m.dns_api_hint({ zone: zone.delegationVia })}
							<button
								type="button"
								class="font-semibold text-brand-blue"
								disabled={busy}
								onclick={applyDelegation}
							>
								{m.dns_apply_api()}
							</button>
						</p>
					{/if}
					<div class="overflow-hidden rounded-[10px] border border-line">
						<div class="flex items-center justify-between gap-2 border-b border-line px-3.5 py-2.5">
							<b class="flex items-center gap-2 text-sm">
								{#if checking}<LoaderCircle
										class="size-4 animate-spin text-brand-blue"
										aria-hidden="true"
									/>{/if}{m.dns_live_title()}
							</b>
							<span class="text-xs text-ink-muted">{m.dns_live_every({ s: String(nextIn) })}</span>
						</div>
						{#if delegation}
							<div class="overflow-x-auto"><DnsLiveGrid check={delegation} zone={zoneName} /></div>
							{#if stale}
								<p
									class="border-t border-line bg-[#fffbeb] px-3.5 py-2.5 text-[12.5px] leading-[1.55] text-warning-ink"
								>
									{stale.negative
										? m.dns_stale_negative({ name: stale.name, time: stale.until })
										: m.dns_stale({ name: stale.name, ttl: String(stale.ttl), time: stale.until })}
								</p>
							{:else if doneRows < delegation.rows.length}
								<p
									class="border-t border-line bg-[#fffbeb] px-3.5 py-2.5 text-[12.5px] leading-[1.55] text-warning-ink"
								>
									{m.dns_wait_hint()}
								</p>
							{/if}
						{:else}
							<p class="px-3.5 py-3 text-[13px] text-ink-muted">{m.dns_checking()}</p>
						{/if}
					</div>
				{:else if step === 5}
					<label
						class="flex cursor-pointer flex-col gap-2 rounded-xl {secondary === 'connect'
							? 'border-2 border-brand-blue p-[15px]'
							: 'border border-line p-4'}"
					>
						<span class="flex items-center gap-2.5">
							<input
								type="radio"
								name="sec"
								checked={secondary === 'connect'}
								onchange={() => (secondary = 'connect')}
								class="accent-brand-blue"
							/><b class="text-[15px]">{m.dns_sec_connect()}</b>
						</span>
						<span class="text-[13px] leading-[1.6] text-[#1f2937]">{m.dns_sec_connect_text()}</span>
						<span
							class="self-start rounded-md bg-chip-ok px-2 py-0.5 text-[11px] font-bold tracking-[.04em] text-success-ink"
						>
							{m.dns_recommended()}
						</span>
					</label>
					{#if secondary === 'connect' && zone}
						<div class="grid gap-3 sm:grid-cols-2">
							<label class="flex flex-col gap-1.5 text-xs font-semibold text-ink-muted">
								{m.dns_ns2_name()}<input
									class="input h-[42px] font-mono text-[13px] text-ink"
									bind:value={ns2}
								/>
							</label>
							<label class="flex flex-col gap-1.5 text-xs font-semibold text-ink-muted">
								{m.dns_ns2_ips()}<input
									class="input h-[42px] font-mono text-[13px] text-ink"
									bind:value={ns2ips}
									placeholder="198.51.100.20, 2001:db8:99::20"
								/><span class="font-normal">{m.dns_ns2_ips_hint()}</span>
							</label>
						</div>
						<div class="flex flex-wrap items-center gap-2 text-[13px]">
							<Toggle checked={tsig} label={m.dns_tsig_toggle()} onchange={(v) => (tsig = v)} />
							<b>{m.dns_tsig_toggle()}</b>
							<span class="text-ink-muted">
								· {m.dns_tsig_name()} <code class="font-mono text-xs">{zone.tsigKeyName}</code>, {m.dns_tsig_algo()}
							</span>
						</div>
						<DnsCodeBlock
							text={bindExample({ ...zone, transferTsig: tsig }, tsigSecret || undefined)}
						>
							{#snippet head()}{m.dns_bind_head()}{/snippet}
						</DnsCodeBlock>
						{#if tsig && !tsigSecret}
							<p class="-mt-2 text-xs text-ink-muted">
								{m.dns_key_hint()}
								<button type="button" class="font-semibold text-brand-blue" onclick={revealKey}>
									{m.dns_key_show()}
								</button>
							</p>
						{/if}
						<div
							class="flex items-center gap-3 rounded-[10px] border border-line px-3.5 py-2.5 text-[13px]"
						>
							<b class="w-12">NS</b>
							<span class="w-32 font-mono text-xs">{relNs}</span>
							<span class="flex-1 font-mono text-xs">{ns2.replace(/\.?$/, '.')}</span>
							<DnsCopy text={ns2.replace(/\.?$/, '.')} />
						</div>
						<p class="-mt-2 text-xs text-ink-muted">{m.dns_ns2_note()}</p>
						<div
							class="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-[10px] bg-brand-light px-3.5 py-3 text-[13px]"
						>
							<b>{m.dns_transfer_test()}</b>
							{#if transfer}
								<span
									class="flex items-center gap-1.5 text-xs font-semibold {transferIp?.state === 'ok'
										? 'text-success-ink'
										: 'text-warning-ink'}"
								>
									<span
										class="size-[7px] rounded-full {transferIp?.state === 'ok'
											? 'bg-dot-ok'
											: 'bg-status-warning'}"
										aria-hidden="true"
									></span>{transferIp?.state === 'ok'
										? m.dns_axfr_ok({ ip: transferIp.server ?? '' })
										: m.dns_axfr_none()}
								</span>
								{#each serials as s (s.server)}
									<span
										class="flex items-center gap-1.5 text-xs font-semibold {s.state === 'ok'
											? 'text-success-ink'
											: 'text-warning-ink'}"
									>
										<span
											class="size-[7px] rounded-full {s.state === 'ok'
												? 'bg-dot-ok'
												: 'bg-status-warning'}"
											aria-hidden="true"
										></span>{s.state === 'ok'
											? m.dns_serial_ok()
											: s.state === 'warning'
												? m.dns_serial_differs({ ip: s.server ?? '' })
												: m.dns_serial_unreachable({ ip: s.server ?? '', error: s.detail ?? '' })}
									</span>
								{/each}
								<span class="text-ink-muted">{formatRelative(transfer.checkedAt)}</span>
							{/if}
							<button
								type="button"
								class="btn btn-secondary btn-sm ml-auto"
								disabled={busy}
								onclick={testTransfer}
							>
								{m.dns_transfer_run()}
							</button>
						</div>
					{/if}
					<label
						class="flex cursor-pointer flex-col gap-2 rounded-xl {secondary === 'later'
							? 'border-2 border-brand-blue p-[15px]'
							: 'border border-line p-4'}"
					>
						<span class="flex items-center gap-2.5">
							<input
								type="radio"
								name="sec"
								checked={secondary === 'later'}
								onchange={() => (secondary = 'later')}
								class="accent-brand-blue"
							/><b class="text-[15px]">{m.dns_sec_later()}</b>
						</span>
						<span class="text-[13px] leading-[1.6] text-[#1f2937]">
							{m.dns_sec_later_text({ host, zone: zoneName })}
						</span>
					</label>
				{:else if step === 6}
					<div class="overflow-hidden rounded-[10px] border border-line">
						<div
							class="flex items-center justify-between gap-2 border-b border-line bg-brand-light px-3.5 py-2.5 text-xs font-semibold text-ink-muted"
						>
							<span>{m.dns_final_head()}</span>
							{#if final}
								<span
									class="flex items-center gap-1.5 {final.ok
										? 'text-success-ink'
										: 'text-warning-ink'}"
								>
									<span
										class="size-[7px] rounded-full {final.ok ? 'bg-dot-ok' : 'bg-status-warning'}"
										aria-hidden="true"
									></span>{m.dns_x_of_y_ok({ x: String(finalOk), y: String(final.items.length) })}
								</span>
							{:else}
								<LoaderCircle class="size-4 animate-spin text-brand-blue" aria-hidden="true" />
							{/if}
						</div>
						<table class="w-full text-[13px]">
							<tbody>
								{#each final?.items ?? [] as i (i.id)}
									<tr class="border-b border-line-soft last:border-0">
										<td class="px-3.5 py-2.5 font-mono text-xs">
											{i.id === 'axfr' ? `${i.name} (TCP)` : i.name?.replace(/\.$/, '')}
										</td>
										<td class="px-3.5 py-2.5 text-xs font-bold">{i.type}</td>
										<td
											class="px-3.5 py-2.5 font-mono text-xs {i.state === 'ok'
												? ''
												: 'text-danger-ink'}"
										>
											{finalValue(i)}
										</td>
										<td class="px-3.5 py-2.5 text-xs text-ink-muted">
											{i.id === 'axfr'
												? m.dns_axfr_where({
														ok: i.state === 'ok' ? m.dns_correct() : m.dns_check_failed()
													})
												: `${i.server}${i.method === 'self' ? ' ' + m.dns_direct() : ''} · ${i.ms ?? 0} ms`}
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
					<div class="grid gap-3.5 sm:grid-cols-2">
						<div class="flex flex-col gap-1.5 rounded-xl border border-line p-3.5">
							<b class="text-sm">{m.dns_first_title()}</b>
							<p class="text-[13px] leading-[1.55] text-[#1f2937]">
								{projectRecs.length
									? m.dns_first_some({
											names: [
												...new Set(
													projectRecs.map((r) => `${r.name}${r.project ? ` (${r.project})` : ''}`)
												)
											].join(', ')
										})
									: m.dns_first_none({ zone: zoneName })}
							</p>
							<a href="/domains/dns" class="text-[13px] font-semibold text-brand-blue">
								{m.dns_zone_show()}
							</a>
						</div>
						<div class="flex flex-col gap-1.5 rounded-xl border border-line p-3.5">
							<b class="text-sm">{m.dns_certs_title()}</b>
							<p class="text-[13px] leading-[1.55] text-[#1f2937]">
								<DnsRich
									render={(v) => m.dns_certs_text({ wildcard: v.wildcard ?? '' })}
									values={{ wildcard: `*.${zoneName}` }}
									mono={['wildcard']}
								/>
							</p>
							<span class="flex items-center gap-1.5 text-xs font-semibold text-brand-blue">
								<span class="size-[7px] rounded-full bg-brand-blue" aria-hidden="true"
								></span>{zone?.acmeDns01 ? m.dns_certs_dns01() : m.dns_certs_http01()}
							</span>
						</div>
					</div>
					<div class="flex flex-col gap-1.5">
						<span class="text-xs font-semibold text-ink-muted">{m.dns_cert_mode()}</span>
						<div
							class="inline-flex self-start rounded-lg bg-[#f1f3f7] p-1"
							role="radiogroup"
							aria-label={m.dns_cert_mode()}
						>
							{#each [true, false] as dns01 (dns01)}
								<button
									type="button"
									role="radio"
									aria-checked={zone?.acmeDns01 === dns01}
									class="rounded-md px-4 py-2 text-[13.5px] {zone?.acmeDns01 === dns01
										? 'bg-white font-semibold shadow-sm'
										: 'text-ink-muted'}"
									onclick={async () =>
										zone && (zone = await patchZone(zone.id, { acmeDns01: dns01 }))}
								>
									{dns01 ? m.dns_mode_dns01() : m.dns_mode_http01()}
								</button>
							{/each}
						</div>
					</div>
					{#if final}
						<div
							class="flex items-center gap-3 rounded-[10px] border px-4 py-3.5 text-sm font-semibold {final.ok
								? 'border-dot-ok/50 bg-chip-ok text-success-ink'
								: 'border-status-warning/50 bg-chip-warn text-warning-ink'}"
						>
							{#if final.ok}<Check class="size-4 flex-none" aria-hidden="true" />{m.dns_done_banner(
									{ zone: zoneName }
								)}{:else}{m.dns_not_done_banner()}{/if}
						</div>
					{/if}
				{/if}
			</div>

			<div
				class="flex flex-wrap items-center gap-2 rounded-b-xl border-t border-line bg-brand-light px-6 py-4"
			>
				{#if step === 1}
					<a href="/domains/dns/new?way=wildcard" class="text-[13px] font-semibold text-brand-blue">
						{m.dns_to_wildcard()}
					</a>
					<span class="flex-1"></span>
					<button
						type="button"
						class="btn btn-primary"
						onclick={() => (way === 'provider' ? goto('/domains/dns/new?way=wildcard') : go(2))}
					>
						{way === 'provider' ? m.dns_next_wildcard() : m.dns_next_zone()}
					</button>
				{:else}
					<button type="button" class="btn btn-ghost" onclick={() => go(step - 1)}>
						{m.dns_back()}
					</button>
					<span class="flex-1"></span>
					{#if step === 2}
						<button
							type="button"
							class="btn btn-primary"
							disabled={busy || !domain.trim()}
							onclick={createZone}
						>
							{m.dns_next_prereq()}
						</button>
					{:else if step === 3}
						{#if !(udpOk && tcpOk)}
							<span class="text-[13px] text-ink-muted">{m.dns_wait_green()}</span>
							<button
								type="button"
								class="text-[13px] font-semibold text-brand-blue"
								onclick={() => go(4)}
							>
								{m.dns_continue_anyway()}
							</button>
						{/if}
						<button
							type="button"
							class="btn btn-primary"
							disabled={!(udpOk && tcpOk)}
							onclick={() => go(4)}
						>
							{m.dns_next()}
						</button>
					{:else if step === 4}
						{#if delegation}
							<span class="text-[13px] text-ink-muted">
								{m.dns_rows_visible({ x: String(doneRows), y: String(delegation.rows.length) })}
							</span>
						{/if}
						<button
							type="button"
							class="btn btn-primary"
							disabled={!delegation || doneRows < delegation.rows.length}
							onclick={() => go(5)}
						>
							{m.dns_next()}
						</button>
						<button type="button" class="btn btn-secondary text-ink" onclick={() => go(5)}>
							{m.dns_continue_anyway()}
						</button>
					{:else if step === 5}
						<button
							type="button"
							class="btn btn-secondary text-ink"
							onclick={async () => {
								secondary = 'later';
								if (await saveSecondary()) go(6);
							}}
						>
							{m.dns_skip()}
						</button>
						<button
							type="button"
							class="btn btn-primary"
							disabled={busy}
							onclick={async () => {
								if (await saveSecondary()) go(6);
							}}
						>
							{m.dns_next_test()}
						</button>
					{:else}
						<a href="/stacks" class="btn btn-secondary">{m.dns_assign_stack()}</a>
						<button type="button" class="btn btn-primary" disabled={busy} onclick={finish}>
							{m.dns_finish()}
						</button>
					{/if}
				{/if}
			</div>
		</section>

		<DnsHelpAside
			text={help.text}
			bullets={help.bullets}
			handbook={help.ref}
			question={help.q}
			answer={help.a}
			prompt={`${help.q} (${m.dns_prompt_context({ zone: zoneName || 'example.de' })})`}
		/>
	</div>
</div>
