<script lang="ts">
	import type { Environment } from '#lib/api/client.ts';
	import type { IngressHost } from '#lib/ingress.svelte.ts';
	import type { ProxyRoute } from '#lib/proxy.ts';
	import { platformStatus, TONE_CLASS } from '#lib/platforms.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Details of the cluster hosts below "Hosts und Eingang" (M31): the Edge agent of a
	 * Kubernetes cluster and the overlay networks of a swarm that are not attachable.
	 */
	let {
		environments,
		ingressHosts,
		routes
	}: {
		environments: Environment[];
		ingressHosts: Record<string, IngressHost>;
		routes: ProxyRoute[];
	} = $props();

	// Kubernetes first, then Swarm (as in the design), by name within.
	const clusters = $derived(
		environments
			.filter((e) => (e.runtime === 'kubernetes' || e.runtime === 'swarm') && ingressHosts[e.id])
			.toSorted(
				(a, b) =>
					(a.runtime === 'kubernetes' ? 0 : 1) - (b.runtime === 'kubernetes' ? 0 : 1) ||
					a.name.localeCompare(b.name)
			)
	);

	/** An example target of a route on the cluster, e.g. "dms.kanzlei.svc:8080". */
	function example(envId: string): string | undefined {
		const r = routes.find((x) => x.environmentId === envId && x.target.kind === 'service');
		return r ? `${r.target.service}.${r.target.project}.svc:${r.target.port}` : undefined;
	}

	const mono = 'font-mono text-[12.5px]';

	/** The compose lines that make the networks attachable. */
	function swarmCode(nets: NonNullable<IngressHost['networks']>): string {
		return [
			m.plat_swarm_code_comment(),
			...nets.map((n) => `${n.composeName}: { driver: overlay, attachable: true }`)
		].join('\n');
	}
</script>

{#if clusters.length}
	<div class="grid items-start gap-4 @main-lg:grid-cols-2">
		{#each clusters as env (env.id)}
			{@const ih = ingressHosts[env.id]}
			{@const st = platformStatus(env, ih)}
			<section class="card flex flex-col gap-3.5 p-[18px]">
				<div class="flex items-center justify-between gap-3">
					<h2 class="font-display text-base font-bold">
						{env.name} · {env.runtime === 'kubernetes' ? 'Kubernetes' : 'Swarm'}
					</h2>
					{#if env.runtime === 'swarm' && ih?.networks?.length}
						<span
							class="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap {TONE_CLASS
								.warn.text}"
						>
							<span class="size-[7px] rounded-full {TONE_CLASS.warn.dot}"></span>
							{ih.networks.length === 1
								? m.plat_hint_one()
								: m.plat_hints({ count: ih.networks.length })}
						</span>
					{:else}
						<span
							class="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap {TONE_CLASS[
								st.tone
							].text}"
							title={st.title}
						>
							<span class="size-[7px] rounded-full {TONE_CLASS[st.tone].dot}"></span>
							{st.text}
						</span>
					{/if}
				</div>
				{#if env.runtime === 'kubernetes' && ih?.kubernetes}
					{@const k = ih.kubernetes}
					{@const ex = example(env.id)}
					<dl class="grid grid-cols-[150px_minmax(0,1fr)] gap-x-3 gap-y-2 text-[13px]">
						<dt class="text-ink-muted">{m.plat_k8s_namespace()}</dt>
						<dd class={mono}>{k.namespace}</dd>
						<dt class="text-ink-muted">{m.plat_k8s_deployment()}</dt>
						<dd>
							<span class={mono}>{k.deployment}</span>
							·
							{k.deployed
								? m.plat_k8s_ready({ ready: k.ready ?? 0, desired: k.desired ?? 1 })
								: m.plat_k8s_not_yet()}
						</dd>
						<dt class="text-ink-muted">{m.plat_k8s_access()}</dt>
						<dd title={m.plat_k8s_access_api()}>
							<span class={mono}>{k.deployment}:{k.port}</span>
						</dd>
						<dt class="text-ink-muted">NetworkPolicy</dt>
						<dd>
							{k.networkPolicy || !k.deployed ? m.plat_k8s_policy() : m.plat_k8s_policy_missing()}
						</dd>
						<dt class="text-ink-muted">{m.plat_k8s_targets()}</dt>
						<dd>
							<span class={mono}>{m.plat_k8s_pattern()}</span>{#if ex}, {m.plat_k8s_example()}
								<span class={mono}>{ex}</span>{/if}
						</dd>
					</dl>
					{#if k.message}
						<p class="text-xs text-[#B91C1C]">{k.message}</p>
					{/if}
				{:else if env.runtime === 'swarm'}
					{#if ih?.networks?.length}
						{#each ih.networks as n (n.network)}
							<p class="text-[13px] leading-[1.55]">
								{m.plat_swarm_hint_a()} <span class={mono}>{n.composeName}</span>
								{m.plat_swarm_hint_b()} <b>attachable</b>{m.plat_swarm_hint_c()}
							</p>
						{/each}
						<pre
							class="m-0 overflow-x-auto rounded-lg bg-[#101828] px-3 py-2.5 font-mono text-[11.5px] leading-[1.7] text-[#E2E8F0]">{swarmCode(
								ih.networks
							)}</pre>
						<p class="text-xs text-ink-muted">{m.plat_swarm_redeploy()}</p>
					{:else}
						<p class="text-[13px] leading-[1.55]">{m.plat_swarm_ok()}</p>
					{/if}
				{/if}
			</section>
		{/each}
	</div>
{/if}
