<script lang="ts">
	import DotLabel from '#lib/components/domains/DotLabel.svelte';
	import ModeChip from './ModeChip.svelte';
	import { m } from '#lib/i18n.ts';
	import { ago, gatewayStatus, listText, modeDetail } from '#lib/gatecontrol.ts';
	import type { Gateway } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';

	/** "Gateway pro Host": mode, state, version, heartbeat and routes of every host. */
	let {
		gateways,
		connected,
		ondetails
	}: { gateways: Gateway[]; connected: boolean; ondetails: (g: Gateway) => void } = $props();
	const uid = $props.id();

	// Hosts that can run a gateway; the others are named in the footer.
	// Order: the local host first, then working gateways, updates, problems, hosts without one.
	const rank = (g: Gateway) =>
		!g.configured
			? 4
			: g.state === 'running' && !g.updating
				? 1
				: g.state === 'running' || g.state === 'pending' || g.state === 'pairing'
					? 2
					: 3;
	const rows = $derived(
		gateways
			.filter((g) => g.supported)
			.toSorted(
				(a, b) =>
					Number(b.kind === 'local' && b.configured) - Number(a.kind === 'local' && a.configured) ||
					rank(a) - rank(b) ||
					a.environmentName.localeCompare(b.environmentName)
			)
	);
	const later = $derived(gateways.filter((g) => !g.supported).map((g) => g.environmentName));
	const canSetup = (g: Gateway) => connected && session.canEnv('proxy:manage', g.environmentId);
	const setupHref = (g: Gateway) =>
		`/domains/gatecontrol/gateway?env=${encodeURIComponent(g.environmentId)}`;
</script>

<section class="card overflow-hidden rounded-xl" aria-labelledby="{uid}-t">
	<div
		class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-[18px] py-3.5"
	>
		<div>
			<h2 id="{uid}-t" class="font-display text-base font-bold">{m.gcb_gateways()}</h2>
			<p class="mt-1 text-[13px] text-ink-muted">{m.gc_gw_text()}</p>
		</div>
		{#if connected && rows.some((g) => !g.configured && canSetup(g))}
			<a href="/domains/gatecontrol/gateway" class="btn btn-primary h-9 flex-none text-[13px]">
				{m.gc_gw_setup_new()}
			</a>
		{/if}
	</div>
	<div class="overflow-x-auto">
		<table class="gt w-full min-w-[820px] border-collapse">
			<thead>
				<tr>
					<th scope="col" class="w-[19%]">{m.gc_col_host()}</th>
					<th scope="col" class="w-[21%]">{m.gcb_col_mode()}</th>
					<th scope="col" class="w-[17%]">{m.gcb_col_state()}</th>
					<th scope="col" class="w-[15%]">{m.gc_col_version()}</th>
					<th scope="col" class="w-[12%]">{m.gc_col_heartbeat()}</th>
					<th scope="col" class="w-[7%]">{m.gcb_col_routes()}</th>
					<th scope="col" class="w-[9%] text-right">
						<span class="sr-only">{m.gc_col_actions()}</span>
					</th>
				</tr>
			</thead>
			<tbody>
				{#each rows as g (g.environmentId)}
					{@const st = gatewayStatus(g)}
					<tr>
						<th scope="row">
							<span class="font-display text-sm font-bold break-all">{g.environmentName}</span>
						</th>
						<td>
							{#if g.configured}
								<span class="flex flex-col items-start gap-[3px]">
									<ModeChip mode={g.mode} />
									<span class="text-xs text-ink-muted">{modeDetail(g)}</span>
								</span>
							{:else}
								<span class="text-xs text-ink-faint">–</span>
							{/if}
						</td>
						<td>
							<span title={g.message ?? ''}><DotLabel tone={st.tone} label={st.label} /></span>
						</td>
						<td>
							{#if g.version}
								<span class="font-mono text-xs">
									{g.updating && g.targetVersion ? `${g.version} → ${g.targetVersion}` : g.version}
								</span>
							{:else}
								<span class="text-xs text-ink-faint">–</span>
							{/if}
						</td>
						<td>
							<span class="text-xs text-ink-muted">{g.configured ? ago(g.lastSeen) : '–'}</span>
						</td>
						<td><b class="tabular-nums">{g.routes}</b></td>
						<td class="text-right">
							{#if g.configured}
								<button
									type="button"
									class="text-[13px] font-semibold whitespace-nowrap text-brand-blue hover:underline"
									onclick={() => ondetails(g)}
								>
									{m.gc_details()}
								</button>
							{:else if canSetup(g)}
								<a
									href={setupHref(g)}
									class="text-[13px] font-semibold whitespace-nowrap text-brand-blue hover:underline"
								>
									{m.gc_gw_setup()}
								</a>
							{/if}
						</td>
					</tr>
				{:else}
					<tr>
						<td colspan="7" class="py-6 text-center text-ink-muted">{m.gc_gw_none()}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
	<p class="border-t border-line px-[18px] py-2.5 text-xs text-ink-muted">
		{m.gc_gw_footer()}
		{#if later.length}
			{m.gc_gw_footer_later({ hosts: listText(later) })}
		{/if}
	</p>
</section>

<style>
	.gt thead th {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: var(--color-brand-light);
		border-bottom: 1px solid var(--color-line);
	}
	.gt tbody th {
		text-align: left;
		font-weight: 400;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.gt td {
		font-size: 13px;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.gt tbody tr:last-child td,
	.gt tbody tr:last-child th {
		border-bottom: 0;
	}
</style>
