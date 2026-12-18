<script lang="ts">
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage, type PruneResult } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		envId,
		hostName,
		preselect,
		ondone
	}: {
		open?: boolean;
		envId: string;
		hostName: string;
		/** Resource type to check when the dialog opens (never volumes). */
		preselect?: 'images' | 'networks';
		ondone?: () => void;
	} = $props();

	let images = $state(false);
	let allImages = $state(false);
	let networks = $state(false);
	let volumes = $state(false);
	let busy = $state(false);
	let failure = $state('');
	let result = $state<PruneResult | undefined>();

	const canImages = $derived(session.can('image:manage'));
	const canNetworks = $derived(session.can('network:manage'));
	const canVolumes = $derived(session.can('volume:manage'));

	onOpen(
		() => open,
		() => {
			images = preselect === 'images' && session.can('image:manage');
			networks = preselect === 'networks' && session.can('network:manage');
			allImages = false;
			volumes = false;
			failure = '';
			result = undefined;
		}
	);

	$effect(() => {
		if (!images) allImages = false;
	});

	async function prune() {
		busy = true;
		failure = '';
		try {
			result = await call(
				api.POST('/environments/{envId}/prune', {
					params: { path: { envId } },
					body: { images, allImages: images && allImages, networks, volumes }
				})
			);
			toasts.success(m.prune_done({ host: hostName }));
			ondone?.();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	const nothing = $derived(!images && !networks && !volumes);
</script>

<Modal bind:open title={m.prune_title({ host: hostName })} description={m.prune_description()}>
	{#if result}
		<div class="flex flex-col gap-3" role="status">
			<Notice kind="success" title={m.prune_result_title()}>
				<ul class="mt-1 flex flex-col gap-0.5">
					{#if images}<li>{m.prune_result_images({ count: result.imagesDeleted })}</li>{/if}
					{#if networks}<li>{m.prune_result_networks({ count: result.networksDeleted })}</li>{/if}
					{#if volumes}<li>{m.prune_result_volumes({ count: result.volumesDeleted })}</li>{/if}
					<li class="font-semibold">
						{m.prune_result_space({ size: formatBytes(result.spaceReclaimedBytes) })}
					</li>
				</ul>
			</Notice>
		</div>
	{:else}
		<div class="flex flex-col gap-4">
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<fieldset class="flex flex-col gap-3" disabled={busy}>
				<legend class="sr-only">{m.prune_what()}</legend>
				<label class="flex items-start gap-3 text-sm {canImages ? '' : 'opacity-50'}">
					<input
						type="checkbox"
						class="mt-0.5 size-4 accent-brand-blue"
						disabled={!canImages}
						bind:checked={images}
					/>
					<span>
						<span class="font-medium">{m.prune_images()}</span>
						<span class="block text-ink-muted">{m.prune_images_hint()}</span>
					</span>
				</label>
				<label
					class="ml-7 flex items-start gap-3 text-sm {images && canImages ? '' : 'opacity-50'}"
				>
					<input
						type="checkbox"
						class="mt-0.5 size-4 accent-brand-blue"
						disabled={!images || !canImages}
						bind:checked={allImages}
					/>
					<span>
						<span class="font-medium">{m.prune_all_images()}</span>
						<span class="block text-ink-muted">{m.prune_all_images_hint()}</span>
					</span>
				</label>
				<label class="flex items-start gap-3 text-sm {canNetworks ? '' : 'opacity-50'}">
					<input
						type="checkbox"
						class="mt-0.5 size-4 accent-brand-blue"
						disabled={!canNetworks}
						bind:checked={networks}
					/>
					<span>
						<span class="font-medium">{m.prune_networks()}</span>
						<span class="block text-ink-muted">{m.prune_networks_hint()}</span>
					</span>
				</label>
				<label class="flex items-start gap-3 text-sm {canVolumes ? '' : 'opacity-50'}">
					<input
						type="checkbox"
						class="mt-0.5 size-4 accent-brand-blue"
						disabled={!canVolumes}
						bind:checked={volumes}
					/>
					<span>
						<span class="font-medium">{m.prune_volumes()}</span>
						<span class="block text-ink-muted">{m.prune_volumes_hint()}</span>
					</span>
				</label>
			</fieldset>
			{#if volumes}
				<Notice kind="error" title={m.prune_volumes_warning_title()}>
					{m.prune_volumes_warning()}
				</Notice>
			{/if}
			{#if allImages}
				<Notice kind="warning">{m.prune_all_images_warning()}</Notice>
			{/if}
			{#if busy}<Spinner label={m.prune_running()} />{/if}
		</div>
	{/if}
	{#snippet footer()}
		{#if result}
			<button type="button" class="btn btn-primary" onclick={() => (open = false)}>
				{m.common_done()}
			</button>
		{:else}
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
				{m.common_cancel()}
			</button>
			<button type="button" class="btn btn-danger" disabled={busy || nothing} onclick={prune}>
				{m.prune_button()}
			</button>
		{/if}
	{/snippet}
</Modal>
