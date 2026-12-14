<script lang="ts">
	import type { DotTone } from '#lib/proxy.ts';

	let { tone, label, detail }: { tone: DotTone; label: string; detail?: string } = $props();

	const ink: Record<DotTone, string> = {
		ok: 'text-success-ink',
		warn: 'text-[#92400e]',
		error: 'text-danger-ink',
		neutral: 'text-ink-muted',
		info: 'text-brand-blue'
	};
	const dot: Record<DotTone, string> = {
		ok: 'bg-dot-ok',
		warn: 'bg-status-warning',
		error: 'bg-status-danger',
		neutral: 'bg-dot-neutral',
		info: 'bg-brand-blue'
	};
</script>

<div class="flex flex-col gap-0.5">
	<span
		class="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap {ink[tone]}"
	>
		<span class="size-[7px] flex-none rounded-full {dot[tone]}" aria-hidden="true"></span>{label}
	</span>
	{#if detail}<span class="line-clamp-3 text-xs break-words text-ink-muted" title={detail}>
			{detail}
		</span>{/if}
</div>
