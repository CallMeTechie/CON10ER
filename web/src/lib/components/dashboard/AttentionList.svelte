<script lang="ts">
	import { CircleCheck } from '@lucide/svelte';
	import type { AttentionItem, AttentionTone } from '#lib/dashboard.ts';
	import { m } from '#lib/i18n.ts';

	let { items, max = 5 }: { items: AttentionItem[] | undefined; max?: number } = $props();

	const box: Record<AttentionTone, string> = {
		danger: 'border-[#f8c9c9] bg-[#fff7f7]',
		warn: 'border-[#f6ddb0] bg-[#fffaf0]',
		info: 'border-line bg-white'
	};
	const dot: Record<AttentionTone, string> = {
		danger: 'bg-status-danger',
		warn: 'bg-status-warning',
		info: 'bg-brand-cyan'
	};

	const shown = $derived((items ?? []).slice(0, max));
	const hidden = $derived(Math.max(0, (items?.length ?? 0) - max));
</script>

<section
	class="card flex flex-col gap-3.5 p-6 {['card-attention', 'card-attention-one'][
		items?.length ?? 9
	] ?? ''}"
	aria-labelledby="dash-attention"
>
	<h2 id="dash-attention" class="font-display text-lg font-semibold">{m.dash_attention_title()}</h2>
	{#if items && items.length === 0}
		<div
			class="flex items-start gap-3 rounded-[10px] border border-line bg-chip-ok/40 p-3.5 text-sm text-ink-muted"
		>
			<CircleCheck class="mt-0.5 size-4 shrink-0 text-dot-ok" aria-hidden="true" />
			{m.dash_attention_empty()}
		</div>
	{:else if items}
		<ul class="flex flex-col gap-3.5">
			{#each shown as item (item.key)}
				<li class="flex flex-col gap-2 rounded-[10px] border p-3.5 {box[item.tone]}">
					<div class="flex items-center gap-2 text-sm font-semibold">
						<span class="size-2 shrink-0 rounded-full {dot[item.tone]}" aria-hidden="true"></span>
						<span class="min-w-0 break-words">{item.title}</span>
					</div>
					<p class="text-[13px] break-words text-ink-muted">{item.text}</p>
					{#if item.links.length}
						<div class="flex flex-wrap gap-x-3 gap-y-1 text-[13px] font-semibold">
							{#each item.links as l (l.href + l.label)}
								<a href={l.href} class="text-brand-blue hover:text-brand-blue-dark hover:underline">
									{l.label}
								</a>
							{/each}
						</div>
					{/if}
				</li>
			{/each}
		</ul>
		{#if hidden > 0}
			<p class="text-[13px] text-ink-faint">{m.dash_attention_more({ count: hidden })}</p>
		{/if}
	{/if}
</section>
