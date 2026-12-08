<script lang="ts">
	import { X } from '@lucide/svelte';
	import { toasts, type ToastKind } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	const bar: Record<ToastKind, string> = {
		success: 'shadow-[inset_0_-3px_0_var(--color-brand-mint)]',
		error: 'shadow-[inset_0_-3px_0_var(--color-status-danger)]',
		warning: 'shadow-[inset_0_-3px_0_var(--color-status-warning)]',
		info: 'shadow-[inset_0_-3px_0_var(--color-brand-cyan)]'
	};
	const kindLabel: Record<ToastKind, () => string> = {
		success: m.toast_kind_success,
		error: m.toast_kind_error,
		warning: m.toast_kind_warning,
		info: m.toast_kind_info
	};
</script>

<!-- Polite live region: screen readers announce new messages without interrupting. -->
<div
	class="on-dark pointer-events-none fixed right-4 bottom-4 z-50 flex w-[min(24rem,calc(100vw-2rem))] flex-col gap-3"
	aria-live="polite"
	aria-relevant="additions"
>
	{#each toasts.items as t (t.id)}
		<div
			class="pointer-events-auto flex items-start gap-3 rounded-[10px] bg-brand-anthracite px-4 py-3.5 text-brand-light {bar[
				t.kind
			]}"
			role={t.kind === 'error' ? 'alert' : 'status'}
		>
			<div class="min-w-0 flex-1">
				<p class="text-sm font-semibold">
					<span class="sr-only">{kindLabel[t.kind]()}: </span>{t.title}
				</p>
				{#if t.detail}<p class="mt-0.5 text-[13px] break-words text-nav-ink">{t.detail}</p>{/if}
			</div>
			<button
				type="button"
				class="-mr-1 grid size-7 shrink-0 place-items-center rounded-md text-nav-muted hover:bg-nav-raised hover:text-white"
				aria-label={m.common_close()}
				onclick={() => toasts.dismiss(t.id)}
			>
				<X class="size-4" aria-hidden="true" />
			</button>
		</div>
	{/each}
</div>
