<script lang="ts">
	import { Ellipsis, ExternalLink, Plus, Server } from '@lucide/svelte';
	import Menu from '../Menu.svelte';
	import Notice from '../Notice.svelte';
	import PageHeader from '../PageHeader.svelte';
	import Spinner from '../Spinner.svelte';
	import PlanCard from './PlanCard.svelte';
	import type { Environment } from '#lib/api/client.ts';
	import { planName, type CloudWorkspace } from '#lib/cloud.svelte.ts';
	import { envStatusLabel, envStatusReason } from '#lib/environments.ts';
	import { hostMenuEntries } from '#lib/hostmenu.ts';
	import { m } from '#lib/i18n.ts';
	import { engineText } from '#lib/runtimes.ts';

	/**
	 * Hosts a customer of CON10ER Cloud connected (from Cloud Team on), or what they are good for
	 * when the plan has none.
	 */
	let {
		ws,
		hosts,
		stackCounts,
		failure,
		canManage,
		onenroll,
		onrename,
		ondelete,
		onhostshell
	}: {
		ws?: CloudWorkspace;
		hosts?: Environment[];
		stackCounts: Record<string, number>;
		failure: string;
		canManage: boolean;
		onenroll: (env: Environment) => void;
		onrename: (env: Environment) => void;
		ondelete: (env: Environment) => void;
		onhostshell: (env: Environment, on: boolean) => void;
	} = $props();

	const allowed = $derived(ws?.features.ownHosts ?? false);
	/** The first plan with own hosts. */
	const withHosts = $derived(ws?.plans.find((p) => p.features.ownHosts));
	const split = $derived.by(() => {
		if (!ws) return '';
		return ws.cloudStacks === 1
			? m.cloud_hosts_split_one({ own: ws.ownHostStacks })
			: m.cloud_hosts_split({ cloud: ws.cloudStacks, own: ws.ownHostStacks });
	});
	const dot = (e: Environment) =>
		e.status === 'online'
			? 'bg-dot-ok'
			: e.status === 'pending'
				? 'bg-brand-cyan'
				: 'bg-status-danger';
</script>

<div class="flex flex-col gap-5">
	<PageHeader title={m.cloud_hosts_title()} subtitle={m.cloud_hosts_text()}>
		{#snippet actions()}
			{#if canManage && allowed}
				<a href="/hosts/new" class="btn btn-primary">
					<Plus class="size-4" aria-hidden="true" />{m.cloud_hosts_add()}
				</a>
			{/if}
		{/snippet}
	</PageHeader>

	{#if failure}<Notice kind="error" title={m.hosts_load_failed()}>{failure}</Notice>{/if}

	{#if !hosts || !ws}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		{#if !allowed}
			<section class="card flex flex-col items-start gap-3 p-6">
				<span class="grid size-11 place-items-center rounded-xl bg-select text-brand-blue">
					<Server class="size-[22px]" aria-hidden="true" />
				</span>
				<h2 class="font-display text-[17px] font-bold">
					{m.cloud_hosts_plan_title({ plan: withHosts ? planName(withHosts.plan) : '' })}
				</h2>
				<p class="max-w-[60ch] text-sm text-ink-muted">{m.cloud_hosts_plan_text()}</p>
				<a href={ws.upgradeUrl} target="_blank" rel="noopener" class="btn btn-primary">
					{m.cloud_plans_view()}<ExternalLink class="size-4" aria-hidden="true" />
				</a>
			</section>
		{/if}
		{#if allowed || hosts.length}
			<div class="card relative overflow-x-auto">
				{#if hosts.length === 0}
					<p class="p-6 text-sm text-ink-muted">{m.cloud_hosts_none()}</p>
				{:else}
					<table class="data-table">
						<caption class="sr-only">{m.cloud_hosts_title()}</caption>
						<thead>
							<tr>
								<th scope="col">{m.containers_host()}</th>
								<th scope="col">{m.col_state()}</th>
								<th scope="col" class="max-sm:hidden">{m.nav_stacks()}</th>
								<th scope="col" class="w-12"><span class="sr-only">{m.col_actions()}</span></th>
							</tr>
						</thead>
						<tbody>
							{#each hosts as h (h.id)}
								<tr>
									<td>
										<span class="flex items-center gap-3">
											<Server class="size-5 shrink-0 text-ink-muted" aria-hidden="true" />
											<span class="min-w-0">
												<a
													href="/hosts/{encodeURIComponent(h.id)}"
													class="font-semibold text-ink hover:text-brand-blue hover:underline"
												>
													{h.name}
												</a>
												<span class="block text-xs text-ink-faint">
													{h.status === 'online'
														? [h.os, engineText(h)].filter(Boolean).join(' · ')
														: envStatusReason(h)}
												</span>
											</span>
										</span>
									</td>
									<td>
										<span class="inline-flex items-center gap-2">
											<span class="size-2 rounded-full {dot(h)}" aria-hidden="true"></span>
											{h.status === 'online' ? m.cloud_hosts_connected() : envStatusLabel(h)}
										</span>
									</td>
									<td class="tabular-nums max-sm:hidden">{stackCounts[h.id] ?? '–'}</td>
									<td class="text-right">
										<Menu
											triggerClass="btn btn-secondary btn-sm grid w-9 place-items-center px-0 text-ink"
											label={m.cloud_op_more({ name: h.name })}
											items={hostMenuEntries(h, {
												canManage,
												onenroll: () => onenroll(h),
												onrename: () => onrename(h),
												ondelete: () => ondelete(h),
												onhostshell: (on) => onhostshell(h, on)
											})}
										>
											{#snippet trigger()}<Ellipsis class="size-4" aria-hidden="true" />{/snippet}
										</Menu>
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				{/if}
			</div>
		{/if}
		<PlanCard {ws} note={allowed || hosts.length ? split : undefined} />
	{/if}
</div>
