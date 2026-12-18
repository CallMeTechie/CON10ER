<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
	import { isPlatformAdmin, meTenant } from '#lib/tenants.ts';
	import { m } from '#lib/i18n.ts';

	// The assistant's rules are stored once for the server today (0.6.0); with more than one
	// tenant the operator should know that a change reaches all of them.
	const shown = $derived(isPlatformAdmin() && (meTenant()?.tenants?.length ?? 0) > 1);
</script>

{#if shown}
	<Notice kind="info">{m.ia06_server_wide_note()}</Notice>
{/if}
