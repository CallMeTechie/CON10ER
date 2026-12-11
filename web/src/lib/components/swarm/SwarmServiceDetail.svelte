<script lang="ts">
	import '#lib/runtime-pages.css';
	import { Trash2 } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import {
		imageTag,
		sinceShort,
		taskStateClass,
		updateConfigLine,
		type SwarmServiceDetail
	} from '#lib/swarm.ts';

	let {
		envId,
		detail,
		canManage,
		onchange,
		onremoved
	}: {
		envId: string;
		detail: SwarmServiceDetail;
		canManage: boolean;
		/** The service changed; the parent reloads. */
		onchange: (d?: SwarmServiceDetail) => void;
		onremoved: () => void;
	} = $props();

	const uid = $props.id();
	let replicas = $state(0);
	let image = $state('');
	let busy = $state(false);
	let removeOpen = $state(false);

	// Start from the service's values whenever another service is shown.
	$effect(() => {
		void detail.id;
		untrack(() => {
			replicas = detail.replicas ?? 0;
			image = detail.image;
		});
	});

	const replicated = $derived(detail.mode === 'replicated');
	// The tasks Swarm keeps running (as in the design); finished and replaced ones only when
	// there is nothing else, e.g. while a service cannot start.
	const shownTasks = $derived.by(() => {
		const current = detail.tasks.filter(
			(t) => t.desiredState !== 'shutdown' && t.desiredState !== 'remove'
		);
		return (current.length ? current : detail.tasks)
			.slice()
			.sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
	});
	const paused = $derived(
		detail.update.state === 'paused' || detail.update.state === 'rollback_paused'
	);
	const changed = $derived(
		(replicated && replicas !== (detail.replicas ?? 0)) || image.trim() !== detail.image
	);
	const canRollback = $derived(!!detail.previousImage);
	const rollbackLabel = $derived(
		detail.previousImage && detail.previousImage !== detail.image
			? m.swarm_rollback_to({ tag: imageTag(detail.previousImage) })
			: m.swarm_rollback()
	);

	type Action = 'scale' | 'image' | 'rollback' | 'resume' | 'restart';

	async function act(action: Action, body: { replicas?: number; image?: string } = {}) {
		return call(
			api.POST('/environments/{envId}/swarm/services/{serviceId}/actions', {
				params: { path: { envId, serviceId: detail.id } },
				body: { action, ...body }
			})
		);
	}

	async function apply() {
		if (!changed || busy) return;
		busy = true;
		try {
			let d: SwarmServiceDetail | undefined;
			if (replicated && replicas !== (detail.replicas ?? 0)) {
				d = await act('scale', { replicas });
				toasts.success(m.swarm_scaled({ name: detail.name, count: replicas }));
			}
			const img = image.trim();
			if (img && img !== detail.image) {
				d = await act('image', { image: img });
				toasts.success(m.swarm_image_updated({ name: detail.name, image: img }));
			}
			onchange(d);
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function simple(action: 'rollback' | 'resume' | 'restart') {
		busy = true;
		try {
			const d = await act(action);
			toasts.success(
				action === 'rollback'
					? m.swarm_rolled_back({ name: detail.name })
					: action === 'resume'
						? m.swarm_resumed({ name: detail.name })
						: m.swarm_restarted({ name: detail.name })
			);
			onchange(d);
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function remove() {
		busy = true;
		try {
			await call(
				api.DELETE('/environments/{envId}/swarm/services/{serviceId}', {
					params: { path: { envId, serviceId: detail.id } }
				})
			);
			toasts.success(m.swarm_service_removed({ name: detail.name }));
			removeOpen = false;
			onremoved();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<section
	aria-label={m.swarm_col_service() + ' ' + detail.name}
	class="design-lh card flex min-w-0 flex-col rounded-xl"
>
	<div class="flex items-center justify-between gap-3 border-b border-line px-4 py-3.5">
		<div class="flex min-w-0 flex-col gap-0.5">
			<b class="truncate font-display text-base">{detail.name}</b>
			<span class="text-xs text-ink-muted">{updateConfigLine(detail.updateConfig)}</span>
		</div>
		{#if canManage}
			<button
				type="button"
				class="btn-ghost grid size-8 shrink-0 place-items-center rounded-md text-danger-ink"
				title={m.swarm_service_remove()}
				aria-label={m.swarm_service_remove()}
				onclick={() => (removeOpen = true)}
			>
				<Trash2 class="size-4" aria-hidden="true" />
			</button>
		{/if}
	</div>
	<div class="flex flex-col gap-3.5 px-4 py-3.5">
		{#if canManage}
			<div class="grid grid-cols-[150px_minmax(0,1fr)] items-end gap-3">
				<div class="flex flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted" id="{uid}-scale">
						{m.swarm_scale()}
					</span>
					{#if replicated}
						<div
							class="flex h-[38px] items-center overflow-hidden rounded-lg border border-line-strong"
							role="group"
							aria-labelledby="{uid}-scale"
						>
							<button
								type="button"
								class="h-full w-[38px] bg-[#F8FAFC] text-base font-semibold hover:bg-line-soft"
								aria-label={m.swarm_scale_less()}
								disabled={replicas <= 0}
								onclick={() => (replicas = Math.max(0, replicas - 1))}
							>
								−
							</button>
							<input
								class="h-full min-w-0 flex-1 text-center font-bold tabular-nums outline-none"
								type="number"
								min="0"
								max="1000"
								aria-label={m.swarm_replicas_label()}
								bind:value={replicas}
							/>
							<button
								type="button"
								class="h-full w-[38px] bg-[#F8FAFC] text-base font-semibold hover:bg-line-soft"
								aria-label={m.swarm_scale_more()}
								disabled={replicas >= 1000}
								onclick={() => (replicas = Math.min(1000, replicas + 1))}
							>
								+
							</button>
						</div>
					{:else}
						<span
							class="flex h-[38px] items-center text-xs leading-tight text-ink-muted"
							title={m.swarm_global_no_scale()}
						>
							{m.swarm_mode_global()}
						</span>
					{/if}
				</div>
				<label class="flex min-w-0 flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.swarm_image_update()}</span>
					<input
						class="h-[38px] min-w-0 rounded-lg border border-line-strong px-2.5 font-mono text-xs"
						bind:value={image}
						autocomplete="off"
						spellcheck="false"
					/>
				</label>
			</div>
			<div class="flex flex-wrap gap-2">
				<button
					type="button"
					class="btn btn-primary h-9 text-[13px]"
					disabled={!changed || busy}
					onclick={apply}
				>
					{m.swarm_apply()}
				</button>
				{#if canRollback}
					<button
						type="button"
						class="btn h-9 border border-[#F6DDB0] bg-[#FFFAF0] px-3.5 text-[13px] font-semibold text-[#92400E] hover:bg-chip-warn"
						disabled={busy}
						onclick={() => simple('rollback')}
					>
						{rollbackLabel}
					</button>
				{/if}
				{#if paused}
					<button
						type="button"
						class="btn h-9 border border-line bg-card px-3.5 text-[13px] font-medium text-ink hover:bg-page"
						disabled={busy}
						title={m.swarm_resume_hint()}
						onclick={() => simple('resume')}
					>
						{m.swarm_resume()}
					</button>
				{:else}
					<button
						type="button"
						class="btn h-9 border border-line bg-card px-3.5 text-[13px] font-medium text-ink hover:bg-page"
						disabled={busy}
						title={m.swarm_restart_hint()}
						onclick={() => simple('restart')}
					>
						{m.swarm_restart()}
					</button>
				{/if}
			</div>
		{/if}
		<div class="overflow-hidden rounded-lg border border-line text-xs">
			<div
				class="grid grid-cols-[1fr_1fr_1.2fr_0.8fr] bg-[#F8FAFC] px-2.5 py-2 font-semibold text-ink-muted"
			>
				<span>{m.swarm_col_task()}</span><span>{m.swarm_col_node()}</span><span>
					{m.swarm_col_state()}
				</span><span>{m.swarm_col_since()}</span>
			</div>
			{#each shownTasks as t (t.id)}
				<div
					class="grid grid-cols-[1fr_1fr_1.2fr_0.8fr] gap-1 border-t border-line-soft px-2.5 py-2"
					title={t.error ?? t.message ?? ''}
				>
					<span class="truncate font-mono">{t.name}</span>
					<span class="truncate">{t.nodeName ?? '–'}</span>
					<span class="truncate font-semibold {taskStateClass(t.state)}">
						{t.state} · {imageTag(t.image)}
					</span>
					<span>{sinceShort(t.since)}</span>
				</div>
			{:else}
				<div class="border-t border-line-soft px-2.5 py-3 text-ink-muted">
					{m.swarm_tasks_empty()}
				</div>
			{/each}
		</div>
	</div>
</section>

<ConfirmDialog
	bind:open={removeOpen}
	title={m.swarm_service_remove_title({ name: detail.name })}
	description={m.swarm_service_remove_text()}
	confirmLabel={m.swarm_service_remove()}
	danger
	{busy}
	onconfirm={remove}
>
	{#if detail.stack}
		<p class="text-sm text-ink-muted">{m.swarm_service_in_stack({ name: detail.stack })}</p>
	{/if}
</ConfirmDialog>
