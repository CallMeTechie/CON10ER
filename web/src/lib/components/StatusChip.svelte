<script lang="ts">
	import type { Tone } from '#lib/containers.ts';

	let { tone, label, small = false }: { tone: Tone; label: string; small?: boolean } = $props();

	const bg: Record<Tone, string> = {
		ok: 'bg-chip-ok',
		info: 'bg-chip-info',
		warn: 'bg-chip-warn',
		error: 'bg-chip-error',
		neutral: 'bg-chip-neutral'
	};
	const dot: Record<Tone, string> = {
		ok: 'bg-dot-ok',
		info: 'bg-brand-cyan',
		warn: 'bg-status-warning',
		error: 'bg-status-danger',
		neutral: 'bg-dot-neutral'
	};
</script>

<!-- Colour is never the only signal: the label always names the state. -->
<span
	class="inline-flex items-center gap-1.5 rounded-full font-semibold tracking-wide whitespace-nowrap text-ink uppercase
		{small ? 'px-2 py-0.5 text-[10px]' : 'px-2.5 py-1 text-[11px]'} {bg[tone]}"
>
	<span class="size-[7px] shrink-0 rounded-full {dot[tone]}" aria-hidden="true"></span>
	{label}
</span>
