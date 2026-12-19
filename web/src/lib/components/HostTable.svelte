<script lang="ts">
	import { MoreHorizontal } from '@lucide/svelte';
	import Menu from './Menu.svelte';
	import RuntimeBadge from './RuntimeBadge.svelte';
	import { api, call, type Environment } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { envStatusReason } from '#lib/environments.ts';
	import { hostMenuEntries } from '#lib/hostmenu.ts';
	import { runtimeLine } from '#lib/runtimes.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';
	import { ingressHostText, type IngressHost } from '#lib/ingress.svelte.ts';

	let {
		environments,
		stackCounts,
		updateAvailable,
		canManage,
		onenroll,
		onrename,
		onscansettings,
		ondelete,
		onhostshell,
		ingressHosts
	}: {
		environments: Environment[];
		stackCounts: Record<string, number>;
		/** Whether the agent of a host is older than the server. */
		updateAvailable: (env: Environment) => boolean;
		canManage: boolean;
		onenroll: (env: Environment) => void;
		onrename: (env: Environment) => void;
		onscansettings: (env: Environment) => void;
		ondelete: (env: Environment) => void;
		onhostshell: (env: Environment, on: boolean) => void;
		/** How the entrance reaches each host (M30); the column is shown when set. */
		ingressHosts?: Record<string, IngressHost>;
	} = $props();

	type Pill = { label: string; cls: string; dot: string };

	function pill(env: Environment): Pill {
		if (env.status === 'online' && updateAvailable(env))
			return {
				label: m.rt_status_agent_update(),
				cls: 'bg-[#FEF4E2] text-[#92400E]',
				dot: 'bg-[#F59E0B]'
			};
		if (env.status === 'online')
			return { label: m.env_online(), cls: 'bg-[#E6FAF6] text-[#0F766E]', dot: 'bg-[#14B8A6]' };
		if (env.status === 'pending')
			return { label: m.env_pending(), cls: 'bg-select text-brand-blue', dot: 'bg-brand-cyan' };
		return { label: m.env_offline(), cls: 'bg-[#FDECEC] text-[#B91C1C]', dot: 'bg-[#EF4444]' };
	}

	function place(env: Environment): string {
		if (env.location) return env.location;
		if (env.kind === 'local' || env.kind === 'socket') return m.host_card_local();
		return env.hostname ?? '';
	}

	/** Nodes and services (Swarm) or pods (Kubernetes) of online clusters, loaded once per list. */
	let clusterCounts = $state<Record<string, { nodes?: number; items: number }>>({});
	$effect(() => {
		for (const env of environments) {
			if (env.status !== 'online' || clusterCounts[env.id]) continue;
			if (env.runtime === 'swarm' && session.canEnv('swarm:read', env.id)) {
				call(
					api.GET('/environments/{envId}/swarm/services', { params: { path: { envId: env.id } } })
				).then(
					(list) => (clusterCounts[env.id] = { nodes: env.swarm?.nodes, items: list.length }),
					() => undefined
				);
			} else if (env.runtime === 'kubernetes' && session.canEnv('container:read', env.id)) {
				call(
					api.GET('/environments/{envId}/kubernetes/overview', {
						params: { path: { envId: env.id } }
					})
				).then(
					(o) => (clusterCounts[env.id] = { nodes: o.nodes, items: o.pods }),
					() => undefined
				);
			}
		}
	});

	function clusterContent(env: Environment): string | undefined {
		const c = clusterCounts[env.id];
		if (!c) return undefined;
		const parts: string[] = [];
		if (c.nodes !== undefined) parts.push(m.rt_list_nodes({ count: c.nodes }));
		parts.push(
			env.runtime === 'swarm'
				? m.rt_list_services({ count: c.items })
				: m.rt_list_pods({ count: c.items })
		);
		return parts.join(' · ');
	}

	function content(env: Environment): string {
		if (env.status === 'pending') return m.hosts_pending_hint();
		if (env.status !== 'online') {
			return env.lastSeenAt
				? m.host_card_last_seen({ when: formatRelative(env.lastSeenAt) })
				: m.host_card_never_seen();
		}
		const cluster = clusterContent(env);
		if (cluster) return cluster;
		const total = env.containers?.total ?? 0;
		const parts = [
			total === 1 ? m.host_card_container_one() : m.host_card_containers({ count: total })
		];
		const stacks = stackCounts[env.id];
		if (env.primary) parts.push(m.rt_list_con10er_itself());
		else if (stacks)
			parts.push(stacks === 1 ? m.host_card_stack_one() : m.host_card_stacks({ count: stacks }));
		return parts.join(' · ');
	}
