<script lang="ts">
	import { ChevronDown, ChevronRight, FileText, GitCompare, History } from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import DiffView from './DiffView.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import StatusChip from './StatusChip.svelte';
	import {
		api,
		call,
		errorMessage,
		type StackDetail,
		type StackOperation,
		type StackRevision
	} from '#lib/api/client.ts';
	import { stripAnsi } from '#lib/ansi.ts';
	import {
		operationDuration,
		operationKindLabel,
		operationStatusLabel,
		operationStatusTone
	} from '#lib/stacks.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';

	let {
		stack,
		canDeploy,
		busy,
		reloadKey,
		onstarted
	}: {
		stack: StackDetail;
		canDeploy: boolean;
		busy: boolean;
		/** Changes whenever an operation finished, to reload both lists. */
		reloadKey: number;
		onstarted: (op: StackOperation) => void;
	} = $props();

	const stackId = $derived(stack.id ?? '');

	let revisions = $state<StackRevision[] | undefined>();
	let operations = $state<StackOperation[] | undefined>();
	let failure = $state('');

	async function load() {
		try {
			const [revs, ops] = await Promise.all([
				call(api.GET('/stacks/{stackId}/revisions', { params: { path: { stackId } } })),
				call(api.GET('/stacks/{stackId}/operations', { params: { path: { stackId } } }))
			]);
			revisions = revs;
			operations = ops;
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void reloadKey;
		void stackId;
		void load();
	});

	/** Full revision content, cached by number. */
	const contents = new Map<number, StackRevision>();
	async function revisionContent(n: number): Promise<StackRevision> {
		const cached = contents.get(n);
		if (cached) return cached;
		const r = await call(
			api.GET('/stacks/{stackId}/revisions/{revision}', {
				params: { path: { stackId, revision: n } }
			})
		);
		contents.set(n, r);
		return r;
	}

	// View / compare dialog
	type Compare = 'active' | 'draft';
	let viewOpen = $state(false);
	let viewRev = $state<StackRevision | undefined>();
	let viewMode = $state<'content' | Compare>('content');
	let viewOther = $state<{ compose: string; env: string; label: string } | undefined>();
	let viewBusy = $state(false);
	let viewFailure = $state('');

	async function open(r: StackRevision, mode: 'content' | Compare) {
		viewOpen = true;
		viewMode = mode;
		viewRev = undefined;
		viewOther = undefined;
		viewFailure = '';
		viewBusy = true;
		try {
			const full = await revisionContent(r.revision);
			if (mode === 'active') {
				const active = stack.activeRevision;
				if (active == null) throw new Error(m.history_no_active());
				const a = await revisionContent(active);
				viewOther = {
					compose: a.compose ?? '',
					env: a.env ?? '',
					label: m.history_rev_label({ rev: active })
				};
			} else if (mode === 'draft') {
				viewOther = {
					compose: stack.draft.compose,
					env: stack.draft.env,
					label: m.history_saved_draft()
				};
			}
			viewRev = full;
		} catch (err) {
			viewFailure = errorMessage(err);
		} finally {
			viewBusy = false;
		}
	}

	const viewTitle = $derived(
		!viewRev
			? m.history_revision_title({ rev: '…' })
			: viewMode === 'content'
				? m.history_revision_title({ rev: viewRev.revision })
				: m.history_compare_title({ rev: viewRev.revision, other: viewOther?.label ?? '' })
	);

	// Rollback
	let rollbackTarget = $state<StackRevision | undefined>();
	let rollbackOpen = $state(false);
	let rollbackBusy = $state(false);

	async function rollback() {
		if (!rollbackTarget) return;
		rollbackBusy = true;
		try {
			const op = await call(
				api.POST('/stacks/{stackId}/deploy', {
					params: { path: { stackId } },
					body: { revision: rollbackTarget.revision, pull: false }
				})
			);
			rollbackOpen = false;
			onstarted(op);
		} catch (err) {
			toasts.error(m.history_rollback_failed(), errorMessage(err));
		} finally {
			rollbackBusy = false;
		}
	}

	// Operation log rows
	let expanded = $state<Record<string, boolean>>({});
	let logs = $state<Record<string, string>>({});

	async function toggleLog(op: StackOperation) {
		const isOpen = !expanded[op.id];
		expanded = { ...expanded, [op.id]: isOpen };
		if (isOpen && (logs[op.id] === undefined || op.status === 'running')) {
			try {
				const full = await call(
					api.GET('/stacks/{stackId}/operations/{operationId}', {
						params: { path: { stackId, operationId: op.id } }
					})
				);
				logs = { ...logs, [op.id]: stripAnsi(full.log ?? '') };
			} catch (err) {
				logs = { ...logs, [op.id]: errorMessage(err) };
			}
		}
	}
