<script lang="ts">
	import { Lock } from '@lucide/svelte';
	import KubeHeader from '#lib/components/KubeHeader.svelte';
	import KubeYamlDialog from '#lib/components/KubeYamlDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { age, type KubeConfigObject } from '#lib/kubernetes.ts';
	import { KubePage } from '#lib/kubernetes-page.svelte.ts';
	import '#lib/kubernetes.css';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const kube = new KubePage();
	useBreadcrumbs(() => [
		...(kube.env ? [{ label: kube.env.name, href: '/hosts' }] : []),
		{ label: m.k8s_nav_config() }
	]);

	let objects = $state<KubeConfigObject[] | undefined>();
	let failure = $state('');
	let filter = $state<'all' | 'ConfigMap' | 'Secret'>('all');
	let yaml = $state<KubeConfigObject | undefined>();
	let yamlOpen = $state(false);

	const shown = $derived((objects ?? []).filter((o) => filter === 'all' || o.kind === filter));

	async function load() {
		if (!(await kube.loadBase())) {
			objects = undefined;
			return;
		}
		try {
			objects = await call(api.GET('/environments/{envId}/kubernetes/configs', kube.nsQuery));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 30_000);
	$effect(() => {
		void [kube.namespace, kube.envId];
		void refresh();
	});
</script>

<svelte:head><title>{m.k8s_nav_config()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<KubeHeader {kube} title={m.k8s_nav_config()} />
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	{#if kube.overview}
		<section
			aria-label={m.k8s_nav_config()}
			class="overflow-hidden rounded-xl border border-line bg-card"
		>
			<div class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3">
				<b class="font-display text-base">{m.k8s_nav_config()}</b>
				<div
					role="group"
					aria-label={m.k8s_col_kind()}
					class="inline-flex gap-0.5 rounded-[9px] bg-[#F1F3F7] p-[3px]"
				>
					{#each [['all', m.k8s_filter_all()], ['ConfigMap', 'ConfigMaps'], ['Secret', 'Secrets']] as [k, label] (k)}
						{@const n = (objects ?? []).filter((o) => k === 'all' || o.kind === k).length}
						<button
							type="button"
							aria-pressed={filter === k}
							class="h-7 rounded-[7px] px-2.5 text-xs {filter === k
								? 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]'
								: 'font-medium text-ink-muted'}"
							onclick={() => (filter = k as typeof filter)}
						>
							{label}
							{n}
						</button>
					{/each}
				</div>
			</div>
			<p
				class="flex items-center gap-2 border-b border-line bg-page px-4 py-2 text-xs text-ink-muted"
			>
				<Lock class="size-3.5" aria-hidden="true" />{m.k8s_secret_values_hidden()}
			</p>
			{#if !objects}
				<div class="p-4"><Spinner label={m.k8s_loading()} /></div>
			{:else}
				<div class="overflow-x-auto">
					<table class="k8s-table w-full">
						<thead>
							<tr>
								<th scope="col" class="w-[28%]">{m.k8s_col_name()}</th>
								<th scope="col" class="w-[18%]">{m.k8s_col_kind()}</th>
								<th scope="col">{m.k8s_col_keys()}</th>
								<th scope="col" class="w-[8%]">{m.k8s_col_age()}</th>
							</tr>
						</thead>
						<tbody>
							{#each shown as o (o.kind + o.namespace + o.name)}
								<tr>
									<th scope="row">
										{#if o.kind === 'ConfigMap'}
											<button
												type="button"
												class="flex flex-col gap-0.5 text-left"
												onclick={() => {
													yaml = o;
													yamlOpen = true;
												}}
											>
												<span class="text-[13px] font-semibold text-brand-blue">{o.name}</span>
												<span class="text-xs text-ink-muted">{o.namespace}</span>
											</button>
										{:else}
											<span class="flex flex-col gap-0.5">
												<span class="text-[13px] font-semibold">{o.name}</span>
												<span class="text-xs text-ink-muted">{o.namespace}</span>
											</span>
										{/if}
									</th>
									<td>
										<span class="flex flex-col gap-0.5">
											<span
												class="w-fit rounded-md px-2 py-0.5 text-xs {o.kind === 'Secret'
													? 'bg-[#FEF3C7] text-[#92400E]'
													: 'bg-[#EAF1FC] text-[#1F4B99]'}"
											>
												{o.kind}
											</span>
											{#if o.type}<span class="text-[11px] text-ink-muted">{o.type}</span>{/if}
										</span>
									</td>
									<td>
										<span class="flex flex-wrap gap-1">
											{#each o.keys as k (k)}
												<span class="rounded bg-[#F1F3F7] px-1.5 py-0.5 font-mono text-[11px]">
													{k}
												</span>
											{:else}
												<span class="text-xs text-ink-muted">–</span>
											{/each}
										</span>
									</td>
									<td>
										<span class="text-xs whitespace-nowrap text-ink-muted">{age(o.createdAt)}</span>
									</td>
								</tr>
							{:else}
								<tr>
									<td colspan="4" class="text-center text-ink-muted">{m.k8s_no_configs()}</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</section>
	{/if}
</div>

{#if yaml}
	<KubeYamlDialog
		bind:open={yamlOpen}
		envId={kube.envId}
		kind="ConfigMap"
		namespace={yaml.namespace}
		name={yaml.name}
	/>
{/if}
