<script lang="ts">
	import { Eye } from '@lucide/svelte';
	import ViewAsDialog from './ViewAsDialog.svelte';
	import { m } from '#lib/i18n.ts';

	// Orange operator tool (0.6.0): opens "Ansicht übernehmen" for a tenant or a person.
	let {
		tenantId,
		tenantName,
		userId = ''
	}: { tenantId: string; tenantName: string; userId?: string } = $props();
	let open = $state(false);
</script>

<button
	type="button"
	class="inline-flex h-8 items-center gap-1.5 rounded-lg border border-lv-server-line bg-lv-server-bg px-3 text-[13px] font-semibold whitespace-nowrap text-lv-server hover:border-lv-server"
	onclick={() => (open = true)}
>
	<Eye class="size-4" aria-hidden="true" />{m.vb06_take_over()}
</button>
<ViewAsDialog bind:open {tenantId} {tenantName} {userId} />