</script>

<div class="flex flex-col gap-6">
	{#if failure}
		<Notice kind="error" title={m.history_load_failed()}>{failure}</Notice>
	{/if}

	<section class="flex flex-col gap-3" aria-labelledby="revisions-heading">
		<h2 id="revisions-heading" class="font-display text-lg font-semibold">
			{m.history_revisions()}
		</h2>
		<div class="card relative overflow-x-auto">
			{#if !revisions}
				<div class="p-6"><Spinner label={m.common_loading()} /></div>
			{:else}
				<table class="data-table min-w-[820px]">
					<caption class="sr-only">{m.history_revisions()}</caption>
					<thead>
						<tr>
							<th scope="col">{m.history_col_revision()}</th>
							<th scope="col">{m.history_col_date()}</th>
							<th scope="col">{m.history_col_author()}</th>
							<th scope="col">{m.history_col_comment()}</th>
							<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
						</tr>
					</thead>
					<tbody>
						{#each revisions as r (r.revision)}
							<tr class={r.active ? 'bg-[#f3f7fe]' : ''}>
								<td class="whitespace-nowrap">
									<span class="font-semibold tabular-nums">#{r.revision}</span>
									{#if r.active}
										<span class="ml-2">
											<StatusChip small tone="ok" label={m.history_active()} />
										</span>
									{/if}
								</td>
								<td class="whitespace-nowrap text-ink-muted">
									<time datetime={r.createdAt} title={formatDateTime(r.createdAt)}>
										{formatRelative(r.createdAt)}
									</time>
								</td>
								<td>{r.createdBy}</td>
								<td class="max-w-80 break-words">{r.comment ?? '–'}</td>
								<td class="text-right whitespace-nowrap">
									<div class="inline-flex flex-wrap justify-end gap-1.5">
										<button
											type="button"
											class="btn btn-ghost btn-sm"
											onclick={() => open(r, 'content')}
										>
											<FileText class="size-3.5" aria-hidden="true" />{m.history_view()}
											<span class="sr-only">: #{r.revision}</span>
										</button>
										{#if !r.active && stack.activeRevision != null}
											<button
												type="button"
												class="btn btn-ghost btn-sm"
												onclick={() => open(r, 'active')}
											>
												<GitCompare class="size-3.5" aria-hidden="true" />{m.history_vs_active()}
												<span class="sr-only">: #{r.revision}</span>
											</button>
										{/if}
										<button
											type="button"
											class="btn btn-ghost btn-sm"
											onclick={() => open(r, 'draft')}
										>
											<GitCompare class="size-3.5" aria-hidden="true" />{m.history_vs_draft()}
											<span class="sr-only">: #{r.revision}</span>
										</button>
										{#if canDeploy && !r.active}
											<button
												type="button"
												class="btn btn-secondary btn-sm"
												disabled={busy}
												onclick={() => {
													rollbackTarget = r;
													rollbackOpen = true;
												}}
											>
												<History class="size-3.5" aria-hidden="true" />{m.history_rollback()}
												<span class="sr-only">: #{r.revision}</span>
											</button>
										{/if}
									</div>
								</td>
							</tr>
						{:else}
							<tr>
								<td colspan="5" class="py-10 text-center text-ink-muted">
									{m.history_no_revisions()}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</div>
	</section>

	<section class="flex flex-col gap-3" aria-labelledby="operations-heading">
		<h2 id="operations-heading" class="font-display text-lg font-semibold">
			{m.history_operations()}
		</h2>
		<div class="card relative overflow-x-auto">
			{#if !operations}
				<div class="p-6"><Spinner label={m.common_loading()} /></div>
			{:else}
				<table class="data-table min-w-[760px]">
					<caption class="sr-only">{m.history_operations()}</caption>
					<thead>
						<tr>
							<th scope="col"><span class="sr-only">{m.history_log()}</span></th>
							<th scope="col">{m.history_col_kind()}</th>
							<th scope="col">{m.col_state()}</th>
							<th scope="col">{m.history_col_revision()}</th>
							<th scope="col">{m.history_col_user()}</th>
							<th scope="col">{m.history_col_started()}</th>
							<th scope="col">{m.history_col_duration()}</th>
						</tr>
					</thead>
					<tbody>
						{#each operations as op (op.id)}
							<tr>
								<td class="w-10">
									<button
										type="button"
										class="btn-ghost grid size-7 place-items-center rounded-md"
										aria-expanded={!!expanded[op.id]}
										aria-controls="oplog-{op.id}"
										aria-label={m.history_toggle_log({
											kind: operationKindLabel(op.kind),
											when: formatDateTime(op.startedAt)
										})}
										onclick={() => toggleLog(op)}
									>
										{#if expanded[op.id]}
											<ChevronDown class="size-4" aria-hidden="true" />
										{:else}
											<ChevronRight class="size-4" aria-hidden="true" />
										{/if}
									</button>
								</td>
								<td>{operationKindLabel(op.kind)}</td>
								<td>
									<StatusChip
										small
										tone={operationStatusTone(op.status)}
										label={operationStatusLabel(op.status)}
									/>
								</td>
								<td class="tabular-nums">{op.revision != null ? `#${op.revision}` : '–'}</td>
								<td>{op.startedBy}</td>
								<td class="whitespace-nowrap text-ink-muted">
									<time datetime={op.startedAt} title={formatDateTime(op.startedAt)}>
										{formatRelative(op.startedAt)}
									</time>
								</td>
								<td class="whitespace-nowrap text-ink-muted">{operationDuration(op) ?? '–'}</td>
							</tr>
							{#if expanded[op.id]}
								<tr id="oplog-{op.id}">
									<td colspan="7" class="bg-line-soft">
										{#if logs[op.id] === undefined}
											<Spinner label={m.common_loading()} />
										{:else}
											<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
											<pre
												class="on-dark max-h-72 overflow-auto rounded-lg bg-term px-4 py-3 font-mono text-[12.5px] leading-[1.6] break-all whitespace-pre-wrap text-term-ink"
												tabindex="0"
												aria-label={m.op_output()}>{logs[op.id] || m.op_no_output()}</pre>
										{/if}
									</td>
								</tr>
							{/if}
						{:else}
							<tr>
								<td colspan="7" class="py-10 text-center text-ink-muted">
									{m.history_no_operations()}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</div>
	</section>
</div>

<Modal bind:open={viewOpen} size="xl" title={viewTitle}>
	{#if viewBusy}
		<Spinner label={m.common_loading()} />
	{:else if viewFailure}
		<Notice kind="error">{viewFailure}</Notice>
	{:else if viewRev}
		{#if viewMode === 'content'}
			<div class="flex flex-col gap-4">
				<p class="text-sm text-ink-muted">
					{m.history_revision_meta({
						user: viewRev.createdBy,
						when: formatDateTime(viewRev.createdAt)
					})}
					{#if viewRev.comment}· {viewRev.comment}{/if}
				</p>
				<div class="flex flex-col gap-1.5">
					<h3 class="font-mono text-sm font-semibold">compose.yaml</h3>
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<pre
						class="max-h-[28rem] overflow-auto rounded-lg border border-line bg-line-soft px-4 py-3 font-mono text-[12.5px] leading-[1.6] whitespace-pre"
						tabindex="0"
						aria-label="compose.yaml">{viewRev.compose ?? ''}</pre>
				</div>
				{#if viewRev.env}
					<div class="flex flex-col gap-1.5">
						<h3 class="font-mono text-sm font-semibold">.env</h3>
						<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
						<pre
							class="max-h-60 overflow-auto rounded-lg border border-line bg-line-soft px-4 py-3 font-mono text-[12.5px] leading-[1.6] whitespace-pre"
							tabindex="0"
							aria-label=".env">{viewRev.env}</pre>
					</div>
				{/if}
			</div>
		{:else if viewOther}
			{@const revLabel = m.history_rev_label({ rev: viewRev.revision })}
			<div class="flex flex-col gap-4">
				<DiffView
					before={viewRev.compose ?? ''}
					after={viewOther.compose}
					label="compose.yaml"
					beforeLabel={revLabel}
					afterLabel={viewOther.label}
				/>
				{#if (viewRev.env ?? '') !== viewOther.env}
					<DiffView
						before={viewRev.env ?? ''}
						after={viewOther.env}
						label=".env"
						beforeLabel={revLabel}
						afterLabel={viewOther.label}
					/>
				{/if}
			</div>
		{/if}
	{/if}
	{#snippet footer()}
		{#if viewRev && canDeploy && !viewRev.active}
			{@const target = viewRev}
			<button
				type="button"
				class="btn btn-secondary"
				disabled={busy}
				onclick={() => {
					viewOpen = false;
					rollbackTarget = target;
					rollbackOpen = true;
				}}
			>
				<History class="size-4" aria-hidden="true" />{m.history_rollback()}
			</button>
		{/if}
		<button type="button" class="btn btn-ghost" onclick={() => (viewOpen = false)}>
			{m.common_close()}
		</button>
	{/snippet}
</Modal>

<ConfirmDialog
	bind:open={rollbackOpen}
	title={m.history_rollback_title({ rev: rollbackTarget?.revision ?? 0 })}
	description={m.history_rollback_description()}
	confirmLabel={m.history_rollback()}
	busy={rollbackBusy}
	onconfirm={rollback}
/>
