<script lang="ts">
	import { X } from '@lucide/svelte';
	import { MAX_LABELS, validLabel } from '#lib/hostlabels.ts';
	import { m } from '#lib/i18n.ts';

	let {
		labels = $bindable([]),
		id,
		error = $bindable('')
	}: {
		labels?: string[];
		/** Id of the text input, for the label element. */
		id: string;
		/** Validation message of the last entry. */
		error?: string;
	} = $props();

	let draft = $state('');

	/** Adds the typed label; returns false when it is invalid. */
	export function commit(): boolean {
		const v = draft.trim().replace(/,+$/, '');
		if (!v) return true;
		if (!validLabel(v)) {
			error = m.host2_label_invalid({ label: v });
			return false;
		}
		if (labels.length >= MAX_LABELS) {
			error = m.host2_label_too_many({ max: MAX_LABELS });
			return false;
		}
		if (!labels.some((l) => l.toLowerCase() === v.toLowerCase())) labels = [...labels, v];
		draft = '';
		error = '';
		return true;
	}

	function onkey(e: KeyboardEvent) {
		if (e.key === 'Enter' || e.key === ',') {
			e.preventDefault();
			commit();
		} else if (e.key === 'Backspace' && !draft && labels.length) {
			labels = labels.slice(0, -1);
		}
	}
</script>

<div
	class="flex min-h-10 flex-wrap items-center gap-1.5 rounded-lg border border-line-strong px-2 py-[5px] focus-within:border-brand-blue"
>
	{#each labels as l (l)}
		<span
			class="inline-flex items-center gap-1.5 rounded-md px-2 py-1 font-mono text-xs {l.startsWith(
				'env='
			)
				? 'bg-select text-brand-blue'
				: 'bg-[#f1f3f7] text-[#344054]'}"
		>
			{l}
			<button
				type="button"
				class="grid"
				aria-label={m.host2_label_remove({ label: l })}
				onclick={() => (labels = labels.filter((x) => x !== l))}
			>
				<X class="size-2.5" strokeWidth={3} aria-hidden="true" />
			</button>
		</span>
	{/each}
	<input
		{id}
		class="min-w-20 flex-1 border-0 bg-transparent font-mono text-[13px] outline-none"
		bind:value={draft}
		autocomplete="off"
		placeholder={labels.length ? '' : m.rt_labels_placeholder()}
		onkeydown={onkey}
		onblur={() => commit()}
		oninput={() => {
			error = '';
			if (draft.endsWith(',')) commit();
		}}
	/>
</div>
