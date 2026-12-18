<script lang="ts">
	import { ShieldCheck } from '@lucide/svelte';
	import { aiLabel, type VaultAIAccess } from '#lib/vault.ts';
	import { m } from '#lib/i18n.ts';
	import '#lib/vault.css';

	let { ai, approval = false }: { ai: VaultAIAccess; approval?: boolean } = $props();
</script>

<span class="flex flex-col items-start gap-1">
	<span class="vt-bd vt-b-{ai}">{aiLabel(ai)}</span>
	{#if ai === 'write' && approval}
		<span class="flex items-center gap-1 text-xs whitespace-nowrap text-[#6b7488]">
			<ShieldCheck
				class="size-[13px] text-ink-muted"
				aria-hidden="true"
			/>{m.v050_ai_approval_needed()}
		</span>
	{/if}
</span>
