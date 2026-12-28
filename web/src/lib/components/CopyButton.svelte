<script lang="ts">
	import { Check, Copy } from '@lucide/svelte';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		text,
		label = m.copy_label(),
		name,
		class: klass = 'btn btn-secondary btn-sm'
	}: {
		/** A function fetches the text on the click (undefined: it failed and said so). */
		text: string | (() => Promise<string | undefined>);
		label?: string;
		/** Accessible name when `label` alone does not say what is copied. */
		name?: string;
		class?: string;
	} = $props();

	let copied = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function copy() {
		const value = typeof text === 'string' ? text : await text();
		if (value === undefined) return;
		try {
			await navigator.clipboard.writeText(value);
		} catch {
			// Clipboard API unavailable (e.g. plain HTTP on another host): fall back to a selection.
			const area = document.createElement('textarea');
			area.value = value;
			area.setAttribute('readonly', '');
			area.className = 'fixed -left-[9999px]';
			document.body.append(area);
			area.select();
			const ok = document.execCommand('copy');
			area.remove();
			if (!ok) {
				toasts.error(m.copy_failed());
				return;
			}
		}
		copied = true;
		clearTimeout(timer);
		timer = setTimeout(() => (copied = false), 2000);
	}

	$effect(() => () => clearTimeout(timer));
</script>

<button type="button" class={klass} aria-label={name} onclick={copy}>
	{#if copied}
		<Check class="size-3.5" aria-hidden="true" />{m.copy_done()}
	{:else}
		<Copy class="size-3.5" aria-hidden="true" />{label}
	{/if}
</button>
<span class="sr-only" aria-live="polite">{copied ? m.copy_done_announce() : ''}</span>
