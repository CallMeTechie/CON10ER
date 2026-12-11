<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import ContainerTerminal from '#lib/components/ContainerTerminal.svelte';
	import KubeYamlDialog from '#lib/components/KubeYamlDialog.svelte';
	import LogViewer from '#lib/components/LogViewer.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { age, podTone, POD_TONE_CLASS, type KubePod } from '#lib/kubernetes.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { apiSocketUrl } from '#lib/ws.ts';
	import { m } from '#lib/i18n.ts';

	const envId = $derived(page.params.envId ?? '');
	const namespace = $derived(page.params.namespace ?? '');
	const name = $derived(page.params.pod ?? '');
	const tab = $derived(page.url.searchParams.get('tab') === 'terminal' ? 'terminal' : 'logs');

	let pod = $state<KubePod | undefined>();
	let failure = $state('');
	let container = $state('');
	let yamlOpen = $state(false);

	useBreadcrumbs(() => [{ label: m.k8s_nav_pods(), href: '/kubernetes/pods' }, { label: name }]);

	const canLogs = $derived(session.canEnv('container:logs', envId));
	const canExec = $derived(session.canEnv('container:exec', envId));
	const base = $derived(
		`/environments/${encodeURIComponent(envId)}/kubernetes/pods/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`
	);

	async function load() {
		try {
			pod = await call(
				api.GET('/environments/{envId}/kubernetes/pods/{namespace}/{name}', {
					params: { path: { envId, namespace, name } }
				})
			);
			if (!container || !pod.containers.includes(container)) container = pod.containers[0] ?? '';
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	usePolling(load, 10_000);

	function logUrl(since?: string): string {
		return apiSocketUrl(`${base}/logs/stream`, { container, tail: 200, since });
	}

	function setTab(t: 'logs' | 'terminal') {
		const url = new URL(page.url.href);
		url.searchParams.set('tab', t);
		void goto(url, { replace: true, reset: false });
	}
</script>

<svelte:head><title>{name} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<div class="flex flex-wrap items-end justify-between gap-4">
		<div class="min-w-0">
			<div class="flex flex-wrap items-center gap-2.5">
				<h1 class="font-mono text-[22px] leading-tight font-bold break-all">{name}</h1>
				{#if pod}
					{@const tone = POD_TONE_CLASS[podTone(pod.status)]}
					<span
						class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[.04em] uppercase {tone.chip}"
					>
						<span class="size-1.5 rounded-full {tone.dot}" aria-hidden="true"></span>{pod.status}
					</span>
				{/if}
			</div>
			{#if pod}
				<p class="mt-1.5 text-sm text-ink-muted">
					{[
						pod.namespace,
						pod.owner,
						pod.node,
						pod.ip,
						m.k8s_restarts_line({ count: pod.restarts }),
						age(pod.createdAt)
					]
						.filter(Boolean)
						.join(' · ')}
				</p>
			{/if}
		</div>
		<div class="flex items-center gap-2">
			{#if pod && pod.containers.length > 1}
				<label
					class="flex h-10 items-center gap-2 rounded-lg border border-line-strong bg-card px-3 text-sm"
				>
					<span class="text-xs font-semibold text-ink-muted">{m.k8s_container()}</span>
					<select class="bg-transparent font-semibold outline-none" bind:value={container}>
						{#each pod.containers as c (c)}<option value={c}>{c}</option>{/each}
					</select>
				</label>
			{/if}
			<button type="button" class="btn btn-secondary h-10" onclick={() => (yamlOpen = true)}>
				YAML
			</button>
		</div>
	</div>

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}

	{#if pod?.lastTermination}
		{@const t = pod.lastTermination}
		<div class="rounded-lg border border-[#F5D9A8] bg-[#FFFAF0] px-4 py-2.5 text-xs text-[#92400E]">
			{m.k8s_last_termination()}
			<span class="font-mono">{t.message || t.reason}</span> · {m.k8s_exit_code({
				code: t.exitCode
			})}
			{#if t.finishedAt}· {m.k8s_ago({ age: age(t.finishedAt) })}{/if}
		</div>
	{/if}

	<div role="tablist" aria-label={m.k8s_pod_tabs()} class="flex gap-1 border-b border-line">
		{#each [['logs', m.k8s_logs()], ['terminal', m.k8s_terminal()]] as [t, label] (t)}
			<button
				type="button"
				role="tab"
				aria-selected={tab === t}
				class="-mb-px border-b-2 px-3 py-2 text-sm font-semibold {tab === t
					? 'border-brand-blue text-brand-blue'
					: 'border-transparent text-ink-muted hover:text-ink'}"
				onclick={() => setTab(t as 'logs' | 'terminal')}
			>
				{label}
			</button>
		{/each}
	</div>

	{#if !pod}
		{#if !failure}<Spinner label={m.k8s_loading()} />{/if}
	{:else if tab === 'logs'}
		{#if canLogs}
			{#key container}
				<LogViewer
					{envId}
					containerId={`${namespace}/${name}/${container}`}
					name={`${name}-${container}`}
					streamUrl={logUrl}
				/>
			{/key}
		{:else}
			<Notice kind="info">{m.k8s_no_logs_right()}</Notice>
		{/if}
	{:else if canExec}
		{#if pod.phase === 'Running'}
			{#key container}
				<ContainerTerminal
					{envId}
					containerId={`${namespace}/${name}/${container}`}
					{name}
					socketPath={`${base}/exec?container=${encodeURIComponent(container)}`}
				/>
			{/key}
		{:else}
			<Notice kind="info">{m.k8s_pod_not_running({ status: pod.status })}</Notice>
		{/if}
	{:else}
		<Notice kind="info">{m.k8s_no_exec_right()}</Notice>
	{/if}
</div>

<KubeYamlDialog bind:open={yamlOpen} {envId} kind="Pod" {namespace} {name} />
