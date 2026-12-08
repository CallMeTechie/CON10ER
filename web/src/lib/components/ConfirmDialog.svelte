<script lang="ts">
	import type { Snippet } from 'svelte';
	import Modal from './Modal.svelte';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		title,
		description,
		confirmLabel,
		danger = false,
		busy = false,
		onconfirm,
		children
	}: {
		open?: boolean;
		title: string;
		description?: string;
		confirmLabel: string;
		danger?: boolean;
		busy?: boolean;
		onconfirm: () => void | Promise<void>;
		children?: Snippet;
	} = $props();
</script>

<Modal bind:open {title} size="sm">
	{#if description}<p class="text-sm text-ink-muted">{description}</p>{/if}
	{#if children}<div class={description ? 'mt-4' : ''}>{@render children()}</div>{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="button"
			class="btn {danger ? 'btn-danger' : 'btn-primary'}"
			disabled={busy}
			onclick={onconfirm}
		>
			{confirmLabel}
		</button>
	{/snippet}
</Modal>
