<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Download, Eraser, Trash2 } from '@lucide/svelte';
	import HostPicker from '#lib/components/HostPicker.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import PruneDialog from '#lib/components/PruneDialog.svelte';
	import PullImageDialog from '#lib/components/PullImageDialog.svelte';
	import RemoveResourceDialog from '#lib/components/RemoveResourceDialog.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage, type Environment, type ImageSummary } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { envStatusReason, selectedEnvId } from '#lib/environments.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_images() }]);

	let environments = $state<Environment[] | undefined>();
	let images = $state<ImageSummary[] | undefined>();
	let failure = $state('');
	let query = $state('');
	let danglingOnly = $state(false);
	let pullOpen = $state(false);
	let pruneOpen = $state(false);
	let removeOpen = $state(false);
	let removeTarget = $state<ImageSummary | undefined>();

	const envId = $derived(selectedEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(environments?.find((e) => e.id === envId));
	const canManage = $derived(session.can('image:manage'));
	const online = $derived(env?.status === 'online');

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!envId || (env && env.status !== 'online')) {
				images = [];
				failure = '';
				return;
			}
			images = await call(api.GET('/environments/{envId}/images', { params: { path: { envId } } }));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 15_000);

	function pickEnv(id: string) {
		images = undefined;
		const url = new URL(page.url.href);
		url.searchParams.set('env', id);
		void goto(url, { replace: true, reset: false }).then(refresh);
	}

	const shortImageId = (id: string) => id.replace(/^sha256:/, '').slice(0, 12);
	const displayName = (i: ImageSummary) => i.tags[0] ?? shortImageId(i.id);

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (images ?? []).filter(
			(i) =>
				(!danglingOnly || i.dangling) &&
				(!q ||
					i.tags.some((t) => t.toLowerCase().includes(q)) ||
					shortImageId(i.id).startsWith(q.replace(/^sha256:/, '')))
		);
	});
	const totalSize = $derived((images ?? []).reduce((sum, i) => sum + i.sizeBytes, 0));

	async function remove(force: boolean) {
		const target = removeTarget;
		if (!target) return;
		await call(
			api.DELETE('/environments/{envId}/images/{imageId}', {
				params: { path: { envId, imageId: target.id }, query: { force } }
			})
		);
		toasts.success(m.image_removed({ name: displayName(target) }));
		await refresh();
	}
</script>

<svelte:head><title>{m.nav_images()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader
		title={m.nav_images()}
		subtitle={images
			? m.images_subtitle({
					count: images.length,
					size: formatBytes(totalSize),
					host: env?.name ?? ''
				})
			: undefined}
	>
		{#snippet actions()}
			{#if canManage}
				<button
					type="button"
					class="btn btn-secondary"
					disabled={!online}
					onclick={() => (pruneOpen = true)}
				>
					<Eraser class="size-4" aria-hidden="true" />{m.prune_open()}
				</button>
				<button
					type="button"
					class="btn btn-primary"
					disabled={!online}
					onclick={() => (pullOpen = true)}
				>
					<Download class="size-4" aria-hidden="true" />{m.image_pull_open()}
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	<div class="flex flex-wrap items-center gap-3">
		<HostPicker {environments} value={envId} onpick={pickEnv} />
		<SearchField
			bind:value={query}
			label={m.images_filter_label()}
			placeholder={m.images_filter_placeholder()}
		/>
		<label class="flex items-center gap-2 text-sm">
			<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={danglingOnly} />
			{m.images_dangling_only()}
		</label>
	</div>

	{#if env && env.status !== 'online'}
		<Notice kind="warning" title={m.containers_host_not_online({ name: env.name })}>
			{envStatusReason(env)}
			<a href="/hosts" class="ml-1 font-semibold text-brand-blue underline">
				{m.containers_to_hosts()}
			</a>
		</Notice>
	{/if}

	{#if failure}
		<Notice kind="error" title={m.images_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card overflow-x-auto">
		{#if !images}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[860px]">
				<caption class="sr-only">{m.images_table_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.images_col_tags()}</th>
						<th scope="col">{m.images_col_id()}</th>
						<th scope="col" class="text-right">{m.images_col_size()}</th>
						<th scope="col">{m.col_created()}</th>
						<th scope="col" class="text-right">{m.images_col_containers()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each visible as i (i.id)}
						<tr>
							<td class="max-w-96">
								{#if i.tags.length}
									<ul class="flex flex-col gap-0.5">
										{#each i.tags as t (t)}
											<li class="truncate font-mono text-[13px] font-semibold" title={t}>{t}</li>
										{/each}
									</ul>
								{:else}
									<span class="inline-flex items-center gap-2">
										<span class="font-mono text-[13px] text-ink-muted">&lt;none&gt;</span>
										<span
											class="rounded-full bg-chip-warn px-2 py-0.5 text-[10px] font-semibold tracking-wide uppercase"
										>
											{m.images_dangling()}
										</span>
									</span>
								{/if}
							</td>
							<td class="font-mono text-xs text-ink-muted" title={i.id}>{shortImageId(i.id)}</td>
							<td class="text-right whitespace-nowrap tabular-nums">{formatBytes(i.sizeBytes)}</td>
							<td class="whitespace-nowrap text-ink-muted">
								<time datetime={i.created} title={formatDateTime(i.created)}>
									{formatRelative(i.created)}
								</time>
							</td>
							<td class="text-right tabular-nums">
								{#if i.containers < 0}–{:else if i.containers === 0}
									<span class="text-ink-faint">0</span>
								{:else}
									<a
										href="/containers?env={encodeURIComponent(envId)}"
										class="font-semibold text-brand-blue hover:underline"
										title={m.images_used_by({ count: i.containers })}
									>
										{i.containers}
									</a>
								{/if}
							</td>
							<td class="w-12 text-right">
								{#if canManage}
									<button
										type="button"
										class="btn-ghost grid size-8 place-items-center rounded-md text-danger-ink"
										aria-label={m.image_remove_label({ name: displayName(i) })}
										title={m.action_remove()}
										onclick={() => {
											removeTarget = i;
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
							<td colspan="6" class="py-10 text-center text-ink-muted">
								{images.length === 0 ? m.images_empty() : m.images_no_match()}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
			<div
				class="flex flex-wrap justify-between gap-2 border-t border-line px-4 py-3 text-[13px] text-ink-muted"
			>
				<span>{m.containers_shown({ shown: visible.length, total: images.length })}</span>
				<span>{m.resources_auto_refresh()}</span>
			</div>
		{/if}
	</div>
</div>

{#if env}
	<PullImageDialog bind:open={pullOpen} {envId} hostName={env.name} onpulled={() => refresh()} />
	<PruneDialog
		bind:open={pruneOpen}
		{envId}
		hostName={env.name}
		preselect="images"
		ondone={() => refresh()}
	/>
{/if}

<RemoveResourceDialog
	bind:open={removeOpen}
	title={m.image_remove_title({ name: removeTarget ? displayName(removeTarget) : '' })}
	description={m.image_remove_description()}
	forceLabel={m.image_remove_force()}
	forceHint={m.image_remove_force_hint()}
	warning={removeTarget && removeTarget.containers > 0
		? m.image_remove_in_use({ count: removeTarget.containers })
		: undefined}
	onconfirm={remove}
/>
