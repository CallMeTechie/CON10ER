<script lang="ts">
	import { Archive, Trash2 } from '@lucide/svelte';
	import Modal from '../Modal.svelte';
	import type { ApprovalRequest, PlanStep } from '#lib/approvals.svelte.ts';
	import { inlineMarkdown } from '#lib/assistantchat.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Dangerous steps of the assistant (delete a stack with its volumes, remove a
	 * volume, restore): the person types the name of what goes away (0.8.0). The
	 * server checks the typed names again.
	 */
	let {
		open = $bindable(false),
		approval: a,
		steps,
		busy = false,
		onconfirm
	}: {
		open?: boolean;
		approval: ApprovalRequest;
		/** The dangerous steps that are about to run. */
		steps: PlanStep[];
		busy?: boolean;
		onconfirm: (names: string[]) => void;
	} = $props();

	let typed = $state<string[]>([]);
	$effect(() => {
		if (open) typed = steps.map(() => '');
	});

	const backup = $derived(a.steps.find((s) => s.auto === 'backup'));
	const first = $derived(steps[0]);
	const ok = $derived(steps.every((s, i) => (typed[i] ?? '').trim() === s.confirmName));
	const numberOf = (s: PlanStep) => s.number ?? a.steps.indexOf(s) + 1;
	const who = $derived(session.user?.username ?? '');
	const inputId = $props.id();
</script>

{#snippet rich(text: string)}{#each inlineMarkdown(text) as p, k (k)}{#if p.kind === 'bold'}<b
				class="font-semibold"
			>
				{p.text}
			</b>{:else if p.kind === 'code'}<code class="font-mono text-[12.5px]">
				{p.text}
			</code>{:else}{p.text}{/if}{/each}{/snippet}

<Modal
	bind:open
	size="md"
	title={first ? m.dock_danger_title({ name: first.confirmName ?? '' }) : ''}
	description={first ? m.dock_danger_sub({ n: numberOf(first), count: a.steps.length }) : undefined}
>
	{#snippet leading()}
		<span
			class="grid size-10 flex-none place-items-center rounded-[10px] bg-chip-error text-danger-ink"
			aria-hidden="true"
		>
			<Trash2 class="size-5" />
		</span>
	{/snippet}
	<div class="flex flex-col gap-4 text-sm" data-testid="danger-dialog">
		{#each steps as s, i (i)}
			<div class="flex flex-col gap-2">
				<p>{@render rich(s.summary)}</p>
				{#if s.details?.length}
					<ul class="divide-y divide-line-soft rounded-lg border border-line">
						{#each s.details as d, k (k)}
							<li class="flex justify-between gap-3 px-3 py-2 font-mono text-[12.5px]">
								<span>{d.label}</span><span class="text-ink-muted">{d.value}</span>
							</li>
						{/each}
					</ul>
				{/if}
			</div>
		{/each}
		{#if backup}
			<div
				class="flex gap-2.5 rounded-[10px] border border-[#b7e4c7] bg-[#eefaf2] px-3.5 py-3 text-[13px] text-[#166534]"
			>
				<Archive class="mt-0.5 size-4 flex-none" aria-hidden="true" />
				<span>{m.dock_danger_backup({ n: numberOf(backup) })}</span>
			</div>
		{/if}
		{#each steps as s, i (i)}
			<div class="flex flex-col gap-1.5">
				<label for="{inputId}-{i}" class="font-semibold">
					{m.dock_danger_type_before()}
					<code class="rounded bg-chip-error px-1.5 py-px font-mono text-danger-ink">
						{s.confirmName}
					</code>{m.dock_danger_type_after()}
				</label>
				<input
					id="{inputId}-{i}"
					class="input font-mono"
					aria-invalid={!!(typed[i] ?? '') && (typed[i] ?? '').trim() !== s.confirmName}
					autocomplete="off"
					spellcheck="false"
					bind:value={typed[i]}
					data-testid="danger-input"
				/>
			</div>
		{/each}
		<p class="text-xs text-ink-muted">
			{m.dock_danger_note_before()}<b class="font-semibold">
				{m.dock_danger_note_audit({ user: who })}
			</b>.
		</p>
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-secondary" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="button"
			class="btn btn-danger"
			disabled={!ok || busy}
			onclick={() => onconfirm(typed.map((t) => t.trim()))}
			data-testid="danger-confirm"
		>
			<Trash2 class="size-4" aria-hidden="true" />
			{m.dock_danger_confirm()}
		</button>
	{/snippet}
</Modal>
