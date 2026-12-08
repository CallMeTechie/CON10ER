<script lang="ts">
	import { ArrowDownToLine, X } from '@lucide/svelte';
	import { tick, untrack } from 'svelte';
	import StatusChip from './StatusChip.svelte';
	import { api, call, errorMessage, type StackOperation } from '#lib/api/client.ts';
	import { stripAnsi } from '#lib/ansi.ts';
	import {
		operationDuration,
		operationKindLabel,
		operationStatusLabel,
		operationStatusTone
	} from '#lib/stacks.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	let {
		stackId,
		operation,
		onfinished,
		onclose
	}: {
		stackId: string;
		/** Operation to show; polled every second while it runs. */
		operation: StackOperation;
		onfinished?: (op: StackOperation) => void;
		onclose?: () => void;
	} = $props();

	let op = $state<StackOperation>(untrack(() => operation));
	let failure = $state('');
	let follow = $state(true);
	let pane: HTMLDivElement | undefined = $state();

	// Keyed by id: the parent may pass the same operation again with a newer status.
	const operationId = $derived(operation.id);

	$effect(() => {
		const id = operationId;
		op = untrack(() => operation);
		let stopped = false;
		let timer: ReturnType<typeof setTimeout> | undefined;
		const poll = async () => {
			try {
				const next = await call(
					api.GET('/stacks/{stackId}/operations/{operationId}', {
						params: { path: { stackId, operationId: id } }
					})
				);
				if (stopped) return;
				op = next;
				failure = '';
				if (next.status !== 'running') {
					onfinished?.(next);
					return;
				}
			} catch (err) {
				if (stopped) return;
				failure = errorMessage(err);
			}
			timer = setTimeout(poll, 1000);
		};
		void poll();
		return () => {
			stopped = true;
			clearTimeout(timer);
		};
	});

	const log = $derived(stripAnsi(op.log ?? ''));

	// Keep the newest output in view while following.
	$effect(() => {
		void log;
		if (!follow || !pane) return;
		void tick().then(() => pane && (pane.scrollTop = pane.scrollHeight));
	});

	function onScroll() {
		if (!pane) return;
		const atBottom = pane.scrollHeight - pane.scrollTop - pane.clientHeight < 24;
		follow = atBottom;
	}

	const duration = $derived(operationDuration(op));
</script>

<section
	class="on-dark flex flex-col overflow-hidden rounded-(--radius-card) bg-term"
	aria-label={m.op_region({ kind: operationKindLabel(op.kind) })}
>
	<div
		class="flex flex-wrap items-center gap-3 border-b border-term-line bg-term-bar px-4 py-2.5 text-[13px] text-term-ink"
	>
		<span class="font-semibold text-brand-light">{operationKindLabel(op.kind)}</span>
		<span role="status" aria-live="polite">
			<StatusChip
				small
				tone={operationStatusTone(op.status)}
				label={operationStatusLabel(op.status)}
			/>
		</span>
		<span class="text-term-muted">
			{m.op_started_by({ user: op.startedBy, when: formatDateTime(op.startedAt) })}
			{#if duration}· {duration}{/if}
		</span>
		<span class="flex-1"></span>
		{#if !follow}
			<button
				type="button"
				class="inline-flex h-7 items-center gap-1.5 rounded-md border border-nav-line px-2 text-xs font-semibold hover:bg-nav-raised"
				onclick={() => {
					follow = true;
					if (pane) pane.scrollTop = pane.scrollHeight;
				}}
			>
				<ArrowDownToLine class="size-3.5" aria-hidden="true" />{m.logs_follow()}
			</button>
		{/if}
		{#if onclose && op.status !== 'running'}
			<button
				type="button"
				class="grid size-7 place-items-center rounded-md hover:bg-nav-raised"
				aria-label={m.op_close()}
				onclick={onclose}
			>
				<X class="size-4" aria-hidden="true" />
			</button>
		{/if}
	</div>
	<!-- The scrollable output must be focusable so keyboard users can scroll it. -->
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<div
		bind:this={pane}
		class="max-h-80 min-h-24 overflow-auto px-4 py-3 font-mono text-[12.5px] leading-[1.6] break-all whitespace-pre-wrap text-term-ink"
		role="log"
		aria-label={m.op_output()}
		tabindex="0"
		onscroll={onScroll}
	>
		{log || (op.status === 'running' ? m.op_waiting_output() : m.op_no_output())}
	</div>
	{#if failure}
		<p class="border-t border-term-line px-4 py-2 text-xs text-[#fca5a5]">{failure}</p>
	{/if}
</section>
