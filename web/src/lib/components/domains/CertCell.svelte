<script lang="ts">
	import DotLabel from './DotLabel.svelte';
	import { m } from '#lib/i18n.ts';
	import type { CertView } from '#lib/proxy.ts';

	// Certificate column: state, validity and, while the certificate is still served, a failed
	// renewal in plain words; the CA's own message only behind "Meldung der CA".
	let { view }: { view: CertView } = $props();
</script>

<div class="flex flex-col gap-0.5">
	<DotLabel tone={view.tone} label={view.label} detail={view.detail} />
	{#if view.warning}
		<span class="text-xs leading-snug font-semibold text-[#92400e]">{view.warning}</span>
	{/if}
	{#if view.raw}
		<details class="text-[11px] text-ink-muted">
			<summary class="cursor-pointer select-none hover:text-ink">{m.v06c_cert_raw()}</summary>
			<span class="mt-0.5 block font-mono break-words">{view.raw}</span>
		</details>
	{/if}
</div>
