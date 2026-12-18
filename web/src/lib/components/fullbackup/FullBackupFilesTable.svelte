<script lang="ts">
	import { Download, Ellipsis, FlaskConical, Trash2, Upload } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		bytes,
		chipClass,
		fileCheck,
		fileData,
		fileScope,
		fileWhen,
		shortSum,
		type FullBackupFile,
		type FullBackupTestRestore,
		type Scope
	} from '#lib/fullbackup.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		files,
		scope,
		canExport,
		canImport,
		onchange
	}: {
		files: FullBackupFile[];
		scope: Scope;
		canExport: boolean;
		canImport: boolean;
		onchange: () => void;
	} = $props();

	type Filter = 'all' | 'auto' | 'manual';
	let filter = $state<Filter>('all');
	const shown = $derived(
		files.filter(
			(f) => filter === 'all' || (filter === 'auto' ? f.origin === 'auto' : f.origin !== 'auto')
		)
	);
	const nAuto = $derived(files.filter((f) => f.origin === 'auto').length);

	let busy = $state<Record<string, boolean>>({});
	async function check(f: FullBackupFile) {
		busy = { ...busy, [f.id]: true };
		try {
			const r = await call(
				api.POST('/full-backups/files/{fileId}/check', { params: { path: { fileId: f.id } } })
			);
			if (r.ok) toasts.success(m.fb_check_done_ok());
			else toasts.error(m.fb_check_done_bad(), (r.problems ?? []).join('; '));
			onchange();
		} catch (err) {
			toasts.error(m.fb_check_done_bad(), errorMessage(err));
		} finally {
			busy = { ...busy, [f.id]: false };
		}
	}

	let errorFile = $state<FullBackupFile | undefined>();
	let errorOpen = $state(false);

	let deleteFile = $state<FullBackupFile | undefined>();
	let deleteOpen = $state(false);
	async function remove() {
		if (!deleteFile) return;
		try {
			await call(
				api.DELETE('/full-backups/files/{fileId}', { params: { path: { fileId: deleteFile.id } } })
			);
			toasts.success(m.fb_deleted());
			onchange();
		} catch (err) {
			toasts.error(m.fb_delete_failed(), errorMessage(err));
		}
	}

	let testFile = $state<FullBackupFile | undefined>();
	let testOpen = $state(false);
	let testSecret = $state('');
	let testBusy = $state(false);
	let testResult = $state<FullBackupTestRestore | undefined>();
	let testError = $state('');
	async function runTest(e: SubmitEvent) {
		e.preventDefault();
		if (!testFile) return;
		testBusy = true;
		testError = '';
		testResult = undefined;
		try {
			testResult = await call(
				api.POST('/full-backups/files/{fileId}/test-restore', {
					params: { path: { fileId: testFile.id } },
					body: { secret: testSecret }
				})
			);
			testSecret = '';
			onchange();
		} catch (err) {
			testError = errorMessage(err);
		} finally {
			testBusy = false;
		}
	}

	function menu(f: FullBackupFile): MenuEntry[] {
		const items: MenuEntry[] = [];
		if (canImport && f.status === 'ok') {
			items.push({
				label: m.fb_test_restore(),
				icon: FlaskConical,
				onselect: () => {
					testFile = f;
					testResult = undefined;
					testError = '';
					testOpen = true;
				}
			});
			items.push({
				label: m.fb_import_this(),
				icon: Upload,
				href: `/backups/import?file=${encodeURIComponent(f.id)}${scope === 'server' ? '&scope=server' : ''}`
			});
		}
		if (canExport) {
			if (items.length) items.push('separator');
			items.push({
				label: m.fb_delete(),
				icon: Trash2,
				danger: true,
				onselect: () => {
					deleteFile = f;
					deleteOpen = true;
				}
			});
		}
		return items;
	}
</script>

