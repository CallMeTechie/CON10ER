<script lang="ts">
	import { CircleCheck, Truck, X } from '@lucide/svelte';
	import { moveReason, moveRuns, moveStep, moveTitle, type CloudMove } from '#lib/cloudmoves.ts';
	import { m } from '#lib/i18n.ts';

	/** One move of stacks between cloud hosts: how far it is, or how it ended. */
	let {
		move,
		empty = false,
		oncancel,
		onhide
	}: {
		move: CloudMove;
		/** The host they left is still a cloud host and has nothing on it. */
		empty?: boolean;
		oncancel: () => void;
		onhide: () => void;
	} = $props();

	const runs = $derived(moveRuns(move));
	const all = $derived(move.items.length);
	const waiting = $derived(
		move.items.filter((i) => ['queued', 'moving', 'returning'].includes(i.state)).length
	);
	const failed = $derived(move.items.filter((i) => i.state === 'failed'));
	const percent = $derived(all ? Math.round(((all - waiting) / all) * 100) : 0);
</script>

<section class="card flex flex-col gap-3 p-[18px]" aria-label={moveTitle(move)}>
	<div class="flex items-start gap-3">
		{#if runs || failed.length || move.status === 'canceled'}
			<Truck class="mt-0.5 size-5 shrink-0 text-ink-muted" aria-hidden="true" />
		{:else}
			<CircleCheck class="mt-0.5 size-5 shrink-0 text-success-ink" aria-hidden="true" />
		{/if}
		<div class="min-w-0 flex-1">
			<h2 class="text-[15px] font-bold break-words">{moveTitle(move)}</h2>
			<p class="text-[13px] break-words text-ink-muted" role="status">
				{#if move.status === 'canceling'}
					{m.cloud_mv_canceling()}
				{:else if runs}
					{moveStep(move)}
				{:else if !failed.length && move.status === 'done'}
					{move.kind === 'host' && empty
						? m.cloud_mv_remove_now({ host: move.hostName })
						: m.cloud_mv_all_moved()}
				{:else}
					{m.cloud_mv_progress({
						done: move.items.filter((i) => i.state === 'moved').length,
						all
					})}
				{/if}
			</p>
		</div>
		{#if runs}
			<button
				type="button"
				class="btn btn-secondary btn-sm shrink-0 text-ink"
				disabled={move.status === 'canceling'}
				onclick={oncancel}
			>
				{m.cloud_mv_cancel()}
			</button>
		{:else}
			<button
				type="button"
				class="btn btn-secondary btn-sm grid w-9 shrink-0 place-items-center px-0 text-ink"
				onclick={onhide}
			>
				<X class="size-4" aria-hidden="true" /><span class="sr-only">{m.cloud_mv_hide()}</span>
			</button>
		{/if}
	</div>
	{#if runs && all > 1}
		<div class="flex flex-col gap-1.5">
			<div
				class="h-[7px] overflow-hidden rounded-full bg-line-soft"
				role="progressbar"
				aria-label={moveTitle(move)}
				aria-valuemin={0}
				aria-valuemax={100}
				aria-valuenow={percent}
			>
				<div
					class="h-full rounded-full bg-brand-blue transition-[width]"
					style="width:{percent}%"
				></div>
			</div>
			<p class="text-xs text-ink-muted tabular-nums">
				{m.cloud_mv_progress({ done: all - waiting, all })}{failed.length
					? ` · ${m.cloud_mv_failed_count({ count: failed.length })}`
					: ''}
			</p>
		</div>
	{/if}
	{#if failed.length}
		<div class="text-[13px]">
			<p class="font-semibold">{m.cloud_mv_not_moved()}</p>
			<ul class="mt-1 flex flex-col gap-1.5">
				{#each failed as i (i.id)}
					<li class="break-words">
						{m.cloud_mv_line({ what: i.label, why: moveReason(i) })}
						{#if i.detail && (i.code !== 'no_backup' || i.stacks > 1)}
							<span class="block text-xs [overflow-wrap:anywhere] text-ink-faint">{i.detail}</span>
						{/if}
					</li>
				{/each}
			</ul>
		</div>
	{/if}
</section>
