<script lang="ts">
	/** Shows a unified diff computed by the server, line by line with colours and signs. */
	let { diff, label }: { diff: string; label: string } = $props();

	const lines = $derived(diff.replace(/\n$/, '').split('\n'));
	function kind(line: string): 'add' | 'del' | 'hunk' | 'head' | 'ctx' {
		if (line.startsWith('+++') || line.startsWith('---')) return 'head';
		if (line.startsWith('@@')) return 'hunk';
		if (line.startsWith('+')) return 'add';
		if (line.startsWith('-')) return 'del';
		return 'ctx';
	}
	const cls = {
		add: 'bg-chip-ok',
		del: 'bg-chip-error',
		hunk: 'bg-select text-brand-blue',
		head: 'font-semibold text-ink-muted',
		ctx: ''
	};
</script>

<!-- The scrollable diff must be focusable so keyboard users can scroll it. -->
<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div
	class="max-h-[28rem] overflow-auto rounded-lg border border-line bg-card font-mono text-[12.5px] leading-[1.6]"
	tabindex="0"
	role="region"
	aria-label={label}
>
	{#each lines as line, i (i)}
		<div class="px-3 break-all whitespace-pre-wrap {cls[kind(line)]}">{line || ' '}</div>
	{/each}
</div>
