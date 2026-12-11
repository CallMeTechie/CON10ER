<script lang="ts">
	import { page } from '$app/state';
	import { Search } from '@lucide/svelte';
	import HelpButton from '#lib/components/HelpButton.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import SwarmBar from '#lib/components/swarm/SwarmBar.svelte';
	import SwarmGate from '#lib/components/swarm/SwarmGate.svelte';
	import SwarmHeader from '#lib/components/swarm/SwarmHeader.svelte';
	import SwarmNodeCard from '#lib/components/swarm/SwarmNodeCard.svelte';
	import SwarmServiceCreateDialog from '#lib/components/swarm/SwarmServiceCreateDialog.svelte';
	import SwarmServiceDetail from '#lib/components/swarm/SwarmServiceDetail.svelte';
	import SwarmServiceLogs from '#lib/components/swarm/SwarmServiceLogs.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import {
		formatPorts,
		revisionText,
		swarmEnvId,
		swarmReady,
		swarmSubtitle,
		UPDATE_TONE_CLASS,
		updateText,
		type SwarmNode,
		type SwarmService,
		type SwarmServiceDetail as Detail,
		type SwarmStack
	} from '#lib/swarm.ts';

	let environments = $state<Environment[] | undefined>();
	let services = $state<SwarmService[] | undefined>();
	let nodes = $state<SwarmNode[]>([]);
	let stacks = $state<SwarmStack[]>([]);
	let detail = $state<Detail | undefined>();
	let selectedId = $state('');
	let query = $state('');
	let failure = $state('');
	let createOpen = $state(false);

	const envId = $derived(swarmEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(environments?.find((e) => e.id === envId));
	const ready = $derived(swarmReady(env));
	const canManage = $derived(session.canEnv('swarm:manage', envId));
	const canDeploy = $derived(session.canEnv('stack:deploy', envId));
	const canLogs = $derived(session.canEnv('container:logs', envId));

	useBreadcrumbs(() => [
		...(env ? [{ label: env.name, href: '/hosts' }] : []),
		{ label: m.swarm_services_title() }
	]);

	async function loadDetail(id: string) {
		if (!id) {
			detail = undefined;
			return;
		}
		try {
			const d = await call(
				api.GET('/environments/{envId}/swarm/services/{serviceId}', {
					params: { path: { envId, serviceId: id } }
				})
			);
			if (id === selectedId) detail = d;
		} catch {
			// The service may just have been removed; the list shows the rest.
		}
	}

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!swarmReady(environments.find((e) => e.id === envId))) {
				services = [];
				return;
			}
			const path = { params: { path: { envId } } };
			const [s, n, st] = await Promise.all([
				call(api.GET('/environments/{envId}/swarm/services', path)),
				call(api.GET('/environments/{envId}/swarm/nodes', path)),
				call(api.GET('/environments/{envId}/swarm/stacks', path))
			]);
			services = s;
			nodes = n;
			stacks = st;
			failure = '';
			if (!selectedId || !s.some((x) => x.id === selectedId)) {
				selectedId =
					(
						s.find((x) => x.update.state === 'updating') ??
						s.find((x) => x.update.state !== 'current') ??
						s[0]
					)?.id ?? '';
			}
			await loadDetail(selectedId);
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 5_000);

	function select(id: string) {
		if (id === selectedId) return;
		selectedId = id;
		detail = undefined;
		void loadDetail(id);
	}

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (services ?? []).filter(
			(s) =>
				!q ||
				s.name.toLowerCase().includes(q) ||
				s.image.toLowerCase().includes(q) ||
				(s.stack ?? '').toLowerCase().includes(q)
		);
	});

	const shownNodes = $derived(nodes.slice(0, 3));
	const modeLabel = (mode: string) =>
		mode === 'global'
			? m.swarm_mode_global()
			: mode === 'replicated-job'
				? m.swarm_mode_job()
				: mode === 'global-job'
					? m.swarm_mode_global_job()
					: m.swarm_mode_replicated();
</script>

