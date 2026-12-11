<script lang="ts">
	import KubeHeader from '#lib/components/KubeHeader.svelte';
	import KubePodTable from '#lib/components/KubePodTable.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { podTone, type KubePod } from '#lib/kubernetes.ts';
	import { KubePage } from '#lib/kubernetes-page.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const kube = new KubePage();
	useBreadcrumbs(() => [
		...(kube.env ? [{ label: kube.env.name, href: '/hosts' }] : []),
		{ label: m.k8s_nav_pods() }
	]);

	let pods = $state<KubePod[] | undefined>();
	let failure = $state('');
	let query = $state('');
	let problems = $state(false);

	const shown = $derived(
		(pods ?? []).filter(
			(p) =>
				(!problems || podTone(p.status) !== 'ok') &&
				(!query.trim() || `${p.namespace}/${p.name} ${p.node}`.includes(query.trim()))
		)
	);
	const problemCount = $derived((pods ?? []).filter((p) => podTone(p.status) !== 'ok').length);

	async function load() {
		if (!(await kube.loadBase())) {
			pods = undefined;
			return;
		}
		try {
			pods = await call(api.GET('/environments/{envId}/kubernetes/pods', kube.nsQuery));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 10_000);
	$effect(() => {
		void [kube.namespace, kube.envId];
		void refresh();
	});
</script>

<svelte:head><title>{m.k8s_nav_pods()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<KubeHeader {kube} title={m.k8s_nav_pods()} />
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	{#if kube.overview}
		<section
			aria-label={m.k8s_nav_pods()}
			class="overflow-hidden rounded-xl border border-line bg-card"
		>
			<div class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3">
				<b class="font-display text-base">{m.k8s_pods_count({ count: pods?.length ?? 0 })}</b>
				<div class="flex flex-wrap items-center gap-3">
					<label class="flex items-center gap-2 text-[13px]">
						<input type="checkbox" bind:checked={problems} class="accent-brand-blue" />
						{m.k8s_only_problems({ count: problemCount })}
					</label>
					<SearchField bind:value={query} label={m.k8s_search_pods()} />
				</div>
			</div>
			{#if !pods}
				<div class="p-4"><Spinner label={m.k8s_loading()} /></div>
			{:else}
				<KubePodTable envId={kube.envId} pods={shown} showNamespace />
			{/if}
		</section>
	{/if}
</div>
