<script lang="ts">
	/** The "Tunnel" card on /domains/proxy (M29): one block per host with a tunnel. */
	import DotLabel from '#lib/components/domains/DotLabel.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { m } from '#lib/i18n.ts';
	import {
		tunnelStateLabel,
		tunnelStateTone,
		type ProxyHost,
		type ProxyTunnel
	} from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';

	let {
		tunnels,
		hosts,
		busy = false,
		ontoggle
	}: {
		tunnels: ProxyTunnel[];
		hosts: ProxyHost[];
		busy?: boolean;
		ontoggle: (t: ProxyTunnel, on: boolean) => void;
	} = $props();

	const uid = $props.id();
	const configured = $derived(tunnels.filter((t) => t.configured));
	const canSetup = $derived(hosts.some((h) => session.canEnv('proxy:manage', h.environmentId)));
	// The card's badge: the worst state of the configured tunnels.
	const order: ProxyTunnel['state'][] = [
		'error',
		'unreachable',
		'connecting',
		'pending',
		'connected',
		'stopped',
		'off'
	];
	const worst = $derived(
		[...configured].sort((a, b) => order.indexOf(a.state) - order.indexOf(b.state))[0]
	);

	function routed(t: ProxyTunnel) {
		return t.hostnames.filter((h) => h.status === 'routed');
	}
	function http(t: ProxyTunnel) {
		return t.hostnames.filter((h) => h.status !== 'tcp' && h.status !== 'extra');
	}
	function connText(t: ProxyTunnel): string {
		if (!t.connections.length) return m.tun_card_no_connections();
		return m.tun_card_connections({
			count: t.connections.length,
			locations: (t.locations ?? []).join(', ')
		});
	}
</script>

<section
	class="flex flex-col gap-2.5 rounded-xl p-5 {configured.length
		? 'card'
		: 'border border-dashed border-line-strong bg-brand-light'}"
	aria-labelledby="{uid}-tun"
>
	<div class="flex items-center justify-between gap-2">
		<h2 id="{uid}-tun" class="font-display text-base font-bold">{m.px_tunnel_title()}</h2>
		{#if worst}
			<StatusChip tone={tunnelStateTone(worst.state)} label={tunnelStateLabel(worst.state)} />
		{:else}
			<span
				class="rounded-full bg-[#e9edf3] px-2 py-[3px] text-[11px] font-bold tracking-[.05em] text-ink-muted"
			>
				{m.tun_badge_none()}
			</span>
		{/if}
	</div>
	{#if !configured.length}
		<span class="text-[13px] leading-relaxed text-ink-muted">{m.tun_card_intro()}</span>
	{:else}
		<span class="text-[13px] leading-relaxed text-ink-muted">{m.tun_card_intro_short()}</span>
		{#each configured as t (t.environmentId)}
			{@const can = session.canEnv('proxy:manage', t.environmentId)}
			<div class="flex flex-col gap-2 border-t border-line-soft pt-2.5 text-[13px]">
				<div class="flex items-center justify-between gap-2">
					<b class="break-all">{t.environmentName}</b>
					<span class="flex items-center gap-2">
						<DotLabel tone={tunnelStateTone(t.state)} label={tunnelStateLabel(t.state)} />
						<button
							type="button"
							role="switch"
							aria-checked={t.enabled}
							aria-label={m.tun_card_toggle({ host: t.environmentName })}
							disabled={!can || busy}
							class="relative inline-block h-[22px] w-10 flex-none rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-60 {t.enabled
								? 'bg-brand-blue'
								: 'bg-line-strong'}"
							onclick={() => ontoggle(t, !t.enabled)}
						>
							<span
								class="absolute top-[3px] size-4 rounded-full bg-white transition-all {t.enabled
									? 'left-[21px]'
									: 'left-[3px]'}"
							></span>
						</button>
					</span>
				</div>
				<div class="row">
					<span class="text-ink-muted">{m.tun_card_edges()}</span>
					<span class="text-right">{t.enabled ? connText(t) : '–'}</span>
				</div>
				<div class="row">
					<span class="text-ink-muted">{m.tun_card_hostnames()}</span>
					<span class="text-right">
						{m.tun_card_hostnames_value({ routed: routed(t).length, total: http(t).length })}
					</span>
				</div>
				{#if routed(t).length}
					<span class="flex flex-wrap gap-1">
						{#each routed(t) as h (h.hostname)}<span class="host">{h.hostname}</span>{/each}
					</span>
				{/if}
				{#if t.enabled && (t.state === 'error' || t.state === 'connecting') && (t.message || t.lastError)}
					<p class="text-xs break-words text-danger-ink">{t.message ?? t.lastError}</p>
				{/if}
				<a
					href="/domains/proxy/tunnel?host={encodeURIComponent(t.environmentId)}&step=4"
					class="self-start text-xs font-semibold text-brand-blue"
				>
					{m.tun_card_details()}
				</a>
			</div>
		{/each}
		<span class="text-xs leading-relaxed text-ink-muted">{m.tun_card_tls()}</span>
	{/if}
	{#if canSetup}
		<a href="/domains/proxy/tunnel" class="btn btn-secondary btn-sm self-start">
			{configured.length ? m.tun_card_setup_more() : m.px_tunnel_button()}
		</a>
	{/if}
</section>

<style>
	.row {
		display: flex;
		justify-content: space-between;
		gap: 8px;
	}
	.host {
		font-family: var(--font-mono);
		font-size: 12px;
		padding: 2px 8px;
		border-radius: 6px;
		background: var(--color-chip-ok);
		color: var(--color-success-ink);
		white-space: nowrap;
	}
</style>
