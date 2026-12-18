<script lang="ts">
	import AssistantSettingsPanel from '#lib/components/AssistantSettingsPanel.svelte';
	import { m } from '#lib/i18n.ts';

	// KI-Anbindung (0.6.0): provider, model and key of the assistant stay a server setting; the
	// panel brings its own header and trail.
</script>

<svelte:head><title>{m.ia06_s_ai()} · CON10ER</title></svelte:head>

<AssistantSettingsPanel scope="server" />
