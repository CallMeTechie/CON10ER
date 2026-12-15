<script lang="ts">
	import { BookOpen } from '@lucide/svelte';
	import AssistantIcon from '#lib/components/icons/AssistantIcon.svelte';
	import { handbookHref } from '#lib/handbook.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Right column of the wizard: "Live-Hilfe zu diesem Schritt" with a link into the
	 * handbook, and the card that hands the same step to the assistant (chat, MCP, REST).
	 */
	let {
		text,
		bullets,
		handbook,
		question,
		answer,
		prompt,
		handbookLabel
	}: {
		text: string;
		bullets: string[];
		handbook: string;
		question: string;
		answer: string;
		prompt: string;
		/** Text of the handbook link (default "Im Handbuch: DNS-Server einrichten"). */
		handbookLabel?: string;
	} = $props();
</script>

<aside aria-label={m.dns_help_aside()} class="flex flex-col gap-4">
	<section class="card flex flex-col gap-2.5 px-[18px] py-4">
		<b class="flex items-center gap-2 text-sm text-brand-blue">
			<BookOpen class="size-4" strokeWidth={1.9} aria-hidden="true" />{m.dns_help_title()}
		</b>
		<p class="text-[13px] leading-[1.65] text-[#1f2937]">{text}</p>
		<ul class="list-disc pl-[18px] text-[13px] leading-[1.65] text-[#1f2937]">
			{#each bullets as b (b)}<li>{b}</li>{/each}
		</ul>
		<a href={handbookHref(handbook)} class="text-[13px] font-semibold text-brand-blue">
			{handbookLabel ?? m.dns_help_handbook()}
		</a>
	</section>
	<section
		class="flex flex-col gap-2.5 rounded-xl border border-select-line/60 bg-[#f7fafd] px-[18px] py-4"
	>
		<b class="flex items-center gap-2 text-sm">
			<AssistantIcon class="size-4 text-brand-blue" />{m.dns_ai_title()}
		</b>
		<p class="text-xs leading-[1.55] text-ink-muted">{m.dns_ai_text()}</p>
		<p
			class="self-end rounded-[10px] rounded-br-[4px] bg-brand-blue px-2.5 py-1.5 text-[13px] leading-[1.45] text-white"
		>
			{question}
		</p>
		<p
			class="rounded-[10px] rounded-bl-[4px] border border-line bg-white px-2.5 py-2 text-[13px] leading-[1.5] text-[#1f2937]"
		>
			{answer}
		</p>
		{#if session.canAny(['assistant:use'])}
			<a
				href={`/assistant?prompt=${encodeURIComponent(prompt)}`}
				class="btn btn-primary btn-sm self-start"
			>
				{m.dns_ai_ask()}
			</a>
		{/if}
	</section>
</aside>
