<script lang="ts">
	import KubeHeader from '#lib/components/KubeHeader.svelte';
	import KubeYamlDialog from '#lib/components/KubeYamlDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { age, bytes, type KubeNode } from '#lib/kubernetes.ts';
	import { KubePage } from '#lib/kubernetes-page.svelte.ts';
	import '#lib/kubernetes.css';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const kube = new KubePage();
	useBreadcrumbs(() => [
		...(kube.env ? [{ label: kube.env.name, href: '/hosts' }] : []),
		{ label: m.k8s_nav_nodes() }
	]);

	let nodes = $state<KubeNode[] | undefined>();
	let failure = $state('');
	let yamlName = $state('');
	let yamlOpen = $state(false);

	async function load() {
		if (!(await kube.loadBase())) {
			nodes = undefined;
			return;
		}
		try {
			nodes = await call(api.GET('/environments/{envId}/kubernetes/nodes', kube.path));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 15_000);
	$effect(() => {
		void kube.envId;
		void refresh();
	});
</script>

<svelte:head><title>{m.k8s_nav_nodes()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<KubeHeader {kube} title={m.k8s_nav_nodes()} namespaces={false} />
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	{#if kube.overview}
		<section
			aria-label={m.k8s_nav_nodes()}
			class="overflow-hidden rounded-xl border border-line bg-card"
		>
			<div class="border-b border-line px-4 py-3">
				<b class="font-display text-base">{m.k8s_nav_nodes()} {nodes?.length ?? ''}</b>
			</div>
			{#if !nodes}
				<div class="p-4"><Spinner label={m.k8s_loading()} /></div>
			{:else}
				<div class="overflow-x-auto">
					<table class="k8s-table w-full">
						<thead>
							<tr>
								<th scope="col">{m.k8s_col_name()}</th>
								<th scope="col">{m.k8s_col_status()}</th>
								<th scope="col">{m.k8s_col_roles()}</th>
								<th scope="col">{m.k8s_col_version()}</th>
								<th scope="col">{m.k8s_col_ip()}</th>
								<th scope="col">{m.k8s_col_resources()}</th>
								<th scope="col">{m.k8s_nav_pods()}</th>
								<th scope="col">{m.k8s_col_age()}</th>
							</tr>
						</thead>
						<tbody>
							{#each nodes as n (n.name)}
								<tr>
									<th scope="row">
										<button
											type="button"
											class="flex flex-col gap-0.5 text-left"
											onclick={() => {
												yamlName = n.name;
												yamlOpen = true;
											}}
										>
											<span class="text-[13px] font-semibold text-brand-blue">{n.name}</span>
											<span class="text-xs text-ink-muted">{n.osImage}</span>
										</button>
									</th>
									<td>
										<span class="flex flex-col gap-1">
											<span
												class="inline-flex w-fit items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[.04em] uppercase {n.ready
													? 'bg-[#E6FAF6] text-[#0F766E]'
													: 'bg-[#FDECEC] text-[#B91C1C]'}"
											>
												<span
													class="size-1.5 rounded-full {n.ready ? 'bg-[#14B8A6]' : 'bg-[#EF4444]'}"
													aria-hidden="true"
												></span>
												{n.ready ? 'Ready' : 'NotReady'}
											</span>
											{#if n.unschedulable}<span class="text-[11px] text-[#92400E]">
													{m.k8s_cordoned()}
												</span>{/if}
											{#each n.conditions as c (c)}<span class="text-[11px] text-[#B91C1C]">
													{c}
												</span>{/each}
										</span>
									</td>
									<td><span class="text-xs">{n.roles.join(', ') || '–'}</span></td>
									<td><span class="font-mono text-xs">{n.version}</span></td>
									<td><span class="font-mono text-xs">{n.internalIP || '–'}</span></td>
									<td>
										<span class="text-xs whitespace-nowrap">
											{m.k8s_node_resources({ cpu: n.cpu, memory: bytes(n.memoryBytes) })}
										</span>
									</td>
									<td><span class="text-xs tabular-nums">{n.pods}/{n.podCapacity}</span></td>
									<td>
										<span class="text-xs whitespace-nowrap text-ink-muted">{age(n.createdAt)}</span>
									</td>
								</tr>
							{:else}
								<tr><td colspan="8" class="text-center text-ink-muted">{m.k8s_no_nodes()}</td></tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</section>
	{/if}
</div>

{#if yamlName}
	<KubeYamlDialog bind:open={yamlOpen} envId={kube.envId} kind="Node" name={yamlName} />
{/if}
