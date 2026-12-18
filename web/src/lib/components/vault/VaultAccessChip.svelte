<script lang="ts">
	/** The Tresor entry a step uses: dark chip with lock, and that the value stays hidden. */
	import { Lock } from '@lucide/svelte';
	import { m } from '#lib/i18n.ts';
	import '#lib/vault.css';

	let { name, target, short = false }: { name: string; target: string; short?: boolean } = $props();
</script>

<span class="flex flex-wrap items-center gap-2">
	<span class="vt-lock">
		<Lock class="size-3 text-brand-cyan" strokeWidth={2.2} aria-hidden="true" />{name}
	</span>
	<span class="text-xs text-ink-muted">
		{short ? m.vai_hidden_short({ target }) : m.vai_hidden_long({ target })}
	</span>
</span>
