<script lang="ts">
	import { sevLabel } from '#lib/scanmods.ts';

	let { sev, label }: { sev: string; label?: string } = $props();

	const tone: Record<string, [string, string]> = {
		critical: ['bg-chip-error text-danger-ink', 'bg-danger-strong'],
		high: ['bg-[#ffedd5] text-[#c2410c]', 'bg-[#f97316]'],
		medium: ['bg-chip-warn text-[#92400e]', 'bg-status-warning'],
		low: ['bg-select text-brand-blue', 'bg-[#5b8def]'],
		info: ['bg-chip-neutral text-ink-muted', 'bg-dot-neutral']
	};
	const t = $derived(tone[sev] ?? tone.info!);
</script>

<!-- The label always names the severity; colour is only a second signal. -->
<span
	class="inline-flex items-center gap-[5px] rounded-full px-2 py-0.5 text-[11px] font-bold tracking-[.03em] whitespace-nowrap uppercase {t[0]}"
>
	<i class="size-[7px] rounded-full {t[1]}" aria-hidden="true"></i>{label ?? sevLabel(sev)}
</span>
