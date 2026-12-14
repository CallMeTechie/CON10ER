<script lang="ts">
	import { MoreHorizontal } from '@lucide/svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { stateLabel, stateTone, type ProxyHost } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';

	let {
		host,
		onsetup,
		ontoggle,
		onremove
	}: {
		host: ProxyHost;
		onsetup: (h: ProxyHost) => void;
		ontoggle: (h: ProxyHost, on: boolean) => void;
		onremove: (h: ProxyHost) => void;
	} = $props();

	const canManage = $derived(session.canEnv('proxy:manage', host.environmentId));
	// Public address (M26): asked for when neither stored nor detected; DNS records point to it.
	const addressUnknown = $derived(!host.addresses?.ipv4 && !host.addresses?.ipv6);
	let addr = $state('');
	let saving = $state(false);
	async function saveAddress(e: SubmitEvent) {
		e.preventDefault();
		const v = addr.trim();
		if (!v || saving) return;
		saving = true;
		try {
			const body = v.includes(':') ? { ipv6: v } : { ipv4: v };
			host.addresses = await call(
				api.PUT('/environments/{envId}/proxy/addresses', {
					params: { path: { envId: host.environmentId } },
					body
				})
			);
			toasts.success(m.px_addr_saved({ host: host.environmentName }));
			addr = '';
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			saving = false;
		}
	}
	const active = $derived(host.configured && host.enabled);
	const ports = $derived(
		active ? [host.httpPort, host.httpsPort, ...host.tcpPorts] : ([] as number[])
	);
	const routesText = $derived(
		[
			host.routesHttp ? m.px_card_routes_http({ count: host.routesHttp }) : '',
			host.routesTcp ? m.px_card_routes_tcp({ count: host.routesTcp }) : ''
		]
			.filter(Boolean)
			.join(' · ') || '0'
	);
	const routeTotal = $derived(host.routesHttp + host.routesTcp);
	const certText = $derived.by(() => {
		const c = host.certificates;
		if (!c.total) return m.px_card_certs({ count: 0 });
		const parts: string[] = [];
		if (c.wildcards?.length) parts.push(m.px_card_certs_wildcard());
		if (c.failed) parts.push(m.px_card_certs_failed({ count: c.failed }));
		if (c.expiring) parts.push(m.px_card_certs_expiring({ count: c.expiring }));
		if (c.pending) parts.push(m.px_card_certs_pending({ count: c.pending }));
		if (!parts.length || (parts.length === 1 && c.wildcards?.length && c.valid === c.total))
			parts.push(m.px_card_certs_all_valid());
		return m.px_card_certs({ count: c.total }) + ' · ' + parts.join(' + ');
	});
	const footer = $derived(
		host.swarm
			? m.px_card_ingress()
			: host.servesUi && host.certificates.total <= 1
				? m.px_card_self()
				: certText
	);
	const menu = $derived<MenuEntry[]>([
		{ label: m.px_card_edit_ports(), onselect: () => onsetup(host) },
		host.enabled
			? { label: m.px_card_stop(), onselect: () => ontoggle(host, false) }
			: { label: m.px_card_start(), onselect: () => ontoggle(host, true) },
		'separator',
		{ label: m.px_card_remove(), danger: true, onselect: () => onremove(host) }
	]);
</script>