<section class="card overflow-hidden" aria-labelledby="fb-files-title">
	<div class="flex flex-wrap items-start justify-between gap-3 px-5 pt-4 pb-3">
		<div>
			<h3 id="fb-files-title" class="font-display text-base font-bold">{m.fb_files_title()}</h3>
			<p class="mt-0.5 text-xs text-ink-muted">{m.fb_files_sub()}</p>
		</div>
		<div class="flex flex-wrap gap-2" role="group" aria-label={m.fb_files_filter()}>
			{#each [['all', m.fb_filter_all(), files.length], ['auto', m.fb_filter_auto(), nAuto], ['manual', m.fb_filter_manual(), files.length - nAuto]] as [id, label, n] (id)}
				<button
					type="button"
					aria-pressed={filter === id}
					class="rounded-full border px-3 py-1.5 text-[13px] {filter === id
						? 'border-select-line bg-select font-semibold text-brand-blue'
						: 'border-line bg-card text-ink hover:bg-line-soft'}"
					onclick={() => (filter = id as Filter)}
				>
					{label}
					{n}
				</button>
			{/each}
		</div>
	</div>
	<div class="relative overflow-x-auto">
		<table class="fb-table w-full min-w-[1040px]">
			<caption class="sr-only">{m.fb_files_title()}</caption>
			<thead>
				<tr>
					<th scope="col" class="w-[15%]">{m.fb_col_created()}</th>
					<th scope="col" class="w-[15%]">{m.fb_col_how()}</th>
					<th scope="col" class="w-[17%]">{m.fb_col_scope()}</th>
					<th scope="col" class="w-[8%] text-right">{m.fb_col_size()}</th>
					<th scope="col" class="w-[14%]">{m.fb_col_where()}</th>
					<th scope="col" class="w-[13%]">{m.fb_col_check()}</th>
					<th scope="col" class="w-[18%] text-right">
						<span class="sr-only">{m.col_actions()}</span>
					</th>
				</tr>
			</thead>
			<tbody>
				{#each shown as f (f.id)}
					{@const c = fileCheck(f)}
					<tr>
						<th scope="row">
							<span class="block text-[13px] font-bold">{fileWhen(f.createdAt)}</span>
							{#if f.sha256}<span class="font-mono text-xs text-ink-muted">
									{shortSum(f.sha256)}
								</span>{/if}
						</th>
						<td>
							{f.origin === 'auto' ? m.fb_auto_cap() : m.fb_manual_cap()}
							{#if f.origin !== 'auto' && f.createdBy}<span class="text-ink-muted">
									· {f.createdBy}
								</span>{/if}
						</td>
						<td>
							<span class="block">{fileScope(f)}</span>
							<span class="text-xs {f.withData ? 'font-semibold' : ''} text-ink-muted">
								{fileData(f)}
							</span>
						</td>
						<td class="text-right font-mono tabular-nums">
							{f.status === 'running' ? '…' : bytes(f.size)}
						</td>
						<td>
							{#if f.onTarget}{f.repositoryName ??
									f.repositoryId}{:else if f.downloadable}{m.fb_downloaded()}{:else}–{/if}
						</td>
						<td>
							<span
								class="inline-block rounded-full px-2 py-0.5 text-[11px] font-bold tracking-wide whitespace-nowrap uppercase {chipClass[
									c.tone
								]}"
							>
								{c.label}
							</span>
						</td>
						<td class="text-right">
							<div class="flex items-center justify-end gap-2">
								{#if f.status === 'failed'}
									<button
										type="button"
										class="btn btn-neutral btn-sm"
										onclick={() => {
											errorFile = f;
											errorOpen = true;
										}}
									>
										{m.fb_show_error()}
									</button>
								{:else if f.status === 'ok'}
									{#if !f.onTarget && f.downloadable}
										<span class="text-xs whitespace-nowrap text-ink-muted">
											{m.fb_only_download()}
										</span>
									{/if}
									{#if canExport && f.downloadable}
										<a
											href={`/api/v1/full-backups/files/${encodeURIComponent(f.id)}/download`}
											download={f.name}
											class="btn btn-neutral btn-sm"
											aria-label={m.fb_download_named({ name: f.name })}
											title={m.fb_download()}
										>
											<Download class="size-4" aria-hidden="true" />
										</a>
									{/if}
									{#if f.onTarget}
										<button
											type="button"
											class="btn btn-neutral btn-sm"
											disabled={busy[f.id]}
											onclick={() => check(f)}
										>
											{busy[f.id] ? m.fb_checking() : m.fb_check()}
										</button>
									{/if}
								{/if}
								{#if menu(f).length}
									<Menu
										label={m.fb_file_actions({ name: f.name })}
										items={menu(f)}
										triggerClass="btn btn-neutral btn-sm px-2"
									>
										{#snippet trigger()}<Ellipsis class="size-4" aria-hidden="true" />{/snippet}
									</Menu>
								{/if}
							</div>
						</td>
					</tr>
				{:else}
					<tr>
						<td colspan="7" class="py-8 text-center text-sm text-ink-muted">
							{m.fb_files_empty()}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
</section>

<Modal bind:open={errorOpen} title={m.fb_error_title()} size="dialog">
	{#if errorFile}
		<p class="text-sm text-ink-muted">{errorFile.name}</p>
		<pre
			class="mt-3 rounded-lg bg-term p-3 font-mono text-xs whitespace-pre-wrap text-term-ink">{errorFile.error}</pre>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-primary" onclick={() => (errorOpen = false)}>
			{m.common_close()}
		</button>
	{/snippet}
</Modal>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.fb_delete_title()}
	description={m.fb_delete_text({ name: deleteFile?.name ?? '' })}
	confirmLabel={m.fb_delete()}
	danger
	onconfirm={remove}
/>

<Modal bind:open={testOpen} title={m.fb_test_title()} description={testFile?.name} size="dialog">
	<form id="fb-test-form" class="flex flex-col gap-3" onsubmit={runTest}>
		<p class="text-sm text-ink-muted">{m.fb_test_text()}</p>
		<label class="flex flex-col gap-1.5 text-sm font-semibold">
			{m.fb_secret_label()}
			<input
				class="input font-normal"
				type="password"
				autocomplete="off"
				bind:value={testSecret}
				required
			/>
		</label>
		{#if testError}<Notice kind="error">{testError}</Notice>{/if}
		{#if testResult}
			<Notice kind="success" title={m.fb_test_result_ok()}>
				{m.fb_test_result({
					total: testResult.summary.total,
					same: testResult.summary.same,
					changed: testResult.summary.replace + testResult.summary.new,
					snaps: testResult.snapshots
				})}
			</Notice>
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-neutral" onclick={() => (testOpen = false)}>
			{m.common_close()}
		</button>
		<button
			type="submit"
			form="fb-test-form"
			class="btn btn-primary"
			disabled={testBusy || !testSecret}
		>
			{testBusy ? m.fb_testing() : m.fb_test_start()}
		</button>
	{/snippet}
</Modal>

<style>
	.fb-table {
		border-collapse: separate;
		border-spacing: 0;
	}
	.fb-table thead th {
		font-size: 11px;
		font-weight: 600;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: var(--color-brand-light);
		border-top: 1px solid var(--color-line);
		border-bottom: 1px solid var(--color-line);
	}
	.fb-table thead th.text-right,
	.fb-table td.text-right {
		text-align: right;
	}
	.fb-table tbody th,
	.fb-table td {
		font-size: 13px;
		font-weight: 400;
		text-align: left;
		padding: 11px 14px;
		border-bottom: 1px solid var(--color-line-soft);
		vertical-align: middle;
	}
	.fb-table tbody tr:last-child th,
	.fb-table tbody tr:last-child td {
		border-bottom: 0;
	}
</style>
