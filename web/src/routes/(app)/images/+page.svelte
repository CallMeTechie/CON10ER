<script lang="ts">
	import { shellData } from '#lib/shell.svelte.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Download, Eraser, ShieldAlert, Trash2 } from '@lucide/svelte';
	import EnvOffline from '#lib/components/EnvOffline.svelte';
	import HostPicker from '#lib/components/HostPicker.svelte';
	import ImageUpdateBadge from '#lib/components/ImageUpdateBadge.svelte';
	import ImageUpdateCheckButton from '#lib/components/ImageUpdateCheckButton.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import PruneDialog from '#lib/components/PruneDialog.svelte';
	import PullImageDialog from '#lib/components/PullImageDialog.svelte';
	import RemoveResourceDialog from '#lib/components/RemoveResourceDialog.svelte';
	import ScanBadge from '#lib/components/ScanBadge.svelte';
	import ScanStartDialog from '#lib/components/ScanStartDialog.svelte';
	import SearchField from '#lib/components/SearchField.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage, type Environment, type ImageSummary } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { fromEnvironments, isCloud, realEnvironments, shownEnvironment } from '#lib/cloudenv.ts';
	import { selectedEnvId } from '#lib/environments.ts';
	import {
		findImageUpdate,
		jobHref,
		waitForJob,
		type ImageUpdate,
		type ScanRun
	} from '#lib/jobs.ts';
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
	let latestScans = $state<ScanRun[] | undefined>();
	let updates = $state<ImageUpdate[] | undefined>();
	/** Scan jobs started from this page, by image ID. */
	let scanning = $state<Record<string, string>>({});

	const envId = $derived(selectedEnvId(environments, page.url.searchParams.get('env')));
	const env = $derived(shownEnvironment(environments ?? [], envId));
	// CON10ER Cloud keeps the images of the stacks itself: they are only shown there.
	const cloud = $derived(isCloud(env));
	const canManage = $derived(session.can('image:manage') && !cloud);
	const online = $derived(env?.status === 'online');
	const canScanRead = $derived(!cloud && !!envId && session.canEnv('scan:read', envId));
	const canScanRun = $derived(!cloud && !!envId && session.canEnv('scan:run', envId));

	async function load() {
		try {
			environments = await call(api.GET('/environments'));
			if (!envId || (env && env.status !== 'online')) {
				images = [];
				failure = '';
				return;
			}
			const path = { params: { path: { envId } } };
			const [list, scans, upd] = await Promise.all([
				fromEnvironments(environments, envId, (id) =>
					call(api.GET('/environments/{envId}/images', { params: { path: { envId: id } } }))
				),
				canScanRead
					? call(api.GET('/environments/{envId}/scans/latest', path)).catch(() => undefined)
					: Promise.resolve(undefined),
				fromEnvironments(environments, envId, (id) =>
					call(api.GET('/environments/{envId}/image-updates', { params: { path: { envId: id } } }))
				).catch(() => undefined)
			]);
			// Stacks in several places may use the same image.
			images = [...new Map(list.map((i) => [i.id, i])).values()];
			latestScans = scans;
			updates = upd;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const refresh = usePolling(load, 15_000);

	function pickEnv(id: string) {
		images = undefined;
		latestScans = undefined;
		updates = undefined;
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
	/** Newest successful scan of an image (matched by ID or by one of its tags). */
	function scanOf(i: ImageSummary): ScanRun | undefined {
		let best: ScanRun | undefined;
		for (const s of latestScans ?? []) {
			if (s.imageId !== i.id && !i.tags.includes(s.image)) continue;
			if (!best || s.startedAt > best.startedAt) best = s;
		}
		return best;
	}

	// Stop polling scan jobs when leaving the page.
	const controller = new AbortController();
	$effect(() => () => controller.abort());

	// The scan button opens a small dialog with the optional choice of the scanner (0.7.2).
	let scanTarget = $state<ImageSummary | undefined>();
	let scanOpen = $state(false);

	async function scan(i: ImageSummary, scanner?: 'grype' | 'trivy') {
		const host = envId;
		const name = displayName(i);
		try {
			const job = await call(
				api.POST('/environments/{envId}/scans', {
					params: { path: { envId: host } },
					body: { image: i.tags[0] ?? i.id, scanner }
				})
			);
			scanning = { ...scanning, [i.id]: job.id };
			toasts.success(m.scans_started({ image: name }));
			const done = await waitForJob(job.id, { signal: controller.signal, intervalMs: 3000 });
			if (controller.signal.aborted) return;
			if (done.status === 'succeeded') toasts.success(m.scans_done({ image: name }));
			else toasts.error(m.scans_job_failed({ image: name }), done.error);
			await refresh();
		} catch (err) {
			if (!controller.signal.aborted)
				toasts.error(m.scans_start_failed({ image: name }), errorMessage(err));
		} finally {
			const { [i.id]: _, ...rest } = scanning;
			scanning = rest;
		}
	}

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
			<ImageUpdateCheckButton
				envId={realEnvironments(environments, envId).map((e) => e.id)}
				disabled={!online}
				onchecked={() => refresh()}
			/>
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
		<EnvOffline {env} />
	{/if}

	{#if failure}
		<Notice kind="error" title={m.images_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card relative overflow-x-auto">
		{#if !images}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[1080px]">
				<caption class="sr-only">
					{shellData.cloudOnly ? m.nav_images() : m.images_table_caption()}
				</caption>
				<thead>
					<tr>
						<th scope="col">{m.images_col_tags()}</th>
						<th scope="col">{m.images_col_id()}</th>
						<th scope="col" class="text-right">{m.images_col_size()}</th>
						<th scope="col">{m.col_created()}</th>
						<th scope="col" class="text-right">{m.images_col_containers()}</th>
						<th scope="col">{m.imgupd_col()}</th>
						{#if canScanRead}<th scope="col">{m.scans_col_security()}</th>{/if}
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
							<td>
								<ImageUpdateBadge update={findImageUpdate(updates, i.tags, i.id)} />
							</td>
							{#if canScanRead}
								{@const s = scanOf(i)}
								<td class="whitespace-nowrap">
									{#if scanning[i.id]}
										<a
											href={jobHref(scanning[i.id] ?? '')}
											class="inline-flex items-center gap-1.5 text-xs text-brand-blue hover:underline"
										>
											<Spinner label={m.scans_scanning()} />
										</a>
									{:else if s}
										<ScanBadge scan={s} />
									{:else}
										<span class="text-ink-faint" title={m.scans_never()}>
											–<span class="sr-only">{m.scans_never()}</span>
										</span>
									{/if}
								</td>
							{/if}
							<td class="w-24 text-right whitespace-nowrap">
								{#if canScanRun}
									<button
										type="button"
										class="btn-ghost inline-grid size-8 place-items-center rounded-md disabled:opacity-40"
										aria-label={m.scans_scan_label({ name: displayName(i) })}
										title={m.scans_scan()}
										disabled={!online || !!scanning[i.id]}
										onclick={() => {
											scanTarget = i;
											scanOpen = true;
										}}
									>
										<ShieldAlert class="size-4" aria-hidden="true" />
									</button>
								{/if}
								{#if canManage}
									<button
										type="button"
										class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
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
							<td colspan={canScanRead ? 8 : 7} class="py-10 text-center text-ink-muted">
								{images.length === 0
									? isCloud(env)
										? m.cloud_images_none()
										: m.images_empty()
									: m.images_no_match()}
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

{#if env && !cloud}
	<PullImageDialog bind:open={pullOpen} {envId} hostName={env.name} onpulled={() => refresh()} />
	<PruneDialog
		bind:open={pruneOpen}
		{envId}
		hostName={env.name}
		preselect="images"
		ondone={() => refresh()}
	/>
	<ScanStartDialog
		bind:open={scanOpen}
		name={scanTarget ? displayName(scanTarget) : ''}
		defaultScanner={env.scanner}
		onstart={(scanner) => {
			if (scanTarget) void scan(scanTarget, scanner);
		}}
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
