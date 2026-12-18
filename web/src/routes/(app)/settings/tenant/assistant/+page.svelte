<script lang="ts">
	import AssistantSettingsPanel from '#lib/components/AssistantSettingsPanel.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ServerWideNote from '#lib/components/settings/ServerWideNote.svelte';
	import { m } from '#lib/i18n.ts';

	// What the assistant may do (levels, tools, emergency stop); the panel sets the trail.
</script>

<svelte:head><title>{m.ia06_s_assistant()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.ia06_s_assistant()} subtitle={m.ia06_assistant_subtitle()} />
	<ServerWideNote />
	<div><AssistantSettingsPanel scope="tenant" /></div>
</div>
