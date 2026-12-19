<script lang="ts">
	import type { StackPlan } from '#lib/api/client.ts';
	import PortCheckList from './PortCheckList.svelte';
	import { planRows, planNote } from '#lib/stacks.ts';
	import { m } from '#lib/i18n.ts';

	let {
		plan,
		activeRevision,
		envId = ''
	}: { plan: StackPlan; activeRevision?: number | null; envId?: string } = $props();

	const rows = $derived(planRows(plan));
	const note = $derived(planNote(plan));
</script>

{#if rows.length === 0}
	<p class="text-[13px] text-ink-muted">{m.stk_plan_no_services()}</p>
{:else if rows.every((r) => r.kind === 'unchanged') && activeRevision != null}
	<p class="text-[13px] text-ink-muted">
		{m.stk_plan_nothing({ rev: activeRevision })}
	</p>
{/if}
{#if rows.length}
	<ul class="flex flex-col">
		{#each rows as r, i (r.key)}
			<li
				class="flex items-baseline justify-between gap-3 py-2 text-[13px] {i < rows.length - 1
					? 'border-b border-line-soft'
					: ''}"
			>
				<span class="min-w-0 flex-1 [overflow-wrap:anywhere]">
					{#each r.names as n, j (n)}<b class="font-semibold">{n}</b>{j < r.names.length - 1
							? ', '
							: ''}{/each}
					{#if r.verb}<span> {r.verb}</span>{/if}
				</span>
				<span class="max-w-[55%] shrink-0 text-right text-ink-muted">{r.reason}</span>
			</li>
		{/each}
	</ul>
{/if}
{#if !plan.valid}
	<div
		class="rounded-lg border border-status-danger/40 bg-chip-error p-2.5 text-[13px] leading-normal"
	>
		<p class="font-semibold text-danger-ink">{m.stk_plan_dry_run_failed()}</p>
		<pre
			class="mt-1 max-h-40 overflow-auto font-mono text-[11.5px] break-all whitespace-pre-wrap text-ink-muted">{plan.output.trim()}</pre>
	</div>
{:else if note}
	<p class="rounded-lg bg-page p-2.5 text-[13px] leading-normal text-ink-muted">
		{note}
	</p>
{/if}
{#if plan.ports?.ports.length}
	<div class="flex flex-col gap-1.5 border-t border-line-soft pt-2.5">
		<h3 class="text-[13px] font-semibold">{m.pc_title()}</h3>
		{#if plan.ports.blocking}
			<p class="text-xs font-medium text-danger-ink">{m.pc_blocks_deploy()}</p>
		{/if}
		<PortCheckList check={plan.ports} entries={plan.ports.ports} {envId} howto />
	</div>
{/if}
