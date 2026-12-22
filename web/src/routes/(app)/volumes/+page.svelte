<script lang="ts">
	import { shellData } from '#lib/shell.svelte.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Eraser, FolderOpen, Trash2 } from '@lucide/svelte';
	import EnvOffline from '#lib/components/EnvOffline.svelte';
	import HostPicker from '#lib/components/HostPicker.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import PruneDialog from '#lib/components/PruneDialog.svelte';
	import RemoveResourceDialog from '#lib/components/RemoveResourceDialog.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type StackSummary,
		type VolumeSummary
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
	import { formatBytes, formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_volumes() }]);

	let environments = $state<Environment[] | undefined>();
	let volumes = $state<OnEnvironment<VolumeSummary>[] | undefined>();
	let stacks = $state<StackSummary[]>([]);
	let failure = $state('');
	let query = $state('');
	let unusedOnly = $state(false);
	let pruneOpen = $state(false);
	let removeOpen = $state(false);
	let removeTarget = $state<OnEnvironment<VolumeSummary> | undefined>();

	const envId = $derived(selectedEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(shownEnvironment(environments ?? [], envId));
	/** Every place in CON10ER Cloud, or the one host. */
	const get = <T extends object>(f: (id: string) => Promise<T[]>) =>
		fromEnvironments(environments, envId, f);
	const canManage = $derived(session.can('volume:manage'));
	const canBrowse = $derived(!!envId && session.canEnv('file:read', envId));
	const online = $derived(env?.status === 'online');

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!envId || (env && env.status !== 'online')) {
				volumes = [];
				failure = '';
				return;
			}
			const [list, st] = await Promise.all([
				get((envId) =>
					call(api.GET('/environments/{envId}/volumes', { params: { path: { envId } } }))
				),
				session.can('stack:read')
					? get((envId) =>
							call(api.GET('/environments/{envId}/stacks', { params: { path: { envId } } }))
						).catch(() => [])
					: Promise.resolve([])
			]);
			volumes = list;
			stacks = st;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 15_000);

	function pickEnv(id: string) {
		volumes = undefined;
		const url = new URL(page.url.href);
		url.searchParams.set('env', id);
		void goto(url, { replace: true, reset: false }).then(refresh);
	}

	const stackIds = $derived(
		new Map(stacks.filter((s) => s.id).map((s) => [s.name, s.id as string]))
	);
	const hasSizes = $derived((volumes ?? []).some((v) => (v.sizeBytes ?? -1) >= 0));

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (volumes ?? []).filter(
			(v) =>
				(!unusedOnly || !v.inUse) &&
				(!q ||
					v.name.toLowerCase().includes(q) ||
					v.driver.toLowerCase().includes(q) ||
					(v.stack ?? '').toLowerCase().includes(q))
		);
	});

	async function remove(force: boolean) {
		const target = removeTarget;
		if (!target) return;
		await call(
			api.DELETE('/environments/{envId}/volumes/{volumeName}', {
				params: { path: { envId: target.environmentId, volumeName: target.name }, query: { force } }
			})
		);
		toasts.success(m.volume_removed({ name: target.name }));
		await refresh();
	}
</script>

<svelte:head><title>{m.nav_volumes()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader
		title={m.nav_volumes()}
		subtitle={volumes
			? m.volumes_subtitle({ count: volumes.length, host: env?.name ?? '' })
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
			label={m.volumes_filter_label()}
			placeholder={m.volumes_filter_placeholder()}
		/>
		<label class="flex items-center gap-2 text-sm">
			<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={unusedOnly} />
			{m.volumes_unused_only()}
		</label>
	</div>

	{#if env && env.status !== 'online'}
		<EnvOffline {env} />
	{/if}

	{#if failure}
		<Notice kind="error" title={m.volumes_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card relative overflow-x-auto">
		{#if !volumes}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[820px]">
				<caption class="sr-only">
					{shellData.cloudOnly ? m.nav_volumes() : m.volumes_table_caption()}
				</caption>
				<thead>
					<tr>
						<th scope="col">{m.col_name()}</th>
						<th scope="col">{m.networks_col_driver()}</th>
						<th scope="col">{m.col_stack()}</th>
						<th scope="col">{m.volumes_col_usage()}</th>
						<th scope="col">{m.col_created()}</th>
						{#if hasSizes}<th scope="col" class="text-right">{m.images_col_size()}</th>{/if}
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each visible as v (v.environmentId + v.name)}
						<tr>
							<td class="max-w-96">
								<span class="block truncate font-mono text-[13px] font-semibold" title={v.name}>
									{v.name}
								</span>
								{#if envId !== CLOUD_ID}
									<span
										class="block truncate font-mono text-xs text-ink-faint"
										title={v.mountpoint}
									>
										{v.mountpoint}
									</span>
								{/if}
							</td>
							<td>{v.driver}</td>
							<td>
								{#if v.stack && stackIds.get(v.stack)}
									<a
										href={stackHref(stackIds.get(v.stack) ?? '')}
										class="font-semibold text-brand-blue hover:underline"
									>
										{v.stack}
									</a>
								{:else}{v.stack ?? '–'}{/if}
							</td>
							<td>
								<StatusChip
									small
									tone={v.inUse ? 'ok' : 'neutral'}
									label={v.inUse ? m.volumes_in_use() : m.volumes_unused()}
								/>
							</td>
							<td class="whitespace-nowrap text-ink-muted">
								{#if v.created}
									<time datetime={v.created} title={formatDateTime(v.created)}>
										{formatRelative(v.created)}
									</time>
								{:else}–{/if}
							</td>
							{#if hasSizes}
								<td class="text-right whitespace-nowrap tabular-nums">
									{formatBytes(v.sizeBytes)}
								</td>
							{/if}
							<td class="w-24 text-right whitespace-nowrap">
								{#if canBrowse && online}
									<a
										href="/volumes/{encodeURIComponent(v.environmentId)}/{encodeURIComponent(
											v.name
										)}"
										class="btn-ghost inline-grid size-8 place-items-center rounded-md text-brand-blue"
										aria-label={m.volume_browse_label({ name: v.name })}
										title={m.volume_browse()}
									>
										<FolderOpen class="size-4" aria-hidden="true" />
									</a>
								{/if}
								{#if canManage}
									<button
										type="button"
										class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
										aria-label={m.volume_remove_label({ name: v.name })}
										title={m.action_remove()}
										onclick={() => {
											removeTarget = v;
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
							<td colspan={hasSizes ? 7 : 6} class="py-10 text-center text-ink-muted">
								{volumes.length === 0 ? m.volumes_empty() : m.volumes_no_match()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
			<div
				class="flex flex-wrap justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
			>
				<span>{m.containers_shown({ shown: visible.length, total: volumes.length })}</span>
				<span>{m.resources_auto_refresh()}</span>
			</div>
		{/if}
	</div>
</div>

{#if env}
	<PruneDialog bind:open={pruneOpen} {envId} hostName={env.name} ondone={() => refresh()} />
{/if}

<RemoveResourceDialog
	bind:open={removeOpen}
	title={m.volume_remove_title({ name: removeTarget?.name ?? '' })}
	description={m.volume_remove_description()}
	forceLabel={m.volume_remove_force()}
	forceHint={m.volume_remove_force_hint()}
	warning={removeTarget?.inUse ? m.volume_remove_in_use() : undefined}
	onconfirm={remove}
/>