<article class="card flex min-w-0 flex-col gap-2.5 rounded-xl p-4">
	<div class="flex items-start justify-between gap-2">
		<span class="font-display text-[15px] font-bold break-all">{host.environmentName}</span>
		<span class="flex items-center gap-1">
			{#if host.configured && canManage}
				<Menu label={m.px_card_menu({ host: host.environmentName })} items={menu}>
					{#snippet trigger()}<MoreHorizontal class="size-4" aria-hidden="true" />{/snippet}
				</Menu>
			{/if}
			<StatusChip tone={stateTone(host.state)} label={stateLabel(host.state)} />
		</span>
	</div>
	{#if !host.configured}
		<p class="text-[13px] text-ink-muted">{m.px_card_not_set_up()}</p>
		{#if routeTotal}
			<div class="row">
				<span class="text-ink-muted">{m.px_card_routes()}</span><span>{routesText}</span>
			</div>
		{/if}
		{#if canManage}
			<button
				type="button"
				class="btn btn-secondary btn-sm self-start"
				onclick={() => onsetup(host)}
			>
				{m.px_card_setup()}
			</button>
		{/if}
	{:else}
		<div class="row">
			<span class="text-ink-muted">{m.px_card_ports()}</span>
			<span class="inline-flex flex-wrap justify-end gap-1">
				{#each ports as p (p)}<span class="port">{p}</span>{/each}
			</span>
		</div>
		<div class="row">
			<span class="text-ink-muted">{m.px_card_version()}</span>
			<span
				class="text-right"
				title={host.proxyVersion ? 'Traefik ' + host.proxyVersion : undefined}
			>
				{host.version
					? host.swarm
						? m.px_card_version_swarm({ version: host.version })
						: m.px_card_version_value({ version: host.version })
					: '–'}
			</span>
		</div>
		<div class="row">
			<span class="text-ink-muted">{m.px_card_routes()}</span><span>{routesText}</span>
		</div>
		{#if host.servesUi && host.uiHostname}
			<div class="flex flex-wrap items-center gap-2 rounded-lg bg-select px-2.5 py-2 text-xs">
				<span class="font-mono">{host.uiHostname}</span><span>{m.px_card_ui_target()}</span>
			</div>
		{/if}
		{#if host.requestsPerMinute != null && !(host.servesUi && routeTotal === 1)}
			<div class="row">
				<span class="text-ink-muted">{m.px_card_requests()}</span>
				<span>{m.px_card_requests_value({ count: host.requestsPerMinute })}</span>
			</div>
		{/if}
		{#if addressUnknown}
			<form
				class="flex flex-col gap-1.5 rounded-lg bg-brand-light px-2.5 py-2"
				onsubmit={saveAddress}
			>
				<span class="text-xs font-semibold">{m.px_addr_title()}</span>
				<span class="text-xs text-ink-muted">{m.px_addr_hint()}</span>
				{#if canManage}
					<span class="flex gap-1.5">
						<input
							class="input h-8 min-w-0 flex-1 font-mono text-[13px]"
							bind:value={addr}
							placeholder="203.0.113.10"
							aria-label={m.px_addr_title()}
							autocomplete="off"
						/>
						<button type="submit" class="btn btn-secondary btn-sm h-8" disabled={saving}>
							{m.px_addr_save()}
						</button>
					</span>
				{/if}
			</form>
		{/if}
		{#if host.state === 'unreachable'}
			<!-- The raw connection error of an offline agent says nothing to the user. -->
			<p class="text-xs text-danger-ink" title={host.message}>{m.par3_px_unreachable()}</p>
		{:else if host.message && host.state !== 'running'}
			<p class="text-xs break-words text-danger-ink">{host.message}</p>
		{/if}
		{#if host.serverTlsActive}
			<p class="rounded-lg bg-chip-warn px-2.5 py-2 text-xs text-[#92400e]">
				{m.px_server_tls_warning()}
			</p>
		{/if}
	{/if}
	<div
		class="mt-auto flex items-center justify-between gap-2 border-t border-line-soft pt-2.5 text-xs text-ink-muted"
	>
		<span>{host.configured ? footer : ''}</span>
		<a
			href="/domains?host={encodeURIComponent(host.environmentId)}"
			class="font-semibold text-brand-blue"
		>
			{m.px_card_routes_link()}
		</a>
	</div>
</article>

<style>
	.row {
		display: flex;
		justify-content: space-between;
		gap: 8px;
		font-size: 13px;
	}
	.port {
		font-family: var(--font-mono);
		font-size: 12px;
		padding: 2px 8px;
		border-radius: 6px;
		background: var(--color-chip-ok);
		color: var(--color-success-ink);
		white-space: nowrap;
	}
</style>
