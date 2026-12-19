<script lang="ts">
	import { BookOpen, X } from '@lucide/svelte';
	import HelpArticle from './help/HelpArticle.svelte';
	import { helpPanel } from '#lib/helppanel.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * The context help over a modal dialog (everything else is inert then). Next
	 * to a page the help lives in the "Hilfe" tab of the assistant dock (0.8.0).
	 */
	let dialog: HTMLDialogElement | undefined = $state();

	$effect(() => {
		if (!dialog) return;
		if (helpPanel.modal && !dialog.open) dialog.showModal();
		if (!helpPanel.modal && dialog.open) dialog.close();
	});
</script>

<dialog
	bind:this={dialog}
	class="no-print fixed top-16 right-0 bottom-0 left-auto z-40 m-0 flex h-auto max-h-none w-[440px] max-w-full flex-col border-0 border-l border-line bg-card p-0 text-ink shadow-[-12px_0_32px_rgba(16,24,40,0.10)] backdrop:bg-transparent [&:not([open])]:hidden"
	aria-labelledby="help-title"
	onclose={() => helpPanel.modal && helpPanel.close()}
>
	{#if helpPanel.modal}
		<div class="flex items-center justify-between gap-3 border-b border-line px-5 py-3.5">
			<span class="flex items-center gap-2 text-[13px] font-semibold text-brand-blue">
				<BookOpen class="size-4" aria-hidden="true" />
				{m.hb_help()}
			</span>
			<button
				type="button"
				class="grid size-[30px] place-items-center rounded-md border border-line bg-white hover:bg-page"
				aria-label={m.hb_help_close()}
				onclick={() => helpPanel.close()}
			>
				<X class="size-4" aria-hidden="true" />
			</button>
		</div>
		<HelpArticle ref={helpPanel.ref} titleId="help-title" onleave={() => helpPanel.close()} />
	{/if}
</dialog>
