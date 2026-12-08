<script lang="ts">
	import { LoaderCircle } from '@lucide/svelte';

	let { label, class: klass = '' }: { label?: string; class?: string } = $props();
</script>

<span class="inline-flex items-center gap-2 text-ink-muted {klass}" role="status">
	<LoaderCircle class="size-4 animate-spin" aria-hidden="true" />
	{#if label}<span>{label}</span>{/if}
</span>
