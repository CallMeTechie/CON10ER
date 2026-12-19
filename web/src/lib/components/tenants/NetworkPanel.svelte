<script lang="ts">
	import { LoaderCircle } from '@lucide/svelte';
	import CopyButton from '../CopyButton.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import AddressCheck from './AddressCheck.svelte';
	import LiveHelp from './LiveHelp.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { meTenant, type TenantAddressList } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * Einstellungen → Netzwerk (IpAddresses): the addresses on the CON10ER server and the own
	 * IPs of the tenants. CON10ER never changes the operating system; it shows what to set up
	 * and checks whether the address is on an interface.
	 */
	let data = $state<TenantAddressList | undefined>();
	let failure = $state('');
	let busy = $state(false);
	let checking = $state(false);
	let os = $state<'netplan' | 'ifupdown' | 'provider'>('netplan');
	let newIp = $state('');
	let newTenant = $state('');
	const tenants = $derived(meTenant()?.tenants ?? []);

	async function load() {
		try {
			data = await call(api.GET('/tenant-addresses'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	async function check(quiet = false) {
		checking = true;
		try {
			data = await call(api.POST('/tenant-addresses/check'));
			failure = '';
		} catch (err) {
			if (!quiet) toasts.error(m.ten_net_check_failed(), errorMessage(err));
		} finally {
			checking = false;
		}
	}

	// While an own IP is missing on the interface, check every 10 s.
	const missing = $derived(data?.addresses.find((a) => a.checkStatus !== 'ok'));
	usePolling(() => (missing ? check(true) : load()), 10_000);

	type Row = {
		ip: string;
		family: 'ipv4' | 'ipv6';
		iface: string;
		prefix?: number;
		primary: boolean;
		addressId?: string;
		tenantId: string;
		status: 'ok' | 'missing' | 'unchecked';
		edgePorts?: 'ok' | 'failed' | 'unchecked' | 'free';
		edgePortsError?: string;
	};
	const rows = $derived.by((): Row[] => {
		if (!data) return [];
		const byIp = new Map(data.addresses.map((a) => [a.ip, a]));
		const out: Row[] = data.server.map((s) => {
			const a = byIp.get(s.ip);
			return {
				ip: s.ip,
				family: s.family,
				iface: s.interface,
				prefix: s.prefix,
				primary: s.primary,
				addressId: a?.id,
				tenantId: a?.tenantId ?? '',
				status: 'ok',
				edgePorts: s.edgePorts,
				edgePortsError: s.edgePortsError
			};
		});
		for (const a of data.addresses) {
			if (!data.server.some((s) => s.ip === a.ip)) {
				out.push({
					ip: a.ip,
					family: a.family,
					iface: '',
					primary: false,
					addressId: a.id,
					tenantId: a.tenantId,
					status: a.checkStatus
				});
			}
		}
		return out;
	});

	function ifaceText(r: Row): string {
		if (!r.iface) return '–';
		if (r.family === 'ipv6') return `${r.iface} · /${r.prefix ?? 64}`;
		return `${r.iface} · ${r.primary ? m.ten_net_primary() : m.ten_net_extra()}`;
	}

	async function assign(r: Row, tenantId: string) {
		busy = true;
		try {
			if (!tenantId && r.addressId) {
				await call(
					api.DELETE('/tenant-addresses/{addressId}', {
						params: { path: { addressId: r.addressId } }
					})
				);
			} else if (tenantId && r.addressId) {
				await call(
					api.PATCH('/tenant-addresses/{addressId}', {
						params: { path: { addressId: r.addressId } },
						body: { tenantId }
					})
				);
			} else if (tenantId) {
				await call(api.POST('/tenant-addresses', { body: { tenantId, ip: r.ip } }));
			}
			toasts.success(m.ten_net_saved({ ip: r.ip }));
			await load();
		} catch (err) {
			toasts.error(m.ten_net_save_failed({ ip: r.ip }), errorMessage(err));
			await load();
		} finally {
			busy = false;
		}
	}

	async function addIp(e: SubmitEvent) {
		e.preventDefault();
		if (!newIp.trim() || !newTenant) return;
		busy = true;
		try {
			await call(
				api.POST('/tenant-addresses', { body: { tenantId: newTenant, ip: newIp.trim() } })
			);
			toasts.success(m.ten_net_saved({ ip: newIp.trim() }));
			newIp = '';
			await load();
		} catch (err) {
			toasts.error(m.ten_net_save_failed({ ip: newIp.trim() }), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const tenantName = (id: string) => tenants.find((t) => t.id === id)?.name ?? id;
	const mainIface = $derived(data?.server.find((s) => s.primary)?.interface || 'eth0');
	const v6Prefix = $derived(data?.server.find((s) => s.family === 'ipv6')?.prefix ?? 64);
	const own = $derived(data?.addresses ?? []);
	const cidr = (ip: string, fam: string) => `${ip}/${fam === 'ipv6' ? v6Prefix : 32}`;
	const netplan = $derived(
		[
			'network:',
			'  version: 2',
			'  ethernets:',
			`    ${mainIface}:`,
			'      addresses:',
			...own.map(
				(a) =>
					`        - ${cidr(a.ip, a.family)}${a.id === missing?.id ? `   # ${m.rel040_netplan_new()}` : ''}`
			)
		].join('\n')
	);
	const ifupdown = $derived(
		[
			`# /etc/network/interfaces.d/60-con10er-ips`,
			...own.map(
				(a) =>
					`iface ${mainIface} ${a.family === 'ipv6' ? 'inet6' : 'inet'} static\n    address ${cidr(a.ip, a.family)}${a.id === missing?.id ? `   # ${m.rel040_netplan_new()}` : ''}`
			)
		].join('\n')
	);
</script>

<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_300px]">
	<div class="flex min-w-0 flex-col gap-4">
		{#if failure}<Notice kind="error" title={m.ten_net_load_failed()}>{failure}</Notice>{/if}
		<section class="card overflow-hidden">
			<div
				class="flex flex-wrap items-start justify-between gap-3 border-b border-line px-[18px] py-3.5"
			>
				<div class="min-w-0 flex-1">
					<h2 class="font-display text-base font-bold">{m.ten_net_found()}</h2>
					<p class="mt-0.5 text-[13px] text-ink-muted">{m.ten_net_found_text()}</p>
				</div>
				<button
					type="button"
					class="btn btn-secondary text-brand-blue"
					disabled={checking}
					onclick={() => check()}
				>
					{m.ten_net_recheck()}
				</button>
			</div>
			{#if !data}
				<div class="p-6"><Spinner label={m.common_loading()} /></div>
			{:else}
				<div class="overflow-x-auto">
					<table class="data-table min-w-[760px]">
						<caption class="sr-only">{m.ten_net_found()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.ten_net_address()}</th>
								<th scope="col">{m.ten_net_family()}</th>
								<th scope="col">{m.ten_net_interface()}</th>
								<th scope="col">{m.ten_col_tenant()}</th>
								<th scope="col">{m.ten_net_on_iface()}</th>
								<th scope="col">{m.ten_net_ports()}</th>
							</tr>
						</thead>
						<tbody>
							{#each rows as r (r.ip)}
								{@const ports =
									r.status !== 'ok'
										? 'na'
										: !r.tenantId && !r.primary
											? 'free'
											: (r.edgePorts ?? 'unchecked')}
								<tr>
									<th
										scope="row"
										class="border-b border-line-soft text-sm font-normal tracking-normal normal-case"
									>
										<span class="font-mono text-[13px]">{r.ip}</span>
									</th>
									<td class="text-[13px]">{r.family === 'ipv4' ? 'IPv4' : 'IPv6'}</td>
									<td class="text-[13px] text-ink-muted">{ifaceText(r)}</td>
									<td>
										<select
											class="input h-9 w-[150px] py-0 text-[13px] font-semibold"
											aria-label={m.ten_net_tenant_of({ ip: r.ip })}
											value={r.tenantId}
											disabled={busy}
											onchange={(e) => assign(r, (e.currentTarget as HTMLSelectElement).value)}
										>
											<option value="">
												{r.primary ? m.ten_net_server() : m.ten_net_unassigned()}
											</option>
											{#each tenants as t (t.id)}<option value={t.id}>{t.name}</option>{/each}
										</select>
									</td>
									<td>
										{#if r.status === 'ok'}
											<span
												class="inline-flex items-center gap-1.5 text-xs font-semibold text-success-ink"
											>
												<span class="size-[7px] rounded-full bg-dot-ok" aria-hidden="true"
												></span>{m.ten_net_present()}
											</span>
										{:else}
											<AddressCheck status={r.status} />
										{/if}
									</td>
									<td>
										<span
											class="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap {ports ===
											'ok'
												? 'text-success-ink'
												: ports === 'failed'
													? 'text-danger-ink'
													: 'text-ink-muted'}"
											title={r.edgePortsError}
										>
											<span
												class="size-[7px] rounded-full {ports === 'ok'
													? 'bg-dot-ok'
													: ports === 'failed'
														? 'bg-status-danger'
														: 'bg-dot-neutral'}"
												aria-hidden="true"
											></span>
											{ports === 'na'
												? m.ten_net_not_checkable()
												: ports === 'free'
													? m.ten_net_free()
													: ports === 'ok'
														? m.edge_ports_ok()
														: ports === 'failed'
															? m.edge_ports_failed()
															: m.edge_ports_unchecked()}
										</span>
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</section>

		<section class="card flex flex-col gap-3 px-5 py-[18px]">
			<div class="flex items-center justify-between gap-3">
				<h2 class="font-display text-base font-bold">{m.ten_net_setup()}</h2>
				<span class="text-xs text-ink-muted">{m.ten_net_step({ n: missing ? 2 : 1 })}</span>
			</div>
			{#if !missing}
				<p class="text-[13px] leading-[1.6]">{m.ten_net_step1_text()}</p>
				<form class="flex flex-wrap items-end gap-2" onsubmit={addIp}>
					<label class="flex flex-col gap-1 text-sm font-medium">
						{m.ten_net_address()}
						<input
							class="input w-[230px] font-mono"
							bind:value={newIp}
							placeholder="203.0.113.24"
							autocomplete="off"
						/>
					</label>
					<label class="flex flex-col gap-1 text-sm font-medium">
						{m.ten_col_tenant()}
						<select class="input w-[200px]" bind:value={newTenant}>
							<option value="" disabled>{m.ten_choose()}</option>
							{#each tenants as t (t.id)}<option value={t.id}>{t.name}</option>{/each}
						</select>
					</label>
					<button
						type="submit"
						class="btn btn-primary"
						disabled={busy || !newIp.trim() || !newTenant}
					>
						{m.ten_net_add()}
					</button>
				</form>
			{:else}
				<p class="text-[13px] leading-[1.6]">
					{m.ten_net_step2_a()} <span class="font-mono">{missing.ip}</span>
					{m.ten_net_step2_b({ tenant: tenantName(missing.tenantId) })}
					<b>{m.ten_net_step2_c()}</b>{m.ten_net_step2_d()}
				</p>
				<div role="tablist" aria-label={m.ten_net_system()} class="flex gap-1 border-b border-line">
					{#each [['netplan', m.ten_net_os_netplan()], ['ifupdown', m.ten_net_os_ifupdown()], ['provider', m.ten_net_os_provider()]] as [k, label] (k)}
						<button
							type="button"
							role="tab"
							aria-selected={os === k}
							class="-mb-px border-b-2 px-3 py-2 text-[13px] font-medium {os === k
								? 'border-brand-blue text-brand-blue'
								: 'border-transparent text-ink-muted'}"
							onclick={() => (os = k as typeof os)}
						>
							{label}
						</button>
					{/each}
				</div>
				{#if os === 'provider'}
					<p class="text-[13px] leading-[1.6]">{m.ten_net_provider_text({ ip: missing.ip })}</p>
				{:else}
					<div class="overflow-hidden rounded-lg bg-term text-term-ink">
						<div class="flex items-center justify-between gap-2 bg-term-bar px-3 py-2 text-xs">
							<span>
								{os === 'netplan'
									? '/etc/netplan/60-con10er-ips.yaml'
									: '/etc/network/interfaces.d/60-con10er-ips'}
							</span>
							<CopyButton
								text={os === 'netplan' ? netplan : ifupdown}
								label={m.ten_net_copy()}
								class="btn btn-sm border border-term-line bg-white text-ink"
							/>
						</div>
						<pre class="overflow-x-auto px-3.5 py-3 font-mono text-[12.5px] leading-[1.75]">{os ===
							'netplan'
								? netplan
								: ifupdown}</pre>
					</div>
					<div class="overflow-hidden rounded-lg bg-term text-term-ink">
						<div class="bg-term-bar px-3 py-2 text-xs">{m.ten_net_then_root()}</div>
						<pre class="overflow-x-auto px-3.5 py-3 font-mono text-[12.5px] leading-[1.75]">{os ===
							'netplan'
								? `netplan try     # ${m.ten_net_try_hint()}\nnetplan apply`
								: `ifup ${mainIface}`}</pre>
					</div>
				{/if}
				<div
					class="flex items-center gap-2 rounded-lg border border-line bg-[#fafbfd] px-3.5 py-2.5 text-[13px]"
				>
					<LoaderCircle class="size-4 animate-spin text-brand-blue" aria-hidden="true" />
					<span class="flex-1">
						{m.ten_net_waiting_a()} <span class="font-mono">{missing.ip}</span>
						{m.ten_net_waiting_b({ iface: mainIface })}
					</span>
					<button
						type="button"
						class="btn btn-primary btn-sm"
						disabled={checking}
						onclick={() => check()}
					>
						{m.ten_net_next()}
					</button>
				</div>
			{/if}
		</section>
	</div>

	<LiveHelp
		text={m.ten_net_help()}
		bullets={[m.ten_net_help_b1(), m.ten_net_help_b2()]}
		handbook="mandanten/eigene-ip"
		handbookLabel={m.ten_net_help_link()}
		question={m.ten_net_ai_q()}
		answer={m.ten_net_ai_a()}
		prompt={m.ten_net_ai_q()}
	/>
</div>
