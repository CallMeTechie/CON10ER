<script lang="ts">
	import '#lib/runtime-pages.css';
	/** Header of the Kubernetes pages: title, badge, cluster line and namespace choice. */
	import { ChevronDown } from '@lucide/svelte';
	import type { Snippet } from 'svelte';
	import Notice from './Notice.svelte';
	import { envStatusReason } from '#lib/environments.ts';
	import type { KubePage } from '#lib/kubernetes-page.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		kube,
		title,
		actions,
		namespaces = true
	}: {
		kube: KubePage;
		title: string;
		actions?: Snippet;
		/** Show the namespace choice (not on cluster-wide pages such as nodes). */
		namespaces?: boolean;
	} = $props();

	const uid = $props.id();
	const o = $derived(kube.overview);
	const line = $derived.by(() => {
		if (!kube.env) return '';
		const parts = [kube.env.name];
		if (o?.version) parts.push(o.version);
		if (o?.nodes != null)
			parts.push(o.nodes === 1 ? m.k8s_nodes_one() : m.k8s_nodes_count({ count: o.nodes }));
		if (o)
			parts.push(
				o.allNamespaces ? m.k8s_scope_all_line() : m.k8s_scope_line({ count: o.namespaces.length })
			);
		return parts.join(' · ');
	});
</script>

<div class="design-lh flex flex-wrap items-end justify-between gap-4">
	<div class="min-w-0">
		<div class="flex items-center gap-2.5">
			<h1 class="font-display text-[28px] leading-tight font-bold">{title}</h1>
			<span class="rounded-md bg-[#EEF2FF] px-2 py-0.5 text-xs whitespace-nowrap text-[#3730A3]">
				Kubernetes
			</span>
		</div>
		{#if line}<p class="mt-1.5 text-sm text-ink-muted">{line}</p>{/if}
	</div>
	<div class="flex items-center gap-2">
		{#if namespaces && o}
			<label
				for="{uid}-ns"
				class="relative flex h-10 items-center gap-2 rounded-lg border border-[#C9D4E8] bg-card pr-8 pl-3 text-sm"
			>
				<span class="text-xs font-semibold text-ink-muted">{m.k8s_namespace()}</span>
				<select
					id="{uid}-ns"
					class="appearance-none bg-transparent font-bold text-ink outline-none [field-sizing:content]"
					value={kube.namespace}
					onchange={(e) => kube.setNamespace(e.currentTarget.value)}
				>
					<option value="">{m.k8s_namespace_all({ count: o.namespaces.length })}</option>
					{#each o.namespaces as ns (ns)}
						<option value={ns}>{ns}</option>
					{/each}
				</select>
				<ChevronDown
					class="pointer-events-none absolute right-2.5 size-4 text-ink-muted"
					aria-hidden="true"
				/>
			</label>
		{/if}
		{@render actions?.()}
	</div>
</div>

{#if kube.environments && !kube.clusters.length}
	<Notice kind="info">
		{m.k8s_no_cluster()}
		<a href="/hosts/new?type=kubernetes" class="font-semibold text-brand-blue hover:underline">
			{m.k8s_add_cluster()}
		</a>
	</Notice>
{:else if kube.env && kube.env.runtime !== 'kubernetes'}
	<Notice kind="info">{m.k8s_not_cluster({ name: kube.env.name })}</Notice>
{:else if kube.env && kube.env.status !== 'online'}
	<Notice kind="error">
		{m.k8s_offline({ name: kube.env.name })}
		{envStatusReason(kube.env)}
	</Notice>
{:else if kube.failure}
	<Notice kind="error">{kube.failure}</Notice>
{/if}
