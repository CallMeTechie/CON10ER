<script lang="ts">
	import { Undo2, X } from '@lucide/svelte';
	import { dockChat } from '#lib/assistantdockchat.svelte.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * "Geändert durch den Assistenten · Rückgängig" (0.8.0): shown once a plan of
	 * the dock ran, on whatever page the person is; undo only while nothing else
	 * changed the same object. It stands in the part of the page next to the dock.
	 */
	const done = $derived(dockChat.done);
	const a = $derived(done?.approval);
	$effect(() => {
		if (!done) return;
		const t = setTimeout(() => {
			if (dockChat.done === done) dockChat.done = undefined;
		}, 15_000);
		return () => clearTimeout(t);
	});
	const summary = $derived(
		a ? (a.steps.find((s) => s.target?.kind)?.summary ?? a.title).replace(/\*\*|`/g, '') : ''
	);
</script>

{#if a}
	<div
		class="no-print fixed bottom-5 left-1/2 z-40 {assistantDock.open && !assistantDock.collapsed
			? 'md:left-[max(424px,calc(248px+(100vw-248px-var(--dock-w,440px))/2))] md:max-w-[max(20rem,calc(100vw-280px-var(--dock-w,440px)))]'
			: 'md:left-[calc(248px+(100vw-248px)/2)]'} flex max-w-[calc(100vw-2rem)] -translate-x-1/2 items-center gap-3 rounded-xl bg-[#101828] px-3.5 py-3 text-[13px] text-[#f8fafc] shadow-[0_16px_40px_rgba(16,24,40,0.35)]"
		role="status"
		data-testid="assistant-toast"
	>
		<span
			class="grid size-7 flex-none place-items-center rounded-lg bg-gradient-to-br from-brand-blue to-brand-cyan"
			aria-hidden="true"
		>
			<Undo2 class="size-3.5 -scale-x-100 text-white" />
		</span>
		<span class="flex min-w-0 flex-col">
			<b class="font-semibold">{m.dock_toast_title()}</b>
			<span class="truncate text-xs text-[#cbd5e1]">{summary}</span>
		</span>
		{#if a.undo?.available}
			<button
				type="button"
				class="inline-flex h-[30px] items-center gap-1.5 rounded-[7px] bg-white px-2.5 text-[12.5px] font-semibold text-ink"
				disabled={dockChat.acting === a.id}
				onclick={() => void dockChat.undo(a)}
				data-testid="toast-undo"
			>
				<Undo2 class="size-3.5" aria-hidden="true" />{m.dock_toast_undo()}
			</button>
		{/if}
		<button
			type="button"
			class="grid size-7 place-items-center rounded text-[#cbd5e1] hover:text-white"
			aria-label={m.common_close()}
			onclick={() => (dockChat.done = undefined)}
		>
			<X class="size-4" aria-hidden="true" />
		</button>
	</div>
{/if}
