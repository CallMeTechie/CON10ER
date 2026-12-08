<script lang="ts">
	import { unifiedDiff } from '#lib/diff.ts';
	import { m } from '#lib/i18n.ts';

	let {
		before,
		after,
		label,
		beforeLabel,
		afterLabel
	}: {
		before: string;
		after: string;
		/** Accessible name of the diff, e.g. the file name. */
		label: string;
		beforeLabel: string;
		afterLabel: string;
	} = $props();

	const diff = $derived(unifiedDiff(before, after));

	const rowClass = {
		add: 'bg-chip-ok',
		del: 'bg-chip-error',
		ctx: '',
		hunk: 'bg-select text-brand-blue'
	};
	const signOf = { add: '+', del: '−', ctx: ' ', hunk: '' };
</script>

<figure class="flex flex-col overflow-hidden rounded-lg border border-line bg-card">
	<figcaption
		class="flex flex-wrap items-center justify-between gap-2 border-b border-line bg-line-soft px-3 py-2 text-xs"
	>
		<span class="font-mono font-semibold">{label}</span>
		<span class="text-ink-muted">
			<span class="font-mono">−</span>
			{beforeLabel} · <span class="font-mono">+</span>
			{afterLabel}
			{#if diff.lines.length}
				· <span class="font-semibold text-success-ink">+{diff.added}</span>
				<span class="font-semibold text-danger-ink">−{diff.removed}</span>
			{/if}
		</span>
	</figcaption>
	{#if diff.lines.length === 0}
		<p class="px-3 py-4 text-sm text-ink-muted">{m.diff_no_changes()}</p>
	{:else}
		<!-- The scrollable diff must be focusable so keyboard users can scroll it. -->
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div class="max-h-[32rem] overflow-auto" tabindex="0" role="region" aria-label={label}>
			<table class="w-full border-collapse font-mono text-[12.5px] leading-[1.6]">
				<tbody>
					{#each diff.lines as line, i (i)}
						<tr class={rowClass[line.kind]}>
							{#if line.kind === 'hunk'}
								<td colspan="4" class="px-3 py-0.5 text-xs">{line.text}</td>
							{:else}
								<td class="w-10 px-2 text-right text-ink-faint select-none">{line.oldNo ?? ''}</td>
								<td class="w-10 px-2 text-right text-ink-faint select-none">{line.newNo ?? ''}</td>
								<td
									class="w-5 text-center select-none {line.kind === 'add'
										? 'text-success-ink'
										: line.kind === 'del'
											? 'text-danger-ink'
											: ''}"
								>
									{signOf[line.kind]}<span class="sr-only">
										{line.kind === 'add'
											? m.diff_added()
											: line.kind === 'del'
												? m.diff_removed()
												: ''}
									</span>
								</td>
								<td class="pr-3 break-all whitespace-pre-wrap">{line.text}</td>
							{/if}
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</figure>