</script>

<section class="overflow-hidden rounded-xl border border-line bg-card">
	<div class="overflow-x-auto">
		<table class="host-table w-full">
			<thead>
				<tr>
					<th scope="col" class="w-[17%]">{m.rt_col_name()}</th>
					<th scope="col" class="w-[22%]">{m.rt_col_runtime()}</th>
					<th scope="col" class="w-[22%]">{m.rt_col_labels()}</th>
					{#if ingressHosts}
						<th scope="col" class="w-[14%]">{m.edge_col_ingress()}</th>
					{/if}
					<th scope="col" class="w-[13%]">{m.rt_col_status()}</th>
					<th scope="col" class="w-[21%]">{m.rt_col_content()}</th>
					<th scope="col" class="w-[5%] text-right">
						<span class="sr-only">{m.rt_col_actions()}</span>
					</th>
				</tr>
			</thead>
			<tbody>
				{#each environments as env (env.id)}
					{@const p = pill(env)}
					{@const menu = hostMenuEntries(env, {
						canManage,
						onenroll: () => onenroll(env),
						onrename: () => onrename(env),
						onscansettings: () => onscansettings(env),
						ondelete: () => ondelete(env),
						onhostshell: (on) => onhostshell(env, on)
					})}
					<tr>
						<th scope="row">
							<div class="flex flex-col gap-0.5">
								<span class="font-display text-sm font-bold break-all">{env.name}</span>
								<span class="text-xs font-normal text-ink-muted">{place(env)}</span>
							</div>
						</th>
						<td>
							<div class="flex flex-col items-start gap-1">
								<RuntimeBadge {env} />
								<span class="text-xs text-ink-muted">{runtimeLine(env)}</span>
							</div>
						</td>
						<td>
							{#if env.labels?.length}
								<ul class="flex flex-wrap gap-1.5" aria-label={m.host2_field_labels()}>
									{#each env.labels as l (l)}
										<li
											class="rounded-md px-2 py-0.5 font-mono text-xs {l.startsWith('env=')
												? 'bg-select text-brand-blue'
												: 'bg-[#f1f3f7] text-[#344054]'}"
										>
											{l}
										</li>
									{/each}
								</ul>
							{:else}
								<span class="text-xs text-ink-faint">–</span>
							{/if}
						</td>
						{#if ingressHosts}
							{@const ih = ingressHosts[env.id]}
							<td
								class={ih?.state === 'needs_agent' || ih?.state === 'agent_update'
									? 'text-[#92400e]'
									: ih?.state === 'unsupported' || ih?.state === 'none'
										? 'text-ink-muted'
										: ''}
							>
								{ih ? ingressHostText(ih) : '–'}
							</td>
						{/if}
						<td>
							<span
								class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[.04em] whitespace-nowrap uppercase {p.cls}"
								title={env.status === 'online' ? undefined : envStatusReason(env)}
							>
								<span class="size-1.5 rounded-full {p.dot}" aria-hidden="true"></span>{p.label}
							</span>
						</td>
						<td>
							{#if env.status === 'online'}
								<a
									href="/containers?env={encodeURIComponent(env.id)}"
									class="text-[13px] text-ink hover:text-brand-blue hover:underline"
								>
									{content(env)}
								</a>
							{:else if env.lastSeenAt}
								<time
									class="text-[13px]"
									datetime={env.lastSeenAt}
									title={formatDateTime(env.lastSeenAt)}
								>
									{content(env)}
								</time>
							{:else}
								<span class="text-[13px]">{content(env)}</span>
							{/if}
						</td>
						<td class="text-right">
							{#if menu.length}
								<Menu
									label={m.hosts_actions_for({ name: env.name })}
									items={menu}
									triggerClass="inline-grid size-8 place-items-center rounded-lg border border-line bg-card hover:bg-page"
								>
									{#snippet trigger()}<MoreHorizontal
											class="size-4 text-ink-muted"
											aria-hidden="true"
										/>{/snippet}
								</Menu>
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
</section>

<style>
	.host-table {
		border-collapse: separate;
		border-spacing: 0;
	}
	.host-table thead th {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 16px;
		background: #f8fafc;
		border-bottom: 1px solid var(--color-line);
	}
	.host-table tbody th,
	.host-table td {
		text-align: left;
		padding: 12px 16px;
		border-bottom: 1px solid #eef1f6;
		vertical-align: middle;
	}
	.host-table td {
		font-size: 13px;
	}
	.host-table td.text-right {
		text-align: right;
	}
	.host-table tbody tr:last-child td,
	.host-table tbody tr:last-child th {
		border-bottom: 0;
	}
</style>
