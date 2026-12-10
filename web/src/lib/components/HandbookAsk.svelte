<script lang="ts">
	import { goto } from '$app/navigation';
	import { ArrowRight, Sparkles } from '@lucide/svelte';
	import { m } from '#lib/i18n.ts';

	/** "Frag den Assistenten dazu": hands a question to the chat (never sends it by itself). */
	let {
		title,
		text,
		questions = [],
		question
	}: { title: string; text?: string; questions?: string[]; question?: string } = $props();

	let own = $state('');

	function ask(q: string) {
		if (q.trim()) void goto(`/assistant?prompt=${encodeURIComponent(q.trim())}`);
	}
</script>

<section
	class="no-print flex flex-col gap-2.5 rounded-xl border border-line-strong bg-[#f4f7fc] px-4 py-3.5"
>
	<b class="flex items-center gap-2 text-sm font-semibold">
		<Sparkles class="size-4 text-brand-blue" aria-hidden="true" />
		{title}
	</b>
	{#if text}<span class="text-xs leading-normal text-ink-muted">{text}</span>{/if}
	{#if question}
		<span class="text-[13px] leading-normal text-[#1f2937]">{m.hb_quoted({ text: question })}</span>
		<button type="button" class="btn btn-primary btn-sm self-start" onclick={() => ask(question)}>
			{m.hb_ask_button()}
		</button>
	{/if}
	{#each questions as q (q)}
		<button
			type="button"
			class="rounded-lg border border-line bg-white px-2.5 py-2 text-left text-[13px] hover:border-line-strong"
			onclick={() => ask(q)}
		>
			{q}
		</button>
	{/each}
	{#if !question}<form
			class="flex items-center gap-1.5 rounded-lg border border-line-strong bg-white py-1 pr-1 pl-2.5 focus-within:border-brand-blue"
			onsubmit={(e) => {
				e.preventDefault();
				ask(own);
			}}
		>
			<input
				bind:value={own}
				class="min-w-0 flex-1 bg-transparent text-[13px] outline-none placeholder:text-ink-faint"
				placeholder={m.hb_ask_own()}
				aria-label={m.hb_ask_own()}
			/>
			<button
				type="submit"
				class="grid size-[30px] place-items-center rounded-md bg-brand-blue text-white disabled:opacity-50"
				aria-label={m.hb_ask_send()}
				disabled={!own.trim()}
			>
				<ArrowRight class="size-3.5" strokeWidth={2.4} aria-hidden="true" />
			</button>
		</form>{/if}
</section>
