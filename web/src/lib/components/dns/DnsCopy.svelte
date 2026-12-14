<script lang="ts">
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/** Text button "Kopieren" (the wizard's style, without icon). */
	let {
		text,
		label = m.dns_copy(),
		class: klass = 'btn btn-secondary btn-sm h-[30px] px-2.5 text-[13px]'
	}: { text: string; label?: string; class?: string } = $props();

	let copied = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function copy() {
		try {
			await navigator.clipboard.writeText(text);
		} catch {
			const area = document.createElement('textarea');
			area.value = text;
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

<button type="button" class={klass} onclick={copy}>{copied ? m.copy_done() : label}</button>
<span class="sr-only" aria-live="polite">{copied ? m.copy_done_announce() : ''}</span>