<svelte:head><title>{m.swarm_services_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<SwarmHeader title={m.swarm_services_title()} subtitle={swarmSubtitle(env)}>
		{#snippet actions()}
			{#if canManage}
				<button
					type="button"
					class="btn btn-secondary h-10 text-[13px] font-semibold"
					disabled={!ready}
					onclick={() => (createOpen = true)}
				>
					{m.swarm_service_create()}
				</button>
			{/if}
			{#if canDeploy}
				<a
					href="/swarm/stacks?new=1{envId ? `&env=${encodeURIComponent(envId)}` : ''}"
					class="btn btn-primary h-10 text-[13px] font-semibold {ready
						? ''
						: 'pointer-events-none opacity-50'}"
				>
					{m.swarm_stack_deploy()}
				</a>
			{/if}
		{/snippet}
	</SwarmHeader>

	<SwarmGate {environments} {env} {failure} />

	{#if ready && services}
		<div class="grid gap-4 md:grid-cols-2 xl:grid-cols-[repeat(3,minmax(0,1fr))_minmax(0,1.1fr)]">
			{#each shownNodes as n (n.id)}
				<SwarmNodeCard node={n} />
			{/each}
			<section class="card flex min-w-0 flex-col gap-2.5 rounded-xl px-4 py-3.5">
				<div class="flex items-center justify-between gap-2">
					<b class="font-display text-sm">{m.swarm_stacks_title()}</b>
					<span class="text-xs text-ink-muted">{m.swarm_stacks_cli()}</span>
				</div>
				{#each stacks.slice(0, 4) as s, i (s.name)}
					<a
						href="/swarm/stacks?stack={encodeURIComponent(s.name)}&env={encodeURIComponent(envId)}"
						class="flex justify-between gap-2 py-1.5 text-[13px] hover:text-brand-blue {i <
						Math.min(stacks.length, 4) - 1
							? 'border-b border-line-soft'
							: ''}"
					>
						<span class="truncate">
							<b>{s.name}</b>
							<span class="text-ink-muted">
								· {i === 0
									? s.services === 1
										? m.swarm_stack_service_one()
										: m.swarm_stack_services_count({ count: s.services })
									: s.services}
							</span>
						</span>
						<span class="shrink-0 text-ink-muted">{revisionText(s)}</span>
					</a>
				{:else}
					<span class="text-[13px] text-ink-muted">{m.swarm_stacks_none()}</span>
				{/each}
			</section>
		</div>
		{#if nodes.length > 3}
			<a
				href="/swarm/nodes?env={encodeURIComponent(envId)}"
				class="-mt-2 self-start text-xs font-semibold text-brand-blue hover:underline"
			>
				{m.swarm_more_nodes({ count: nodes.length - 3 })}
			</a>
		{/if}

		<section aria-label={m.swarm_services_title()} class="card overflow-hidden rounded-xl">
			<div class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3">
				<b class="font-display text-base">{m.swarm_services_title()}</b>
				<label
					class="flex h-[34px] w-[260px] items-center gap-2 rounded-lg border border-line px-2.5 text-[13px] text-ink-faint focus-within:outline-2 focus-within:outline-brand-blue"
				>
					<Search class="size-3.5 shrink-0" aria-hidden="true" />
					<input
						type="search"
						class="min-w-0 flex-1 bg-transparent text-ink outline-none"
						placeholder={m.swarm_services_filter()}
						aria-label={m.swarm_services_filter_label()}
						bind:value={query}
					/>
				</label>
			</div>
			<div class="overflow-x-auto">
				<table class="swarm-table w-full min-w-[820px]">
					<caption class="sr-only">{m.swarm_services_caption()}</caption>
					<thead>
						<tr>
							<th scope="col" class="w-[24%]">{m.swarm_col_service()}</th>
							<th scope="col" class="w-[30%]">{m.swarm_col_image()}</th>
							<th scope="col" class="w-[13%]">{m.swarm_col_replicas()}</th>
							<th scope="col" class="w-[12%]">{m.swarm_col_ports()}</th>
							<th scope="col" class="w-[21%]">
								<span class="inline-flex items-center gap-1.5">
									{m.swarm_col_update()}<HelpButton
										id="swarm.services.update"
										label={m.swarm_col_update()}
									/>
								</span>
							</th>
						</tr>
					</thead>
					<tbody>
						{#each visible as s (s.id)}
							{@const u = updateText(s.update)}
							{@const on = s.id === selectedId}
							<tr class="relative {on ? 'bg-select' : 'hover:bg-page'}" aria-selected={on}>
								<th scope="row" class={on ? 'shadow-[inset_3px_0_0_var(--color-brand-blue)]' : ''}>
									<button
										type="button"
										class="flex flex-col gap-0.5 text-left after:absolute after:inset-0 after:content-['']"
										onclick={() => select(s.id)}
									>
										<span class="text-[13px] font-semibold">{s.name}</span>
										<span class="text-xs text-ink-muted">
											{s.stack ? m.swarm_stack_of({ name: s.stack }) : m.swarm_no_stack()}
										</span>
									</button>
								</th>
								<td><span class="font-mono text-xs break-all">{s.image}</span></td>
								<td>
									<div class="flex flex-col gap-0.5">
										<b class="tabular-nums">{s.running}/{s.desired}</b>
										<span class="text-xs text-ink-muted">{modeLabel(s.mode)}</span>
									</div>
								</td>
								<td><span class="font-mono text-xs">{formatPorts(s.ports)}</span></td>
								<td>
									{#if u.progress != null}
										<div class="flex flex-col gap-1">
											<span class="text-xs font-semibold {UPDATE_TONE_CLASS[u.tone]}">
												{u.text}
											</span>
											<SwarmBar value={u.progress} label={u.text} cls="w-[120px]" />
										</div>
									{:else}
										<span
											class="text-xs font-semibold {UPDATE_TONE_CLASS[u.tone]}"
											title={s.update.message ?? ''}
										>
											{u.text}
										</span>
									{/if}
								</td>
							</tr>
						{:else}
							<tr>
								<td colspan="5" class="py-10 text-center text-ink-muted">
									{services.length === 0 ? m.swarm_services_empty() : m.swarm_services_no_match()}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		</section>

		{#if detail}
			<div class="grid items-stretch gap-4 lg:grid-cols-2">
				<SwarmServiceDetail
					{envId}
					{detail}
					{canManage}
					onchange={(d) => {
						if (d) detail = d;
						void refresh();
					}}
					onremoved={() => {
						selectedId = '';
						detail = undefined;
						void refresh();
					}}
				/>
				{#if canLogs}
					<SwarmServiceLogs
						{envId}
						serviceId={detail.id}
						serviceName={detail.name}
						tasks={detail.tasks}
					/>
				{:else}
					<p class="card p-4 text-sm text-ink-muted">{m.swarm_logs_no_permission()}</p>
				{/if}
			</div>
		{:else if services.length && !selectedId}
			<p class="text-sm text-ink-muted">{m.swarm_pick_service()}</p>
		{/if}
	{:else if env && env.status === 'online' && !services && !failure}
		<div class="card p-6"><Spinner label={m.common_loading()} /></div>
	{/if}
</div>

{#if ready}
	<SwarmServiceCreateDialog
		bind:open={createOpen}
		{envId}
		oncreated={(d) => {
			selectedId = d.id;
			detail = d;
			void refresh();
		}}
	/>
{/if}

<style>
	.swarm-table {
		border-collapse: separate;
		border-spacing: 0;
	}
	.swarm-table thead th {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: #f8fafc;
		border-bottom: 1px solid var(--color-line);
	}
	.swarm-table tbody th {
		text-align: left;
		font-weight: 400;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.swarm-table td {
		font-size: 13px;
		padding: 12px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.swarm-table tbody tr:last-child td,
	.swarm-table tbody tr:last-child th {
		border-bottom: 0;
	}
</style>
