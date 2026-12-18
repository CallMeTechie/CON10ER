<script lang="ts">
	import StatusBadge from './StatusBadge.svelte';
	import { m } from '#lib/i18n.ts';
	import { topicLabel, whenShort, type SupportRequestSummary } from '#lib/supportrequests.ts';

	// "Deine Anfragen" (0.6.0): the person's own requests, newest activity first.
	let { items, current }: { items: SupportRequestSummary[]; current?: number } = $props();
</script>

<section class="card flex flex-col gap-2.5 px-[22px] py-5">
	<div class="flex items-center justify-between gap-2">
		<h2 class="font-display text-base font-bold">{m.sr06_mine()}</h2>
		{#if current !== undefined}
			<a href="/help/requests" class="text-[13px] font-semibold text-brand-blue hover:underline">
				{m.sr06_new_short()}
			</a>
		{/if}
	</div>
	{#if items.length === 0}
		<p class="text-[13px] text-ink-muted">{m.sr06_mine_none()}</p>
	{/if}
	{#each items as r (r.id)}
		<a
			href="/help/requests/{r.number}"
			class="flex flex-col gap-1 rounded-[10px] border px-3.5 py-3 hover:bg-[#fafbfd] {current ===
			r.number
				? 'border-select-line bg-select'
				: 'border-line'}"
			aria-current={current === r.number ? 'page' : undefined}
		>
			<span class="flex items-center justify-between gap-2">
				<span class="font-mono text-xs text-ink-faint">#{r.number}</span>
				<StatusBadge status={r.status} />
			</span>
			<b class="text-[13px] font-semibold">{r.subject}</b>
			<span class="text-xs text-ink-faint">
				{[topicLabel(r.topic), whenShort(r.updatedAt), r.lastAnswerBy].filter(Boolean).join(' · ')}
			</span>
		</a>
	{/each}
</section>
