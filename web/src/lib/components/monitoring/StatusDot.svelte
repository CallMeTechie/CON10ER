<script lang="ts">
	import { toneDot, toneText, type Tone } from '#lib/monitoring.ts';

	let { tone, label }: { tone: Tone; label: string } = $props();
</script>

<span class="inline-flex items-center gap-1.5 text-[13px] font-semibold {toneText[tone]}">
	<span class="size-[7px] shrink-0 rounded-full {toneDot[tone]}" aria-hidden="true"></span>{label}
</span>
