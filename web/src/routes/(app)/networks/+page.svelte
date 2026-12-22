<script lang="ts">
	import { shellData } from '#lib/shell.svelte.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Eraser, Trash2 } from '@lucide/svelte';
	import EnvOffline from '#lib/components/EnvOffline.svelte';
	import HostPicker from '#lib/components/HostPicker.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import PruneDialog from '#lib/components/PruneDialog.svelte';
	import RemoveResourceDialog from '#lib/components/RemoveResourceDialog.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type NetworkSummary,
		type StackSummary
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import {
		CLOUD_ID,
		fromEnvironments,
		shownEnvironment,
		type OnEnvironment
	} from '#lib/cloudenv.ts';
	import { selectedEnvId } from '#lib/environments.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { stackHref } from '#lib/stacks.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_networks() }]);

	let environments = $state<Environment[] | undefined>();
	let networks = $state<OnEnvironment<NetworkSummary>[] | undefined>();
	let stacks = $state<StackSummary[]>([]);
	let failure = $state('');
	let query = $state('');
	let pruneOpen = $state(false);
	let removeOpen = $state(false);
	let removeTarget = $state<OnEnvironment<NetworkSummary> | undefined>();

	const envId = $derived(selectedEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(shownEnvironment(environments ?? [], envId));
	/** Every place in CON10ER Cloud, or the one host. */
	const get = <T extends object>(f: (id: string) => Promise<T[]>) =>
		fromEnvironments(environments, envId, f);
	const canManage = $derived(session.can('network:manage'));
	const online = $derived(env?.status === 'online');

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!envId || (env && env.status !== 'online')) {
				networks = [];
				failure = '';
				return;
			}
			const [list, st] = await Promise.all([
				get((envId) =>
					call(api.GET('/environments/{envId}/networks', { params: { path: { envId } } }))
				),
				session.can('stack:read')
					? get((envId) =>
							call(api.GET('/environments/{envId}/stacks', { params: { path: { envId } } }))
						).catch(() => [])
					: Promise.resolve([])
			]);
			networks = list;
			stacks = st;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 15_000);

	function pickEnv(id: string) {
		networks = undefined;
		const url = new URL(page.url.href);
		url.searchParams.set('env', id);
		void goto(url, { replace: true, reset: false }).then(refresh);
	}

	const stackIds = $derived(
		new Map(stacks.filter((s) => s.id).map((s) => [s.name, s.id as string]))
	);

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (networks ?? []).filter(
			(n) =>
				!q ||
				n.name.toLowerCase().includes(q) ||
				n.driver.toLowerCase().includes(q) ||
				(n.stack ?? '').toLowerCase().includes(q) ||
				n.id.startsWith(q)
		);
	});

	async function remove() {
		const target = removeTarget;
		if (!target) return;
		await call(
			api.DELETE('/environments/{envId}/networks/{networkId}', {
				params: { path: { envId: target.environmentId, networkId: target.id } }
			})
		);
		toasts.success(m.network_removed({ name: target.name }));
		await refresh();
	}
</script>

<svelte:head><title>{m.nav_networks()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader
		title={m.nav_networks()}
		subtitle={networks
			? m.networks_subtitle({ count: networks.length, host: env?.name ?? '' })
			: undefined}
	>
		{#snippet actions()}
			{#if canManage && envId !== CLOUD_ID}
				<button
					type="button"
					class="btn btn-secondary"
					disabled={!online}
					onclick={() => (pruneOpen = true)}
				>
					<Eraser class="size-4" aria-hidden="true" />{m.prune_open()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	<div class="flex flex-wrap items-center gap-3">
		<HostPicker {environments} value={envId} onpick={pickEnv} />
		<SearchField
			bind:value={query}
			label={m.networks_filter_label()}
			placeholder={m.networks_filter_placeholder()}
		/>
	</div>

	{#if env && env.status !== 'online'}
		<EnvOffline {env} />
	{/if}

	{#if failure}
		<Notice kind="error" title={m.networks_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card relative overflow-x-auto">
		{#if !networks}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[900px]">
				<caption class="sr-only">
					{shellData.cloudOnly ? m.nav_networks() : m.networks_table_caption()}
				</caption>
				<thead>
					<tr>
						<th scope="col">{m.col_name()}</th>
						<th scope="col">{m.networks_col_driver()}</th>
						<th scope="col">{m.networks_col_scope()}</th>
						<th scope="col">{m.networks_col_subnets()}</th>
						<th scope="col" class="text-right">{m.images_col_containers()}</th>
						<th scope="col">{m.col_stack()}</th>
						<th scope="col">{m.col_created()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each visible as n (n.environmentId + n.id)}
						<tr>
							<td class="max-w-72">
								<div class="flex flex-wrap items-center gap-2">
									<span class="truncate font-semibold">{n.name}</span>
									{#if n.builtin}
										<span
											class="rounded-full bg-select px-2 py-0.5 text-[10px] font-semibold tracking-wide text-brand-blue uppercase"
											title={m.networks_builtin_hint()}
										>
											{m.networks_builtin()}
										</span>
									{/if}
									{#if n.internal}
										<span
											class="rounded-full bg-chip-neutral px-2 py-0.5 text-[10px] font-semibold tracking-wide uppercase"
										>
											{m.networks_internal()}
										</span>
									{/if}
								</div>
								<div class="font-mono text-xs text-ink-faint">{n.id.slice(0, 12)}</div>
							</td>
							<td>{n.driver}</td>
							<td>{n.scope}</td>
							<td class="font-mono text-xs text-ink-muted">
								{n.subnets?.length ? n.subnets.join(', ') : '–'}
							</td>
							<td class="text-right tabular-nums">{n.containers}</td>
							<td>
								{#if n.stack && stackIds.get(n.stack)}
									<a
										href={stackHref(stackIds.get(n.stack) ?? '')}
										class="font-semibold text-brand-blue hover:underline"
									>
										{n.stack}
									</a>
								{:else}{n.stack ?? '–'}{/if}
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								{#if n.created}
									<time datetime={n.created} title={formatDateTime(n.created)}>
										{formatRelative(n.created)}
									</time>
								{:else}–{/if}
							</td>
							<td class="w-12 text-right">
								{#if canManage && !n.builtin}
									<button
										type="button"
										class="btn-ghost grid size-8 place-items-center rounded-md text-danger-ink"
										aria-label={m.network_remove_label({ name: n.name })}
										title={m.action_remove()}
										onclick={() => {
											removeTarget = n;
											removeOpen = true;
										}}
									>
										<Trash2 class="size-4" aria-hidden="true" />
									</button>
								{/if}
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="8" class="py-10 text-center text-ink-muted">
								{networks.length === 0 ? m.networks_empty() : m.networks_no_match()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
			<div
				class="flex flex-wrap justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
			>
				<span>{m.containers_shown({ shown: visible.length, total: networks.length })}</span>
				<span>{m.resources_auto_refresh()}</span>
			</div>
		{/if}
	</div>
</div>

{#if env}
	<PruneDialog
		bind:open={pruneOpen}
		{envId}
		hostName={env.name}
		preselect="networks"
		ondone={() => refresh()}
	/>
{/if}

<RemoveResourceDialog
	bind:open={removeOpen}
	title={m.network_remove_title({ name: removeTarget?.name ?? '' })}
	description={m.network_remove_description()}
	warning={removeTarget && removeTarget.containers > 0
		? removeTarget.containers === 1
			? m.fx050_network_in_use_one()
			: m.network_remove_in_use({ count: removeTarget.containers })
		: undefined}
	onconfirm={remove}
/>
