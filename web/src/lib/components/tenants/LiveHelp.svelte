<script lang="ts">
	import { BookOpen } from '@lucide/svelte';
	import AssistantIcon from '#lib/components/icons/AssistantIcon.svelte';
	import { handbookHref } from '#lib/handbook.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * "Live-Hilfe" and "Assistent" of the 0.4 pages: a short help with a link into the
	 * handbook and an example question for the assistant (chat, MCP, REST). `row` places
	 * both cards side by side below a table (Mandanten), else they stack in a side column.
	 */
	let {
		text,
		bullets,
		handbook,
		handbookLabel,
		question,
		answer,
		prompt,
		row = false
	}: {
		text: string;
		bullets: string[];
		handbook: string;
		handbookLabel: string;
		question?: string;
		answer?: string;
		prompt?: string;
		row?: boolean;
	} = $props();
</script>

<aside
	aria-label={m.ten_help_label()}
	class={row ? 'grid items-start gap-4 @main-lg:grid-cols-2' : 'flex flex-col gap-4'}
>
	<section class="card flex flex-col gap-2.5 px-[18px] py-4">
		<b class="flex items-center gap-2 text-sm text-brand-blue">
			<BookOpen class="size-4" strokeWidth={1.9} aria-hidden="true" />{m.ten_help_label()}
		</b>
		<p class="text-[13px] leading-[1.65] text-[#1f2937]">{text}</p>
		<ul class="list-disc pl-[18px] text-[13px] leading-[1.65] text-[#1f2937]">
			{#each bullets as b (b)}<li>{b}</li>{/each}
		</ul>
		<a href={handbookHref(handbook)} class="text-[13px] font-semibold text-brand-blue">
			{handbookLabel}
		</a>
	</section>
	{#if question && answer}
		<section
			class="flex flex-col gap-2.5 rounded-xl border border-line-strong bg-[#f4f7fc] px-[18px] py-4"
		>
			<b class="flex items-center gap-2 text-sm">
				<AssistantIcon class="size-4 text-brand-blue" />{m.ten_ai_title()}
			</b>
			<div class="flex flex-col gap-1.5 text-[12.5px] leading-[1.5]">
				<span
					class="max-w-[85%] self-end rounded-[10px] rounded-br-[3px] bg-brand-blue px-2.5 py-[7px] text-white"
				>
					{question}
				</span>
				<span
					class="max-w-[92%] rounded-[10px] rounded-bl-[3px] border border-line bg-white px-2.5 py-[7px]"
				>
					{answer}
				</span>
			</div>
			{#if session.can('assistant:use') && prompt}
				<a
					href={`/assistant?prompt=${encodeURIComponent(prompt)}`}
					class="btn btn-primary btn-sm self-start"
				>
					{m.ten_ai_ask()}
				</a>
			{/if}
		</section>
	{/if}
</aside>
