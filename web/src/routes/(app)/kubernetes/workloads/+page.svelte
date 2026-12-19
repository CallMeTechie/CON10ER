<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import KubeHeader from '#lib/components/KubeHeader.svelte';
	import KubeManifestPanel from '#lib/components/KubeManifestPanel.svelte';
	import KubePodTable from '#lib/components/KubePodTable.svelte';
	import KubeYamlDialog from '#lib/components/KubeYamlDialog.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		age,
		KIND_CLASS,
		podTone,
		kindPlural,
		orderWorkloads,
		readyClass,
		WORKLOAD_KINDS,
		type KubePod,
		type KubeWorkload,
		type WorkloadKind
	} from '#lib/kubernetes.ts';
	import { KubePage } from '#lib/kubernetes-page.svelte.ts';
	import '#lib/kubernetes.css';
	import '#lib/runtime-pages.css';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const kube = new KubePage();
	useBreadcrumbs(() => [
		...(kube.env ? [{ label: kube.env.name, href: '/hosts' }] : []),
		{ label: m.k8s_nav_workloads() }
	]);

	let workloads = $state<KubeWorkload[] | undefined>();
	let filter = $state<'all' | WorkloadKind>('all');
	let selectedKey = $state('');
	let pods = $state<KubePod[] | undefined>();
	let selected = $state<KubeWorkload | undefined>();
	let podFailure = $state('');
	let failure = $state('');
	let busy = $state('');
	let scaleOpen = $state(false);
	let replicas = $state(1);
	let yamlOpen = $state(false);
	let panel: KubeManifestPanel | undefined = $state();

	const key = (w: KubeWorkload) => `${w.namespace}/${w.kind}/${w.name}`;
	const shown = $derived((workloads ?? []).filter((w) => filter === 'all' || w.kind === filter));
	const canRestart = $derived(session.canEnv('container:restart', kube.envId));
	const canDeploy = $derived(session.canEnv('stack:deploy', kube.envId));

	async function load() {
		const ok = await kube.loadBase();
		if (!ok) {
			workloads = undefined;
			return;
		}
		try {
			workloads = orderWorkloads(
				await call(api.GET('/environments/{envId}/kubernetes/workloads', kube.nsQuery))
			);
			failure = '';
			const sel = page.url.searchParams.get('workload');
			if (sel && workloads.some((w) => key(w) === sel)) selectedKey = sel;
			else if (!workloads.some((w) => key(w) === selectedKey)) {
				// Start with the first workload that has a problem, else the first one.
				const first = workloads.find((w) => w.ready < w.desired) ?? workloads[0];
				selectedKey = first ? key(first) : '';
			}
			await loadPods();
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	async function loadPods() {
		const w = workloads?.find((x) => key(x) === selectedKey);
		if (!w) {
			pods = undefined;
			selected = undefined;
			return;
		}
		try {
			const r = await call(
				api.GET('/environments/{envId}/kubernetes/workloads/{namespace}/{kind}/{name}/pods', {
					params: {
						path: { envId: kube.envId, namespace: w.namespace, kind: w.kind, name: w.name }
					}
				})
			);
			selected = r.workload;
			pods = r.pods;
			podFailure = '';
		} catch (err) {
			podFailure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 10_000);

	// Another namespace or cluster: load again.
	$effect(() => {
		void [kube.namespace, kube.envId];
		void refresh();
	});

	function choose(w: KubeWorkload) {
		selectedKey = key(w);
		pods = undefined;
		void loadPods();
		const url = new URL(page.url.href);
		url.searchParams.set('workload', selectedKey);
		void goto(url, { replace: true, reset: false });
	}

	/** The newest termination among the pods of the chosen workload. */
	const lastTerm = $derived.by(() => {
		// Pods with a problem first: their crash is what the line should explain.
		const list = pods ?? [];
		const troubled = list.filter((p) => podTone(p.status) !== 'ok' && p.lastTermination);
		let best: (KubePod['lastTermination'] & object) | undefined;
		for (const p of troubled.length ? troubled : list) {
			const t = p.lastTermination;
			if (!t) continue;
			if (!best || (t.finishedAt ?? '') > (best.finishedAt ?? '')) best = t;
		}
		return best;
	});

	async function restart() {
		if (!selected) return;
		busy = 'restart';
		try {
			await call(
				api.POST('/environments/{envId}/kubernetes/workloads/{namespace}/{kind}/{name}/restart', {
					params: { path: pathOf(selected) }
				})
			);
			toasts.success(m.k8s_restart_started({ name: selected.name }));
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = '';
		}
	}

	async function scale(e: SubmitEvent) {
		e.preventDefault();
		if (!selected) return;
		busy = 'scale';
		try {
			await call(
				api.POST('/environments/{envId}/kubernetes/workloads/{namespace}/{kind}/{name}/scale', {
					params: { path: pathOf(selected) },
					body: { replicas: Number(replicas) }
				})
			);
			toasts.success(m.k8s_scaled({ name: selected.name, count: Number(replicas) }));
			scaleOpen = false;
			await refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = '';
		}
	}

	function pathOf(w: KubeWorkload) {
		return { envId: kube.envId, namespace: w.namespace, kind: w.kind, name: w.name };
	}

	function imageText(w: KubeWorkload): string {
		if (!w.images.length) return '–';
		return w.images.length > 1 ? `${w.images[0]} +${w.images.length - 1}` : (w.images[0] ?? '–');
	}
</script>

<svelte:head><title>{m.k8s_nav_workloads()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<KubeHeader {kube} title={m.k8s_nav_workloads()}>
		{#snippet actions()}
			{#if kube.overview}
				<button type="button" class="btn btn-primary h-10" onclick={() => panel?.focus()}>
					{m.k8s_manifest_title()}
				</button>
			{/if}
		{/snippet}
	</KubeHeader>

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	{#if kube.overview}
		<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_380px]">
			<div class="flex min-w-0 flex-col gap-4">
				<section
					aria-label={m.k8s_nav_workloads()}
					class="design-lh overflow-hidden rounded-xl border border-line bg-card"
				>
					<div
						class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3"
					>
						<b class="font-display text-base">{m.k8s_nav_workloads()}</b>
						<div
							role="group"
							aria-label={m.k8s_col_kind()}
							class="inline-flex gap-0.5 rounded-[9px] bg-[#F1F3F7] p-[3px]"
						>
							{#each ['all', ...WORKLOAD_KINDS] as k (k)}
								{@const on = filter === k}
								{@const n = (workloads ?? []).filter((w) => k === 'all' || w.kind === k).length}
								<button
									type="button"
									aria-pressed={on}
									class="h-7 rounded-[7px] px-2.5 text-xs {on
										? 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]'
										: 'font-medium text-ink-muted'}"
									onclick={() => (filter = k as typeof filter)}
								>
									{k === 'all' ? m.k8s_filter_all() : kindPlural(k as WorkloadKind)}
									{n}
								</button>
							{/each}
						</div>
					</div>
					{#if !workloads}
						<div class="p-4"><Spinner label={m.k8s_loading()} /></div>
					{:else}
						<div class="overflow-x-auto">
							<table class="k8s-table w-full">
								<thead>
									<tr>
										<th scope="col" class="w-[26%]">{m.k8s_col_name()}</th>
										<th scope="col" class="w-[15%]">{m.k8s_col_kind()}</th>
										<th scope="col" class="w-[10%]">{m.k8s_col_ready()}</th>
										<th scope="col" class="w-[41%]">{m.k8s_col_image()}</th>
										<th scope="col" class="w-[8%]">{m.k8s_col_age()}</th>
									</tr>
								</thead>
								<tbody>
									{#each shown as w (key(w))}
										{@const on = key(w) === selectedKey}
										<tr class={on ? 'k8s-selected' : 'hover:bg-page'}>
											<th scope="row">
												<button
													type="button"
													class="flex flex-col gap-0.5 text-left"
													aria-pressed={on}
													onclick={() => choose(w)}
												>
													<span class="text-[13px] font-semibold">{w.name}</span>
													<span class="text-xs text-ink-muted">{w.namespace}</span>
												</button>
											</th>
											<td>
												<span
													class="rounded-md px-2 py-0.5 text-xs whitespace-nowrap {KIND_CLASS[
														w.kind
													]}"
												>
													{w.kind}
												</span>
											</td>
											<td>
												<b class="tabular-nums {readyClass(w.ready, w.desired)}">
													{w.ready}/{w.desired}
												</b>
											</td>
											<td><span class="font-mono text-xs break-words">{imageText(w)}</span></td>
											<td>
												<span class="text-xs whitespace-nowrap text-ink-muted">
													{age(w.createdAt)}
												</span>
											</td>
										</tr>
									{:else}
										<tr>
											<td colspan="5" class="text-center text-ink-muted">{m.k8s_no_workloads()}</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</section>

				{#if selected}
					<section
						aria-label={m.k8s_pods_of({ name: selected.name })}
						class="design-lh overflow-hidden rounded-xl border border-line bg-card"
					>
						<div
							class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3"
						>
							<div class="flex flex-col gap-0.5">
								<b class="font-display text-base">{m.k8s_pods_title({ name: selected.name })}</b>
								<span class="text-xs text-ink-muted">
									{[
										selected.kind,
										selected.desired === 1
											? m.k8s_replicas_one()
											: m.k8s_replicas({ count: selected.desired }),
										selected.strategy
									]
										.filter(Boolean)
										.join(' · ')}
								</span>
							</div>
							<div class="flex gap-2">
								<button
									type="button"
									class="btn h-8 border border-line bg-card px-3.5 text-[13px] font-medium text-ink hover:bg-page"
									disabled={!canRestart || !!busy}
									onclick={restart}
								>
									{m.k8s_restart()}
								</button>
								{#if selected.kind !== 'DaemonSet'}
									<button
										type="button"
										class="btn h-8 border border-line bg-card px-3.5 text-[13px] font-medium text-ink hover:bg-page"
										disabled={!canDeploy || !!busy}
										onclick={() => {
											replicas = selected?.desired ?? 1;
											scaleOpen = true;
										}}
									>
										{m.k8s_scale()}
									</button>
								{/if}
								<button
									type="button"
									class="btn h-8 border border-line bg-card px-3.5 text-[13px] font-medium text-ink hover:bg-page"
									onclick={() => (yamlOpen = true)}
								>
									YAML
								</button>
							</div>
						</div>
						{#if podFailure}
							<div class="p-4"><Notice kind="error">{podFailure}</Notice></div>
						{:else if !pods}
							<div class="p-4"><Spinner label={m.k8s_loading()} /></div>
						{:else}
							<KubePodTable envId={kube.envId} {pods} />
							{#if lastTerm}
								<div class="border-t border-line bg-[#FFFAF0] px-4 py-2.5 text-xs text-[#92400E]">
									{m.k8s_last_termination()}
									<span class="font-mono">{lastTerm.message || lastTerm.reason}</span>
									· {m.k8s_exit_code({ code: lastTerm.exitCode })}
									{#if lastTerm.finishedAt}· {m.k8s_ago({ age: age(lastTerm.finishedAt) })}{/if}
								</div>
							{/if}
						{/if}
					</section>
				{/if}
			</div>

			<KubeManifestPanel
				bind:this={panel}
				envId={kube.envId}
				envName={kube.env?.name ?? ''}
				namespace={kube.namespace || (selected?.namespace ?? '')}
				canApply={canDeploy}
				onapplied={() => void refresh()}
			/>
		</div>
	{/if}
</div>

{#if selected}
	<KubeYamlDialog
		bind:open={yamlOpen}
		envId={kube.envId}
		kind={selected.kind}
		namespace={selected.namespace}
		name={selected.name}
	/>
	<Modal bind:open={scaleOpen} title={m.k8s_scale_title({ name: selected.name })} size="sm">
		<form id="k8s-scale" class="flex flex-col gap-2" onsubmit={scale}>
			<label for="k8s-replicas" class="text-xs font-semibold text-ink-muted">
				{m.k8s_replicas_label()}
			</label>
			<input
				id="k8s-replicas"
				type="number"
				min="0"
				max="1000"
				class="input h-10"
				bind:value={replicas}
			/>
			<p class="text-xs text-ink-muted">{m.k8s_scale_hint({ count: selected.desired })}</p>
		</form>
		{#snippet footer()}
			<button type="button" class="btn btn-secondary" onclick={() => (scaleOpen = false)}>
				{m.common_cancel()}
			</button>
			<button type="submit" form="k8s-scale" class="btn btn-primary" disabled={busy === 'scale'}>
				{m.k8s_scale()}
			</button>
		{/snippet}
	</Modal>
{/if}
