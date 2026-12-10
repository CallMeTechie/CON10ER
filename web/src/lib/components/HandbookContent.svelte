<script lang="ts">
	import { handleCopyClick } from '#lib/handbook.ts';
	import { m } from '#lib/i18n.ts';

	/** Sanitized HTML of a handbook article or section (rendered by the server). */
	let { html, compact = false }: { html: string; compact?: boolean } = $props();
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div
	class="hb-content {compact ? 'hb-compact' : ''}"
	onclick={(e) => void handleCopyClick(e, m.hb_copied())}
>
	{@html html}
</div>
