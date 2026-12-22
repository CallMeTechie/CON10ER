<script lang="ts">
	import { X } from '@lucide/svelte';
	import type { Snippet } from 'svelte';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		title,
		description,
		size = 'md',
		children,
		footer,
		subheader,
		leading,
		onclose,
		onbeforeclose,
		top = false
	}: {
		open?: boolean;
		title: string;
		description?: string;
		size?: 'sm' | 'md' | 'plan' | 'lg' | 'dialog' | 'form' | 'wide' | 'xl';
		children: Snippet;
		footer?: Snippet;
		/** Rendered in the header below the description (e.g. the steps of a wizard). */
		subheader?: Snippet;
		/** Rendered left of the title (e.g. an icon). */
		leading?: Snippet;
		onclose?: () => void;
		/** Asked before the user closes the dialog (Escape, close button); false keeps it open. */
		onbeforeclose?: () => boolean;
		/** Place the dialog 40 px below the top instead of centred (wizards whose height changes per step). */
		top?: boolean;
	} = $props();

	let dialog: HTMLDialogElement | undefined = $state();
	const id = $props.id();

	// The native modal dialog traps focus, closes on Escape and restores focus on close.
	$effect(() => {
		if (!dialog) return;
		if (open && !dialog.open) dialog.showModal();
		if (!open && dialog.open) dialog.close();
	});

	function requestClose() {
		if (!onbeforeclose || onbeforeclose()) open = false;
	}

	function handleCancel(e: Event) {
		if (onbeforeclose && !onbeforeclose()) e.preventDefault();
	}

	function handleClose() {
		open = false;
		onclose?.();
	}

	const width = {
		sm: 'max-w-md',
		md: 'max-w-lg',
		plan: 'max-w-[560px]',
		lg: 'max-w-2xl',
		wide: 'max-w-[820px]',
		dialog: 'max-w-[780px]',
		form: 'max-w-[760px]',
		xl: 'max-w-5xl'
	};
</script>

<dialog
	bind:this={dialog}
	class="{top
		? 'mx-auto mt-10 mb-auto max-h-[calc(100dvh-3.5rem)]'
		: 'm-auto max-h-[calc(100dvh-2rem)]'} w-[calc(100vw-2rem)] flex-col overflow-hidden text-left open:flex {width[
		size
	]} rounded-[14px] border border-line bg-card p-0 text-ink shadow-xl"
	aria-labelledby="{id}-title"
	aria-describedby={description ? `${id}-desc` : undefined}
	onclose={handleClose}
	oncancel={handleCancel}
>
	{#if open}
		<div
			class="flex shrink-0 items-start justify-between gap-4 border-b border-line px-6 pt-[22px] pb-4"
		>
			{#if leading}{@render leading()}{/if}
			<div class={subheader || leading ? 'min-w-0 flex-1' : ''}>
				<h2 id="{id}-title" class="font-display text-xl leading-tight font-bold">{title}</h2>
				{#if description}
					<p id="{id}-desc" class="mt-1.5 text-[13px] text-ink-muted">{description}</p>
				{/if}
				{#if subheader}{@render subheader()}{/if}
			</div>
			<button
				type="button"
				class="grid size-[34px] shrink-0 place-items-center rounded-lg border border-line bg-card text-ink-muted hover:bg-page"
				aria-label={m.common_close()}
				onclick={requestClose}
			>
				<X class="size-4" aria-hidden="true" />
			</button>
		</div>
		<!-- Header and footer stay in view; only the body scrolls when the dialog is taller than the window. -->
		<div class="min-h-0 flex-1 overflow-y-auto overscroll-contain px-6 py-[18px]">
			{@render children()}
		</div>
		{#if footer}
			<div
				class="flex shrink-0 flex-wrap items-center justify-end gap-2 rounded-b-[14px] border-t border-line bg-[#f8fafc] px-6 py-4"
			>
				{@render footer()}
			</div>
		{/if}
	{/if}
</dialog>
