<script lang="ts">
	import KubeHeader from '#lib/components/KubeHeader.svelte';
	import KubeYamlDialog from '#lib/components/KubeYamlDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { age, type KubeIngress, type KubeService } from '#lib/kubernetes.ts';
	import { KubePage } from '#lib/kubernetes-page.svelte.ts';
	import '#lib/kubernetes.css';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const kube = new KubePage();
	useBreadcrumbs(() => [
		...(kube.env ? [{ label: kube.env.name, href: '/hosts' }] : []),
		{ label: m.k8s_nav_services() }
	]);

	let services = $state<KubeService[] | undefined>();
	let ingresses = $state<KubeIngress[] | undefined>();
	let failure = $state('');
	let yaml = $state<{ kind: 'Service' | 'Ingress'; namespace: string; name: string } | undefined>();
	let yamlOpen = $state(false);

	async function load() {
		if (!(await kube.loadBase())) {
			services = ingresses = undefined;
			return;
		}
		try {
			const r = await call(api.GET('/environments/{envId}/kubernetes/services', kube.nsQuery));
			services = r.services;
			ingresses = r.ingresses;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 15_000);
	$effect(() => {
		void [kube.namespace, kube.envId];
		void refresh();
	});

	function show(kind: 'Service' | 'Ingress', namespace: string, name: string) {
		yaml = { kind, namespace, name };
		yamlOpen = true;
	}
</script>

<svelte:head><title>{m.k8s_nav_services()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<KubeHeader {kube} title={m.k8s_nav_services()} />
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	{#if kube.overview}
		<section
			aria-label={m.k8s_services()}
			class="overflow-hidden rounded-xl border border-line bg-card"
		>
			<div class="border-b border-line px-4 py-3">
				<b class="font-display text-base">{m.k8s_services()} {services?.length ?? ''}</b>
			</div>
			{#if !services}
				<div class="p-4"><Spinner label={m.k8s_loading()} /></div>
			{:else}
				<table class="k8s-table w-full">
					<thead>
						<tr>
							<th scope="col">{m.k8s_col_name()}</th>
							<th scope="col">{m.k8s_col_type()}</th>
							<th scope="col">{m.k8s_col_cluster_ip()}</th>
							<th scope="col">{m.k8s_col_ports()}</th>
							<th scope="col">{m.k8s_col_external()}</th>
							<th scope="col">{m.k8s_col_age()}</th>
						</tr>
					</thead>
					<tbody>
						{#each services as s (s.namespace + '/' + s.name)}
							<tr>
								<th scope="row">
									<button
										type="button"
										class="flex flex-col gap-0.5 text-left"
										onclick={() => show('Service', s.namespace, s.name)}
									>
										<span class="text-[13px] font-semibold text-brand-blue">{s.name}</span>
										<span class="text-xs text-ink-muted">{s.namespace}</span>
									</button>
								</th>
								<td><span class="rounded-md bg-[#F1F3F7] px-2 py-0.5 text-xs">{s.type}</span></td>
								<td><span class="font-mono text-xs">{s.clusterIP || '–'}</span></td>
								<td><span class="font-mono text-xs">{s.ports.join(', ') || '–'}</span></td>
								<td><span class="font-mono text-xs">{s.externalIPs.join(', ') || '–'}</span></td>
								<td>
									<span class="text-xs whitespace-nowrap text-ink-muted">{age(s.createdAt)}</span>
								</td>
							</tr>
						{:else}
							<tr><td colspan="6" class="text-center text-ink-muted">{m.k8s_no_services()}</td></tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</section>

		<section
			aria-label={m.k8s_ingresses()}
			class="overflow-hidden rounded-xl border border-line bg-card"
		>
			<div class="border-b border-line px-4 py-3">
				<b class="font-display text-base">{m.k8s_ingresses()} {ingresses?.length ?? ''}</b>
			</div>
			{#if ingresses}
				<table class="k8s-table w-full">
					<thead>
						<tr>
							<th scope="col">{m.k8s_col_name()}</th>
							<th scope="col">{m.k8s_col_class()}</th>
							<th scope="col">{m.k8s_col_rules()}</th>
							<th scope="col">TLS</th>
							<th scope="col">{m.k8s_col_address()}</th>
							<th scope="col">{m.k8s_col_age()}</th>
						</tr>
					</thead>
					<tbody>
						{#each ingresses as i (i.namespace + '/' + i.name)}
							<tr>
								<th scope="row">
									<button
										type="button"
										class="flex flex-col gap-0.5 text-left"
										onclick={() => show('Ingress', i.namespace, i.name)}
									>
										<span class="text-[13px] font-semibold text-brand-blue">{i.name}</span>
										<span class="text-xs text-ink-muted">{i.namespace}</span>
									</button>
								</th>
								<td><span class="text-xs">{i.class ?? '–'}</span></td>
								<td>
									<ul class="flex flex-col gap-0.5 font-mono text-xs">
										{#each i.rules as r, n (n)}
											<li>{r.host || '*'}{r.path} → {r.service}{r.port ? `:${r.port}` : ''}</li>
										{/each}
									</ul>
								</td>
								<td><span class="text-xs">{i.tls ? m.k8s_yes() : m.k8s_no()}</span></td>
								<td><span class="font-mono text-xs">{i.address.join(', ') || '–'}</span></td>
								<td>
									<span class="text-xs whitespace-nowrap text-ink-muted">{age(i.createdAt)}</span>
								</td>
							</tr>
						{:else}
							<tr>
								<td colspan="6" class="text-center text-ink-muted">{m.k8s_no_ingresses()}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</section>
	{/if}
</div>

{#if yaml}
	<KubeYamlDialog
		bind:open={yamlOpen}
		envId={kube.envId}
		kind={yaml.kind}
		namespace={yaml.namespace}
		name={yaml.name}
	/>
{/if}
