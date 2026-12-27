<script lang="ts">
	import { itext } from '#lib/ingress.svelte.ts';
	import { Trash2, TriangleAlert, X } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import DnsAccessFields from './DnsAccessFields.svelte';
	import DnsCodeBlock from './DnsCodeBlock.svelte';
	import DnsWayCards from './DnsWayCards.svelte';
	import GcBadge from '#lib/components/gatecontrol/GcBadge.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		PROVIDERS,
		delegationText,
		hasApi,
		parentOf,
		patchZone,
		providerLabel,
		runCheck,
		type DnsProvider,
		type DnsRecordList,
		type DnsZone,
		type DnsZoneCheck
	} from '#lib/dns.ts';
	import { gatecontrolInfo } from '#lib/gatecontrol.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatRelative, m } from '#lib/i18n.ts';

	/** One zone in "DNS & Zertifikate": its way, provider or delegation, records, transfer. */
	let { zone, onchange }: { zone: DnsZone; onchange: (z?: DnsZone) => void } = $props();

	const canManage = $derived(session.can('dns:manage'));
	const auth = $derived(zone.mode === 'authoritative');
	const parent = $derived(zone.parentZone ?? parentOf(zone.name));

	let busy = $state(false);
	let token = $state('');
	let records = $state<DnsRecordList | undefined>();
	let wildcard = $state<DnsZoneCheck | undefined>();
	let newIp = $state('');
	let confirmWay = $state<'provider' | 'authoritative' | undefined>();
	let wayOpen = $state(false);
	let deleteOpen = $state(false);
	let rec = $state({ name: '', type: 'A', value: '' });

	const delegation = $derived(zone.lastChecks['delegation']);
	const prereq = $derived(zone.lastChecks['prerequisites']);
	const wildcardCheck = $derived(wildcard ?? zone.lastChecks['wildcard']);

	async function loadRecords() {
		if (!auth) return;
		try {
			records = await call(
				api.GET('/dns/zones/{zoneId}/records', { params: { path: { zoneId: zone.id } } })
			);
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	$effect(() => {
		void zone.id;
		void zone.serial;
		void loadRecords();
	});

	async function patch(body: Parameters<typeof patchZone>[1]) {
		busy = true;
		try {
			onchange(await patchZone(zone.id, body));
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function checkToken() {
		busy = true;
		try {
			if (token.trim()) {
				await patchZone(zone.id, { token: token.trim() });
				token = '';
			}
			const r = await call(
				api.POST('/dns/zones/{zoneId}/token-check', { params: { path: { zoneId: zone.id } } })
			);
			if (r.ok) toasts.success(m.dns_token_ok_toast());
			else toasts.error(r.message);
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function check(kind: 'wildcard' | 'delegation' | 'prerequisites') {
		busy = true;
		try {
			const r = await runCheck(zone.id, kind);
			if (kind === 'wildcard') wildcard = r;
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function applyWildcard() {
		busy = true;
		try {
			await call(
				api.POST('/dns/zones/{zoneId}/wildcard-apply', { params: { path: { zoneId: zone.id } } })
			);
			toasts.success(m.dns_apply_done());
			await check('wildcard');
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	let recFormOpen = $state(false);

	async function addRecord(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		try {
			await call(
				api.POST('/dns/zones/{zoneId}/records', {
					params: { path: { zoneId: zone.id } },
					body: { name: rec.name, type: rec.type as 'A', value: rec.value }
				})
			);
			rec = { name: '', type: rec.type, value: '' };
			await loadRecords();
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function deleteRecord(id: string) {
		busy = true;
		try {
			await call(
				api.DELETE('/dns/zones/{zoneId}/records/{recordId}', {
					params: { path: { zoneId: zone.id, recordId: id } }
				})
			);
			await loadRecords();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function deleteZone() {
		try {
			await call(api.DELETE('/dns/zones/{zoneId}', { params: { path: { zoneId: zone.id } } }));
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	function addIp() {
		const v = newIp.trim();
		if (!v) return;
		newIp = '';
		void patch({ secondaryIps: [...zone.secondaryIps, v] });
	}

	/** Records shown in "Einträge der Zone": everything but the generated NS and glue. */
	const shown = $derived((records?.records ?? []).filter((r) => r.source !== 'system'));
	const fromProjects = $derived(shown.some((r) => r.source === 'project'));

	const status = $derived.by(() => {
		if (zone.state === 'setup') return { tone: 'warn', label: m.dns_status_setup() };
		if (auth) {
			if (!delegation) return { tone: 'neutral', label: m.dns_status_unchecked() };
			return delegation.ok
				? { tone: 'ok', label: m.dns_status_delegated() }
				: { tone: 'warn', label: m.dns_status_not_delegated() };
		}
		if (hasApi(zone.provider) && !zone.tokenOk)
			return { tone: 'warn', label: m.dns_status_token() };
		if (wildcardCheck && !wildcardCheck.ok) return { tone: 'warn', label: m.dns_status_wildcard() };
		return { tone: 'ok', label: m.dns_status_ready() };
	});

	function sourceLabel(r: { source: string; project?: string }): string {
		switch (r.source) {
			case 'project':
				return m.dns_source_project({ project: r.project ?? '' });
			default:
				return m.dns_source_manual();
		}
	}

	function parentCellsOk(c: DnsZoneCheck): boolean {
		const i = c.servers.findIndex((s) => !s.recursive);
		return i >= 0 && c.rows.every((r) => r.cells[i]?.state === 'ok');
	}

	const udp = $derived(prereq?.items.find((i) => i.id === 'udp'));
	const tcp = $derived(prereq?.items.find((i) => i.id === 'tcp'));
	// Records point to GateControl: its public addresses unless the zone sets its own.
	let gcTarget = $state('');
	$effect(() => {
		void gatecontrolInfo().then((c) => {
			if (c?.connected) gcTarget = [c.publicIpv4, c.publicIpv6].filter(Boolean).join(' / ');
		});
	});
	const target = $derived(
		[zone.targetIpv4, zone.targetIpv6].filter(Boolean).join(' / ') || gcTarget
	);
</script>

<section class="card flex flex-col gap-4 p-5" aria-labelledby="zone-{zone.id}">
	<header class="flex flex-wrap items-center gap-2.5">
		<h2 id="zone-{zone.id}" class="font-mono text-lg font-bold">{zone.name}</h2>
		<span class="rounded-md bg-select px-2 py-0.5 text-xs font-medium text-brand-blue">
			{auth ? m.dns_way_auth_title() : m.par3_dns_badge_provider()}
		</span>
		<span class="flex-1"></span>
		<span
			class="flex items-center gap-1.5 text-xs font-semibold {status.tone === 'ok'
				? 'text-success-ink'
				: status.tone === 'warn'
					? 'text-warning-ink'
					: 'text-ink-muted'}"
		>
			<span
				class="size-[7px] rounded-full {status.tone === 'ok'
					? 'bg-dot-ok'
					: status.tone === 'warn'
						? 'bg-status-warning'
						: 'bg-dot-neutral'}"
				aria-hidden="true"
			></span>{status.label}
		</span>
	</header>

	{#if zone.state === 'setup'}
		<p class="rounded-lg border border-status-warning/40 bg-chip-warn px-3.5 py-2.5 text-[13px]">
			{m.dns_setup_unfinished()}
			<a
				class="font-semibold text-brand-blue"
				href={auth
					? `/domains/dns/new?zone=${zone.id}&step=3`
					: `/domains/dns/new?way=wildcard&zone=${zone.id}`}
			>
				{m.dns_setup_continue()}
			</a>
		</p>
	{/if}

	<DnsWayCards
		name="way-{zone.id}"
		value={zone.mode}
		disabled={!canManage || busy}
		onchange={(w) => {
			confirmWay = w;
			wayOpen = true;
		}}
	/>

	{#if !auth}
		<div class="flex flex-col gap-2">
			<span class="text-xs font-semibold text-ink-muted">{m.dns_provider_label()}</span>
			<div class="flex flex-wrap gap-2" role="group" aria-label={m.dns_provider_label()}>
				{#each PROVIDERS.filter((p) => p.id !== 'strato' || zone.provider === 'strato') as p (p.id)}
					<button
						type="button"
						disabled={!canManage || busy}
						aria-pressed={zone.provider === p.id}
						class="h-9 rounded-lg px-3 text-[13.5px] {zone.provider === p.id
							? 'border-2 border-brand-blue bg-select font-semibold text-brand-blue'
							: 'border border-line bg-white'}"
						onclick={() => patch({ provider: p.id as DnsProvider })}
					>
						{p.id === 'other' ? m.dns_provider_other_manual() : providerLabel(p.id)}
					</button>
				{/each}
			</div>
		</div>
		{#if hasApi(zone.provider)}
			<div class="flex flex-col gap-1.5">
				<div
					class="flex flex-col gap-2 {zone.provider === 'ovh' ? '' : 'sm:flex-row sm:items-end'}"
				>
					<div class="min-w-0 flex-1">
						<DnsAccessFields
							provider={zone.provider}
							zone={zone.name}
							stored={zone.hasToken}
							disabled={!canManage}
							placeholder={m.dns_token_placeholder()}
							bind:value={token}
						/>
					</div>
					<button
						type="button"
						class="btn btn-secondary h-[42px] self-start sm:self-auto"
						disabled={!canManage || busy || (!token && !zone.hasToken)}
						onclick={checkToken}
					>
						{m.dns_token_check()}
					</button>
				</div>
				<p class="text-xs text-ink-muted">
					{#if zone.hasToken && zone.tokenOk}
						{m.dns_token_valid({ info: zone.tokenInfo ?? '' })}
					{:else if zone.hasToken && zone.tokenCheckedAt}
						<span class="text-danger-ink">
							{m.dns_token_invalid({ info: zone.tokenInfo ?? '' })}
						</span>
					{:else if zone.hasToken}
						{m.dns_token_unchecked()}
					{:else}
						{m.dns_token_missing()}
					{/if}
					{#if canManage && zone.provider === 'ovh' && zone.hasToken}
						· <a class="font-semibold text-brand-blue" href="/domains/dns/ovh?zone={zone.id}">
							{m.dns_ovh_connect_again()}
						</a>
					{/if}
				</p>
			</div>
		{/if}

		<div class="overflow-hidden rounded-[10px] border border-line">
			<div
				class="flex items-center justify-between gap-2 border-b border-line bg-brand-light px-3.5 py-2.5 text-xs font-semibold text-ink-muted"
			>
				<span>{itext('dns_wildcard_head', { target: target || '–' })}</span>
				<span class="flex gap-3">
					{#if canManage && hasApi(zone.provider) && zone.tokenOk && wildcardCheck && !wildcardCheck.ok}
						<button type="button" class="text-brand-blue" disabled={busy} onclick={applyWildcard}>
							{m.dns_apply_api()}
						</button>
					{/if}
					<button
						type="button"
						class="text-brand-blue"
						disabled={busy}
						onclick={() => check('wildcard')}
					>
						{m.dns_check_now()}
					</button>
				</span>
			</div>
			<div class="overflow-x-auto">
				<table class="w-full text-[13px]">
					<tbody>
						{#if !wildcardCheck}
							<tr><td class="px-3.5 py-3 text-ink-muted">{m.dns_wildcard_unchecked()}</td></tr>
						{:else}
							{#each wildcardCheck.rows as r (r.name + r.type)}
								{@const ok = r.cells[r.cells.length - 1]?.state === 'ok'}
								{@const found = r.cells.find((c) => c.values?.length)?.values ?? []}
								<tr class="border-b border-line-soft last:border-0">
									<td class="px-3.5 py-2.5 font-mono text-xs">{r.name}</td>
									<td class="px-3.5 py-2.5 text-xs font-semibold">{r.type}</td>
									<td class="px-3.5 py-2.5 font-mono text-xs">
										{(ok ? r.values : found).join(', ') || m.dns_not_set()}
									</td>
									<td class="px-3.5 py-2.5 text-right text-xs font-semibold">
										<span
											class="inline-flex items-center gap-1.5 {ok
												? 'text-success-ink'
												: 'text-warning-ink'}"
										>
											<span
												class="size-[7px] rounded-full {ok ? 'bg-dot-ok' : 'bg-status-warning'}"
												aria-hidden="true"
											></span>{ok ? m.dns_ok() : m.dns_missing()}
										</span>
									</td>
								</tr>
							{/each}
						{/if}
					</tbody>
				</table>
			</div>
		</div>

		<div
			class="flex items-start gap-3 rounded-[10px] border border-line-soft bg-brand-light px-3 py-2.5 text-[13px] leading-normal"
		>
			<span class="mt-px flex-none"><GcBadge label="GateControl" /></span>
			<span>{itext('gc_dns_cert_note')}</span>
		</div>

		<div class="flex flex-col gap-3">
			<div class="flex items-start gap-3">
				<Toggle
					checked={zone.dyndns}
					label={itext('dns_toggle_dyndns')}
					disabled={!canManage || busy || !hasApi(zone.provider) || !zone.hasToken}
					onchange={(v) => patch({ dyndns: v })}
				/>
				<div class="text-[13px]">
					<b>{itext('dns_toggle_dyndns')}</b>
					<p class="text-ink-muted">
						{itext('dns_toggle_dyndns_hint')}
						{#if zone.dyndnsState?.error}<span class="text-danger-ink">
								{zone.dyndnsState.error}
							</span>{/if}
					</p>
				</div>
			</div>
		</div>
	{:else}
		<div class="flex flex-col gap-2">
			<h3 class="text-sm font-semibold">{m.dns_sec1()}</h3>
			<DnsCodeBlock text={delegationText(zone, false)}>
				{#snippet head()}{m.dns_enter_at_pre()} <b class="text-white">{parent}</b>
					{m.dns_enter_at_post()}{/snippet}
				{#snippet children()}{delegationText(zone)}{/snippet}
			</DnsCodeBlock>
			<p class="text-xs text-ink-muted">
				{#if delegation}
					{delegation.ok || parentCellsOk(delegation)
						? m.dns_delegation_found({ parent })
						: m.dns_delegation_missing({ parent })}
					· {m.dns_checked_ago({ ago: formatRelative(delegation.checkedAt) })}
				{:else}
					{m.dns_delegation_unchecked()}
				{/if}
				<button
					type="button"
					class="ml-1 font-semibold text-brand-blue"
					disabled={busy}
					onclick={() => check('delegation')}
				>
					{m.dns_check_now()}
				</button>
				{#if canManage && zone.delegationVia && !delegation?.ok}
					·
					<button
						type="button"
						class="font-semibold text-brand-blue"
						disabled={busy}
						onclick={async () => {
							busy = true;
							try {
								await call(
									api.POST('/dns/zones/{zoneId}/delegation-apply', {
										params: { path: { zoneId: zone.id } }
									})
								);
								toasts.success(m.dns_apply_done());
							} catch (err) {
								toasts.error(errorMessage(err));
							} finally {
								busy = false;
							}
						}}
					>
						{m.dns_apply_api()}
					</button>
				{/if}
			</p>
		</div>

		<div class="flex flex-col gap-2">
			<div class="flex items-baseline justify-between gap-2">
				<h3 class="text-sm font-semibold">{m.dns_sec2()}</h3>
				<span class="text-xs text-ink-muted">
					{fromProjects ? m.dns_from_projects() + ' · ' : ''}{m.dns_serial({
						serial: String(zone.serial)
					})}
				</span>
			</div>
			<div class="overflow-hidden rounded-[10px] border border-line">
				<div class="overflow-x-auto">
					<table class="w-full text-[13px]">
						<thead>
							<tr class="bg-brand-light text-left text-xs font-semibold text-ink-muted">
								<th class="border-b border-line px-3.5 py-2.5">{m.dns_col_name()}</th>
								<th class="border-b border-line px-3.5 py-2.5">{m.dns_col_type()}</th>
								<th class="border-b border-line px-3.5 py-2.5">{m.dns_col_value()}</th>
								<th class="border-b border-line px-3.5 py-2.5">{m.dns_col_source()}</th>
							</tr>
						</thead>
						<tbody>
							{#each shown as r, i (i)}
								<tr class="border-b border-line-soft last:border-0">
									<td class="px-3.5 py-3 font-mono text-xs">{r.name}</td>
									<td class="px-3.5 py-3 text-xs font-semibold">{r.type}</td>
									<td class="max-w-[16rem] truncate px-3.5 py-3 font-mono text-xs" title={r.value}>
										{r.type === 'TXT' ? `„${r.value}“` : r.value}
									</td>
									<td class="px-3.5 py-3 text-xs text-ink-muted">
										<span class="flex items-center justify-between gap-2">
											{sourceLabel(r)}
											{#if r.id && canManage && r.source === 'manual'}
												<button
													type="button"
													class="text-ink-faint hover:text-danger-ink"
													aria-label={m.dns_record_delete({ name: r.name })}
													disabled={busy}
													onclick={() => deleteRecord(r.id!)}
												>
													<Trash2 class="size-3.5" aria-hidden="true" />
												</button>
											{/if}
										</span>
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="4" class="px-3.5 py-3 text-ink-muted">
										{m.dns_records_empty({ zone: zone.name })}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			</div>
			{#if canManage && !recFormOpen}
				<!-- Manual records are the exception; the form opens on request. -->
				<button
					type="button"
					class="self-start text-xs font-semibold text-brand-blue hover:underline"
					onclick={() => (recFormOpen = true)}
				>
					+ {m.dns_record_add()}
				</button>
			{:else if canManage}
				<form class="flex flex-wrap items-end gap-2" onsubmit={addRecord}>
					<label class="flex flex-col gap-1 text-xs font-medium text-ink-muted">
						{m.dns_col_name()}<input
							class="input h-8 w-36 font-mono text-xs"
							bind:value={rec.name}
							placeholder="www"
							required
						/>
					</label>
					<label class="flex flex-col gap-1 text-xs font-medium text-ink-muted">
						{m.dns_col_type()}<select class="input h-8 w-24 text-xs" bind:value={rec.type}>
							{#each ['A', 'AAAA', 'CNAME', 'TXT', 'CAA'] as t (t)}<option>{t}</option>{/each}
						</select>
					</label>
					<label class="flex min-w-48 flex-1 flex-col gap-1 text-xs font-medium text-ink-muted">
						{m.dns_col_value()}<input
							class="input h-8 font-mono text-xs"
							bind:value={rec.value}
							required
						/>
					</label>
					<button type="submit" class="btn btn-secondary btn-sm" disabled={busy}>
						{m.dns_record_add()}
					</button>
				</form>
			{/if}
		</div>

		<div class="flex flex-col gap-3">
			<h3 class="text-sm font-semibold">{m.dns_sec3()}</h3>
			<div class="grid gap-4 sm:grid-cols-2">
				<div class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.dns_axfr_for()}</span>
					<div
						class="flex min-h-[42px] flex-wrap items-center gap-1.5 rounded-lg border border-line px-2 py-1.5"
					>
						{#each zone.secondaryIps as ip (ip)}
							<span
								class="inline-flex items-center gap-1 rounded-md bg-select px-2 py-0.5 font-mono text-xs text-brand-blue"
							>
								{ip}
								{#if canManage}<button
										type="button"
										aria-label={m.dns_ip_remove({ ip })}
										onclick={() =>
											patch({ secondaryIps: zone.secondaryIps.filter((x) => x !== ip) })}
									>
										<X class="size-3" aria-hidden="true" />
									</button>{/if}
							</span>
						{/each}
						{#if canManage}
							<input
								class="min-w-24 flex-1 border-0 bg-transparent font-mono text-xs outline-none"
								placeholder={zone.secondaryIps.length ? '' : '198.51.100.20'}
								aria-label={m.dns_ip_add()}
								bind:value={newIp}
								onkeydown={(e) => {
									if (e.key === 'Enter' || e.key === ',') {
										e.preventDefault();
										addIp();
									}
								}}
								onblur={addIp}
							/>
						{/if}
					</div>
				</div>
				<div class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.dns_security()}</span>
					<div class="flex min-h-[42px] items-center gap-2.5 text-[13px]">
						<Toggle
							checked={zone.transferTsig}
							label={m.dns_tsig_toggle()}
							disabled={!canManage || busy}
							onchange={(v) => patch({ transferTsig: v })}
						/>
						<span>
							{m.dns_tsig_key()} <code class="font-mono text-xs">{zone.tsigKeyName}</code> ·
							<button
								type="button"
								class="text-ink"
								disabled={!canManage || busy}
								onclick={() => patch({ notify: !zone.notify })}
							>
								{zone.notify ? m.dns_notify_on() : m.dns_notify_off()}
							</button>
						</span>
					</div>
				</div>
			</div>
			<p class="text-xs text-ink-muted">
				{#if zone.lastTransfer}
					{m.dns_last_transfer({
						serial: String(zone.lastTransfer.serial),
						client: zone.lastTransfer.client,
						ago: formatRelative(zone.lastTransfer.at)
					})}
				{:else}
					{m.dns_no_transfer()}
				{/if}
			</p>
			<div class="flex flex-col gap-3 rounded-[10px] border border-line bg-brand-light px-3.5 py-3">
				<div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-[13px]">
					<b>{m.dns_port53_outside()}</b>
					{#each [udp, tcp] as it, i (i)}
						{@const label = i === 0 ? 'UDP' : 'TCP'}
						<span
							class="flex items-center gap-1.5 text-xs font-semibold {it?.state === 'ok'
								? 'text-success-ink'
								: it?.state === 'error'
									? 'text-danger-ink'
									: 'text-ink-muted'}"
						>
							<span
								class="size-[7px] rounded-full {it?.state === 'ok'
									? 'bg-dot-ok'
									: it?.state === 'error'
										? 'bg-status-danger'
										: 'bg-dot-neutral'}"
								aria-hidden="true"
							></span>{it?.state === 'ok'
								? m.dns_reachable({ proto: label })
								: it?.state === 'error'
									? m.dns_blocked({ proto: label })
									: m.dns_unknown({ proto: label })}
						</span>
					{/each}
					<span class="text-ink-muted">
						{udp?.method === 'resolver'
							? m.dns_checked_resolvers()
							: udp
								? m.dns_checked_self()
								: m.dns_not_checked()}
					</span>
				</div>
				<button
					type="button"
					class="btn btn-secondary btn-sm self-start text-ink"
					disabled={busy}
					onclick={() => check('prerequisites')}
				>
					{m.dns_recheck()}
				</button>
			</div>
			<div
				class="flex gap-3 rounded-[10px] border border-status-warning/60 bg-[#fffbeb] px-4 py-3.5 text-[13px] leading-[1.6]"
			>
				<TriangleAlert class="mt-0.5 size-4 flex-none text-warning-ink" aria-hidden="true" />
				<div>
					<b class="text-warning-ink">{m.dns_redundancy_title()}</b>
					<p class="mt-1 text-[#1f2937]">{m.dns_redundancy_text()}</p>
				</div>
			</div>
		</div>
	{/if}

	{#if auth || (hasApi(zone.provider) && zone.hasToken)}
		<!-- Decided by people in their own session only; the server refuses everyone else. -->
		<div class="flex items-start gap-3">
			<Toggle
				checked={zone.assistantNames}
				label={m.dns_assistant_toggle()}
				disabled={!canManage || busy || !!session.view}
				onchange={(v) => patch({ assistantNames: v })}
			/>
			<div class="text-[13px]">
				<b>{m.dns_assistant_toggle()}</b>
				<p class="text-ink-muted">
					{m.dns_assistant_hint({ zone: zone.name })}
					<a
						href="/handbook/assistent/app-mit-domain#ohne-freigabe"
						class="font-semibold text-brand-blue"
					>
						{m.dns_assistant_more()}
					</a>
				</p>
			</div>
		</div>
	{/if}

	{#if canManage}
		<div class="flex justify-end">
			<button
				type="button"
				class="text-xs font-semibold text-danger-ink"
				onclick={() => (deleteOpen = true)}
			>
				{m.dns_zone_delete()}
			</button>
		</div>
	{/if}
</section>

<ConfirmDialog
	bind:open={wayOpen}
	title={m.dns_way_switch_title()}
	description={m.dns_way_switch_text({ zone: zone.name })}
	confirmLabel={m.dns_way_switch_confirm()}
	onconfirm={async () => {
		wayOpen = false;
		if (confirmWay) await patch({ mode: confirmWay });
	}}
/>
<ConfirmDialog
	bind:open={deleteOpen}
	title={m.dns_zone_delete()}
	description={m.dns_zone_delete_text({ zone: zone.name })}
	confirmLabel={m.dns_zone_delete()}
	danger
	onconfirm={async () => {
		deleteOpen = false;
		await deleteZone();
	}}
/>
