<script lang="ts">
	import { modeChipClass, modeLabel, type GatewayMode } from '#lib/gatecontrol.ts';

	/** Mode of a gateway as a small chip (Lokal mint, Direkt blue, Tunnel violet). */
	let { mode }: { mode: GatewayMode | undefined } = $props();
</script>

<span class="rounded-md px-2 py-0.5 text-xs whitespace-nowrap {modeChipClass(mode)}">
	{modeLabel(mode)}
</span>
