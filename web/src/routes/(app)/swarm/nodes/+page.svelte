<script lang="ts">
	import { page } from '$app/state';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import HelpButton from '#lib/components/HelpButton.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import SwarmGate from '#lib/components/swarm/SwarmGate.svelte';
	import SwarmHeader from '#lib/components/swarm/SwarmHeader.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, formatNumber, m } from '#lib/i18n.ts';
	import {
		reservedPercent,
		swarmEnvId,
		swarmReady,
		swarmSubtitle,
		type SwarmNode
	} from '#lib/swarm.ts';

	type Availability = SwarmNode['availability'];

	let environments = $state<Environment[] | undefined>();
	let nodes = $state<SwarmNode[] | undefined>();
	let failure = $state('');
	let busy = $state('');
	let drainNode = $state<SwarmNode | undefined>();
	function drainText(count: number): string {
		if (count === 0) return m.fx050_drain_none();
		if (count === 1) return m.fx050_drain_one();
		return m.swarm_drain_text({ count });
	}
	let drainOpen = $state(false);

	const envId = $derived(swarmEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(environments?.find((e) => e.id === envId));
	const ready = $derived(swarmReady(env));
	const canManage = $derived(session.canEnv('swarm:manage', envId));

	useBreadcrumbs(() => [
		...(env ? [{ label: env.name, href: '/hosts' }] : []),
		{ label: m.swarm_nodes_title() }
	]);

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!swarmReady(environments.find((e) => e.id === envId))) {
				nodes = [];
				return;
			}
			nodes = await call(
				api.GET('/environments/{envId}/swarm/nodes', { params: { path: { envId } } })
			);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 5_000);

	const AVAIL: { value: Availability; label: () => string; hint: () => string }[] = [
		{ value: 'active', label: m.swarm_avail_active, hint: m.swarm_avail_active_hint },
		{ value: 'pause', label: m.swarm_avail_pause, hint: m.swarm_avail_pause_hint },
		{ value: 'drain', label: m.swarm_avail_drain, hint: m.swarm_avail_drain_hint }
	];

	function choose(n: SwarmNode, value: Availability) {
		if (n.availability === value) return;
		if (value === 'drain' && n.tasks > 0) {
			drainNode = n;
			drainOpen = true;
			return;
		}
		void setAvailability(n, value);
	}

	async function setAvailability(n: SwarmNode, value: Availability) {
		busy = n.id;
		try {
			await call(
				api.PATCH('/environments/{envId}/swarm/nodes/{nodeId}', {
					params: { path: { envId, nodeId: n.id } },
					body: { availability: value }
				})
			);
			toasts.success(
				m.swarm_avail_changed({
					name: n.name,
					availability: AVAIL.find((a) => a.value === value)?.label() ?? value
				})
			);
			drainOpen = false;
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = '';
		}
	}
</script>

<svelte:head><title>{m.swarm_nodes_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<SwarmHeader title={m.swarm_nodes_title()} subtitle={swarmSubtitle(env)} />
	<SwarmGate {environments} {env} {failure} />

	{#if ready && nodes}
		<div class="card relative overflow-x-auto rounded-xl">
			<table class="data-table min-w-[960px]">
				<caption class="sr-only">{m.swarm_nodes_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.swarm_col_node()}</th>
						<th scope="col">{m.swarm_col_status()}</th>
						<th scope="col">
							<span class="inline-flex items-center gap-1.5">
								{m.swarm_col_availability()}<HelpButton
									id="swarm.nodes.availability"
									label={m.swarm_col_availability()}
								/>
							</span>
						</th>
						<th scope="col">{m.swarm_col_resources()}</th>
						<th scope="col" class="text-right">{m.swarm_col_tasks()}</th>
						<th scope="col">{m.swarm_col_engine()}</th>
						<th scope="col">{m.swarm_col_address()}</th>
					</tr>
				</thead>
				<tbody>
					{#each nodes as n (n.id)}
						<tr>
							<td>
								<div class="flex flex-col gap-0.5">
									<span class="flex items-center gap-2 font-semibold">
										{n.name}
										{#if n.self}
											<span
												class="rounded bg-chip-info px-1.5 text-[10px] font-semibold tracking-wide text-[#075985] uppercase"
											>
												{m.swarm_this_node()}
											</span>
										{/if}
									</span>
									<span class="text-xs text-ink-muted">
										{n.role === 'manager' ? m.swarm_role_manager() : m.swarm_role_worker()}{n.leader
											? ` · ${m.swarm_leader()}`
											: n.reachability
												? ` · ${n.reachability === 'reachable' ? m.swarm_reachable() : m.swarm_unreachable()}`
												: ''}
									</span>
								</div>
							</td>
							<td>
								<span
									class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[.04em] uppercase {n.state ===
									'ready'
										? 'bg-chip-ok text-[#0F766E]'
										: 'bg-chip-error text-danger-ink'}"
									title={n.message ?? ''}
								>
									<span
										class="size-1.5 rounded-full {n.state === 'ready'
											? 'bg-dot-ok'
											: 'bg-status-danger'}"
									></span>{n.state}
								</span>
							</td>
							<td>
								{#if canManage}
									<div
										class="inline-flex gap-0.5 rounded-[9px] bg-[#f1f3f7] p-[3px]"
										role="radiogroup"
										aria-label={m.swarm_avail_change() + ' ' + n.name}
									>
										{#each AVAIL as a (a.value)}
											<button
												type="button"
												role="radio"
												aria-checked={n.availability === a.value}
												title={a.hint()}
												disabled={busy === n.id}
												class="h-7 rounded-[7px] px-3 text-xs {n.availability === a.value
													? 'bg-card font-semibold shadow-[0_1px_2px_rgba(16,24,40,.12)] ' +
														(a.value === 'drain'
															? 'text-[#92400E]'
															: a.value === 'pause'
																? 'text-warning-ink'
																: 'text-[#0F766E]')
													: 'font-medium text-ink-muted'}"
												onclick={() => choose(n, a.value)}
											>
												{a.label()}
											</button>
										{/each}
									</div>
								{:else}
									<span class="text-xs font-bold uppercase">{n.availability}</span>
								{/if}
							</td>
							<td>
								<div class="flex flex-col gap-0.5 text-[13px]">
									<span>
										{m.swarm_resources({
											cpus: formatNumber(n.cpus, 1),
											memory: formatBytes(n.memoryBytes)
										})}
									</span>
									<span class="text-xs text-ink-muted">
										{m.swarm_reserved_line({
											cpu: reservedPercent(n.reservedCpus, n.cpus) ?? 0,
											ram: reservedPercent(n.reservedMemoryBytes, n.memoryBytes) ?? 0
										})}
									</span>
								</div>
							</td>
							<td class="text-right tabular-nums">{n.tasks}</td>
							<td class="text-ink-muted">{n.engineVersion ?? '–'}</td>
							<td class="font-mono text-xs text-ink-muted">{n.address ?? '–'}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		<p class="text-xs text-ink-muted">{m.swarm_nodes_help()}</p>
	{:else if env && env.status === 'online' && !nodes && !failure}
		<div class="card p-6"><Spinner label={m.common_loading()} /></div>
	{/if}
</div>

<ConfirmDialog
	bind:open={drainOpen}
	title={m.swarm_drain_title({ name: drainNode?.name ?? '' })}
	description={drainText(drainNode?.tasks ?? 0)}
	confirmLabel={m.swarm_drain_confirm()}
	busy={!!busy}
	onconfirm={() => {
		if (drainNode) void setAvailability(drainNode, 'drain');
	}}
/>
